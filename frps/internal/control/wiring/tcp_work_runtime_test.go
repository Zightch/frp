package wiring

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/pkg/framebuf"
	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/ratepolicy"
	"github.com/zightch/frp/frps/pkg/tap"
	"github.com/zightch/frp/frps/pkg/transport"
)

func TestRelayPublicToMuxWritesFramedPayload(t *testing.T) {
	src := &fakeRelayConn{reads: [][]byte{[]byte("payload")}, readErr: io.EOF}
	recorder := &frameRecorder{}
	mux := newWorkConnMux(nil, recorder.write)
	stream, err := mux.register(7, 1)
	if err != nil {
		t.Fatalf("register stream: %v", err)
	}
	handle, err := newTCPWorkConnHandle(&fakeRelayConn{}, mux)
	if err != nil {
		t.Fatalf("new handle: %v", err)
	}
	publicStream := &publicStream{Conn: src}

	if err := relayPublicToMux(handle, stream, publicStream, context.Background(), nil); err != nil {
		t.Fatalf("relay public to mux: %v", err)
	}

	frames := recorder.frames()
	if len(frames) != 2 {
		t.Fatalf("expected data frame and close frame, got %d", len(frames))
	}
	if frames[0].Type != protocol.TypeStreamData || string(frames[0].Body) != "payload" {
		t.Fatalf("unexpected data frame: %#v", frames[0])
	}
	if frames[1].Type != protocol.TypeStreamClose || frames[1].Flags&protocol.StreamCloseFlagHalf == 0 {
		t.Fatalf("unexpected close frame: %#v", frames[1])
	}
	if got := publicStream.BytesToBackend.Load(); got != int64(len("payload")) {
		t.Fatalf("unexpected to-backend byte count: %d", got)
	}
}

func TestRelayPublicToMuxStopsWhilePaused(t *testing.T) {
	src := &blockingRelayConn{pending: [][]byte{[]byte("first")}}
	recorder := &frameRecorder{}
	mux := newWorkConnMux(nil, recorder.write)
	stream, err := mux.register(7, 1)
	if err != nil {
		t.Fatalf("register stream: %v", err)
	}
	handle, err := newTCPWorkConnHandle(&fakeRelayConn{}, mux)
	if err != nil {
		t.Fatalf("new handle: %v", err)
	}
	publicStream := &publicStream{Conn: src}

	done := make(chan error, 1)
	go func() {
		done <- relayPublicToMux(handle, stream, publicStream, context.Background(), nil)
	}()

	// 先让它写出第一帧
	deadline := time.Now().Add(time.Second)
	for len(recorder.frames()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("first frame was not written")
		}
		time.Sleep(5 * time.Millisecond)
	}

	stream.gate.Pause()
	readsBefore := src.readCount()
	src.push([]byte("second"))

	// 暂停后允许把已经发起的那次读交付，但不得再发起新的读。
	time.Sleep(150 * time.Millisecond)
	if got := src.readCount(); got != readsBefore {
		t.Fatalf("paused stream started %d new reads", got-readsBefore)
	}

	stream.gate.Resume()
	deadline = time.Now().Add(time.Second)
	for src.readCount() == readsBefore {
		if time.Now().After(deadline) {
			t.Fatal("stream did not resume after gate release")
		}
		time.Sleep(5 * time.Millisecond)
	}

	src.closeWith(io.EOF)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("relay returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("relay did not exit")
	}
}

