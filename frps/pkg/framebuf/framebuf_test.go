package framebuf

import (
	"bytes"
	"net"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/transport"
)

func TestReadFrameOwnedSizesBufferToFrame(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	small := []byte("small-frame")
	full := make([]byte, 64*1024+protocol.HeaderLen)
	overflow := make([]byte, 64*1024+protocol.HeaderLen+1)
	errCh := make(chan error, 1)
	go func() {
		for _, frame := range [][]byte{small, full, overflow} {
			if err := transport.WriteFrame(client, frame, time.Second); err != nil {
				errCh <- err
				return
			}
		}
		errCh <- nil
	}()

	gotSmall, release, err := ReadFrameOwned(server, time.Second)
	if err != nil {
		t.Fatalf("read small frame: %v", err)
	}
	if !bytes.Equal(gotSmall, small) {
		t.Fatalf("unexpected small frame: %v", gotSmall)
	}
	// 小帧只占它所在 body 档位的缓冲，不按最大帧长取整。
	if classCap := cap(gotSmall); classCap >= 1024 {
		t.Fatalf("small frame took a %d-byte buffer", classCap)
	}
	release()

	gotFull, release, err := ReadFrameOwned(server, time.Second)
	if err != nil {
		t.Fatalf("read full frame: %v", err)
	}
	if len(gotFull) != len(full) {
		t.Fatalf("unexpected full frame length: %d", len(gotFull))
	}
	// 64 KiB body 落在最大档位，缓冲正好是档位加业务头。
	if classCap := cap(gotFull); classCap != 64*1024+protocol.HeaderLen {
		t.Fatalf("full frame buffer is %d bytes, want %d", classCap, 64*1024+protocol.HeaderLen)
	}
	release()

	// 超过当前业务 body 上限的帧按实际长度分配，不进入档位池。
	gotOverflow, release, err := ReadFrameOwned(server, time.Second)
	if err != nil {
		t.Fatalf("read overflow frame: %v", err)
	}
	if classCap := cap(gotOverflow); classCap != len(overflow) {
		t.Fatalf("overflow frame buffer is %d bytes, want %d", classCap, len(overflow))
	}
	release()

	if err := <-errCh; err != nil {
		t.Fatalf("write frames: %v", err)
	}
}

func TestReadFrameFromFallsBackForCustomFrameIO(t *testing.T) {
	payload := []byte("scripted-frame")
	frames := fakeFrameIO{payload: payload}

	got, release, err := ReadFrameFrom(frames, nil, 0, transport.FrameContext{})
	if err != nil {
		t.Fatalf("read frame from custom frame io: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("unexpected payload: %v", got)
	}
	release()
}

type fakeFrameIO struct {
	payload []byte
}

func (f fakeFrameIO) ReadFrame(net.Conn, time.Duration, transport.FrameContext) ([]byte, error) {
	return append([]byte(nil), f.payload...), nil
}

func (f fakeFrameIO) WriteFrame(net.Conn, []byte, time.Duration, transport.FrameContext) error {
	return nil
}
