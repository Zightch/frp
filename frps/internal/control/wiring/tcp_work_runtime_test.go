package wiring

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/ratepolicy"
	"github.com/zightch/frp/frps/pkg/tap"
)

func TestRelayPublicToWorkSplitsPayloadByLimiterBurst(t *testing.T) {
	src := &fakeRelayConn{
		reads:   [][]byte{[]byte("payload")},
		readErr: io.EOF,
	}
	work := &fakeWorkConn{}
	limiter := &fakeRelayLimiter{
		config: ratepolicy.BucketConfig{
			RateBPS:    8_000,
			BurstBytes: 3,
		},
	}
	stream := &publicStream{Conn: src}

	if err := relayPublicToWork(work, &sync.Mutex{}, 7, stream, context.Background(), limiter); err != nil {
		t.Fatalf("relay public to work: %v", err)
	}

	frames := decodeFrames(t, work.Bytes())
	if len(frames) != 4 {
		t.Fatalf("expected 3 data frames and 1 close frame, got %d", len(frames))
	}
	for index, want := range []string{"pay", "loa", "d"} {
		if frames[index].Type != protocol.TypeStreamData || string(frames[index].Body) != want {
			t.Fatalf("unexpected data frame %d: %#v", index, frames[index])
		}
	}
	if frames[3].Type != protocol.TypeStreamClose {
		t.Fatalf("expected close frame, got %s", frames[3].Type)
	}
	if frames[3].Flags&protocol.StreamCloseFlagHalf == 0 {
		t.Fatalf("expected half-close flags, got %d", frames[3].Flags)
	}

	if len(limiter.waits) != 3 || limiter.waits[0] != 3 || limiter.waits[1] != 3 || limiter.waits[2] != 1 {
		t.Fatalf("unexpected limiter waits: %#v", limiter.waits)
	}
	if got := stream.BytesToBackend.Load(); got != int64(len("payload")) {
		t.Fatalf("unexpected to-backend byte count: %d", got)
	}
	if stream.LastActiveUnixMs.Load() == 0 {
		t.Fatal("expected stream last-active timestamp to be updated")
	}
}

func TestRelayPublicToWorkSendsAbortOnReadError(t *testing.T) {
	readErr := errors.New("boom")
	src := &fakeRelayConn{
		reads:   [][]byte{[]byte("payload")},
		readErr: readErr,
	}
	work := &fakeWorkConn{}
	stream := &publicStream{Conn: src}

	err := relayPublicToWork(work, &sync.Mutex{}, 7, stream, context.Background(), nil)
	if !errors.Is(err, readErr) {
		t.Fatalf("expected read error, got %v", err)
	}

	frames := decodeFrames(t, work.Bytes())
	if len(frames) != 2 {
		t.Fatalf("expected data frame and abort frame, got %d", len(frames))
	}
	if frames[1].Type != protocol.TypeStreamClose {
		t.Fatalf("expected close frame, got %s", frames[1].Type)
	}
	if frames[1].Flags&protocol.StreamCloseFlagHalf != 0 {
		t.Fatalf("expected abort flags, got %d", frames[1].Flags)
	}
}

func TestRelayWorkToPublicForwardsDataAndHalfClose(t *testing.T) {
	work := &fakeWorkConn{reads: bytes.NewReader(encodeFrames(t,
		protocol.Frame{Type: protocol.TypeStreamData, StreamID: 7, Body: []byte("payload")},
		protocol.Frame{
			Type:     protocol.TypeStreamClose,
			Flags:    protocol.StreamCloseFlagHalf,
			StreamID: 7,
			Body:     mustMarshalClose(t, protocol.CloseReasonEOF),
		},
	))}
	dst := &fakeRelayConn{supportCloseWrite: true}
	stream := &publicStream{Conn: dst}
	sink := &recordingTapSink{}
	stream.Captures.Attach(sink)

	if err := relayWorkToPublic(work, 7, stream, context.Background(), nil); err != nil {
		t.Fatalf("relay work to public: %v", err)
	}

	if got := dst.writes.String(); got != "payload" {
		t.Fatalf("unexpected dst payload: %q", got)
	}
	if dst.closeWriteCalls != 1 {
		t.Fatalf("expected one close-write call, got %d", dst.closeWriteCalls)
	}
	if got := stream.BytesToClient.Load(); got != int64(len("payload")) {
		t.Fatalf("unexpected to-client byte count: %d", got)
	}
	chunks, directions := sink.snapshot()
	if len(chunks) != 1 || chunks[0] != "payload" || directions[0] != tap.ToClient {
		t.Fatalf("unexpected captured payload: %#v %#v", chunks, directions)
	}
}

