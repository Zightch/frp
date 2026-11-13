package client

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/streamflow"
	"github.com/zightch/frp/frps/pkg/transport"
)

var errWorkConnMuxClosed = errors.New("tcp work connection mux closed")

// workMuxControlQueue 是每条 work 连接的暂停/恢复帧队列。
// 暂停必须由独立写入者排出，否则读循环会阻塞在共享连接的写锁上。
const workMuxControlQueue = 256

type workMuxStream struct {
	id        uint32
	requestID uint32

	// inbound 承载 work 连接发来的数据，供本地写协程消费。
	inbound *streamflow.Buffer
	// gate 由 frps 的 stream.pause / stream.resume 驱动，
	// 阻塞读取本地后端连接的协程。
	gate *streamflow.Gate

	peerClosedOnce sync.Once
	peerClosed     chan struct{}
	peerErr        error

	timerMu    sync.Mutex
	pauseTimer *time.Timer
}

func newWorkMuxStream(id uint32, requestID uint32) *workMuxStream {
	return &workMuxStream{
		id:         id,
		requestID:  requestID,
		gate:       streamflow.NewGate(),
		peerClosed: make(chan struct{}),
	}
}

// peerClose 处理对端的 stream.close。
// 半关闭只结束该方向的数据，另一方向继续；不关闭 gate。
// armPauseTimer 在流进入暂停后启动兜底计时。
func (s *workMuxStream) armPauseTimer(delay time.Duration, onFire func()) {
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	s.stopPauseTimerLocked()
	s.pauseTimer = time.AfterFunc(delay, onFire)
}

func (s *workMuxStream) stopPauseTimer() {
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	s.stopPauseTimerLocked()
}

func (s *workMuxStream) stopPauseTimerLocked() {
	if s.pauseTimer != nil {
		s.pauseTimer.Stop()
		s.pauseTimer = nil
	}
}

func (s *workMuxStream) peerClose(err error) {
	s.stopPauseTimer()
	s.peerClosedOnce.Do(func() {
		s.peerErr = err
		s.inbound.CloseWithError(err)
		close(s.peerClosed)
	})
}

// abort 用于连接级拆除：同时结束两个方向。
func (s *workMuxStream) abort(err error) {
	s.peerClose(err)
	s.gate.Close()
}

// workConnMux 拥有一条 work 连接的读循环、写锁和流表。
type workConnMux struct {
	client *Client
	state  *sessionState
	write  func(protocol.Frame) error

	writeMu   sync.Mutex
	controlCh chan protocol.Frame
	framePool *streamflow.BufferPool
	stopCh    chan struct{}
	stopOnce  sync.Once

	mu      sync.Mutex
	streams map[uint32]*workMuxStream
	closed  bool

	onClose        func()
	onStreamServed func()

	// pauseTimeout 是流保持暂停的最长时间，测试可覆盖。
	pauseTimeout time.Duration
}

func newWorkConnMux(client *Client, state *sessionState, write func(protocol.Frame) error) *workConnMux {
	return &workConnMux{
		client:       client,
		state:        state,
		write:        write,
		controlCh:    make(chan protocol.Frame, workMuxControlQueue),
		framePool:    streamflow.NewBufferPool(transport.MaxFramePayload),
		stopCh:       make(chan struct{}),
		streams:      make(map[uint32]*workMuxStream),
		pauseTimeout: protocol.FlowPauseTimeout,
	}
}

