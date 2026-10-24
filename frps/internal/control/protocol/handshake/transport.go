package handshake

import (
	"fmt"
	"net"

	controlprotocolerrors "github.com/zightch/frp/frps/internal/control/protocol/errors"
	"github.com/zightch/frp/frps/pkg/protocol"
)

type FrameReader interface {
	ReadFrame(conn net.Conn) (protocol.Frame, error)
}

type FrameReaderFunc func(conn net.Conn) (protocol.Frame, error)

func (fn FrameReaderFunc) ReadFrame(conn net.Conn) (protocol.Frame, error) {
	return fn(conn)
}

type NegotiateOptions struct {
	Conn         net.Conn
	InitialFrame *protocol.Frame
	Reader       FrameReader
	Writer       controlprotocolerrors.FrameWriter
}

// NegotiateTransport reads the client hello. TLS, when enabled, already happened before this point.
func NegotiateTransport(options NegotiateOptions) (net.Conn, [16]byte, error) {
	if options.Conn == nil {
		return nil, [16]byte{}, fmt.Errorf("control connection is nil")
	}
	if options.InitialFrame == nil && options.Reader == nil {
		return nil, [16]byte{}, fmt.Errorf("transport frame reader is nil")
	}
	if options.Writer == nil {
		return nil, [16]byte{}, fmt.Errorf("transport frame writer is nil")
	}

	frame := protocol.Frame{}
	var err error
	if options.InitialFrame != nil {
		frame = *options.InitialFrame
	} else {
		frame, err = options.Reader.ReadFrame(options.Conn)
		if err != nil {
			return nil, [16]byte{}, controlprotocolerrors.ReplyProtocolError(options.Writer, frame, err)
		}
	}
	if frame.Type != protocol.TypeTransportClientHello {
		return nil, [16]byte{}, controlprotocolerrors.ReplyError(
			options.Writer,
			frame.RequestID,
			frame.StreamID,
			protocol.ErrorCodeProtocolBadBody,
			"expected transport.client_hello, got %s",
			frame.Type.String(),
		)
	}
	if frame.RequestID == 0 {
		return nil, [16]byte{}, controlprotocolerrors.ReplyError(options.Writer, 0, frame.StreamID, protocol.ErrorCodeProtocolBadBody, "transport.client_hello requestId must be non-zero")
	}
	if frame.StreamID != 0 {
		return nil, [16]byte{}, controlprotocolerrors.ReplyError(options.Writer, frame.RequestID, frame.StreamID, protocol.ErrorCodeProtocolBadBody, "transport.client_hello streamId must be zero")
	}

	hello, err := protocol.UnmarshalTransportClientHello(frame.Body)
	if err != nil {
		return nil, [16]byte{}, controlprotocolerrors.ReplyProtocolError(options.Writer, frame, err)
	}

	return options.Conn, hello.ClientID, nil
}