func TestRelayWorkToPublicRejectsAbort(t *testing.T) {
	work := &fakeWorkConn{reads: bytes.NewReader(encodeFrames(t,
		protocol.Frame{
			Type:     protocol.TypeStreamClose,
			StreamID: 7,
			Body:     mustMarshalClose(t, protocol.CloseReasonReadError),
		},
	))}

	if err := relayWorkToPublic(work, 7, &publicStream{}, context.Background(), nil); err == nil {
		t.Fatal("expected abort error")
	}
}

func TestRelayWorkToPublicRejectsWrongStreamID(t *testing.T) {
	work := &fakeWorkConn{reads: bytes.NewReader(encodeFrames(t,
		protocol.Frame{Type: protocol.TypeStreamData, StreamID: 8, Body: []byte("payload")},
	))}

	if err := relayWorkToPublic(work, 7, &publicStream{}, context.Background(), nil); err == nil {
		t.Fatal("expected stream id mismatch error")
	}
}

func TestWriteStreamCloseRoundTrip(t *testing.T) {
	work := &fakeWorkConn{}
	if err := writeStreamClose(work, &sync.Mutex{}, 9, protocol.CloseReasonAdminTerminated, true); err != nil {
		t.Fatalf("write stream close: %v", err)
	}
	frames := decodeFrames(t, work.Bytes())
	if len(frames) != 1 || frames[0].Type != protocol.TypeStreamClose || frames[0].StreamID != 9 {
		t.Fatalf("unexpected frames: %#v", frames)
	}
	closeMessage, err := protocol.UnmarshalStreamClose(frames[0].Body)
	if err != nil {
		t.Fatalf("unmarshal close: %v", err)
	}
	if closeMessage.Reason != protocol.CloseReasonAdminTerminated {
		t.Fatalf("unexpected reason: %d", closeMessage.Reason)
	}
}

func TestIsTCPListenerClosedRecognizesWrappedNetErrClosed(t *testing.T) {
	err := &net.OpError{Op: "accept", Net: "tcp", Err: net.ErrClosed}
	if !isTCPListenerClosed(err) {
		t.Fatalf("expected wrapped net.ErrClosed to stop accept loop, got %v", err)
	}
}

func encodeFrames(t *testing.T, frames ...protocol.Frame) []byte {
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

func decodeFrames(t *testing.T, data []byte) []protocol.Frame {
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

func mustMarshalClose(t *testing.T, reason uint16) []byte {
	t.Helper()
	body, err := protocol.MarshalStreamClose(protocol.StreamClose{Reason: reason})
	if err != nil {
		t.Fatalf("marshal close: %v", err)
	}
	return body
}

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

type fakeRelayLimiter struct {
	config ratepolicy.BucketConfig
	waits  []int
	wait   func(context.Context, int) error
}

func (l *fakeRelayLimiter) Config() ratepolicy.BucketConfig {
	return l.config
}

func (l *fakeRelayLimiter) WaitN(ctx context.Context, bytes int) error {
	l.waits = append(l.waits, bytes)
	if l.wait != nil {
		return l.wait(ctx, bytes)
	}
	return nil
}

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

func (c *fakeRelayConn) SetDeadline(time.Time) error {
	return nil
}

func (c *fakeRelayConn) SetReadDeadline(time.Time) error {
	return nil
}

func (c *fakeRelayConn) SetWriteDeadline(time.Time) error {
	return nil
}

type fakeWorkConn struct {
	bytes.Buffer
	reads *bytes.Reader
}

func (c *fakeWorkConn) Read(payload []byte) (int, error) {
	if c.reads == nil {
		return 0, io.EOF
	}
	return c.reads.Read(payload)
}

func (c *fakeWorkConn) Write(payload []byte) (int, error) {
	return c.Buffer.Write(payload)
}

func (c *fakeWorkConn) Close() error {
	return nil
}

func (c *fakeWorkConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7000}
}

func (c *fakeWorkConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 43000}
}

func (c *fakeWorkConn) SetDeadline(time.Time) error {
	return nil
}

func (c *fakeWorkConn) SetReadDeadline(time.Time) error {
	return nil
}

func (c *fakeWorkConn) SetWriteDeadline(time.Time) error {
	return nil
}
