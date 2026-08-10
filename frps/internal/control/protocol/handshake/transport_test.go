package handshake

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"testing"
	"time"

	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	"github.com/zightch/frp/frps/internal/proxygroups"
	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/transport"
)

type staticTLSProvider struct {
	certificate *tls.Certificate
}

func (p staticTLSProvider) CurrentCertificate() (*tls.Certificate, bool) {
	if p.certificate == nil {
		return nil, false
	}
	return p.certificate, true
}

type staticRepository struct {
	group controldomainruntime.GroupRuntime
	err   error
}

func (r staticRepository) LoadGroupRuntimeByClientID(context.Context, [16]byte) (controldomainruntime.GroupRuntime, error) {
	return r.group, r.err
}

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

type connFrameWriter struct {
	conn net.Conn
}

func (w connFrameWriter) WriteFrame(frame protocol.Frame) error {
	frameBytes, err := frame.MarshalBinary()
	if err != nil {
		return err
	}
	return transport.WriteFrame(w.conn, frameBytes, time.Second)
}

func TestNegotiateTransportTLSRequiredUnavailableWritesError(t *testing.T) {
	writer := &recordingFrameWriter{}

	_, _, err := NegotiateTransport(NegotiateOptions{
		Conn:   noopConn{},
		Reader: staticFrameReader{frame: transportClientHelloFrame(t)},
		Writer: writer,
		Repository: staticRepository{group: controldomainruntime.GroupRuntime{
			Enabled:                  true,
			ControlTransportSecurity: proxygroups.ControlTransportSecurityTLSRequired,
		}},
	})
	if code := protocolErrorCode(t, err); code != protocol.ErrorCodeTransportTLSUnavailable {
		t.Fatalf("unexpected error code: got %d want %d", code, protocol.ErrorCodeTransportTLSUnavailable)
	}
	if code := writtenErrorCode(t, writer); code != protocol.ErrorCodeTransportTLSUnavailable {
		t.Fatalf("unexpected written error code: got %d want %d", code, protocol.ErrorCodeTransportTLSUnavailable)
	}
}

func TestNegotiateTransportTLSRequiredRejectsPlainNextFrame(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	done := make(chan error, 1)
	go func() {
		_, _, err := NegotiateTransport(NegotiateOptions{
			Conn:         serverConn,
			InitialFrame: ptrFrame(transportClientHelloFrame(t)),
			Writer:       connFrameWriter{conn: serverConn},
			Repository: staticRepository{group: controldomainruntime.GroupRuntime{
				Enabled:                  true,
				ControlTransportSecurity: proxygroups.ControlTransportSecurityTLSRequired,
			}},
			ReadTimeout:  time.Second,
			Certificates: staticTLSProvider{certificate: &tls.Certificate{}},
		})
		done <- err
	}()

	writeFrame(t, clientConn, authBeginFrame(t))
	errorFrame := readFrame(t, clientConn)
	if body := errorBody(t, errorFrame); body.ErrorCode != protocol.ErrorCodeTransportTLSRequired {
		t.Fatalf("unexpected error code: got %d want %d", body.ErrorCode, protocol.ErrorCodeTransportTLSRequired)
	}
	if code := protocolErrorCode(t, <-done); code != protocol.ErrorCodeTransportTLSRequired {
		t.Fatalf("unexpected server error code: got %d want %d", code, protocol.ErrorCodeTransportTLSRequired)
	}
}

func TestNegotiateTransportPlainRejectsTLSClientHello(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	done := make(chan error, 1)
	go func() {
		_, _, err := NegotiateTransport(NegotiateOptions{
			Conn:         serverConn,
			InitialFrame: ptrFrame(transportClientHelloFrame(t)),
			Writer:       connFrameWriter{conn: serverConn},
			Repository: staticRepository{group: controldomainruntime.GroupRuntime{
				Enabled: true,
			}},
			ReadTimeout: time.Second,
		})
		done <- err
	}()

	if _, err := clientConn.Write([]byte{0x16, 0x03, 0x03, 0x00, 0x01, 0x01}); err != nil {
		t.Fatalf("write tls client hello prefix: %v", err)
	}
	errorFrame := readFrame(t, clientConn)
	if body := errorBody(t, errorFrame); body.ErrorCode != protocol.ErrorCodeTransportTLSNotExpected {
		t.Fatalf("unexpected error code: got %d want %d", body.ErrorCode, protocol.ErrorCodeTransportTLSNotExpected)
	}
	if code := protocolErrorCode(t, <-done); code != protocol.ErrorCodeTransportTLSNotExpected {
		t.Fatalf("unexpected server error code: got %d want %d", code, protocol.ErrorCodeTransportTLSNotExpected)
	}
}

