package wiring

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

func TestServerReadsTimeoutProviderOnEveryUse(t *testing.T) {
	provider := testTimeouts(nil)
	server := NewServer(
		Options{Timeouts: provider},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	if got, want := server.tcpWorkAcquireWaitTimeout(), 200*time.Millisecond; got != want {
		t.Fatalf("unexpected default acquire wait: got %v want %v", got, want)
	}
	if got, want := server.timeouts().ControlWrite, 5*time.Second; got != want {
		t.Fatalf("unexpected default write timeout: got %v want %v", got, want)
	}

	values := provider.Current()
	values.TCPWorkAcquireWait = 2 * time.Second
	values.ControlWrite = 10 * time.Second
	provider.Store(values)

	if got, want := server.tcpWorkAcquireWaitTimeout(), 2*time.Second; got != want {
		t.Fatalf("acquire wait did not follow provider: got %v want %v", got, want)
	}
	if got, want := server.timeouts().ControlWrite, 10*time.Second; got != want {
		t.Fatalf("write timeout did not follow provider: got %v want %v", got, want)
	}
}

func TestServerFallsBackToDefaultsWithoutProvider(t *testing.T) {
	server := NewServer(
		Options{},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	if got, want := server.tcpWorkAcquireWaitTimeout(), 200*time.Millisecond; got != want {
		t.Fatalf("unexpected fallback acquire wait: got %v want %v", got, want)
	}
	if got, want := server.RuntimeScanPoll(), 5*time.Second; got != want {
		t.Fatalf("unexpected fallback runtime scan poll: got %v want %v", got, want)
	}
}
