package client

import (
	"crypto/x509"
	"errors"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestReconnectBackoffGrowsAndCaps(t *testing.T) {
	backoff := &reconnectBackoff{}
	expected := []struct {
		min time.Duration
		max time.Duration
	}{
		{500 * time.Millisecond, time.Second},
		{time.Second, 2 * time.Second},
		{2 * time.Second, 4 * time.Second},
		{4 * time.Second, 8 * time.Second},
		{8 * time.Second, 16 * time.Second},
		{16 * time.Second, 32 * time.Second},
		{30 * time.Second, 60 * time.Second},
		{30 * time.Second, 60 * time.Second},
	}

	for index, bounds := range expected {
		delay, class := backoff.next(errors.New("dial failed"))
		if class != reconnectClassTransient {
			t.Fatalf("attempt %d: unexpected class %s", index+1, class)
		}
		if delay < bounds.min || delay > bounds.max {
			t.Fatalf("attempt %d: delay %s outside [%s, %s]", index+1, delay, bounds.min, bounds.max)
		}
	}
}

func TestReconnectBackoffResetsAfterLogin(t *testing.T) {
	backoff := &reconnectBackoff{}
	for i := 0; i < 5; i++ {
		_, _ = backoff.next(errors.New("dial failed"))
	}
	backoff.reset()

	delay, class := backoff.next(errors.New("dial failed"))
	if class != reconnectClassTransient {
		t.Fatalf("unexpected class: %s", class)
	}
	if delay < 500*time.Millisecond || delay > time.Second {
		t.Fatalf("expected first delay in [500ms, 1s], got %s", delay)
	}
}

func TestReconnectBackoffClassifiesDeterministicTLSFailure(t *testing.T) {
	backoff := &reconnectBackoff{}
	delay, class := backoff.next(x509.UnknownAuthorityError{})
	if class != reconnectClassDeterministic {
		t.Fatalf("unexpected class: %s", class)
	}
	if delay < 5*time.Minute || delay > 5*time.Minute+30*time.Second {
		t.Fatalf("expected deterministic delay in [5m, 5m30s], got %s", delay)
	}
}

func TestReconnectBackoffClassifiesProtocolVersionFailure(t *testing.T) {
	backoff := &reconnectBackoff{}
	_, class := backoff.next(&protocol.ProtocolError{Code: protocol.ErrorCodeProtocolInvalidVersion})
	if class != reconnectClassDeterministic {
		t.Fatalf("unexpected class: %s", class)
	}
}

func TestReconnectBackoffClassifiesConflict(t *testing.T) {
	backoff := &reconnectBackoff{}
	delay, class := backoff.next(&remoteError{
		Code:      protocol.ErrorCodeAuthClientLimitReached,
		Retryable: false,
		Message:   "other frpc already online",
	})
	if class != reconnectClassConflict {
		t.Fatalf("unexpected class: %s", class)
	}
	if delay < 30*time.Second || delay > 60*time.Second {
		t.Fatalf("expected conflict delay in [30s, 60s], got %s", delay)
	}
}

func TestReconnectBackoffClassifiesNonRetryableRemoteError(t *testing.T) {
	backoff := &reconnectBackoff{}
	delay, class := backoff.next(&remoteError{
		Code:      protocol.ErrorCodeAuthFailed,
		Retryable: false,
		Message:   "invalid key",
	})
	if class != reconnectClassDeterministic {
		t.Fatalf("unexpected class: %s", class)
	}
	if delay < 5*time.Minute || delay > 5*time.Minute+30*time.Second {
		t.Fatalf("expected deterministic delay in [5m, 5m30s], got %s", delay)
	}
}
