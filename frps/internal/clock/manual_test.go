package clock

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestManualEveryRunsOnAdvance(t *testing.T) {
	start := time.Date(2026, 4, 22, 10, 0, 0, 0, time.UTC)
	manual := NewManual(start)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	fired := make([]time.Time, 0, 2)
	task := manual.Every(ctx, "runtime.scan", 5*time.Second, func(_ context.Context, firedAt time.Time) {
		fired = append(fired, firedAt)
	})

	if task == nil {
		t.Fatal("expected manual scheduler to return a task")
	}

	manual.Advance(4 * time.Second)
	if len(fired) != 0 {
		t.Fatalf("job should not run before due time: %#v", fired)
	}

	manual.Advance(time.Second)
	if got, want := fired, []time.Time{start.Add(5 * time.Second)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected fired schedule: got %#v want %#v", got, want)
	}

	manual.Advance(20 * time.Second)
	if got, want := fired, []time.Time{start.Add(5 * time.Second), start.Add(10 * time.Second)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected fired schedule after large advance: got %#v want %#v", got, want)
	}
}

func TestManualEveryDynamicReadsIntervalEachRun(t *testing.T) {
	start := time.Date(2026, 4, 22, 10, 0, 0, 0, time.UTC)
	manual := NewManual(start)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	interval := 2 * time.Second
	fired := make([]time.Time, 0, 3)
	manual.EveryDynamic(ctx, "network.snapshot", func() time.Duration { return interval }, func(_ context.Context, firedAt time.Time) {
		fired = append(fired, firedAt)
	})

	manual.Advance(2 * time.Second)
	if got, want := fired, []time.Time{start.Add(2 * time.Second)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected first run: got %#v want %#v", got, want)
	}

	interval = 7 * time.Second
	manual.Advance(2 * time.Second)
	if got, want := fired, []time.Time{start.Add(2 * time.Second), start.Add(4 * time.Second)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("already scheduled run should still fire: got %#v want %#v", got, want)
	}

	manual.Advance(6 * time.Second)
	if len(fired) != 2 {
		t.Fatalf("updated interval should delay next run: %#v", fired)
	}

	manual.Advance(time.Second)
	if got, want := fired, []time.Time{start.Add(2 * time.Second), start.Add(4 * time.Second), start.Add(11 * time.Second)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("dynamic interval not applied: got %#v want %#v", got, want)
	}
}

func TestManualEveryDynamicFallsBackWhenIntervalInvalid(t *testing.T) {
	start := time.Date(2026, 4, 22, 10, 0, 0, 0, time.UTC)
	manual := NewManual(start)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runs := 0
	manual.EveryDynamic(ctx, "invalid.interval", func() time.Duration { return 0 }, func(context.Context, time.Time) {
		runs++
	})

	manual.Advance(999 * time.Millisecond)
	if runs != 0 {
		t.Fatalf("fallback interval should be one second: runs=%d", runs)
	}

	manual.Advance(time.Millisecond)
	if runs != 1 {
		t.Fatalf("expected fallback interval to fire: runs=%d", runs)
	}
}