func TestNegotiateTransportPlainReturnsBufferedConn(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	done := make(chan struct {
		conn     net.Conn
		clientID [16]byte
		err      error
	}, 1)
	go func() {
		conn, clientID, err := NegotiateTransport(NegotiateOptions{
			Conn:         serverConn,
			InitialFrame: ptrFrame(transportClientHelloFrame(t)),
			Writer:       connFrameWriter{conn: serverConn},
			Repository: staticRepository{group: controldomainruntime.GroupRuntime{
				Enabled: true,
			}},
			ReadTimeout: time.Second,
		})
		done <- struct {
			conn     net.Conn
			clientID [16]byte
			err      error
		}{conn: conn, clientID: clientID, err: err}
	}()

	writeFrame(t, clientConn, authBeginFrame(t))
	result := <-done
	if result.err != nil {
		t.Fatalf("negotiate transport: %v", result.err)
	}
	if result.clientID != [16]byte{1, 2, 3, 4} {
		t.Fatalf("unexpected client id: %v", result.clientID)
	}
	frameBytes, err := transport.ReadFrame(result.conn, time.Second)
	if err != nil {
		t.Fatalf("read buffered frame: %v", err)
	}
	frame, err := protocol.ParseFrame(frameBytes)
	if err != nil {
		t.Fatalf("parse buffered frame: %v", err)
	}
	if frame.Type != protocol.TypeAuthBegin {
		t.Fatalf("expected auth.begin, got %s", frame.Type.String())
	}
}

func protocolErrorCode(t *testing.T, err error) uint16 {
	t.Helper()

	var protocolErr *protocol.ProtocolError
	if !errors.As(err, &protocolErr) {
		t.Fatalf("expected protocol error, got %T %[1]v", err)
	}
	return protocolErr.Code
}

func transportClientHelloFrame(t *testing.T) protocol.Frame {
	t.Helper()

	body, err := protocol.MarshalTransportClientHello(protocol.TransportClientHello{
		ClientID: [16]byte{1, 2, 3, 4},
	})
	if err != nil {
		t.Fatalf("marshal transport.client_hello: %v", err)
	}
	return protocol.Frame{
		Type:      protocol.TypeTransportClientHello,
		RequestID: 1,
		Body:      body,
	}
}

func authBeginFrame(t *testing.T) protocol.Frame {
	t.Helper()

	body, err := protocol.MarshalAuthBegin(protocol.AuthBegin{
		ClientID: [16]byte{1, 2, 3, 4},
	})
	if err != nil {
		t.Fatalf("marshal auth.begin: %v", err)
	}
	return protocol.Frame{
		Type:      protocol.TypeAuthBegin,
		RequestID: 2,
		Body:      body,
	}
}

func ptrFrame(frame protocol.Frame) *protocol.Frame {
	return &frame
}

func writeFrame(t *testing.T, conn net.Conn, frame protocol.Frame) {
	t.Helper()

	frameBytes, err := frame.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	if err := transport.WriteFrame(conn, frameBytes, time.Second); err != nil {
		t.Fatalf("write frame: %v", err)
	}
}

func readFrame(t *testing.T, conn net.Conn) protocol.Frame {
	t.Helper()

	frameBytes, err := transport.ReadFrame(conn, time.Second)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	frame, err := protocol.ParseFrame(frameBytes)
	if err != nil {
		t.Fatalf("parse frame: %v", err)
	}
	return frame
}

func errorBody(t *testing.T, frame protocol.Frame) protocol.ErrorBody {
	t.Helper()

	if frame.Type != protocol.TypeError {
		t.Fatalf("expected error frame, got %s", frame.Type.String())
	}
	body, err := protocol.UnmarshalErrorBody(frame.Body)
	if err != nil {
		t.Fatalf("unmarshal error body: %v", err)
	}
	return body
}

func writtenErrorCode(t *testing.T, writer *recordingFrameWriter) uint16 {
	t.Helper()

	if len(writer.frames) != 1 {
		t.Fatalf("expected one written frame, got %d", len(writer.frames))
	}
	return errorBody(t, writer.frames[0]).ErrorCode
}

type noopConn struct{}

func (noopConn) Read([]byte) (int, error)         { return 0, nil }
func (noopConn) Write([]byte) (int, error)        { return 0, nil }
func (noopConn) Close() error                     { return nil }
func (noopConn) LocalAddr() net.Addr              { return noopAddr("local") }
func (noopConn) RemoteAddr() net.Addr             { return noopAddr("remote") }
func (noopConn) SetDeadline(time.Time) error      { return nil }
func (noopConn) SetReadDeadline(time.Time) error  { return nil }
func (noopConn) SetWriteDeadline(time.Time) error { return nil }

type noopAddr string

func (a noopAddr) Network() string { return string(a) }
func (a noopAddr) String() string  { return string(a) }
