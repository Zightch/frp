package streamflow

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

// Stream 管理 work 连接上单条流的接收缓冲与反向发送闸门。
type Stream struct {
	Inbound *Buffer
	Gate    *Gate
}

func NewStream(timeout time.Duration, notify func(protocol.Type), expire func()) *Stream {
	s := &Stream{Gate: NewGate()}
	// 读写协程可能交错跨过水位，按最新状态串行通知，避免恢复后又发出旧暂停。
	var mu sync.Mutex
	var sentPause bool
	update := func() {
		mu.Lock()
		defer mu.Unlock()
		paused := s.Inbound.Paused()
		if paused == sentPause {
			return
		}
		sentPause = paused
		if paused {
			notify(protocol.TypeStreamPause)
		} else {
			notify(protocol.TypeStreamResume)
		}
	}
	s.Inbound = NewBuffer(protocol.FlowHighWatermark, protocol.FlowLowWatermark, update, update)
	s.Inbound.pauseTimeout = timeout
	s.Inbound.onTimeout = expire
	return s
}

func (s *Stream) Abort(err error) {
	s.Gate.Close()
	s.Inbound.Abort(err)
}

// Dispatch 处理两个方向共用的帧。
// 仅在接管数据缓冲时返回 true。对端中止时只清理本地，不回写。
func (s *Stream) Dispatch(frame protocol.Frame, release, abort func()) (bool, error) {
	if frame.RequestID != 0 {
		return false, fmt.Errorf("%s requestId must be zero", frame.Type)
	}
	switch frame.Type {
	case protocol.TypeStreamData:
		if len(frame.Body) == 0 {
			return false, fmt.Errorf("stream.data body is empty")
		}
		s.Inbound.AppendOwned(frame.Body, release)
		return true, nil
	case protocol.TypeStreamClose:
		err := protocol.StreamCloseResult(frame)
		var aborted *protocol.StreamAbortError
		switch {
		case err == nil:
			s.Inbound.CloseWithError(nil)
		case errors.As(err, &aborted):
			abort()
		default:
			return false, err
		}
	case protocol.TypeStreamPause, protocol.TypeStreamResume:
		if len(frame.Body) != 0 {
			return false, fmt.Errorf("%s body must be empty", frame.Type)
		}
		if frame.Type == protocol.TypeStreamPause {
			s.Gate.Pause()
		} else {
			s.Gate.Resume()
		}
	default:
		return false, fmt.Errorf("unexpected work frame %s", frame.Type)
	}
	return false, nil
}

// CloseFrame 仅在正常 EOF 时半关闭。
func CloseFrame(id uint32, reason uint16) protocol.Frame {
	body, _ := protocol.MarshalStreamClose(protocol.StreamClose{Reason: reason})
	frame := protocol.Frame{Type: protocol.TypeStreamClose, StreamID: id, Body: body}
	if reason == protocol.CloseReasonEOF {
		frame.Flags = protocol.StreamCloseFlagHalf
	}
	return frame
}

// DrainTo 将已接收的数据依次写入本地连接，写完后归还缓冲。
// 正常半关闭时仅关闭写方向，保留反向转发。
func (s *Stream) DrainTo(conn net.Conn, write func([]byte) error) error {
	for {
		chunk, release, err := s.Inbound.ReadOwned()
		if err != nil {
			if !errors.Is(err, ErrClosed) {
				return err
			}
			if writer, ok := conn.(interface{ CloseWrite() error }); ok {
				err = writer.CloseWrite()
			} else {
				err = conn.Close()
			}
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		err = write(chunk)
		if release != nil {
			release()
		}
		if err != nil {
			return err
		}
	}
}
