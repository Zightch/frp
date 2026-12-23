package client

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/transport"
)

func TestClientRunSession(t *testing.T) {
	credentials := testCredentials(t)

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		defer serverConn.Close()

		performPlainTransportHello(t, serverConn, credentials.ClientID)

		frame := readFrame(t, serverConn)
		if frame.Type != protocol.TypeAuthBegin {
			t.Errorf("expected auth.begin, got %s", frame.Type.String())
			return
		}
		begin, err := protocol.UnmarshalAuthBegin(frame.Body)
		if err != nil {
			t.Errorf("unmarshal auth.begin: %v", err)
			return
		}

		frame = serveAuthChallenge(t, serverConn, frame, credentials)

		helloBodyValue, err := protocol.MarshalServerHello(protocol.ServerHello{
			HeartbeatIntervalMs: 50,
			SessionID:           11,
			ServerVersion:       "test-server",
		})
		if err != nil {
			t.Errorf("marshal server.hello: %v", err)
			return
		}
		writeFrame(t, serverConn, protocol.Frame{
			Type:      protocol.TypeServerHello,
			RequestID: frame.RequestID,
			Body:      helloBodyValue,
		})

		configPushBodyValue, err := protocol.MarshalConfigPush(protocol.ConfigPush{
			ConfigVersion: 99,
			GeneratedAtMs: 1234,
			Tunnels: []protocol.TunnelEntry{
				{
					TunnelID:    1,
					Protocol:    protocol.ProtocolTCP,
					TunnelFlags: protocol.TunnelFlagEnabled,
					RemoteStart: 20000,
					RemoteEnd:   20000,
					LocalHost:   mustHost(t, "127.0.0.1"),
					LocalStart:  22,
					LocalEnd:    22,
				},
			},
		})
		if err != nil {
			t.Errorf("marshal config.push: %v", err)
			return
		}
		writeFrame(t, serverConn, protocol.Frame{
			Type:      protocol.TypeConfigPush,
			RequestID: 2147483648,
			Body:      configPushBodyValue,
		})

		frame = readFrame(t, serverConn)
		if frame.Type != protocol.TypeConfigAck {
			t.Errorf("expected config.ack, got %s", frame.Type.String())
			return
		}

		frame = readFrame(t, serverConn)
		if frame.Type != protocol.TypeHeartbeatPing {
			t.Errorf("expected heartbeat.ping, got %s", frame.Type.String())
			return
		}
		ping, err := protocol.UnmarshalHeartbeatPing(frame.Body)
		if err != nil {
			t.Errorf("unmarshal heartbeat.ping: %v", err)
			return
		}
		if ping.LastAckedConfigVersion != 99 {
			t.Errorf("unexpected last acked config version: %d", ping.LastAckedConfigVersion)
			return
		}

		pongBodyValue, err := protocol.MarshalHeartbeatPong(protocol.HeartbeatPong{
			ClientUnixMs: ping.ClientUnixMs,
			ServerUnixMs: uint64(time.Now().UTC().UnixMilli()),
		})
		if err != nil {
			t.Errorf("marshal heartbeat.pong: %v", err)
			return
		}
		writeFrame(t, serverConn, protocol.Frame{
			Type:      protocol.TypeHeartbeatPong,
			RequestID: frame.RequestID,
			Body:      pongBodyValue,
		})

		if begin.ClientID != credentials.ClientID {
			t.Errorf("unexpected client id")
			return
		}

		cancel()
		<-ctx.Done()
	}()

	if err := client.runSession(ctx, clientConn, credentials); err != nil {
		t.Fatalf("run session: %v", err)
	}

	select {
	case <-serverDone:
	case <-time.After(2 * time.Second):
		t.Fatal("mock server did not exit")
	}
}

func TestClientRunRetriesWithFixedDelay(t *testing.T) {
	credentials := testCredentials(t)
	logBuffer := &bytes.Buffer{}
	client := New(
		testConfig(),
		slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug})),
		"test-client",
	)

	dialCount := 0
	serverDone := make(chan struct{}, 1)
	client.dialContext = func(_ context.Context, _, _ string) (net.Conn, error) {
		dialCount++
		clientConn, serverConn := net.Pipe()
		go func() {
			defer close(serverDone)
			defer serverConn.Close()

			performPlainTransportHello(t, serverConn, credentials.ClientID)

			frame := readFrame(t, serverConn)
			if frame.Type != protocol.TypeAuthBegin {
				t.Errorf("expected auth.begin, got %s", frame.Type.String())
				return
			}

			frame = serveAuthChallenge(t, serverConn, frame, credentials)

			errorBody, err := protocol.MarshalErrorBody(protocol.ErrorBody{
				ErrorCode: protocol.ErrorCodeAuthClientLimitReached,
				Retryable: false,
				Message:   "other frpc already online ip=203.0.113.10:7000",
			})
			if err != nil {
				t.Errorf("marshal error body: %v", err)
				return
			}
			writeFrame(t, serverConn, protocol.Frame{
				Type:      protocol.TypeError,
				RequestID: frame.RequestID,
				Body:      errorBody,
			})
		}()
		return clientConn, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wait time.Duration
	client.reconnectSleep = func(_ context.Context, delay time.Duration) bool {
		wait = delay
		cancel()
		return false
	}

	if err := client.Run(ctx, credentials); err != nil {
		t.Fatalf("run should keep retrying, got %v", err)
	}
	if dialCount != 1 {
		t.Fatalf("expected one dial attempt, got %d", dialCount)
	}
	if wait != reconnectDelay {
		t.Fatalf("expected fixed reconnect delay %s, got %s", reconnectDelay, wait)
	}
	if !strings.Contains(logBuffer.String(), "重连 frps 中...") {
		t.Fatalf("expected one reconnect log, got %q", logBuffer.String())
	}

	select {
	case <-serverDone:
	case <-time.After(2 * time.Second):
		t.Fatal("mock server did not exit")
	}
}

