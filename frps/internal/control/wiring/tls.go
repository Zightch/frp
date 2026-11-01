package wiring

import (
	"fmt"
	"net"

	controlhandshake "github.com/zightch/frp/frps/internal/control/protocol/handshake"
	"github.com/zightch/frp/frps/internal/tlscerts"
	"github.com/zightch/frp/frps/pkg/protocol"
)

// acceptControlTLS runs the control listener TLS handshake. The global frpc_tls binding is the
// single switch: present means every frpc connection on the control port must use TLS, absent
// means the port stays plaintext for every frpc connection.
func (s *Server) acceptControlTLS(conn net.Conn) (net.Conn, error) {
	if s == nil || s.controlTLS == nil {
		return conn, nil
	}
	if _, ok := s.controlTLS.CurrentCertificates(); !ok {
		return conn, nil
	}
	return controlhandshake.UpgradeControlConnToTLS(
		conn,
		s.clock,
		s.timeouts().ControlRead,
		s.controlTLS,
	)
}

func (s *Server) negotiateTransport(conn net.Conn, initialFrame protocol.Frame) (net.Conn, [16]byte, error) {
	return controlhandshake.NegotiateTransport(controlhandshake.NegotiateOptions{
		Conn:         conn,
		InitialFrame: &initialFrame,
		Reader:       controlhandshake.FrameReaderFunc(s.readFrame),
		Writer:       s.frameWriter(conn, nil),
	})
}

func (s *Server) ConfigureControlTLS(entries []tlscerts.Entry) error {
	if s == nil {
		return fmt.Errorf("control server is unavailable")
	}
	if len(entries) == 0 {
		return fmt.Errorf("control tls certificate set is empty")
	}

	s.ensureControlTLSStore().Set(entries)
	return nil
}

func (s *Server) ClearControlTLS() error {
	if s == nil {
		return fmt.Errorf("control server is unavailable")
	}
	if s.controlTLS != nil {
		s.controlTLS.Clear()
	}
	return nil
}

func (s *Server) ensureControlTLSStore() *controlhandshake.ControlTLSStore {
	if s.controlTLS == nil {
		s.controlTLS = controlhandshake.NewControlTLSStore()
	}
	return s.controlTLS
}
