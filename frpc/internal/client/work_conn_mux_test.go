package client

import (
	"context"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/streamflow"
	"github.com/zightch/frp/frps/pkg/transport"
)

// startWorkMux 在客户端侧启动一条 work 连接的 mux，返回结束通道。
func startWorkMux(t *testing.T, client *Client, state *sessionState, conn net.Conn) (*workConnMux, chan error) {
	t.Helper()

	mux := newWorkConnMux(client, state, func(frame protocol.Frame) error {
		return client.writeMessage(conn, nil, frame)
	})
	done := make(chan error, 1)
	go func() {
		done <- mux.Run(func() ([]byte, func(), error) {
			return client.readWorkFrameOwned(conn, state)
		})
	}()
	return mux, done
}

func openStreamForTest(t *testing.T, server net.Conn, streamID uint32, requestID uint32, tunnelID uint32) {
	t.Helper()
	body, err := protocol.MarshalStreamOpen(protocol.StreamOpen{
		TunnelID:   tunnelID,
		RemotePort: 20000,
		ClientAddr: protocol.SockAddr{IP: net.ParseIP("203.0.113.10").To4(), Port: 54321},
		OpenedAtMs: 1234,
	})
	if err != nil {
		t.Fatalf("marshal stream.open: %v", err)
	}
	writeFrame(t, server, protocol.Frame{
		Type:      protocol.TypeStreamOpen,
		RequestID: requestID,
		StreamID:  streamID,
		Body:      body,
	})
}

func expectOpened(t *testing.T, server net.Conn, wantStatus uint8) {
	t.Helper()
	frame := readFrame(t, server)
	if frame.Type != protocol.TypeStreamOpened {
		t.Fatalf("expected stream.opened, got %s", frame.Type)
	}
	opened, err := protocol.UnmarshalStreamOpened(frame.Body)
	if err != nil {
		t.Fatalf("unmarshal stream.opened: %v", err)
	}
	if opened.Status != wantStatus {
		t.Fatalf("unexpected opened status: %#v", opened)
	}
}

func expectNoFrame(t *testing.T, conn net.Conn, wait time.Duration) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(wait)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()

	buffer := make([]byte, 1)
	n, err := conn.Read(buffer)
	if err == nil {
		t.Fatalf("expected no frame, got first byte %#x", buffer[:n])
	}
	if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
		t.Fatalf("unexpected read error: %v", err)
	}
}

func TestWorkMuxOpensStreamAndRelaysBothDirections(t *testing.T) {
	localListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer localListener.Close()

	localDone := make(chan struct{})
	go func() {
		defer close(localDone)
		conn, err := localListener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buffer := make([]byte, 64)
		n, err := conn.Read(buffer)
		if err != nil {
			return
		}
		_, _ = conn.Write(buffer[:n])
	}()

	workClient, workServer := net.Pipe()
	defer workClient.Close()
	defer workServer.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")
	state := newSessionState(1000)
	state.setSnapshot(protocol.ConfigPush{
		ConfigVersion: 1,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    7,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: 20000,
				RemoteEnd:   20000,
				LocalHost:   mustHost(t, "127.0.0.1"),
				LocalStart:  uint16(localListener.Addr().(*net.TCPAddr).Port),
				LocalEnd:    uint16(localListener.Addr().(*net.TCPAddr).Port),
			},
		},
	})

	_, muxDone := startWorkMux(t, client, state, workClient)

	openStreamForTest(t, workServer, 7, 1, 7)
	expectOpened(t, workServer, protocol.StatusOK)

	writeFrame(t, workServer, protocol.Frame{
		Type:     protocol.TypeStreamData,
		StreamID: 7,
		Body:     []byte("hello"),
	})
	echoed := readFrame(t, workServer)
	if echoed.Type != protocol.TypeStreamData || string(echoed.Body) != "hello" {
		t.Fatalf("unexpected echoed frame: %#v", echoed)
	}

	writeFrame(t, workServer, protocol.Frame{
		Type:     protocol.TypeStreamClose,
		Flags:    protocol.StreamCloseFlagHalf,
		StreamID: 7,
		Body:     mustMarshalClientClose(t, protocol.CloseReasonEOF),
	})
	clientClose := readFrame(t, workServer)
	if clientClose.Type != protocol.TypeStreamClose {
		t.Fatalf("unexpected client close frame: %#v", clientClose)
	}

	select {
	case <-localDone:
	case <-time.After(2 * time.Second):
		t.Fatal("local echo did not finish")
	}

	_ = workServer.Close()
	select {
	case <-muxDone:
	case <-time.After(2 * time.Second):
		t.Fatal("mux did not exit")
	}
}

