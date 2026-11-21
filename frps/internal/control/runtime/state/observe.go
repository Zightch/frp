package state

import (
	"net"
	"sort"
	"strconv"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/transport"
)

type ObservedConfigState struct {
	State        controlsession.SessionState
	Group        GroupRuntime
	PendingGroup GroupRuntime
	RecoveryMode observe.RecoveryMode
}

type RuntimePendingConfig struct {
	RequestID   uint32
	Snapshot    ConfigSnapshot
	EffectiveIP string
}

type RuntimeObservedConfig struct {
	EffectiveIP            string
	Snapshot               ConfigSnapshot
	LastAckedConfigVersion uint64
	Pending                *RuntimePendingConfig
}

type ObservedListener struct {
	TunnelID uint32
	Protocol string
	BindIP   string
	Port     uint16
}

const (
	ConnectionKindTCP = "tcp_stream"
	ConnectionKindUDP = "udp_session"
)

type ObservedConnection struct {
	ConnectionID   uint32
	Kind           string
	Protocol       string
	TunnelID       uint32
	RemotePort     uint16
	ClientAddr     string
	LocalAddr      string
	OpenedAtMs     uint64
	LastActiveAtMs uint64
	IdleTimeoutMs  uint32
	BytesToBackend int64
	BytesToClient  int64
}

type ObservedState struct {
	Frozen                bool
	ListenersStarted      bool
	Generation            uint64
	AttachedConfigVersion uint64
	ActiveTunnelIDs       map[uint32]struct{}
	AttachedListeners     []ObservedListener
	ActiveStreamCount     uint32
	ActiveUDPSessionCount uint32
	Connections           []ObservedConnection
}

func projectSessionBindings(snapshot controlsession.DesiredRuntimeSnapshot, activeTunnelIDs map[uint32]struct{}) map[controlsession.BindingKey]controlsession.BindingState {
	bindings := make(map[controlsession.BindingKey]controlsession.BindingState)
	for _, tunnel := range snapshot.Tunnels {
		if !tunnel.Enabled {
			continue
		}

		phase := controlsession.BindingPhaseClosed
		if _, ok := activeTunnelIDs[tunnel.TunnelID]; ok {
			phase = controlsession.BindingPhaseActive
		}

		for port := tunnel.RemoteStart; port <= tunnel.RemoteEnd; port++ {
			for _, listenIP := range system.ExpandListenIPs(snapshot.EffectiveIP) {
				key := controlsession.BindingKey{
					Protocol:    tunnel.Protocol,
					EffectiveIP: listenIP,
					Port:        port,
				}
				bindings[key] = controlsession.BindingState{
					Key:   key,
					Phase: phase,
				}
			}
			if port == tunnel.RemoteEnd {
				break
			}
		}
	}
	return bindings
}

func projectedRuntimePhase(snapshot controlsession.DesiredRuntimeSnapshot, bindings map[controlsession.BindingKey]controlsession.BindingState, runtime ObservedState) controlsession.RuntimePhase {
	if !controldomainruntime.DesiredSnapshotHasEnabledTunnels(snapshot) {
		return controlsession.RuntimePhaseEmpty
	}
	if runtime.Frozen {
		return controlsession.RuntimePhaseBlocked
	}
	if len(bindings) == 0 {
		return controlsession.RuntimePhaseBinding
	}
	for _, binding := range bindings {
		if binding.Phase != controlsession.BindingPhaseActive {
			if runtime.ListenersStarted {
				return controlsession.RuntimePhaseRecovering
			}
			return controlsession.RuntimePhaseBinding
		}
	}
	return controlsession.RuntimePhaseActive
}

func ListenerAddr(addr net.Addr) (string, uint16) {
	if addr == nil {
		return "", 0
	}
	host, portText, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String(), 0
	}
	port, _ := strconv.Atoi(portText)
	return host, uint16(port)
}

func ObserveRuntimeListeners(tcp map[uint32][]net.Listener, udp map[uint32][]controlbind.UDPListener) []ObservedListener {
	listeners := make([]ObservedListener, 0, len(tcp)+len(udp))
	for tunnelID, tunnelListeners := range tcp {
		for _, listener := range tunnelListeners {
			bindIP, port := ListenerAddr(listener.Addr())
			listeners = append(listeners, ObservedListener{
				TunnelID: tunnelID,
				Protocol: "tcp",
				BindIP:   bindIP,
				Port:     port,
			})
		}
	}
	for tunnelID, tunnelListeners := range udp {
		for _, listener := range tunnelListeners {
			bindIP, port := ListenerAddr(listener.LocalAddr())
			listeners = append(listeners, ObservedListener{
				TunnelID: tunnelID,
				Protocol: "udp",
				BindIP:   bindIP,
				Port:     port,
			})
		}
	}
	return listeners
}