func TestRelayMuxToPublicWritesPayloadAndHalfCloses(t *testing.T) {
	dst := &fakeRelayConn{supportCloseWrite: true}
	mux := newWorkConnMux(nil, func(protocol.Frame) error { return nil })
	stream, err := mux.register(7, 1)
	if err != nil {
		t.Fatalf("register stream: %v", err)
	}
	publicStream := &publicStream{Conn: dst}
	sink := &recordingTapSink{}
	publicStream.Captures.Attach(sink)

	stream.inbound.Append([]byte("payload"))
	stream.peerClose(nil)

	if err := relayMuxToPublic(nil, stream, publicStream, context.Background(), nil); err != nil {
		t.Fatalf("relay mux to public: %v", err)
	}

	if got := dst.writes.String(); got != "payload" {
		t.Fatalf("unexpected dst payload: %q", got)
	}
	if dst.closeWriteCalls != 1 {
		t.Fatalf("expected one close-write call, got %d", dst.closeWriteCalls)
	}
	if got := publicStream.BytesToClient.Load(); got != int64(len("payload")) {
		t.Fatalf("unexpected to-client byte count: %d", got)
	}
	chunks, directions := sink.snapshot()
	if len(chunks) != 1 || chunks[0] != "payload" || directions[0] != tap.ToClient {
		t.Fatalf("unexpected captured payload: %#v %#v", chunks, directions)
	}
}

func TestMuxPausesWhenInboundReachesWatermark(t *testing.T) {
	recorder := &frameRecorder{}
	mux := newWorkConnMux(nil, recorder.write)
	go mux.controlLoop()
	t.Cleanup(func() { mux.closeWithError(nil) })

	stream, err := mux.register(7, 1)
	if err != nil {
		t.Fatalf("register stream: %v", err)
	}

	chunk := make([]byte, protocol.MaxDataBodyLen)
	for total := 0; total < protocol.FlowHighWatermark; total += len(chunk) {
		stream.inbound.Append(chunk)
	}

	if !stream.inbound.Paused() {
		t.Fatal("expected inbound buffer to pause at high watermark")
	}
	waitForFrameType(t, recorder, protocol.TypeStreamPause)

	for i := 0; i < protocol.FlowHighWatermark/len(chunk); i++ {
		if _, err := stream.inbound.Read(); err != nil {
			t.Fatalf("drain inbound: %v", err)
		}
	}
	if stream.inbound.Paused() {
		t.Fatal("expected inbound buffer to resume below low watermark")
	}
	waitForFrameType(t, recorder, protocol.TypeStreamResume)
}

func TestMuxIgnoresFramesForClosedStream(t *testing.T) {
	mux := newWorkConnMux(nil, func(protocol.Frame) error { return nil })
	release := func() {}

	// 流刚结束时对端仍可能有在途帧，这类帧应被忽略而不是打掉连接。
	for _, frameType := range []protocol.Type{
		protocol.TypeStreamData,
		protocol.TypeStreamClose,
		protocol.TypeStreamPause,
		protocol.TypeStreamResume,
	} {
		owned, err := mux.dispatch(protocol.Frame{Type: frameType, StreamID: 9, Body: []byte("x")}, release)
		if err != nil {
			t.Fatalf("%s for unknown stream should be ignored, got %v", frameType, err)
		}
		if owned {
			t.Fatalf("%s for unknown stream must not take buffer ownership", frameType)
		}
	}
}

func TestMuxRejectsEmptyDataBody(t *testing.T) {
	mux := newWorkConnMux(nil, func(protocol.Frame) error { return nil })
	if _, err := mux.register(7, 1); err != nil {
		t.Fatalf("register stream: %v", err)
	}
	if _, err := mux.dispatch(protocol.Frame{Type: protocol.TypeStreamData, StreamID: 7}, func() {}); err == nil {
		t.Fatal("expected error for empty stream.data body")
	}
}