func TestWorkMuxRejectsUnknownTunnelButKeepsConnection(t *testing.T) {
	workClient, workServer := net.Pipe()
	defer workClient.Close()
	defer workServer.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")
	state := newSessionState(1000)
	state.setSnapshot(protocol.ConfigPush{ConfigVersion: 1})

	_, muxDone := startWorkMux(t, client, state, workClient)

	openStreamForTest(t, workServer, 7, 1, 99)
	expectOpened(t, workServer, protocol.StatusError)

	select {
	case err := <-muxDone:
		t.Fatalf("mux should stay alive after rejected open, exited with %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	if state.activeStreams.Load() != 0 {
		t.Fatalf("unexpected active stream count: %d", state.activeStreams.Load())
	}

	_ = workServer.Close()
	select {
	case <-muxDone:
	case <-time.After(2 * time.Second):
		t.Fatal("mux did not exit")
	}
}

func TestWorkMuxStopsSendingWhenPaused(t *testing.T) {
	localListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer localListener.Close()

	localAccepted := make(chan net.Conn, 1)
	go func() {
		conn, err := localListener.Accept()
		if err != nil {
			return
		}
		localAccepted <- conn
	}()

	workClient, workServer := net.Pipe()
	defer workClient.Close()
	defer workServer.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")
	state := newSessionState(1000)
	state.setSnapshot(protocol.ConfigPush{
		ConfigVersion: 1,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    7,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: 20000,
				RemoteEnd:   20000,
				LocalHost:   mustHost(t, "127.0.0.1"),
				LocalStart:  uint16(localListener.Addr().(*net.TCPAddr).Port),
				LocalEnd:    uint16(localListener.Addr().(*net.TCPAddr).Port),
			},
		},
	})

	mux, muxDone := startWorkMux(t, client, state, workClient)

	openStreamForTest(t, workServer, 7, 1, 7)
	expectOpened(t, workServer, protocol.StatusOK)

	var local net.Conn
	select {
	case local = <-localAccepted:
	case <-time.After(2 * time.Second):
		t.Fatal("local backend was not dialed")
	}
	defer local.Close()

	writeFrame(t, workServer, protocol.Frame{Type: protocol.TypeStreamPause, StreamID: 7})
	waitForGatePaused(t, mux, 7)

	// 暂停生效前已经发起的那次读允许交付，把在途帧读完再断言。
	drainFrames(t, workServer, 200*time.Millisecond)

	counted := &countingConn{Conn: local}
	readsBefore := counted.readCount()
	if _, err := counted.Write([]byte("downlink")); err != nil {
		t.Fatalf("write local: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	// 暂停生效前若已有一次读尚未返回，它仍会交付这一块数据；
	// 真正的不变量是暂停后不再发起新的本地读。
	if got := counted.readCount(); got != readsBefore {
		t.Fatalf("paused stream started %d new local reads", got-readsBefore)
	}

	writeFrame(t, workServer, protocol.Frame{Type: protocol.TypeStreamResume, StreamID: 7})
	waitForGateResumed(t, mux, 7)

	frame := readFrame(t, workServer)
	if frame.Type != protocol.TypeStreamData || string(frame.Body) != "downlink" {
		t.Fatalf("unexpected frame after resume: %#v", frame)
	}

	_ = workServer.Close()
	select {
	case <-muxDone:
	case <-time.After(2 * time.Second):
		t.Fatal("mux did not exit")
	}
}

func TestWorkMuxIgnoresFramesForClosedStream(t *testing.T) {
	workClient, workServer := net.Pipe()
	defer workClient.Close()
	defer workServer.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")
	state := newSessionState(1000)
	state.setSnapshot(protocol.ConfigPush{ConfigVersion: 1})

	_, muxDone := startWorkMux(t, client, state, workClient)

	writeFrame(t, workServer, protocol.Frame{
		Type:     protocol.TypeStreamData,
		StreamID: 42,
		Body:     []byte("payload"),
	})
	writeFrame(t, workServer, protocol.Frame{Type: protocol.TypeStreamPause, StreamID: 43})

	select {
	case err := <-muxDone:
		t.Fatalf("mux should stay alive on frames for closed streams, exited with %v", err)
	case <-time.After(150 * time.Millisecond):
	}
}

func mustMarshalClientClose(t *testing.T, reason uint16) []byte {
	t.Helper()
	body, err := protocol.MarshalStreamClose(protocol.StreamClose{Reason: reason})
	if err != nil {
		t.Fatalf("marshal close: %v", err)
	}
	return body
}

func waitForGatePaused(t *testing.T, mux *workConnMux, streamID uint32) {
	t.Helper()
	waitForGate(t, mux, streamID, true)
}

func waitForGateResumed(t *testing.T, mux *workConnMux, streamID uint32) {
	t.Helper()
	waitForGate(t, mux, streamID, false)
}

func waitForGate(t *testing.T, mux *workConnMux, streamID uint32, wantPaused bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		stream := mux.Lookup(streamID)
		if stream != nil && stream.Gate.Paused() == wantPaused {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("gate did not reach paused=%v for stream %d", wantPaused, streamID)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// countingConn 记录本地连接上发起的读次数，用于验证暂停后不再发起新读。
type countingConn struct {
	net.Conn

	mu    sync.Mutex
	reads int
}

func (c *countingConn) Read(payload []byte) (int, error) {
	c.mu.Lock()
	c.reads++
	c.mu.Unlock()
	return c.Conn.Read(payload)
}

func (c *countingConn) readCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

// drainFrames 读走所有在 quiet 窗口内到达的完整帧，超时即认为已静默。
func drainFrames(t *testing.T, conn net.Conn, quiet time.Duration) {
	t.Helper()
	for {
		if err := conn.SetReadDeadline(time.Now().Add(quiet)); err != nil {
			t.Fatalf("set read deadline: %v", err)
		}
		frameBytes, err := transport.ReadFrame(conn, 0)
		_ = conn.SetReadDeadline(time.Time{})
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				return
			}
			return
		}
		if len(frameBytes) < protocol.HeaderLen {
			t.Fatalf("drained malformed frame of %d bytes", len(frameBytes))
		}
	}
}

func TestWorkMuxAbortsStreamWhenPauseExpires(t *testing.T) {
	conn, server := net.Pipe()
	defer conn.Close()
	defer server.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")
	state := newSessionState(1000)
	state.setSnapshot(protocol.ConfigPush{ConfigVersion: 1})

	mux, _ := startWorkMux(t, client, state, conn)
	mux.PauseTimeout = 30 * time.Millisecond

	stream, err := mux.register(7, 1)
	if err != nil {
		t.Fatalf("register stream: %v", err)
	}

	chunk := make([]byte, protocol.MaxDataBodyLen)
	for total := 0; total < protocol.FlowHighWatermark; total += len(chunk) {
		stream.Inbound.Append(chunk)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		if mux.Lookup(7) == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("paused stream was not aborted after pause timeout")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// 中止前会先收到 stream.pause，取到 stream.close(flags=0) 为止。
	var frame protocol.Frame
	for i := 0; i < 4; i++ {
		frame = readFrame(t, server)
		if frame.Type == protocol.TypeStreamClose {
			break
		}
	}
	if frame.Type != protocol.TypeStreamClose || frame.Flags != 0 {
		t.Fatalf("unexpected abort frame: %#v", frame)
	}
	message, err := protocol.UnmarshalStreamClose(frame.Body)
	if err != nil {
		t.Fatalf("unmarshal close: %v", err)
	}
	if message.Reason != protocol.CloseReasonIdleTimeout {
		t.Fatalf("unexpected close reason: %d", message.Reason)
	}
}

func TestWorkMuxRelayIsolatesAbort(t *testing.T) {
	for _, source := range []string{"peer", "local"} {
		t.Run(source, func(t *testing.T) {
			frames := make(chan protocol.Frame, 8)
			write := func(f protocol.Frame) error {
				f.Body = append([]byte(nil), f.Body...)
				frames <- f
				return nil
			}
			state := newSessionState(1000)
			mux := newWorkConnMux(nil, state, write)
			defer mux.Close(nil)
			start := func(id uint32) (net.Conn, net.Conn, chan struct{}) {
				stream, err := mux.register(id, id)
				if err != nil {
					t.Fatal(err)
				}
				conn, peer := net.Pipe()
				t.Cleanup(func() { _ = peer.Close() })
				if err := peer.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
					t.Fatal(err)
				}
				done := make(chan struct{})
				stream.State.local = &localStream{conn: conn}
				if !state.addStream(id, stream.State.local) {
					t.Fatal("duplicate stream")
				}
				go func() {
					defer close(done)
					defer mux.Unregister(stream)
					mux.relay(stream, stream.State.local)
				}()
				return conn, peer, done
			}
			wait := func(done chan struct{}) {
				t.Helper()
				select {
				case <-done:
				case <-time.After(2 * time.Second):
					t.Fatal("relay did not exit")
				}
			}
			next := func() protocol.Frame {
				t.Helper()
				select {
				case f := <-frames:
					return f
				case <-time.After(2 * time.Second):
					t.Fatal("no work frame")
				}
				return protocol.Frame{}
			}
			bad, _, stopped := start(7)
			_, peer, active := start(8)
			if source == "peer" {
				if _, err := mux.Dispatch(streamflow.CloseFrame(7, protocol.CloseReasonReadError), nil); err != nil {
					t.Fatal(err)
				}
			} else {
				_ = bad.Close()
				f := next()
				if f.Type != protocol.TypeStreamClose || f.StreamID != 7 || f.Flags != 0 {
					t.Fatalf("unexpected abort: %#v", f)
				}
			}
			wait(stopped)
			if len(frames) != 0 {
				t.Fatal("duplicate or echoed close")
			}
			if state.activeStreams.Load() != 1 {
				t.Fatalf("active streams=%d", state.activeStreams.Load())
			}
			if _, err := peer.Write([]byte("out")); err != nil {
				t.Fatal(err)
			}
			if f := next(); f.Type != protocol.TypeStreamData || f.StreamID != 8 || string(f.Body) != "out" {
				t.Fatalf("bad outbound data: %#v", f)
			}
			if _, err := mux.Dispatch(protocol.Frame{Type: protocol.TypeStreamData, StreamID: 8, Body: []byte("in")}, nil); err != nil {
				t.Fatal(err)
			}
			data := make([]byte, 2)
			if _, err := io.ReadFull(peer, data); err != nil || string(data) != "in" {
				t.Fatalf("bad inbound data: %q %v", data, err)
			}
			mux.Close(nil)
			wait(active)
			if state.activeStreams.Load() != 0 {
				t.Fatal("connection failure left live streams")
			}
		})
	}
}

func TestWorkMuxAbortWhileDialingPreservesOtherOwner(t *testing.T) {
	state := newSessionState(1000)
	mux := newWorkConnMux(nil, state, nil)
	defer mux.Close(nil)
	local, peer := net.Pipe()
	defer peer.Close()
	defer state.closeAllStreams()
	if !state.addStream(7, &localStream{conn: local}) {
		t.Fatal("register local stream")
	}
	stream, err := mux.register(7, 1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream.State.cancelDial = cancel
	if _, err := mux.Dispatch(streamflow.CloseFrame(7, protocol.CloseReasonReadError), nil); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil || state.activeStreams.Load() != 1 {
		t.Fatal("abort must cancel dialing and preserve unrelated owner")
	}
	replacement, err := mux.register(7, 2)
	if err != nil {
		t.Fatal(err)
	}
	mux.AbortStream(stream, protocol.CloseReasonIdleTimeout)
	if got := mux.Lookup(7); got != replacement {
		t.Fatal("stale abort removed replacement")
	}
}
