package app

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/settings/timeouts"
)

type countingRevalidator struct {
	calls atomic.Int64
}

func (c *countingRevalidator) RevalidateEntryCertificates(context.Context) error {
	c.calls.Add(1)
	return nil
}

func TestRunCertificateRefreshFollowsConfiguredInterval(t *testing.T) {
	values := timeouts.Defaults()
	values.CertValidatePoll = 20 * time.Millisecond
	counter := &countingRevalidator{}

	application := &App{
		logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		timeouts:     timeouts.NewProvider(values),
		certificates: counter,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go application.runCertificateRefresh(ctx)

	waitForRevalidations(t, counter, 2)
}

func TestRunCertificateRefreshRearmsWhenIntervalChanges(t *testing.T) {
	values := timeouts.Defaults()
	values.CertValidatePoll = 300 * time.Millisecond
	provider := timeouts.NewProvider(values)
	counter := &countingRevalidator{}

	application := &App{
		logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		timeouts:     provider,
		certificates: counter,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go application.runCertificateRefresh(ctx)

	waitForRevalidations(t, counter, 1)

	updated := values
	updated.CertValidatePoll = time.Hour
	provider.Store(updated)
	before := counter.calls.Load()

	time.Sleep(500 * time.Millisecond)

	if after := counter.calls.Load(); after != before {
		t.Fatalf("timer did not re-arm with the new interval: %d extra revalidations", after-before)
	}
}

func waitForRevalidations(t *testing.T, counter *countingRevalidator, want int64) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for counter.calls.Load() < want {
		if time.Now().After(deadline) {
			t.Fatalf("expected at least %d revalidations, got %d", want, counter.calls.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