func TestMuxStreamDataKeepsFrameSizedBuffer(t *testing.T) {
	server, peer := net.Pipe()
	defer server.Close()
	defer peer.Close()

	mux := newWorkConnMux(nil, func(protocol.Frame) error { return nil })
	t.Cleanup(func() { mux.closeWithError(nil) })

	stream, err := mux.register(7, 1)
	if err != nil {
		t.Fatalf("register stream: %v", err)
	}
	go mux.start(func() ([]byte, func(), error) {
		return framebuf.ReadFrameOwned(server, 0)
	})

	body := []byte("tiny")
	wire, err := protocol.Frame{Type: protocol.TypeStreamData, StreamID: 7, Body: body}.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	go func() { _ = transport.WriteFrame(peer, wire, time.Second) }()

	chunk, release, err := stream.inbound.ReadOwned()
	if err != nil {
		t.Fatalf("read inbound: %v", err)
	}
	if string(chunk) != string(body) {
		t.Fatalf("unexpected payload: %q", chunk)
	}
	// 小帧不得在流缓冲里背着一块整帧长缓冲，否则水位按 payload 计数会放大占用。
	if classCap := cap(chunk); classCap >= 1024 {
		t.Fatalf("stream data kept a %d-byte buffer", classCap)
	}
	release()
}

func TestPoolPicksLeastLoadedConn(t *testing.T) {
	pool := newTCPWorkConnPool()
	handles := make([]*tcpWorkConnHandle, 0, 2)
	for i := 0; i < 2; i++ {
		mux := newWorkConnMux(nil, func(protocol.Frame) error { return nil })
		handle, err := newTCPWorkConnHandle(&fakeRelayConn{}, mux)
		if err != nil {
			t.Fatalf("new handle: %v", err)
		}
		handle.id = string(rune('a' + i))
		if err := pool.Register(handle); err != nil {
			t.Fatalf("register: %v", err)
		}
		handles = append(handles, handle)
	}

	first, ok := pool.Acquire()
	if !ok {
		t.Fatal("expected first acquire")
	}
	second, ok := pool.Acquire()
	if !ok {
		t.Fatal("expected second acquire")
	}
	if first == second {
		t.Fatal("second acquire should pick the least loaded connection")
	}

	third, ok := pool.Acquire()
	if !ok {
		t.Fatal("expected third acquire on the first connection")
	}
	if third != first && third != second {
		t.Fatal("unexpected connection")
	}

	before := first.ActiveStreams()
	pool.Release(first)
	if got := first.ActiveStreams(); got != before-1 {
		t.Fatalf("expected one released stream slot, got %d want %d", got, before-1)
	}
}

func TestPoolAllowsUnboundedStreamsOnOneConn(t *testing.T) {
	pool := newTCPWorkConnPool()
	mux := newWorkConnMux(nil, func(protocol.Frame) error { return nil })
	handle, err := newTCPWorkConnHandle(&fakeRelayConn{}, mux)
	if err != nil {
		t.Fatalf("new handle: %v", err)
	}
	if err := pool.Register(handle); err != nil {
		t.Fatalf("register: %v", err)
	}

	const streams = 300
	for i := 0; i < streams; i++ {
		got, ok := pool.Acquire()
		if !ok {
			t.Fatalf("acquire %d failed: single conn must accept unbounded streams", i+1)
		}
		if got != handle {
			t.Fatalf("acquire %d returned a different connection", i+1)
		}
	}
	if active := handle.ActiveStreams(); active != streams {
		t.Fatalf("unexpected active streams: got %d want %d", active, streams)
	}
}

func waitForFrameType(t *testing.T, recorder *frameRecorder, want protocol.Type) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		for _, frame := range recorder.frames() {
			if frame.Type == want {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("frame %s was not written", want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type frameRecorder struct {
	mu     sync.Mutex
	values []protocol.Frame
}

func (r *frameRecorder) write(frame protocol.Frame) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := frame
	copied.Body = append([]byte(nil), frame.Body...)
	r.values = append(r.values, copied)
	return nil
}

func (r *frameRecorder) frames() []protocol.Frame {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]protocol.Frame(nil), r.values...)
}

type blockingRelayConn struct {
	mu      sync.Mutex
	pending [][]byte
	closed  error
	notify  chan struct{}
	reads   int
}

func (c *blockingRelayConn) readCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

