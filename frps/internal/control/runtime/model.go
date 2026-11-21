package runtime

import (
	"net"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	controllistener "github.com/zightch/frp/frps/internal/control/runtime/listener"
	controlruntimestate "github.com/zightch/frp/frps/internal/control/runtime/state"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/observe"
)

type ObservedListener = controlruntimestate.ObservedListener
type ObservedConnection = controlruntimestate.ObservedConnection
type ObservedState = controlruntimestate.ObservedState

type SessionSnapshot struct {
	GroupID       int64
	SessionID     uint64
	ConnectedAtMs uint64
	Conn          net.Conn
	Config        controlruntimestate.ObservedConfigState
	RecoveryMode  observe.RecoveryMode
	State         controlsession.SessionState
	Runtime       ObservedState
}

// RuntimeGroupSnapshot represents a snapshot of a runtime group.
type RuntimeGroupSnapshot struct {
	Group    GroupRuntime
	Snapshot ConfigSnapshot
}

// ActiveRuntimeTunnelIDs returns the active runtime tunnel IDs for the session.
func (s SessionSnapshot) ActiveRuntimeTunnelIDs() map[uint32]struct{} {
	if s.Runtime.Frozen {
		return nil
	}
	return s.Runtime.ActiveTunnelIDs
}

// ActiveRuntimeGroup returns the active runtime group snapshot if there are active tunnel IDs.
func (s SessionSnapshot) ActiveRuntimeGroup() (RuntimeGroupSnapshot, bool) {
	activeTunnelIDs := s.ActiveRuntimeTunnelIDs()
	if len(activeTunnelIDs) == 0 {
		return RuntimeGroupSnapshot{}, false
	}

	group := s.Config.Group
	config := s.Config.RuntimeObservedConfig()
	snapshot := config.Snapshot
	snapshot.Tunnels = controldomainruntime.FilterTunnelsByID(snapshot.Tunnels, activeTunnelIDs)
	if len(snapshot.Tunnels) == 0 {
		return RuntimeGroupSnapshot{}, false
	}

	group.EffectiveIP = config.EffectiveIP
	group.Snapshot = snapshot
	return RuntimeGroupSnapshot{
		Group:    group,
		Snapshot: snapshot,
	}, true
}

// CloseStartedTunnelListeners closes the given TCP and UDP listeners.
func CloseStartedTunnelListeners(tcpListeners []net.Listener, udpListeners []controlbind.UDPListener) {
	controllistener.CloseStartedTunnelListeners(tcpListeners, udpListeners)
}
