package client

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestRelayLocalToWorkWritesFramedPayload(t *testing.T) {
	local := &fakeStreamConn{
		reads:   [][]byte{[]byte("payload")},
		readErr: io.EOF,
	}
	work := &fakeFrameConn{}
	stream := &localStream{conn: local}

	if err := relayLocalToWork(work, &sync.Mutex{}, 7, stream); err != nil {
		t.Fatalf("relay local to work: %v", err)
	}

	frames := decodeClientFrames(t, work.Bytes())
	if len(frames) != 2 {
		t.Fatalf("expected data frame and close frame, got %d", len(frames))
	}
	if frames[0].Type != protocol.TypeStreamData || string(frames[0].Body) != "payload" {
		t.Fatalf("unexpected data frame: %#v", frames[0])
	}
	if frames[1].Type != protocol.TypeStreamClose || frames[1].Flags&protocol.StreamCloseFlagHalf == 0 {
		t.Fatalf("unexpected close frame: %#v", frames[1])
	}
}

func TestRelayWorkToLocalForwardsDataAndHalfClose(t *testing.T) {
	work := &fakeFrameConn{reads: bytes.NewReader(encodeClientFrames(t,
		protocol.Frame{Type: protocol.TypeStreamData, StreamID: 7, Body: []byte("payload")},
		protocol.Frame{
			Type:     protocol.TypeStreamClose,
			Flags:    protocol.StreamCloseFlagHalf,
			StreamID: 7,
			Body:     mustMarshalClientClose(t, protocol.CloseReasonEOF),
		},
	))}
	local := &fakeStreamConn{supportCloseWrite: true}
	stream := &localStream{conn: local}

	if err := relayWorkToLocal(work, 7, stream); err != nil {
		t.Fatalf("relay work to local: %v", err)
	}

	if got := local.writes.String(); got != "payload" {
		t.Fatalf("unexpected local payload: %q", got)
	}
	if local.closeWriteCalls != 1 {
		t.Fatalf("expected one close-write call, got %d", local.closeWriteCalls)
	}
}

func TestRelayWorkToLocalRejectsAbort(t *testing.T) {
	work := &fakeFrameConn{reads: bytes.NewReader(encodeClientFrames(t,
		protocol.Frame{
			Type:     protocol.TypeStreamClose,
			StreamID: 7,
			Body:     mustMarshalClientClose(t, protocol.CloseReasonReadError),
		},
	))}
	stream := &localStream{conn: &fakeStreamConn{}}

	if err := relayWorkToLocal(work, 7, stream); err == nil {
		t.Fatal("expected abort error")
	}
}

func TestRelayWorkToLocalRejectsWrongStreamID(t *testing.T) {
	work := &fakeFrameConn{reads: bytes.NewReader(encodeClientFrames(t,
		protocol.Frame{Type: protocol.TypeStreamData, StreamID: 8, Body: []byte("payload")},
	))}
	stream := &localStream{conn: &fakeStreamConn{}}

	if err := relayWorkToLocal(work, 7, stream); err == nil {
		t.Fatal("expected stream id mismatch error")
	}
}

func encodeClientFrames(t *testing.T, frames ...protocol.Frame) []byte {
	t.Helper()
	var output bytes.Buffer
	for _, frame := range frames {
		wire, err := frame.MarshalBinary()
		if err != nil {
			t.Fatalf("marshal frame: %v", err)
		}
		var prefix [4]byte
		binary.LittleEndian.PutUint32(prefix[:], uint32(len(wire)-1))
		output.Write(prefix[:])
		output.Write(wire)
	}
	return output.Bytes()
}

func decodeClientFrames(t *testing.T, data []byte) []protocol.Frame {
	t.Helper()
	var frames []protocol.Frame
	for len(data) > 0 {
		if len(data) < 4 {
			t.Fatalf("truncated length prefix: %d", len(data))
		}
		length := int(binary.LittleEndian.Uint32(data[:4])) + 1
		data = data[4:]
		if len(data) < length {
			t.Fatalf("truncated frame: want %d have %d", length, len(data))
		}
		frame, err := protocol.ParseFrame(data[:length])
		if err != nil {
			t.Fatalf("parse frame: %v", err)
		}
		frames = append(frames, frame)
		data = data[length:]
	}
	return frames
}

func mustMarshalClientClose(t *testing.T, reason uint16) []byte {
	t.Helper()
	body, err := protocol.MarshalStreamClose(protocol.StreamClose{Reason: reason})
	if err != nil {
		t.Fatalf("marshal close: %v", err)
	}
	return body
}

type fakeStreamConn struct {
	reads             [][]byte
	readErr           error
	writes            bytes.Buffer
	closeCalls        int
	closeWriteCalls   int
	supportCloseWrite bool
}

func (c *fakeStreamConn) Read(payload []byte) (int, error) {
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
	if len(c.reads) == 0 && c.readErr != nil {
		return n, c.readErr
	}
	return n, nil
}

