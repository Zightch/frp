package wiring

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/streamflow"
	"github.com/zightch/frp/frps/pkg/transport"
)

var (
	errWorkMuxClosed = errors.New("tcp work connection mux closed")
	// errStreamUnknown 表示 work 连接上收到未知 streamId 的帧。
	errStreamUnknown = errors.New("stream not found on tcp work connection")
)

// controlFrameQueue 是每条 work 连接的暂停/恢复帧队列。
// 暂停必须由独立写入者排出，否则读循环会阻塞在共享连接的写锁上。
const controlFrameQueue = 256

// muxStream 是单条流在 work 连接上的状态。
type muxStream struct {
	id        uint32
	requestID uint32
	opened    chan error

	// inbound 承载 work 连接发来的数据，供本地写协程消费。
	inbound *streamflow.Buffer
	// gate 由对端的 stream.pause / stream.resume 驱动，
	// 阻塞本地读源连接的协程。
	gate *streamflow.Gate

	peerClosedOnce sync.Once
	peerClosed     chan struct{}
	peerErr        error

	timerMu    sync.Mutex
	pauseTimer *time.Timer
}

func newMuxStream(id uint32) *muxStream {
	return &muxStream{
		id:         id,
		opened:     make(chan error, 1),
		gate:       streamflow.NewGate(),
		peerClosed: make(chan struct{}),
	}
}

// peerClose 处理对端的 stream.close。
// 半关闭只结束该方向的数据，另一方向继续；不关闭 gate。
// armPauseTimer 在流进入暂停后启动兜底计时。
func (s *muxStream) armPauseTimer(delay time.Duration, onFire func()) {
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	s.stopPauseTimerLocked()
	s.pauseTimer = time.AfterFunc(delay, onFire)
}

func (s *muxStream) stopPauseTimer() {
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	s.stopPauseTimerLocked()
}

func (s *muxStream) stopPauseTimerLocked() {
	if s.pauseTimer != nil {
		s.pauseTimer.Stop()
		s.pauseTimer = nil
	}
}

func (s *muxStream) peerClose(err error) {
	s.stopPauseTimer()
	s.peerClosedOnce.Do(func() {
		s.peerErr = err
		s.inbound.CloseWithError(err)
		close(s.peerClosed)
	})
}

// abort 用于连接级拆除：同时结束两个方向。
func (s *muxStream) abort(err error) {
	s.peerClose(err)
	s.gate.Close()
}

// workConnMux 拥有一条 work 连接的读循环、写锁和流表。
type workConnMux struct {
	session *sessionState
	write   func(protocol.Frame) error

	writeMu   sync.Mutex
	controlCh chan protocol.Frame
	framePool *streamflow.BufferPool
	stopCh    chan struct{}
	stopOnce  sync.Once

	mu       sync.Mutex
	streams  map[uint32]*muxStream
	closed   bool
	closeErr error

	onClose func()

	// pauseTimeout 是流保持暂停的最长时间，测试可覆盖。
	pauseTimeout time.Duration
}

func newWorkConnMux(session *sessionState, write func(protocol.Frame) error) *workConnMux {
	return &workConnMux{
		session:      session,
		write:        write,
		controlCh:    make(chan protocol.Frame, controlFrameQueue),
		framePool:    streamflow.NewBufferPool(transport.MaxFramePayload),
		stopCh:       make(chan struct{}),
		streams:      make(map[uint32]*muxStream),
		pauseTimeout: protocol.FlowPauseTimeout,
	}
}

// start 启动读循环与控制帧写入协程。readInto 把下一帧读进给定缓冲。
func (m *workConnMux) start(readInto func([]byte) ([]byte, error)) {
	go m.controlLoop()

	for {
		buffer := m.framePool.Get()
		data, err := readInto(buffer)
		if err != nil {
			m.framePool.Put(buffer)
			m.closeWithError(err)
			return
		}
		frame, err := protocol.ParseFrameInPlace(data)
		if err != nil {
			m.framePool.Put(buffer)
			m.closeWithError(err)
			return
		}
		owned, dispatchErr := m.dispatch(frame, buffer)
		if !owned {
			m.framePool.Put(buffer)
		}
		if dispatchErr != nil {
			m.closeWithError(dispatchErr)
			return
		}
	}
}

func (m *workConnMux) controlLoop() {
	for {
		select {
		case frame := <-m.controlCh:
			if err := m.writeFrame(frame); err != nil {
				return
			}
		case <-m.stopCh:
			return
		}
	}
}

