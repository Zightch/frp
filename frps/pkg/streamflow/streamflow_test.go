package streamflow

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestBufferPausesAtHighWatermarkAndResumesAtLow(t *testing.T) {
	var mu sync.Mutex
	var events []string
	record := func(name string) {
		mu.Lock()
		events = append(events, name)
		mu.Unlock()
	}

	buffer := NewBuffer(100, 50, func() { record("pause") }, func() { record("resume") })

	buffer.Append(make([]byte, 60))
	if buffer.Paused() {
		t.Fatal("did not expect pause below high watermark")
	}

	buffer.Append(make([]byte, 40))
	if !buffer.Paused() {
		t.Fatal("expected pause at high watermark")
	}

	// 重复追加不再触发 pause
	buffer.Append(make([]byte, 10))

	chunk, err := buffer.Read()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(chunk) != 60 {
		t.Fatalf("unexpected chunk length: %d", len(chunk))
	}
	if buffer.Paused() {
		t.Fatal("expected resume after draining below low watermark")
	}

	mu.Lock()
	got := append([]string(nil), events...)
	mu.Unlock()
	if len(got) != 2 || got[0] != "pause" || got[1] != "resume" {
		t.Fatalf("unexpected watermark events: %#v", got)
	}
}

func TestBufferReadBlocksUntilAppend(t *testing.T) {
	buffer := NewBuffer(0, 0, nil, nil)

	done := make(chan []byte, 1)
	go func() {
		chunk, err := buffer.Read()
		if err != nil {
			close(done)
			return
		}
		done <- chunk
	}()

	select {
	case <-done:
		t.Fatal("read should block while buffer is empty")
	case <-time.After(50 * time.Millisecond):
	}

	buffer.Append([]byte("payload"))
	select {
	case chunk := <-done:
		if string(chunk) != "payload" {
			t.Fatalf("unexpected chunk: %q", chunk)
		}
	case <-time.After(time.Second):
		t.Fatal("read did not unblock after append")
	}
}

func TestBufferCloseWakesReader(t *testing.T) {
	buffer := NewBuffer(0, 0, nil, nil)
	wantErr := errors.New("boom")

	errCh := make(chan error, 1)
	go func() {
		_, err := buffer.Read()
		errCh <- err
	}()

	time.Sleep(20 * time.Millisecond)
	buffer.CloseWithError(wantErr)

	select {
	case err := <-errCh:
		if !errors.Is(err, wantErr) {
			t.Fatalf("unexpected error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("close did not wake reader")
	}
}

func TestBufferDrainsBeforeReportingClose(t *testing.T) {
	buffer := NewBuffer(0, 0, nil, nil)
	buffer.Append([]byte("a"))
	buffer.Append([]byte("b"))
	buffer.CloseWithError(ErrClosed)

	for _, want := range []string{"a", "b"} {
		chunk, err := buffer.Read()
		if err != nil {
			t.Fatalf("read %q: %v", want, err)
		}
		if string(chunk) != want {
			t.Fatalf("unexpected chunk: %q", chunk)
		}
	}
	if _, err := buffer.Read(); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed, got %v", err)
	}
}

func TestGateBlocksAndResumes(t *testing.T) {
	gate := NewGate()
	gate.Pause()

	released := make(chan struct{})
	go func() {
		_ = gate.Wait()
		close(released)
	}()

	select {
	case <-released:
		t.Fatal("gate should block while paused")
	case <-time.After(50 * time.Millisecond):
	}

	gate.Resume()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("gate did not release after resume")
	}
}

func TestGateCloseReleasesWaiters(t *testing.T) {
	gate := NewGate()
	gate.Pause()

	errCh := make(chan error, 1)
	go func() {
		errCh <- gate.Wait()
	}()

	time.Sleep(20 * time.Millisecond)
	gate.Close()

	select {
	case err := <-errCh:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("expected ErrClosed, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("close did not release waiter")
	}
}

func TestGateResumeIsIdempotent(t *testing.T) {
	gate := NewGate()
	gate.Resume()
	gate.Resume()
	if err := gate.Wait(); err != nil {
		t.Fatalf("wait on open gate: %v", err)
	}

	gate.Pause()
	gate.Pause()

	released := make(chan struct{})
	go func() {
		_ = gate.Wait()
		close(released)
	}()
	select {
	case <-released:
		t.Fatal("gate should stay closed after repeated pause")
	case <-time.After(50 * time.Millisecond):
	}

	gate.Resume()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("single resume should release a doubly paused gate")
	}
}

func TestAbortReleasesOnlyUnreadBuffers(t *testing.T) {
	b := NewBuffer(0, 0, nil, nil)
	released := [3]int{}
	for i := range 2 {
		b.AppendOwned([]byte("data"), func() { released[i]++ })
	}
	_, release, err := b.ReadOwned()
	if err != nil {
		t.Fatal(err)
	}
	b.CloseWithError(nil)
	b.Abort(ErrClosed)
	b.Abort(ErrClosed)
	b.AppendOwned([]byte("late"), func() { released[2]++ })
	if b.Size() != 0 || released != [3]int{0, 1, 1} {
		t.Fatalf("unexpected releases: %v", released)
	}
	release()
	if released != [3]int{1, 1, 1} {
		t.Fatalf("unexpected releases: %v", released)
	}
}

func TestReadCopiesBeforeReturningOwnedBuffer(t *testing.T) {
	b := NewBuffer(0, 0, nil, nil)
	data := []byte("abc")
	b.AppendOwned(data, func() { clear(data) })
	got, err := b.Read()
	if err != nil || string(got) != "abc" {
		t.Fatalf("read %q: %v", got, err)
	}
}
