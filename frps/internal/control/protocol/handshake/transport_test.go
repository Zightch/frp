package handshake

import (
	"net"
	"testing"

	"github.com/zightch/frp/frps/pkg/protocol"
)

type staticFrameReader struct {
	frame protocol.Frame
	err   error
}

func (r staticFrameReader) ReadFrame(net.Conn) (protocol.Frame, error) {
	return r.frame, r.err
}

type recordingFrameWriter struct {
	frames []protocol.Frame
}

func (w *recordingFrameWriter) WriteFrame(frame protocol.Frame) error {
	w.frames = append(w.frames, frame)
	return nil
}

func TestNegotiateTransportReturnsClientID(t *testing.T) {
	var clientID [16]byte
	copy(clientID[:], []byte("client-id-000001"))
	body, err := protocol.MarshalTransportClientHello(protocol.TransportClientHello{ClientID: clientID})
	if err != nil {
		t.Fatalf("marshal transport hello: %v", err)
	}

	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	writer := &recordingFrameWriter{}
	conn, gotClientID, err := NegotiateTransport(NegotiateOptions{
		Conn: serverConn,
		Reader: staticFrameReader{frame: protocol.Frame{
			Type:      protocol.TypeTransportClientHello,
			RequestID: 1,
			Body:      body,
		}},
		Writer: writer,
	})
	if err != nil {
		t.Fatalf("negotiate transport: %v", err)
	}
	if gotClientID != clientID {
		t.Fatalf("unexpected client id: %x", gotClientID)
	}
	if conn != serverConn {
		t.Fatal("negotiation must return the accepted connection")
	}
	if len(writer.frames) != 0 {
		t.Fatalf("negotiation must not write frames: %#v", writer.frames)
	}
}