func (c *blockingRelayConn) push(payload []byte) {
	c.mu.Lock()
	c.pending = append(c.pending, payload)
	if c.notify == nil {
		c.notify = make(chan struct{}, 1)
	}
	notify := c.notify
	c.mu.Unlock()
	select {
	case notify <- struct{}{}:
	default:
	}
}

func (c *blockingRelayConn) closeWith(err error) {
	c.mu.Lock()
	c.closed = err
	if c.notify == nil {
		c.notify = make(chan struct{}, 1)
	}
	notify := c.notify
	c.mu.Unlock()
	select {
	case notify <- struct{}{}:
	default:
	}
}

func (c *blockingRelayConn) Read(payload []byte) (int, error) {
	c.mu.Lock()
	c.reads++
	c.mu.Unlock()

	for {
		c.mu.Lock()
		if len(c.pending) > 0 {
			next := c.pending[0]
			c.pending = c.pending[1:]
			c.mu.Unlock()
			return copy(payload, next), nil
		}
		if c.closed != nil {
			err := c.closed
			c.mu.Unlock()
			return 0, err
		}
		if c.notify == nil {
			c.notify = make(chan struct{}, 1)
		}
		notify := c.notify
		c.mu.Unlock()
		<-notify
	}
}

func (c *blockingRelayConn) Write(payload []byte) (int, error) { return len(payload), nil }
func (c *blockingRelayConn) Close() error                      { return nil }
func (c *blockingRelayConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7000}
}
func (c *blockingRelayConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 43000}
}
func (c *blockingRelayConn) SetDeadline(time.Time) error      { return nil }
func (c *blockingRelayConn) SetReadDeadline(time.Time) error  { return nil }
func (c *blockingRelayConn) SetWriteDeadline(time.Time) error { return nil }

type fakeRelayConn struct {
	reads             [][]byte
	readErr           error
	writeErr          error
	writes            bytes.Buffer
	closeCalls        int
	closeWriteCalls   int
	readFromCalls     int
	supportCloseWrite bool
}

func (c *fakeRelayConn) Read(payload []byte) (int, error) {
	if len(c.reads) == 0 {
		if c.readErr != nil {
			return 0, c.readErr
		}
		return 0, io.EOF
	}
	next := c.reads[0]
	if len(next) <= len(payload) {
		c.reads = c.reads[1:]
	} else {
		c.reads[0] = next[len(payload):]
		next = next[:len(payload)]
	}
	n := copy(payload, next)
	return n, c.readErrIfDone()
}

func (c *fakeRelayConn) readErrIfDone() error {
	if len(c.reads) == 0 && c.readErr != nil {
		return c.readErr
	}
	return nil
}

func (c *fakeRelayConn) Write(payload []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return c.writes.Write(payload)
}

func (c *fakeRelayConn) Close() error {
	c.closeCalls++
	return nil
}

func (c *fakeRelayConn) CloseWrite() error {
	if !c.supportCloseWrite {
		return net.ErrClosed
	}
	c.closeWriteCalls++
	return nil
}

func (c *fakeRelayConn) ReadFrom(r io.Reader) (int64, error) {
	c.readFromCalls++
	return io.Copy(&c.writes, r)
}

func (c *fakeRelayConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7000}
}

func (c *fakeRelayConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 43000}
}

func (c *fakeRelayConn) SetDeadline(time.Time) error      { return nil }
func (c *fakeRelayConn) SetReadDeadline(time.Time) error  { return nil }
func (c *fakeRelayConn) SetWriteDeadline(time.Time) error { return nil }

type recordingTapSink struct {
	mu         sync.Mutex
	chunks     []string
	directions []tap.Direction
}

func (s *recordingTapSink) Write(direction tap.Direction, payload []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chunks = append(s.chunks, string(payload))
	s.directions = append(s.directions, direction)
}

func (s *recordingTapSink) snapshot() ([]string, []tap.Direction) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.chunks...), append([]tap.Direction(nil), s.directions...)
}