func (c *fakeStreamConn) Write(payload []byte) (int, error) {
	return c.writes.Write(payload)
}

func (c *fakeStreamConn) Close() error {
	c.closeCalls++
	return nil
}

func (c *fakeStreamConn) CloseWrite() error {
	if !c.supportCloseWrite {
		return net.ErrClosed
	}
	c.closeWriteCalls++
	return nil
}

func (c *fakeStreamConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7000}
}

func (c *fakeStreamConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 43000}
}

func (c *fakeStreamConn) SetDeadline(time.Time) error {
	return nil
}

func (c *fakeStreamConn) SetReadDeadline(time.Time) error {
	return nil
}

func (c *fakeStreamConn) SetWriteDeadline(time.Time) error {
	return nil
}

type fakeFrameConn struct {
	bytes.Buffer
	reads *bytes.Reader
}

func (c *fakeFrameConn) Read(payload []byte) (int, error) {
	if c.reads == nil {
		return 0, io.EOF
	}
	return c.reads.Read(payload)
}

func (c *fakeFrameConn) Write(payload []byte) (int, error) {
	return c.Buffer.Write(payload)
}

func (c *fakeFrameConn) Close() error {
	return nil
}

func (c *fakeFrameConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7000}
}

func (c *fakeFrameConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 43000}
}

func (c *fakeFrameConn) SetDeadline(time.Time) error {
	return nil
}

func (c *fakeFrameConn) SetReadDeadline(time.Time) error {
	return nil
}

func (c *fakeFrameConn) SetWriteDeadline(time.Time) error {
	return nil
}

func TestServeTCPWorkConnReusesConnectionForSequentialStreams(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo server: %v", err)
	}
	defer listener.Close()

	accepted := make(chan struct{}, 2)
	go func() {
		for i := 0; i < 2; i++ {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted <- struct{}{}
			go func(conn net.Conn) {
				defer conn.Close()
				buffer := make([]byte, 64)
				n, err := conn.Read(buffer)
				if err != nil {
					return
				}
				_, _ = conn.Write(buffer[:n])
			}(conn)
		}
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
				LocalStart:  uint16(listener.Addr().(*net.TCPAddr).Port),
				LocalEnd:    uint16(listener.Addr().(*net.TCPAddr).Port),
			},
		},
	})
	if err := state.registerTCPWorkConn(workClient); err != nil {
		t.Fatalf("register work conn: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wakeCh := make(chan struct{}, 1)
	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		client.serveTCPWorkConn(ctx, state, workClient, wakeCh, newWorkPoolHealth())
	}()

	for i := 0; i < 2; i++ {
		streamID := uint32(70 + i)
		openBody, err := protocol.MarshalStreamOpen(protocol.StreamOpen{
			TunnelID:   7,
			RemotePort: 20000,
			ClientAddr: protocol.SockAddr{
				IP:   net.ParseIP("203.0.113.10").To4(),
				Port: 54321,
			},
			OpenedAtMs: 1234,
		})
		if err != nil {
			t.Fatalf("marshal stream.open: %v", err)
		}
		writeFrame(t, workServer, protocol.Frame{
			Type:      protocol.TypeStreamOpen,
			RequestID: uint32(i + 1),
			StreamID:  streamID,
			Body:      openBody,
		})
		openedFrame := readFrame(t, workServer)
		if openedFrame.Type != protocol.TypeStreamOpened {
			t.Fatalf("stream %d: expected stream.opened, got %s", i, openedFrame.Type)
		}
		opened, err := protocol.UnmarshalStreamOpened(openedFrame.Body)
		if err != nil {
			t.Fatalf("stream %d: unmarshal stream.opened: %v", i, err)
		}
		if opened.Status != protocol.StatusOK {
			t.Fatalf("stream %d: unexpected status: %#v", i, opened)
		}

		writeFrame(t, workServer, protocol.Frame{
			Type:     protocol.TypeStreamData,
			StreamID: streamID,
			Body:     []byte("ping"),
		})
		echoed := readFrame(t, workServer)
		if echoed.Type != protocol.TypeStreamData || string(echoed.Body) != "ping" {
			t.Fatalf("stream %d: unexpected echoed frame: %#v", i, echoed)
		}

		writeFrame(t, workServer, protocol.Frame{
			Type:     protocol.TypeStreamClose,
			Flags:    protocol.StreamCloseFlagHalf,
			StreamID: streamID,
			Body:     mustMarshalClientClose(t, protocol.CloseReasonEOF),
		})
		clientClose := readFrame(t, workServer)
		if clientClose.Type != protocol.TypeStreamClose || clientClose.Flags&protocol.StreamCloseFlagHalf == 0 {
			t.Fatalf("stream %d: unexpected client close frame: %#v", i, clientClose)
		}
	}

	cancel()
	_ = workServer.Close()
	select {
	case <-serveDone:
	case <-time.After(2 * time.Second):
		t.Fatal("serveTCPWorkConn did not exit after context cancel")
	}
}
