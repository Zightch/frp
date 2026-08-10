package handshake

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"time"

	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	controlprotocolerrors "github.com/zightch/frp/frps/internal/control/protocol/errors"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/internal/proxygroups"
	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/transport"
)

type Repository interface {
	LoadGroupRuntimeByClientID(ctx context.Context, clientID [16]byte) (controldomainruntime.GroupRuntime, error)
}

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
	Repository   Repository
	ReadTimeout  time.Duration
	Clock        Clock
	Certificates TLSCertificateProvider
}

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
	if options.Repository == nil {
		return nil, [16]byte{}, fmt.Errorf("transport repository is nil")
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

	ctx, cancel := context.WithTimeout(context.Background(), options.ReadTimeout)
	group, err := options.Repository.LoadGroupRuntimeByClientID(ctx, hello.ClientID)
	cancel()
	if err != nil {
		switch {
		case errors.Is(err, controlrepo.ErrGroupNotFound):
			return nil, [16]byte{}, controlprotocolerrors.ReplyError(options.Writer, frame.RequestID, 0, protocol.ErrorCodeAuthInvalidClient, "client_id not found")
		default:
			return nil, [16]byte{}, err
		}
	}
	if !group.Enabled {
		return nil, [16]byte{}, controlprotocolerrors.ReplyError(options.Writer, frame.RequestID, 0, protocol.ErrorCodeAuthGroupDisabled, "proxy group is disabled")
	}

	conn, err := PrepareGroupTransport(PrepareGroupTransportOptions{
		Conn:         options.Conn,
		Group:        group,
		Writer:       options.Writer,
		RequestID:    frame.RequestID,
		StreamID:     frame.StreamID,
		ReadTimeout:  options.ReadTimeout,
		Clock:        options.Clock,
		Certificates: options.Certificates,
	})
	if err != nil {
		return nil, [16]byte{}, err
	}
	return conn, hello.ClientID, nil
}

type PrepareGroupTransportOptions struct {
	Conn         net.Conn
	Group        controldomainruntime.GroupRuntime
	Writer       controlprotocolerrors.FrameWriter
	RequestID    uint32
	StreamID     uint32
	ReadTimeout  time.Duration
	Clock        Clock
	Certificates TLSCertificateProvider
}

func PrepareGroupTransport(options PrepareGroupTransportOptions) (net.Conn, error) {
	if options.Conn == nil {
		return nil, fmt.Errorf("connection is nil")
	}
	if options.Writer == nil {
		return nil, fmt.Errorf("transport frame writer is nil")
	}

	security := normalizedControlTransportSecurity(options.Group)
	if security == proxygroups.ControlTransportSecurityTLSRequired {
		if err := ensureTLSAvailable(options.Certificates); err != nil {
			return nil, controlprotocolerrors.ReplyProtocolError(options.Writer, protocol.Frame{
				RequestID: options.RequestID,
				StreamID:  options.StreamID,
			}, err)
		}
	}
	buffered := newBufferedConn(options.Conn)
	header, err := peekBytes(buffered, tlsRecordHeaderLen, options.ReadTimeout)
	if err != nil {
		return nil, err
	}

	switch security {
	case proxygroups.ControlTransportSecurityPlain:
		if looksLikeTLSClientHello(header) {
			return nil, controlprotocolerrors.ReplyError(
				options.Writer,
				options.RequestID,
				options.StreamID,
				protocol.ErrorCodeTransportTLSNotExpected,
				"代理分组未启用 TLS，请移除 --tls 参数后重试",
			)
		}
		return buffered, nil
	case proxygroups.ControlTransportSecurityTLSRequired:
		if !looksLikeTLSClientHello(header) {
			frame, ok, err := peekProtocolFrame(buffered, options.ReadTimeout)
			if err != nil {
				return nil, err
			}
			requestID := options.RequestID
			streamID := options.StreamID
			if ok {
				requestID = frame.RequestID
				streamID = frame.StreamID
			}
			return nil, controlprotocolerrors.ReplyError(
				options.Writer,
				requestID,
				streamID,
				protocol.ErrorCodeTransportTLSRequired,
				"代理分组要求 TLS，请添加 --tls 参数后重试",
			)
		}
		return UpgradeControlConnToTLS(buffered, options.Clock, options.ReadTimeout, options.Certificates)
	default:
		return nil, protocol.NewError(protocol.ErrorCodeProtocolBadBody, "unsupported control transport security %q", security)
	}
}

func ensureTLSAvailable(certificates TLSCertificateProvider) error {
	if certificates == nil {
		return protocol.NewError(protocol.ErrorCodeTransportTLSUnavailable, "control listener tls certificate is unavailable")
	}
	if _, ok := certificates.CurrentCertificate(); !ok {
		return protocol.NewError(protocol.ErrorCodeTransportTLSUnavailable, "control listener tls certificate is unavailable")
	}
	return nil
}

func normalizedControlTransportSecurity(group controldomainruntime.GroupRuntime) proxygroups.ControlTransportSecurity {
	security := group.ControlTransportSecurity
	if security == "" {
		security = proxygroups.DefaultControlTransportSecurity()
	}
	return security
}

const tlsRecordHeaderLen = 5

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func newBufferedConn(conn net.Conn) *bufferedConn {
	return &bufferedConn{
		Conn:   conn,
		reader: bufio.NewReader(conn),
	}
}

func (c *bufferedConn) Read(buffer []byte) (int, error) {
	return c.reader.Read(buffer)
}

func peekBytes(conn *bufferedConn, size int, timeout time.Duration) ([]byte, error) {
	if timeout > 0 {
		if err := conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
			return nil, err
		}
		defer conn.SetReadDeadline(time.Time{})
	}
	return conn.reader.Peek(size)
}

func looksLikeTLSClientHello(header []byte) bool {
	if len(header) < tlsRecordHeaderLen {
		return false
	}
	if header[0] != 0x16 || header[1] != 0x03 {
		return false
	}
	if header[2] < 0x01 || header[2] > 0x04 {
		return false
	}
	return binary.BigEndian.Uint16(header[3:5]) > 0
}

func peekProtocolFrame(conn *bufferedConn, timeout time.Duration) (protocol.Frame, bool, error) {
	header, err := peekBytes(conn, transport.LengthPrefixSize, timeout)
	if err != nil {
		return protocol.Frame{}, false, err
	}
	length := int(binary.LittleEndian.Uint32(header))
	if length < transport.MinFrameSize || length > transport.MaxFrameSize {
		return protocol.Frame{}, false, nil
	}

	payload, err := peekBytes(conn, transport.LengthPrefixSize+length, timeout)
	if err != nil {
		return protocol.Frame{}, false, err
	}
	frame, err := protocol.ParseFrame(payload[transport.LengthPrefixSize:])
	if err != nil {
		return protocol.Frame{}, false, nil
	}
	return frame, true, nil
}
