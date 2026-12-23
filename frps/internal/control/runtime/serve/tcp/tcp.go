package tcp

import (
	"net"
	"strconv"
	"time"

	controlruntimestate "github.com/zightch/frp/frps/internal/control/runtime/state"
	"github.com/zightch/frp/frps/pkg/protocol"
)

type Stream = controlruntimestate.Stream

type Session interface {
	NextTunnelStreamID() uint32
	NextRequestID() uint32
	AddPublicStream(streamID uint32, stream *Stream, configVersion uint64) bool
	ClosePublicStream(streamID uint32) bool
}

type StreamOpenOperation struct {
	Blocked   bool
	StreamID  uint32
	Stream    *Stream
	OpenFrame protocol.Frame
}

func PreparePublicStreamOpen(session Session, configVersion uint64, tunnel protocol.TunnelEntry, remotePort uint16, publicConn net.Conn, now time.Time) (StreamOpenOperation, error) {
	streamID := session.NextTunnelStreamID()
	requestID := session.NextRequestID()
	stream := newPublicStream(configVersion, tunnel, remotePort, publicConn, now)
	if !session.AddPublicStream(streamID, stream, configVersion) {
		return StreamOpenOperation{Blocked: true}, nil
	}

	body, err := protocol.MarshalStreamOpen(protocol.StreamOpen{
		TunnelID:   tunnel.TunnelID,
		RemotePort: remotePort,
		ClientAddr: stream.ClientAddr,
		OpenedAtMs: stream.OpenedAtMs,
	})
	if err != nil {
		session.ClosePublicStream(streamID)
		return StreamOpenOperation{}, err
	}

	return StreamOpenOperation{
		StreamID: streamID,
		Stream:   stream,
		OpenFrame: protocol.Frame{
			Type:      protocol.TypeStreamOpen,
			RequestID: requestID,
			StreamID:  streamID,
			Body:      body,
		},
	}, nil
}

func newPublicStream(configVersion uint64, tunnel protocol.TunnelEntry, remotePort uint16, publicConn net.Conn, now time.Time) *Stream {
	stream := &Stream{
		ConfigVersion: configVersion,
		Conn:          publicConn,
		Tunnel:        tunnel,
		RemotePort:    remotePort,
		ClientAddr:    SockAddrFromNetAddr(publicConn.RemoteAddr()),
		OpenedAtMs:    uint64(now.UTC().UnixMilli()),
	}
	stream.Touch(now)
	return stream
}

func SockAddrFromNetAddr(addr net.Addr) protocol.SockAddr {
	if addr == nil {
		return protocol.SockAddr{}
	}
	switch typed := addr.(type) {
	case *net.TCPAddr:
		return protocol.SockAddr{IP: append(net.IP(nil), typed.IP...), Port: uint16(typed.Port)}
	case *net.UDPAddr:
		return protocol.SockAddr{IP: append(net.IP(nil), typed.IP...), Port: uint16(typed.Port)}
	default:
		host, portText, err := net.SplitHostPort(addr.String())
		if err != nil {
			return protocol.SockAddr{}
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			return protocol.SockAddr{}
		}
		return protocol.SockAddr{IP: net.ParseIP(host), Port: uint16(port)}
	}
}