// dispatch 按 streamId 分发一帧。
// owned 为 true 表示 buffer 的所有权已转交给流缓冲，调用方不得再归还。
// 返回错误表示连接级协议错误。
func (m *workConnMux) dispatch(frame protocol.Frame, buffer []byte) (bool, error) {
	switch frame.Type {
	case protocol.TypeStreamOpened:
		stream, err := m.stream(frame.StreamID)
		if err != nil {
			return false, err
		}
		if frame.RequestID != stream.requestID {
			return false, fmt.Errorf("stream.opened requestId %d does not match %d", frame.RequestID, stream.requestID)
		}
		select {
		case stream.opened <- openedResult(frame):
		default:
		}
		return false, nil

	case protocol.TypeStreamData:
		if frame.RequestID != 0 {
			return false, fmt.Errorf("stream.data requestId must be zero")
		}
		if len(frame.Body) == 0 {
			return false, fmt.Errorf("stream.data body is empty")
		}
		stream, err := m.stream(frame.StreamID)
		if err != nil {
			// 流刚结束，对端可能还有在途帧；忽略而不是打掉整条连接。
			return false, nil
		}
		// body 引用读缓冲，这里把缓冲所有权一起转交，避免整段复制。
		stream.inbound.AppendOwned(frame.Body, func() { m.framePool.Put(buffer) })
		return true, nil

	case protocol.TypeStreamClose:
		stream, err := m.stream(frame.StreamID)
		if err != nil {
			return false, nil
		}
		stream.peerClose(closeResult(frame))
		return false, nil

	case protocol.TypeStreamPause:
		stream, err := m.stream(frame.StreamID)
		if err != nil {
			return false, nil
		}
		stream.gate.Pause()
		return false, nil

	case protocol.TypeStreamResume:
		stream, err := m.stream(frame.StreamID)
		if err != nil {
			return false, nil
		}
		stream.gate.Resume()
		return false, nil

	case protocol.TypeError:
		return false, fmt.Errorf("work connection received error frame")

	default:
		return false, fmt.Errorf("unexpected work frame %s", frame.Type)
	}
}

func openedResult(frame protocol.Frame) error {
	opened, err := protocol.UnmarshalStreamOpened(frame.Body)
	if err != nil {
		return err
	}
	switch opened.Status {
	case protocol.StatusOK:
		return nil
	case protocol.StatusError:
		return streamOpenRejectedError{err: fmt.Errorf("%s", opened.Message)}
	default:
		return fmt.Errorf("unsupported stream.opened status %d", opened.Status)
	}
}

func closeResult(frame protocol.Frame) error {
	closeMessage, err := protocol.UnmarshalStreamClose(frame.Body)
	if err != nil {
		return err
	}
	if frame.Flags&protocol.StreamCloseFlagHalf == 0 {
		return fmt.Errorf("stream aborted: reason=%d", closeMessage.Reason)
	}
	return nil
}

// register 注册一条新流。调用方随后发送 stream.open。
func (m *workConnMux) register(streamID uint32, requestID uint32) (*muxStream, error) {
	if streamID == 0 {
		return nil, fmt.Errorf("stream id must be non-zero")
	}

	stream := newMuxStream(streamID)
	stream.requestID = requestID
	stream.inbound = streamflow.NewBuffer(
		protocol.FlowHighWatermark,
		protocol.FlowLowWatermark,
		func() {
			m.enqueueControl(protocol.TypeStreamPause, streamID)
			stream.armPauseTimer(m.pauseTimeout, func() {
				m.abortStream(streamID, protocol.CloseReasonIdleTimeout)
			})
		},
		func() {
			stream.stopPauseTimer()
			m.enqueueControl(protocol.TypeStreamResume, streamID)
		},
	)

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errWorkMuxClosed
	}
	if _, exists := m.streams[streamID]; exists {
		return nil, fmt.Errorf("stream %d already registered", streamID)
	}
	m.streams[streamID] = stream
	return stream, nil
}

// abortStream 以中止语义结束一条流：发送 stream.close(flags=0) 并本地摘除。
func (m *workConnMux) abortStream(streamID uint32, reason uint16) {
	if _, err := m.stream(streamID); err != nil {
		return
	}
	// 先本地摘除，保证写阻塞时也能释放缓冲和并发槽位。
	m.unregister(streamID)
	body, marshalErr := protocol.MarshalStreamClose(protocol.StreamClose{Reason: reason})
	if marshalErr == nil {
		_ = m.writeFrame(protocol.Frame{
			Type:     protocol.TypeStreamClose,
			StreamID: streamID,
			Body:     body,
		})
	}
}

func (m *workConnMux) unregister(streamID uint32) {
	m.mu.Lock()
	stream := m.streams[streamID]
	delete(m.streams, streamID)
	m.mu.Unlock()
	if stream != nil {
		stream.abort(errWorkMuxClosed)
	}
}

func (m *workConnMux) stream(streamID uint32) (*muxStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stream := m.streams[streamID]
	if stream == nil {
		return nil, fmt.Errorf("%w: stream %d", errStreamUnknown, streamID)
	}
	return stream, nil
}

func (m *workConnMux) enqueueControl(frameType protocol.Type, streamID uint32) {
	select {
	case m.controlCh <- protocol.Frame{Type: frameType, StreamID: streamID}:
	case <-m.stopCh:
	default:
		// 队列溢出说明水位事件异常密集，按连接级错误处理，避免静默丢控制帧。
		m.closeWithError(fmt.Errorf("control frame queue overflow"))
	}
}

func (m *workConnMux) writeFrame(frame protocol.Frame) error {
	m.writeMu.Lock()
	err := m.write(frame)
	m.writeMu.Unlock()
	if err != nil {
		m.closeWithError(err)
	}
	return err
}

func (m *workConnMux) closeWithError(err error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.closeErr = err
	streams := make([]*muxStream, 0, len(m.streams))
	for _, stream := range m.streams {
		streams = append(streams, stream)
	}
	m.streams = make(map[uint32]*muxStream)
	onClose := m.onClose
	m.mu.Unlock()

	m.stopOnce.Do(func() { close(m.stopCh) })
	for _, stream := range streams {
		stream.abort(err)
	}
	if onClose != nil {
		onClose()
	}
}
