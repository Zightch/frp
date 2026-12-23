package tcp

import (
	"bytes"
	"net"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestPreparePublicStreamOpenBuildsFrameAndTracksStream(t *testing.T) {
	session := newFakeSession()
	publicConn := &fakeConn{remote: &net.TCPAddr{IP: net.ParseIP("198.51.100.10"), Port: 43000}}
	now := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)

	op, err := PreparePublicStreamOpen(session, 7, protocol.TunnelEntry{
		TunnelID: 9,
		Protocol: protocol.ProtocolTCP,
	}, 22000, publicConn, now)
	if err != nil {
		t.Fatalf("prepare stream open: %v", err)
	}
	if op.Blocked || op.StreamID == 0 || op.Stream == nil {
		t.Fatalf("unexpected operation: %#v", op)
	}
	if session.streams[op.StreamID] != op.Stream {
		t.Fatal("expected stream to be tracked")
	}
	if op.OpenFrame.Type != protocol.TypeStreamOpen || op.OpenFrame.StreamID != op.StreamID || op.OpenFrame.RequestID != 77 {
		t.Fatalf("unexpected open frame: %#v", op.OpenFrame)
	}

	body, err := protocol.UnmarshalStreamOpen(op.OpenFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal stream.open: %v", err)
	}
	if body.TunnelID != 9 || body.RemotePort != 22000 || body.OpenedAtMs != uint64(now.UnixMilli()) {
		t.Fatalf("unexpected stream.open body: %#v", body)
	}
	if !body.ClientAddr.IP.Equal(net.ParseIP("198.51.100.10")) || body.ClientAddr.Port != 43000 {
		t.Fatalf("unexpected client addr: %#v", body.ClientAddr)
	}
}

type fakeSession struct {
	nextRequestID uint32
	nextStreamID  uint32
	streams       map[uint32]*Stream
	admit         bool
}

func newFakeSession() *fakeSession {
	return &fakeSession{
		nextRequestID: 76,
		nextStreamID:  11,
		streams:       make(map[uint32]*Stream),
		admit:         true,
	}
}

func (s *fakeSession) NextTunnelStreamID() uint32 {
	s.nextStreamID++
	return s.nextStreamID
}

func (s *fakeSession) NextRequestID() uint32 {
	s.nextRequestID++
	return s.nextRequestID
}

func (s *fakeSession) AddPublicStream(streamID uint32, stream *Stream, _ uint64) bool {
	if !s.admit {
		return false
	}
	s.streams[streamID] = stream
	return true
}

func (s *fakeSession) ClosePublicStream(streamID uint32) bool {
	_, ok := s.streams[streamID]
	delete(s.streams, streamID)
	return ok
}

type fakeConn struct {
	writes bytes.Buffer
	remote net.Addr
}

func (c *fakeConn) Read([]byte) (int, error) {
	return 0, net.ErrClosed
}

func (c *fakeConn) Write(payload []byte) (int, error) {
	return c.writes.Write(payload)
}

func (c *fakeConn) Close() error {
	return nil
}

func (c *fakeConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7000}
}

func (c *fakeConn) RemoteAddr() net.Addr {
	if c.remote != nil {
		return c.remote
	}
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 43000}
}

func (c *fakeConn) SetDeadline(time.Time) error {
	return nil
}

func (c *fakeConn) SetReadDeadline(time.Time) error {
	return nil
}

func (c *fakeConn) SetWriteDeadline(time.Time) error {
	return nil
}