var _ = ratepolicy.ChunkSize

func mustMarshalClose(t *testing.T, reason uint16) []byte {
	t.Helper()
	body, err := protocol.MarshalStreamClose(protocol.StreamClose{Reason: reason})
	if err != nil {
		t.Fatalf("marshal close: %v", err)
	}
	return body
}

func TestMuxAbortsStreamWhenPauseExpires(t *testing.T) {
	recorder := &frameRecorder{}
	mux := newWorkConnMux(nil, recorder.write)
	mux.pauseTimeout = 30 * time.Millisecond
	go mux.controlLoop()
	t.Cleanup(func() { mux.closeWithError(nil) })

	stream, err := mux.register(7, 1)
	if err != nil {
		t.Fatalf("register stream: %v", err)
	}

	chunk := make([]byte, protocol.MaxDataBodyLen)
	for total := 0; total < protocol.FlowHighWatermark; total += len(chunk) {
		stream.inbound.Append(chunk)
	}
	if !stream.inbound.Paused() {
		t.Fatal("expected buffer to pause at high watermark")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := mux.stream(7); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("paused stream was not aborted after pause timeout")
		}
		time.Sleep(5 * time.Millisecond)
	}

	waitForFrameType(t, recorder, protocol.TypeStreamClose)
	for _, frame := range recorder.frames() {
		if frame.Type != protocol.TypeStreamClose {
			continue
		}
		if frame.Flags != 0 {
			t.Fatalf("expected abort close, got flags %d", frame.Flags)
		}
		message, err := protocol.UnmarshalStreamClose(frame.Body)
		if err != nil {
			t.Fatalf("unmarshal close: %v", err)
		}
		if message.Reason != protocol.CloseReasonIdleTimeout {
			t.Fatalf("unexpected close reason: %d", message.Reason)
		}
	}
}

func TestMuxResumeCancelsPauseTimeout(t *testing.T) {
	recorder := &frameRecorder{}
	mux := newWorkConnMux(nil, recorder.write)
	mux.pauseTimeout = 50 * time.Millisecond
	go mux.controlLoop()
	t.Cleanup(func() { mux.closeWithError(nil) })

	stream, err := mux.register(7, 1)
	if err != nil {
		t.Fatalf("register stream: %v", err)
	}

	chunk := make([]byte, protocol.MaxDataBodyLen)
	for total := 0; total < protocol.FlowHighWatermark; total += len(chunk) {
		stream.inbound.Append(chunk)
	}
	for i := 0; i < protocol.FlowHighWatermark/len(chunk); i++ {
		if _, err := stream.inbound.Read(); err != nil {
			t.Fatalf("drain: %v", err)
		}
	}

	time.Sleep(120 * time.Millisecond)
	if _, err := mux.stream(7); err != nil {
		t.Fatal("resumed stream should not be aborted by pause timeout")
	}
}

// TestTCPRelayLimitersFollowDocumentedDirections 钉死 TCP 两个中继方向与
// 限速器的对应关系。docs/frps/design/rate-policy.md 定义：
//
//	下行：公网客户端 -> frps -> frpc -> 本地服务
//	上行：本地服务 -> frpc -> frps -> 公网客户端
//
// 这两个函数名与方向刚好反直觉，曾经把两个限速器传反过，所以单独测。
func TestTCPRelayLimitersFollowDocumentedDirections(t *testing.T) {
	downlink := &fakeRelayLimiter{}
	uplink := &fakeRelayLimiter{}

	downstream, upstream := tcpRelayLimiters(ratepolicy.TunnelLimiters{
		Downlink: downlink,
		Uplink:   uplink,
	})

	if downstream != downlink {
		t.Fatal("公网客户端到本地服务属于下行，必须使用 Downlink 限速器")
	}
	if upstream != uplink {
		t.Fatal("本地服务到公网客户端属于上行，必须使用 Uplink 限速器")
	}
}