// run 启动读循环与控制帧写入协程，返回连接级错误。
// readInto 把下一帧读进给定缓冲，缓冲会被逐帧复用。
func (m *workConnMux) run(readInto func([]byte) ([]byte, error)) error {
	go m.controlLoop()
	defer m.close()

	for {
		buffer := m.framePool.Get()
		data, err := readInto(buffer)
		if err != nil {
			m.framePool.Put(buffer)
			return err
		}
		frame, err := protocol.ParseFrameInPlace(data)
		if err != nil {
			m.framePool.Put(buffer)
			return err
		}
		owned, dispatchErr := m.dispatch(frame, buffer)
		if !owned {
			m.framePool.Put(buffer)
		}
		if dispatchErr != nil {
			return dispatchErr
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
func (m *workConnMux) dispatch(frame protocol.Frame, buffer []byte) (bool, error) {
	switch frame.Type {
	case protocol.TypeStreamOpen:
		return false, m.handleOpen(frame)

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

	default:
		return false, fmt.Errorf("unexpected work frame %s", frame.Type)
	}
}

// handleOpen 注册流并在独立协程里完成本地拨号和建链，
// 避免拨号阻塞共享连接的读循环。
func (m *workConnMux) handleOpen(frame protocol.Frame) error {
	if frame.RequestID == 0 {
		return fmt.Errorf("stream.open requestId must be non-zero")
	}
	if frame.StreamID == 0 {
		return fmt.Errorf("stream.open streamId must be non-zero")
	}
	open, err := protocol.UnmarshalStreamOpen(frame.Body)
	if err != nil {
		return err
	}

	stream, err := m.register(frame.StreamID, frame.RequestID)
	if err != nil {
		return err
	}

	go m.serveOpen(stream, open)
	return nil
}

func (m *workConnMux) serveOpen(stream *workMuxStream, open protocol.StreamOpen) {
	_, local, errorCode, err := m.client.prepareLocalTCPStream(m.state, open)
	if err != nil {
		_ = m.replyOpened(stream, protocol.StreamOpened{
			Status:    protocol.StatusError,
			ErrorCode: errorCode,
			Message:   err.Error(),
		})
		m.unregister(stream.id)
		return
	}

	if !m.state.addStream(stream.id, local) {
		_ = local.conn.Close()
		_ = m.replyOpened(stream, protocol.StreamOpened{
			Status:    protocol.StatusError,
			ErrorCode: protocol.ErrorCodeProtocolBadBody,
			Message:   fmt.Sprintf("stream %d already exists", stream.id),
		})
		m.unregister(stream.id)
		return
	}

	if err := m.replyOpened(stream, protocol.StreamOpened{Status: protocol.StatusOK}); err != nil {
		m.state.closeStream(stream.id)
		m.unregister(stream.id)
		return
	}

	if m.onStreamServed != nil {
		m.onStreamServed()
	}
	m.relay(stream, local)
	m.state.closeStream(stream.id)
	m.unregister(stream.id)
}

func (m *workConnMux) replyOpened(stream *workMuxStream, opened protocol.StreamOpened) error {
	body, err := protocol.MarshalStreamOpened(opened)
	if err != nil {
		return err
	}
	return m.writeFrame(protocol.Frame{
		Type:      protocol.TypeStreamOpened,
		RequestID: stream.requestID,
		StreamID:  stream.id,
		Body:      body,
	})
}

// relay 双向转发一条流。
func (m *workConnMux) relay(stream *workMuxStream, local *localStream) {
	var waitGroup sync.WaitGroup
	waitGroup.Add(2)
	go func() {
		defer waitGroup.Done()
		_ = relayMuxToLocal(stream, local)
	}()
	go func() {
		defer waitGroup.Done()
		_ = relayLocalToMux(m, stream, local)
	}()
	waitGroup.Wait()
}

// relayMuxToLocal 是接收方向：把 work 连接送来的数据写进本地后端连接。
func relayMuxToLocal(stream *workMuxStream, local *localStream) error {
	for {
		chunk, release, err := stream.inbound.ReadOwned()
		if err != nil {
			closeErr := closeTCPWrite(local.conn)
			if closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
				return closeErr
			}
			return stream.peerErr
		}
		writeErr := writeConnFull(local.conn, chunk)
		if release != nil {
			release()
		}
		if writeErr != nil {
			return writeErr
		}
	}
}

// relayLocalToMux 是发送方向：读本地后端连接、写 stream.data。
// 收到 frps 的 stream.pause 时阻塞在 gate 上，停止读本地连接。
func relayLocalToMux(mux *workConnMux, stream *workMuxStream, local *localStream) error {
	buffer := make([]byte, protocol.MaxDataBodyLen)

	for {
		if err := stream.gate.Wait(); err != nil {
			return err
		}

		n, err := local.conn.Read(buffer)
		if n > 0 {
			if writeErr := mux.writeFrame(protocol.Frame{
				Type:     protocol.TypeStreamData,
				StreamID: stream.id,
				Body:     buffer[:n],
			}); writeErr != nil {
				return writeErr
			}
		}

		if err == nil {
			continue
		}
		if errors.Is(err, io.EOF) {
			return writeWorkMuxClose(mux, stream.id, protocol.CloseReasonEOF, true)
		}
		_ = writeWorkMuxClose(mux, stream.id, protocol.CloseReasonReadError, false)
		return err
	}
}

func writeWorkMuxClose(mux *workConnMux, streamID uint32, reason uint16, half bool) error {
	body, err := protocol.MarshalStreamClose(protocol.StreamClose{Reason: reason})
	if err != nil {
		return err
	}
	flags := uint16(0)
	if half {
		flags = protocol.StreamCloseFlagHalf
	}
	return mux.writeFrame(protocol.Frame{
		Type:     protocol.TypeStreamClose,
		Flags:    flags,
		StreamID: streamID,
		Body:     body,
	})
}

func (m *workConnMux) register(streamID uint32, requestID uint32) (*workMuxStream, error) {
	stream := newWorkMuxStream(streamID, requestID)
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
		return nil, errWorkConnMuxClosed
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
		stream.abort(errWorkConnMuxClosed)
	}
}

func (m *workConnMux) stream(streamID uint32) (*workMuxStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stream := m.streams[streamID]
	if stream == nil {
		return nil, fmt.Errorf("stream %d not found on work connection", streamID)
	}
	return stream, nil
}

func (m *workConnMux) enqueueControl(frameType protocol.Type, streamID uint32) {
	select {
	case m.controlCh <- protocol.Frame{Type: frameType, StreamID: streamID}:
	case <-m.stopCh:
	default:
		// 队列溢出说明水位事件异常密集，按连接级错误处理。
		m.close()
	}
}

func (m *workConnMux) writeFrame(frame protocol.Frame) error {
	m.writeMu.Lock()
	err := m.write(frame)
	m.writeMu.Unlock()
	if err != nil {
		m.close()
	}
	return err
}

func (m *workConnMux) close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	streams := make([]*workMuxStream, 0, len(m.streams))
	for _, stream := range m.streams {
		streams = append(streams, stream)
	}
	m.streams = make(map[uint32]*workMuxStream)
	onClose := m.onClose
	m.mu.Unlock()

	m.stopOnce.Do(func() { close(m.stopCh) })
	for _, stream := range streams {
		stream.abort(errWorkConnMuxClosed)
	}
	if onClose != nil {
		onClose()
	}
}

// closeResult 把 stream.close 解析成对端关闭原因。
// half=1 视为正常半关闭，half=0 视为中止。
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
