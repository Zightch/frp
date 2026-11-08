package wiring

import (
	"fmt"

	controlruntimestate "github.com/zightch/frp/frps/internal/control/runtime/state"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/tap"
)

// ConnectionRuntimeState reads the current proxied sessions and connections
// without touching stored configuration. The diagnostics sampler calls this
// once per second.
func (s *Server) ConnectionRuntimeState() observe.RuntimeConnectionObservedState {
	if s == nil || s.supervisor == nil {
		return observe.RuntimeConnectionObservedState{}
	}

	snapshot := s.supervisor.Snapshot(nil)
	state := observe.RuntimeConnectionObservedState{
		CapturedAtMs: uint64(s.clock.Now().UTC().UnixMilli()),
		GroupSlots:   make(map[int64]uint64, len(snapshot.groupSlots)),
	}
	for groupID, sessionID := range snapshot.groupSlots {
		state.GroupSlots[groupID] = sessionID
	}

	for _, session := range snapshot.sessions {
		remoteAddr := ""
		if session.Conn != nil && session.Conn.RemoteAddr() != nil {
			remoteAddr = session.Conn.RemoteAddr().String()
		}
		state.Sessions = append(state.Sessions, observe.RuntimeSessionObservedState{
			GroupID:       session.GroupID,
			GroupName:     session.Config.Group.Name,
			SessionID:     session.SessionID,
			ConnectedAtMs: session.ConnectedAtMs,
			RemoteAddr:    remoteAddr,
			EffectiveIP:   session.Config.Group.EffectiveIP,
			TunnelCount:   len(session.Runtime.ActiveTunnelIDs),
		})

		for _, connection := range session.Runtime.Connections {
			state.Connections = append(state.Connections, observe.ConnectionObservedState{
				GroupID:        session.GroupID,
				SessionID:      session.SessionID,
				ConnectionID:   connection.ConnectionID,
				Kind:           connection.Kind,
				Protocol:       connection.Protocol,
				TunnelID:       connection.TunnelID,
				RemotePort:     connection.RemotePort,
				ClientAddr:     connection.ClientAddr,
				LocalAddr:      connection.LocalAddr,
				OpenedAtMs:     connection.OpenedAtMs,
				LastActiveAtMs: connection.LastActiveAtMs,
				IdleTimeoutMs:  connection.IdleTimeoutMs,
				BytesToBackend: connection.BytesToBackend,
				BytesToClient:  connection.BytesToClient,
			})
		}
	}

	return state
}

// CloseConnection closes one proxied connection. For UDP sessions the client
// side is told to drop the local socket before the session state is removed.
func (s *Server) CloseConnection(groupID int64, kind string, connectionID uint32) error {
	active, ok := s.activeSession(groupID)
	if !ok || active.session == nil {
		return fmt.Errorf("group %d has no active session", groupID)
	}

	switch kind {
	case controlruntimestate.ConnectionKindTCP:
		if active.session.ClosePublicStream(connectionID) {
			return nil
		}
		return fmt.Errorf("tcp connection %d not found", connectionID)
	case controlruntimestate.ConnectionKindUDP:
		if err := s.sendUDPClose(active.conn, active.session, connectionID, protocol.CloseReasonAdminTerminated, "connection closed by management"); err != nil {
			return err
		}
		if !active.session.ClosePublicUDPSession(connectionID) {
			return fmt.Errorf("udp connection %d not found", connectionID)
		}
		return nil
	default:
		return fmt.Errorf("unsupported connection kind %q", kind)
	}
}

// AttachCapture attaches one capture sink to a live connection.
func (s *Server) AttachCapture(groupID int64, kind string, connectionID uint32, sink tap.Sink) error {
	if sink == nil {
		return fmt.Errorf("capture sink is nil")
	}
	holder, err := s.connectionTapHolder(groupID, kind, connectionID)
	if err != nil {
		return err
	}
	holder.Attach(sink)
	return nil
}

// DetachCapture removes one capture sink from a live connection.
func (s *Server) DetachCapture(groupID int64, kind string, connectionID uint32, sink tap.Sink) error {
	holder, err := s.connectionTapHolder(groupID, kind, connectionID)
	if err != nil {
		return err
	}
	holder.Detach(sink)
	return nil
}

func (s *Server) connectionTapHolder(groupID int64, kind string, connectionID uint32) (*tap.Holder, error) {
	active, ok := s.activeSession(groupID)
	if !ok || active.session == nil {
		return nil, fmt.Errorf("group %d has no active session", groupID)
	}

	switch kind {
	case controlruntimestate.ConnectionKindTCP:
		stream := active.session.PublicStream(connectionID)
		if stream == nil {
			return nil, fmt.Errorf("tcp connection %d not found", connectionID)
		}
		return &stream.Captures, nil
	case controlruntimestate.ConnectionKindUDP:
		udpSession := active.session.PublicUDPSession(connectionID)
		if udpSession == nil {
			return nil, fmt.Errorf("udp connection %d not found", connectionID)
		}
		return &udpSession.Captures, nil
	default:
		return nil, fmt.Errorf("unsupported connection kind %q", kind)
	}
}