func TestClientRunReconnectKeepsFixedDelayAndLogsEachDisconnect(t *testing.T) {
	credentials := testCredentials(t)
	logBuffer := &bytes.Buffer{}
	client := New(
		testConfig(),
		slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelInfo})),
		"test-client",
	)

	var dialCount int
	serverDone := make(chan struct{}, 3)
	client.dialContext = func(_ context.Context, _, _ string) (net.Conn, error) {
		dialCount++
		attempt := dialCount
		clientConn, serverConn := net.Pipe()
		go func() {
			defer func() { serverDone <- struct{}{} }()
			defer serverConn.Close()

			performPlainTransportHello(t, serverConn, credentials.ClientID)

			frame := readFrame(t, serverConn)
			if frame.Type != protocol.TypeAuthBegin {
				t.Errorf("expected auth.begin, got %s", frame.Type.String())
				return
			}
			frame = serveAuthChallenge(t, serverConn, frame, credentials)

			if attempt < 3 {
				errorBody, err := protocol.MarshalErrorBody(protocol.ErrorBody{
					ErrorCode: protocol.ErrorCodeAuthClientLimitReached,
					Retryable: true,
					Message:   "auth rejected",
				})
				if err != nil {
					t.Errorf("marshal error body: %v", err)
					return
				}
				writeFrame(t, serverConn, protocol.Frame{
					Type:      protocol.TypeError,
					RequestID: frame.RequestID,
					Body:      errorBody,
				})
				return
			}

			helloBody, err := protocol.MarshalServerHello(protocol.ServerHello{
				HeartbeatIntervalMs: 60000,
				SessionID:           11,
				ServerVersion:       "test-server",
			})
			if err != nil {
				t.Errorf("marshal server.hello: %v", err)
				return
			}
			writeFrame(t, serverConn, protocol.Frame{
				Type:      protocol.TypeServerHello,
				RequestID: frame.RequestID,
				Body:      helloBody,
			})

			pushBody, err := protocol.MarshalConfigPush(protocol.ConfigPush{
				ConfigVersion: 1,
				GeneratedAtMs: 1,
			})
			if err != nil {
				t.Errorf("marshal config.push: %v", err)
				return
			}
			writeFrame(t, serverConn, protocol.Frame{
				Type:      protocol.TypeConfigPush,
				RequestID: 2147483648,
				Body:      pushBody,
			})

			ack := readFrame(t, serverConn)
			if ack.Type != protocol.TypeConfigAck {
				t.Errorf("expected config.ack, got %s", ack.Type.String())
			}
			// 返回后关闭控制连接，模拟成功登录后又断线。
		}()
		return clientConn, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var waits []time.Duration
	client.reconnectSleep = func(_ context.Context, delay time.Duration) bool {
		waits = append(waits, delay)
		if len(waits) >= 3 {
			cancel()
			return false
		}
		return true
	}

	if err := client.Run(ctx, credentials); err != nil {
		t.Fatalf("run: %v", err)
	}
	if dialCount != 3 {
		t.Fatalf("expected three dial attempts, got %d", dialCount)
	}
	if len(waits) != 3 {
		t.Fatalf("expected three reconnect waits, got %d", len(waits))
	}
	for index, wait := range waits {
		if wait != reconnectDelay {
			t.Fatalf("wait %d = %s, want fixed %s", index+1, wait, reconnectDelay)
		}
	}
	if got := strings.Count(logBuffer.String(), "重连 frps 中..."); got != 2 {
		t.Fatalf("expected one reconnect info line per disconnect (2), got %d: %q", got, logBuffer.String())
	}

	for i := 0; i < 3; i++ {
		select {
		case <-serverDone:
		case <-time.After(2 * time.Second):
			t.Fatal("mock server did not exit")
		}
	}
}

func writeFrame(t *testing.T, conn net.Conn, frame protocol.Frame) {
	t.Helper()

	frameBytes, err := frame.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	if err := transport.WriteFrame(conn, frameBytes, time.Second); err != nil {
		t.Fatalf("write frame: %v", err)
	}
}

func performPlainTransportHello(t *testing.T, conn net.Conn, clientID [16]byte) {
	t.Helper()

	frame := readFrame(t, conn)
	if frame.Type != protocol.TypeTransportClientHello {
		t.Fatalf("expected transport.client_hello, got %s", frame.Type.String())
	}

	hello, err := protocol.UnmarshalTransportClientHello(frame.Body)
	if err != nil {
		t.Fatalf("unmarshal transport.client_hello: %v", err)
	}
	if hello.ClientID != clientID {
		t.Fatal("unexpected client id in transport.client_hello")
	}
}

func readFrame(t *testing.T, conn net.Conn) protocol.Frame {
	t.Helper()

	frameBytes, err := transport.ReadFrame(conn, time.Second)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	frame, err := protocol.ParseFrame(frameBytes)
	if err != nil {
		t.Fatalf("parse frame: %v", err)
	}
	return frame
}

func mustHost(t *testing.T, value string) protocol.Host {
	t.Helper()

	host, err := protocol.ParseHost(value)
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}
	return host
}

func isNetClosed(err error) bool {
	if err == nil {
		return false
	}
	return err.Error() == "io: read/write on closed pipe"
}

// currentState 仅用于测试：读取当前会话状态，避免为测试保留生产 API。
func (c *Client) currentState() *sessionState {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.state
}
