package streamflow

import (
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestMuxWriteFailureRetiresAllStreamsOnce(t *testing.T) {
	var writes, closes, released, finished atomic.Int32
	m := NewMux(func(protocol.Frame) error {
		writes.Add(1)
		return io.ErrShortWrite
	}, nil, func(s *MuxStream[int], err error) {
		if !errors.Is(err, io.ErrShortWrite) {
			t.Errorf("stream %d got %v", s.ID, err)
		}
		finished.Add(1)
	})
	m.OnClose = func() { closes.Add(1) }
	for _, id := range []uint32{7, 8} {
		s, err := m.Register(id, id, 0)
		if err != nil {
			t.Fatal(err)
		}
		s.Inbound.AppendOwned([]byte{1}, func() { released.Add(1) })
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			err := m.WriteFrame(protocol.Frame{})
			if !errors.Is(err, io.ErrShortWrite) && !errors.Is(err, ErrMuxClosed) {
				t.Errorf("write error: %v", err)
			}
		})
	}
	wg.Wait()
	m.Close(nil)
	if writes.Load() != 1 || closes.Load() != 1 || finished.Load() != 2 || released.Load() != 2 {
		t.Fatalf("writes=%d closes=%d finishes=%d releases=%d", writes.Load(), closes.Load(), finished.Load(), released.Load())
	}
	if _, err := m.Register(7, 9, 0); !errors.Is(err, ErrMuxClosed) {
		t.Fatalf("registration after close: %v", err)
	}
}

func TestMuxRejectsStaleOwnerAfterIDReuse(t *testing.T) {
	m := NewMux(func(protocol.Frame) error { t.Fatal("stale close sent"); return nil }, nil, func(*MuxStream[int], error) {})
	defer m.Close(nil)
	old, err := m.Register(7, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Register(7, 2, 0); err == nil {
		t.Fatal("accepted duplicate stream")
	}
	if !m.Unregister(old) {
		t.Fatal("failed to unregister")
	}
	current, err := m.Register(7, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if m.WithCurrent(old, func() { t.Fatal("updated stale owner") }) {
		t.Fatal("matched stale owner")
	}
	m.AbortStream(old, protocol.CloseReasonIdleTimeout)
	if m.Lookup(7) != current {
		t.Fatal("replacement lost")
	}
}

func TestMuxControlQueueOverflowClosesConnection(t *testing.T) {
	var finished int
	m := NewMux(func(protocol.Frame) error { t.Fatal("reader blocked on control write"); return nil }, nil, func(*MuxStream[int], error) { finished++ })
	if _, err := m.Register(1, 1, 0); err != nil {
		t.Fatal(err)
	}
	// Leave the writer stopped to fill the queue deterministically.
	for range cap(m.control) {
		m.enqueueControl(protocol.TypeStreamPause, 1)
	}
	if finished != 0 {
		t.Fatal("closed before overflow")
	}
	m.enqueueControl(protocol.TypeStreamResume, 1)
	if finished != 1 || m.Lookup(1) != nil {
		t.Fatal("overflow left connection active")
	}
}

func TestMuxReadLoopReleasesMalformedAndBufferedFrames(t *testing.T) {
	m := NewMux(nil, nil, func(*MuxStream[int], error) {})
	if _, err := m.Register(7, 1, 0); err != nil {
		t.Fatal(err)
	}
	wire, err := (protocol.Frame{Type: protocol.TypeStreamData, StreamID: 7, Body: []byte("held")}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	frames := [][]byte{wire, {1}}
	var releases [2]int
	next := 0
	err = m.Run(func() ([]byte, func(), error) {
		i := next
		next++
		if i == 1 && releases[0] != 0 {
			t.Fatal("released unread payload early")
		}
		if i >= len(frames) {
			t.Fatal("accepted malformed frame")
		}
		return frames[i], func() { releases[i]++ }, nil
	})
	if err == nil || releases != [2]int{1, 1} {
		t.Fatalf("err=%v releases=%v", err, releases)
	}
}