func observeRuntimeConnections(streams map[uint32]*Stream, udpSessions map[uint32]*UDPSession) []ObservedConnection {
	connections := make([]ObservedConnection, 0, len(streams)+len(udpSessions))
	for streamID, stream := range streams {
		if stream == nil {
			continue
		}
		connections = append(connections, stream.ObservedConnection(streamID))
	}
	for _, udpSession := range udpSessions {
		if udpSession == nil {
			continue
		}
		connections = append(connections, udpSession.ObservedConnection())
	}

	sort.Slice(connections, func(i, j int) bool {
		if connections[i].Kind == connections[j].Kind {
			if connections[i].TunnelID == connections[j].TunnelID {
				return connections[i].ConnectionID < connections[j].ConnectionID
			}
			return connections[i].TunnelID < connections[j].TunnelID
		}
		return connections[i].Kind < connections[j].Kind
	})

	return connections
}

func (s *ConcreteSessionState) ObserveState() (ObservedConfigState, ObservedState) {
	s.ControlMu.Lock()
	configState := ObservedConfigState{
		State:        controlsession.Clone(s.Control),
		Group:        s.currentGroupLocked(),
		PendingGroup: s.pendingGroupLocked(),
		RecoveryMode: s.recoveryModeLocked(),
	}
	s.ControlMu.Unlock()

	s.RuntimeMu.Lock()
	runtimeConnections := observeRuntimeConnections(s.Runtime.Streams, s.Runtime.UDP.Sessions)
	runtimeState := ObservedState{
		Frozen:                s.Runtime.Frozen,
		ListenersStarted:      s.Runtime.Listeners.Started,
		Generation:            s.Runtime.Generation,
		AttachedConfigVersion: s.Runtime.AttachedConfigVersion,
		ActiveTunnelIDs:       s.ActiveRuntimeTunnelIDsLocked(),
		AttachedListeners:     ObserveRuntimeListeners(s.Runtime.Listeners.TCP, s.Runtime.Listeners.UDP),
		ActiveStreamCount:     uint32(len(s.Runtime.Streams)),
		ActiveUDPSessionCount: uint32(len(s.Runtime.UDP.Sessions)),
		Connections:           runtimeConnections,
	}
	s.RuntimeMu.Unlock()

	return configState, runtimeState
}

func (o ObservedConfigState) RuntimeObservedConfig() RuntimeObservedConfig {
	config := RuntimeObservedConfig{
		EffectiveIP: o.Group.EffectiveIP,
		Snapshot:    o.Group.Snapshot,
	}

	if o.State.Applied != nil {
		config.LastAckedConfigVersion = o.State.Applied.Snapshot.Version
	}

	if o.State.Pending != nil {
		pending := o.PendingGroup
		if pending.ID == 0 {
			pending.Snapshot = controldomainruntime.ConfigSnapshotFromDesired(o.State.Pending.Snapshot)
			pending.EffectiveIP = o.State.Pending.Snapshot.EffectiveIP
		}
		config.Pending = &RuntimePendingConfig{
			RequestID:   o.State.Pending.RequestID,
			Snapshot:    pending.Snapshot,
			EffectiveIP: pending.EffectiveIP,
		}
	}

	return config
}

func (s *ConcreteSessionState) ProjectedSessionState(conn net.Conn) controlsession.SessionState {
	if s == nil {
		return controlsession.SessionState{}
	}

	configState, runtimeState := s.ObserveState()
	state := controlsession.Clone(configState.State)
	if state.GroupID == 0 {
		state = controlsession.NewState(configState.Group.ID, s.SessionID())
	}
	state.GroupID = configState.Group.ID
	state.SessionID = s.SessionID()
	state.Conn = controlsession.ControlConnState{
		Attached: conn != nil,
		ConnID:   transport.ConnectionID(conn),
	}
	if state.Phase == controlsession.SessionPhaseUnknown {
		state.Phase = controlsession.SessionPhaseOnline
	}

	if state.Desired == nil {
		desired := controldomainruntime.DesiredRuntimeFromSnapshot(configState.Group.EffectiveIP, configState.Group.Snapshot)
		state.Desired = &desired
	}
	desired := *state.Desired
	state.Desired = &desired
	state.Bindings = projectSessionBindings(desired, runtimeState.ActiveTunnelIDs)
	state.RuntimePhase = projectedRuntimePhase(desired, state.Bindings, runtimeState)

	return state
}
