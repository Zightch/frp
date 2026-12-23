package streamflow

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

var ErrMuxClosed = errors.New("tcp work connection mux closed")

// MuxStream 的指针标识一次注册。流 ID 复用后，旧回调不能摘除新流。
type MuxStream[T any] struct {
	*Stream
	ID        uint32
	RequestID uint32
	State     T
}

// Mux 拥有一条 work 连接的流表和读写循环。T 保存各端独有的流状态。
type Mux[T any] struct {
	mu      sync.Mutex
	streams map[uint32]*MuxStream[T]
	stop    chan struct{}
	control chan protocol.Frame

	writeMu   sync.Mutex
	write     func(protocol.Frame) error
	handshake func(protocol.Frame) error
	finish    func(*MuxStream[T], error)

	// 在连接对外可用前设置。OnClose 应关闭底层连接，唤醒读写协程。
	OnClose      func()
	PauseTimeout time.Duration
}

func NewMux[T any](write, handshake func(protocol.Frame) error, finish func(*MuxStream[T], error)) *Mux[T] {
	return &Mux[T]{
		streams:      make(map[uint32]*MuxStream[T]),
		stop:         make(chan struct{}),
		control:      make(chan protocol.Frame, 256),
		write:        write,
		handshake:    handshake,
		finish:       finish,
		PauseTimeout: protocol.FlowPauseTimeout,
	}
}

// Run 由连接的唯一读协程调用。仅在流缓冲接管数据时延后归还读缓冲。
func (m *Mux[T]) Run(read func() ([]byte, func(), error)) (err error) {
	go m.controlLoop()
	defer func() { m.Close(err) }()
	for {
		data, release, err := read()
		if err != nil {
			return err
		}
		frame, err := protocol.ParseFrameInPlace(data)
		if err != nil {
			release()
			return err
		}
		owned, err := m.Dispatch(frame, release)
		if !owned {
			release()
		}
		if err != nil {
			return err
		}
	}
}

func (m *Mux[T]) Dispatch(frame protocol.Frame, release func()) (bool, error) {
	switch frame.Type {
	case protocol.TypeStreamData, protocol.TypeStreamClose, protocol.TypeStreamPause, protocol.TypeStreamResume:
		s := m.Lookup(frame.StreamID)
		if s == nil {
			return false, nil // 已经关闭的流仍可能有在途帧。
		}
		return s.Dispatch(frame, release, func() { m.Unregister(s) })
	case protocol.TypeStreamOpen, protocol.TypeStreamOpened:
		return false, m.handshake(frame)
	default:
		return false, fmt.Errorf("unexpected work frame %s", frame.Type)
	}
}

func (m *Mux[T]) Register(id, requestID uint32, state T) (*MuxStream[T], error) {
	if id == 0 {
		return nil, fmt.Errorf("stream id must be non-zero")
	}
	s := &MuxStream[T]{ID: id, RequestID: requestID, State: state}
	s.Stream = NewStream(m.PauseTimeout,
		func(t protocol.Type) { m.enqueueControl(t, id) },
		func() { m.AbortStream(s, protocol.CloseReasonIdleTimeout) },
	)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.streams == nil {
		return nil, ErrMuxClosed
	}
	if m.streams[id] != nil {
		return nil, fmt.Errorf("stream %d already registered", id)
	}
	m.streams[id] = s
	return s, nil
}

func (m *Mux[T]) Lookup(id uint32) *MuxStream[T] {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.streams[id]
}

// WithCurrent 将拨号状态更新与摘除互斥。回调不能阻塞或重入 Mux。
func (m *Mux[T]) WithCurrent(s *MuxStream[T], update func()) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.streams[s.ID] != s {
		return false
	}
	update()
	return true
}

func (m *Mux[T]) Unregister(s *MuxStream[T]) bool {
	m.mu.Lock()
	if m.streams[s.ID] != s {
		m.mu.Unlock()
		return false
	}
	delete(m.streams, s.ID)
	m.mu.Unlock()
	m.finishStream(s, ErrMuxClosed)
	return true
}

func (m *Mux[T]) finishStream(s *MuxStream[T], err error) {
	s.Abort(err)
	m.finish(s, err)
}

// AbortStream 仅在本地首次中止时通知对端。
func (m *Mux[T]) AbortStream(s *MuxStream[T], reason uint16) {
	if m.Unregister(s) {
		_ = m.WriteFrame(CloseFrame(s.ID, reason))
	}
}

// 独立排出水位通知，避免读循环等待共享写锁。
func (m *Mux[T]) enqueueControl(t protocol.Type, id uint32) {
	select {
	case m.control <- protocol.Frame{Type: t, StreamID: id}:
	case <-m.stop:
	default:
		m.Close(errors.New("control frame queue overflow"))
	}
}

func (m *Mux[T]) controlLoop() {
	for {
		select {
		case f := <-m.control:
			if m.WriteFrame(f) != nil {
				return
			}
		case <-m.stop:
			return
		}
	}
}

func (m *Mux[T]) WriteFrame(f protocol.Frame) error {
	m.writeMu.Lock()
	select {
	case <-m.stop:
		m.writeMu.Unlock()
		return ErrMuxClosed
	default:
	}
	err := m.write(f)
	if err == nil {
		m.writeMu.Unlock()
		return nil
	}

	// 先禁止后续写入，再释放写锁并在锁外通知池和各条流。
	streams := m.detach()
	m.writeMu.Unlock()
	m.finishClose(streams, err)
	return err
}

func (m *Mux[T]) Close(err error) {
	m.finishClose(m.detach(), err)
}

func (m *Mux[T]) detach() map[uint32]*MuxStream[T] {
	m.mu.Lock()
	defer m.mu.Unlock()
	streams := m.streams
	if streams != nil {
		m.streams = nil
		close(m.stop)
	}
	return streams
}

func (m *Mux[T]) finishClose(streams map[uint32]*MuxStream[T], err error) {
	if streams == nil {
		return
	}

	if m.OnClose != nil {
		m.OnClose()
	}
	if err == nil {
		err = ErrMuxClosed
	}
	for _, s := range streams {
		m.finishStream(s, err)
	}
}
