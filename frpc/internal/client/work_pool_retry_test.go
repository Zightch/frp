package client

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkPoolRetryDelayGrowsAndCaps(t *testing.T) {
	cases := []struct {
		failures int
		want     time.Duration
	}{
		{failures: 0, want: 0},
		{failures: 1, want: 250 * time.Millisecond},
		{failures: 2, want: 500 * time.Millisecond},
		{failures: 3, want: time.Second},
		{failures: 4, want: 2 * time.Second},
		{failures: 5, want: 4 * time.Second},
		{failures: 6, want: 8 * time.Second},
		{failures: 7, want: 16 * time.Second},
		{failures: 8, want: workPoolRetryMax},
		{failures: 32, want: workPoolRetryMax},
	}

	for _, testCase := range cases {
		if got := workPoolRetryDelay(testCase.failures); got != testCase.want {
			t.Fatalf("workPoolRetryDelay(%d) = %s, want %s", testCase.failures, got, testCase.want)
		}
	}
}

func TestWorkPoolHealthAdvancesOneStepPerCooldown(t *testing.T) {
	now := time.Unix(1700000000, 0)
	health := &workPoolHealth{now: func() time.Time { return now }}
	failure := errors.New("dial tcp 203.0.113.9:6998: connect: connection refused")

	failures, delay, stepped := health.recordFailure(failure)
	if !stepped || failures != 1 || delay != 250*time.Millisecond {
		t.Fatalf("first failure: got failures=%d delay=%s stepped=%v", failures, delay, stepped)
	}

	// 同一次补池会并发拨出多条连接，它们的失败几乎同时返回，不能继续推进退避。
	for i := 0; i < 31; i++ {
		_, _, stepped = health.recordFailure(failure)
		if stepped {
			t.Fatalf("第 %d 次并发失败不应推进退避", i+2)
		}
	}

	now = now.Add(250 * time.Millisecond)
	failures, delay, stepped = health.recordFailure(failure)
	if !stepped || failures != 2 || delay != 500*time.Millisecond {
		t.Fatalf("second step: got failures=%d delay=%s stepped=%v", failures, delay, stepped)
	}
}

func TestWorkPoolHealthResetsAfterCarryingTraffic(t *testing.T) {
	now := time.Unix(1700000000, 0)
	health := &workPoolHealth{now: func() time.Time { return now }}
	failure := errors.New("read tcp: connection reset by peer")

	for i := 0; i < 4; i++ {
		health.recordFailure(failure)
		now = now.Add(workPoolRetryDelay(i + 1))
	}
	if got := health.cooldown(); got != 0 {
		t.Fatalf("冷却结束后 cooldown 应为 0，实际 %s", got)
	}

	health.recordSuccess()

	failures, delay, stepped := health.recordFailure(failure)
	if !stepped || failures != 1 || delay != 250*time.Millisecond {
		t.Fatalf("成功后应从头计数: got failures=%d delay=%s stepped=%v", failures, delay, stepped)
	}
}

func TestWorkPoolHealthRejectsRefillDuringCooldown(t *testing.T) {
	now := time.Unix(1700000000, 0)
	health := &workPoolHealth{now: func() time.Time { return now }}
	health.recordFailure(errors.New("dial tcp: connection refused"))

	if got := health.cooldown(); got != 250*time.Millisecond {
		t.Fatalf("cooldown = %s, want 250ms", got)
	}

	now = now.Add(100 * time.Millisecond)
	if got := health.cooldown(); got != 150*time.Millisecond {
		t.Fatalf("cooldown = %s, want 150ms", got)
	}

	now = now.Add(200 * time.Millisecond)
	if got := health.cooldown(); got != 0 {
		t.Fatalf("cooldown = %s, want 0", got)
	}
}

func TestIsSessionFatalWorkPoolError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "证书校验失败",
			err:  fmt.Errorf("tls handshake with frps:6998 failed: %w", x509.UnknownAuthorityError{}),
			want: true,
		},
		{
			name: "x509 文本错误",
			err:  errors.New("x509: certificate signed by unknown authority"),
			want: true,
		},
		{
			name: "终态远端错误",
			err:  &remoteError{Code: 1002, Retryable: false, Message: "auth failed"},
			want: true,
		},
		{
			name: "连接被拒",
			err:  errors.New("dial tcp 203.0.113.9:6998: connect: connection refused"),
			want: false,
		},
		{
			name: "对端关闭",
			err:  io.EOF,
			want: false,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := isSessionFatalWorkPoolError(testCase.err); got != testCase.want {
				t.Fatalf("isSessionFatalWorkPoolError(%v) = %v, want %v", testCase.err, got, testCase.want)
			}
		})
	}
}

// 证书类补池失败必须在会话内升级为会话重建：一次性结束会话，
// 并且拨号次数受补池批次上限约束，不能形成持续握手风暴。
func TestClientRunSessionRebuildsOnWorkPoolCertificateFailure(t *testing.T) {
	credentials := testCredentials(t)
	var workSecret [32]byte
	copy(workSecret[:], []byte("0123456789abcdef0123456789abcdef"))

	controlClientConn, controlServerConn := net.Pipe()
	defer controlClientConn.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")

	var dials atomic.Int32
	client.dialContext = func(context.Context, string, string) (net.Conn, error) {
		dials.Add(1)
		return nil, fmt.Errorf("tls handshake with frps:6998 failed: %w", x509.UnknownAuthorityError{})
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	controlDone := make(chan struct{})
	go func() {
		defer close(controlDone)
		defer controlServerConn.Close()
		serveControlSession(t, controlServerConn, credentials, 11, workSecret, 32)
		<-ctx.Done()
	}()

	runDone := make(chan error, 1)
	go func() {
		runDone <- client.runSession(ctx, controlClientConn, credentials)
	}()

	select {
	case err := <-runDone:
		if err == nil {
			t.Fatal("证书类补池失败应结束当前会话")
		}
		if !isTLSHandshakeError(err) {
			t.Fatalf("会话结束原因应为证书错误，实际 %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("补池一直失败但没有结束会话")
	}

	if got := dials.Load(); got > int32(maxConcurrentTCPWorkOpens) {
		t.Fatalf("补池拨号 %d 次，超过单批上限 %d", got, maxConcurrentTCPWorkOpens)
	}

	cancel()
	select {
	case <-controlDone:
	case <-time.After(2 * time.Second):
		t.Fatal("control server did not exit")
	}
}