// TestRelayPublicTCPOverMuxStreamKeepsLimiterDirections 用真实的中继入口驱动
// 两个方向，断言两个方向的字节分别记在正确的限速器上：
// 公网 -> work 走下行桶，work -> 公网走上行桶。
// 只测 tcpRelayLimiters 的映射是不够的——接反曾经发生在调用点上。
func TestRelayPublicTCPOverMuxStreamKeepsLimiterDirections(t *testing.T) {
	session := newSessionState(1, controlrepo.GroupRuntime{}, controlrepo.ConfigSnapshot{}, time.Second)

	downlink := &fakeRelayLimiter{}
	uplink := &fakeRelayLimiter{}
	limitCtx, cancelLimit := context.WithCancel(context.Background())
	t.Cleanup(cancelLimit)
	session.rateLimit.mu.Lock()
	session.rateLimit.entries[7] = rateLimitEntry{
		ctx:      limitCtx,
		cancel:   cancelLimit,
		limiters: ratepolicy.TunnelLimiters{Downlink: downlink, Uplink: uplink},
	}
	session.rateLimit.mu.Unlock()

	recorder := &frameRecorder{}
	mux := newWorkConnMux(session, recorder.write)
	stream, err := mux.register(7, 1)
	if err != nil {
		t.Fatalf("register stream: %v", err)
	}
	handle, err := newTCPWorkConnHandle(&fakeRelayConn{}, mux)
	if err != nil {
		t.Fatalf("new handle: %v", err)
	}
	if err := session.RegisterTCPWorkConn(handle); err != nil {
		t.Fatalf("register work conn: %v", err)
	}

	// 两个方向的载荷长度必须不同：只比较字节总数时，等长载荷会让接反也通过。
	const upload = "public-to-backend-payload"
	const download = "backend-to-public"
	publicConn := &fakeRelayConn{reads: [][]byte{[]byte(upload)}, readErr: io.EOF}
	publicStream := &publicStream{Conn: publicConn}

	// 后端 -> 公网方向的数据先放进流缓冲，并在读完后让写协程退出。
	stream.inbound.Append([]byte(download))
	stream.peerClose(nil)

	server := &Server{}
	server.relayPublicTCPOverMuxStream(session, sessionStreamOpenOperation{
		streamID: 7,
		stream:   publicStream,
	}, stream, handle)

	if got, want := downlink.waited(), len(upload); got != want {
		t.Fatalf("公网到 work 的字节必须记在下行桶：got %d want %d", got, want)
	}
	if got, want := uplink.waited(), len(download); got != want {
		t.Fatalf("work 到公网的字节必须记在上行桶：got %d want %d", got, want)
	}
	if got, want := publicStream.BytesToBackend.Load(), int64(len(upload)); got != want {
		t.Fatalf("unexpected to-backend byte count: got %d want %d", got, want)
	}
	if got, want := publicStream.BytesToClient.Load(), int64(len(download)); got != want {
		t.Fatalf("unexpected to-client byte count: got %d want %d", got, want)
	}
	if got := publicConn.writes.String(); got != download {
		t.Fatalf("unexpected payload written to public conn: %q", got)
	}
}

type fakeRelayLimiter struct {
	mu     sync.Mutex
	config ratepolicy.BucketConfig
	waits  []int
	wait   func(context.Context, int) error
}

func (l *fakeRelayLimiter) Config() ratepolicy.BucketConfig {
	return l.config
}

func (l *fakeRelayLimiter) WaitN(ctx context.Context, bytes int) error {
	l.mu.Lock()
	l.waits = append(l.waits, bytes)
	wait := l.wait
	l.mu.Unlock()
	if wait != nil {
		return wait(ctx, bytes)
	}
	return nil
}

// waited 返回该限速器累计放行的字节数。
func (l *fakeRelayLimiter) waited() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	total := 0
	for _, bytes := range l.waits {
		total += bytes
	}
	return total
}
