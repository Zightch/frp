package session

import "github.com/zightch/frp/frps/pkg/protocol"

type SessionPhase uint8

const (
	SessionPhaseUnknown SessionPhase = iota
	SessionPhaseHandshaking
	SessionPhaseSyncingConfig
	SessionPhaseOnline
	SessionPhaseDraining
	SessionPhaseClosed
)

type RuntimePhase uint8

const (
	RuntimePhaseUnknown RuntimePhase = iota
	RuntimePhaseEmpty
	RuntimePhaseBinding
	RuntimePhaseActive
	RuntimePhaseBlocked
	RuntimePhaseRecovering
)

type BlockReason uint8

const (
	BlockReasonNone BlockReason = iota
	BlockReasonEffectiveIPInvalid
	BlockReasonEffectiveIPNotLocal
	BlockReasonPortConflict
	BlockReasonListenerStartFailed
	BlockReasonSessionReplaced
	BlockReasonShutdown
)

type BindingPhase uint8

const (
	BindingPhaseUnknown BindingPhase = iota
	BindingPhasePrepared
	BindingPhaseStarting
	BindingPhaseActive
	BindingPhaseClosing
	BindingPhaseClosed
	BindingPhaseFailed
)

type ControlConnState struct {
	Attached bool
	Closing  bool
	ConnID   string
}

type DesiredTunnelRuntime struct {
	TunnelID              uint32
	TunnelName            string
	Protocol              string
	Enabled               bool
	RemoteStart           uint16
	RemoteEnd             uint16
	LocalHost             protocol.Host
	LocalStart            uint16
	LocalEnd              uint16
	RatePolicyID          uint32
	RatePolicyMode        uint8
	RatePolicyDownlinkBPS uint64
	RatePolicyUplinkBPS   uint64
}

type DesiredRuntimeSnapshot struct {
	Version       uint64
	GeneratedAtMs uint64
	EffectiveIP   string
	Tunnels       []DesiredTunnelRuntime
}

type PendingConfigPush struct {
	RequestID uint32
	Snapshot  DesiredRuntimeSnapshot
}

type AppliedRuntimeSnapshot struct {
	Snapshot DesiredRuntimeSnapshot
}

type BindingKey struct {
	Protocol    string
	EffectiveIP string
	Port        uint16
}

type BindingState struct {
	Key       BindingKey
	Epoch     uint64
	Phase     BindingPhase
	LastError string
}

type SessionState struct {
	GroupID   int64
	SessionID uint64

	Phase        SessionPhase
	RuntimePhase RuntimePhase
	BlockReason  BlockReason

	Desired *DesiredRuntimeSnapshot
	Pending *PendingConfigPush
	Applied *AppliedRuntimeSnapshot

	Conn          ControlConnState
	Epoch         uint64
	NextRequestID uint32

	Bindings map[BindingKey]BindingState
}

func NewState(groupID int64, sessionID uint64) SessionState {
	return SessionState{
		GroupID:       groupID,
		SessionID:     sessionID,
		Phase:         SessionPhaseHandshaking,
		RuntimePhase:  RuntimePhaseEmpty,
		BlockReason:   BlockReasonNone,
		NextRequestID: 1,
		Bindings:      make(map[BindingKey]BindingState),
	}
}

func cloneState(state SessionState) SessionState {
	next := state

	if state.Desired != nil {
		desired := *state.Desired
		desired.Tunnels = append([]DesiredTunnelRuntime(nil), state.Desired.Tunnels...)
		next.Desired = &desired
	}
	if state.Pending != nil {
		pending := *state.Pending
		pending.Snapshot.Tunnels = append([]DesiredTunnelRuntime(nil), state.Pending.Snapshot.Tunnels...)
		next.Pending = &pending
	}
	if state.Applied != nil {
		applied := *state.Applied
		applied.Snapshot.Tunnels = append([]DesiredTunnelRuntime(nil), state.Applied.Snapshot.Tunnels...)
		next.Applied = &applied
	}

	next.Bindings = make(map[BindingKey]BindingState, len(state.Bindings))
	for key, value := range state.Bindings {
		next.Bindings[key] = value
	}

	return next
}

func Clone(state SessionState) SessionState {
	return cloneState(state)
}

func Advance(state SessionState, event Event) SessionState {
	current := cloneState(state)
	queue := []Event{event}

	for len(queue) > 0 {
		nextEvent := queue[0]
		queue = queue[1:]

		next, actions := Reduce(current, nextEvent)
		current = next
		for _, action := range actions {
			request, ok := action.(ActionRequestReconcile)
			if !ok {
				continue
			}
			queue = append(queue, ReconcileRequested{Reason: request.Reason})
		}
	}

	return current
}

func nextRequestID(state *SessionState) uint32 {
	requestID := state.NextRequestID
	state.NextRequestID++
	if state.NextRequestID == 0 {
		state.NextRequestID = 1
	}
	return requestID
}

func bindingKeys(bindings map[BindingKey]BindingState) []BindingKey {
	keys := make([]BindingKey, 0, len(bindings))
	for key := range bindings {
		keys = append(keys, key)
	}
	return keys
}

func desiredHasEnabledTunnels(snapshot DesiredRuntimeSnapshot) bool {
	for _, tunnel := range snapshot.Tunnels {
		if tunnel.Enabled {
			return true
		}
	}
	return false
}

func snapshotsEqual(left, right DesiredRuntimeSnapshot) bool {
	if left.Version != right.Version ||
		left.GeneratedAtMs != right.GeneratedAtMs ||
		left.EffectiveIP != right.EffectiveIP ||
		len(left.Tunnels) != len(right.Tunnels) {
		return false
	}
	for index := range left.Tunnels {
		if !desiredTunnelsEqual(left.Tunnels[index], right.Tunnels[index]) {
			return false
		}
	}
	return true
}

// desiredTunnelsEqual 比较两条目标隧道。
//
// protocol.Host 内含 net.IP 切片，结构体不能直接用 == 比较；这里逐字段比较，
// 主机按类型与地址语义比较。
func desiredTunnelsEqual(left, right DesiredTunnelRuntime) bool {
	return left.TunnelID == right.TunnelID &&
		left.TunnelName == right.TunnelName &&
		left.Protocol == right.Protocol &&
		left.Enabled == right.Enabled &&
		left.RemoteStart == right.RemoteStart &&
		left.RemoteEnd == right.RemoteEnd &&
		sameHost(left.LocalHost, right.LocalHost) &&
		left.LocalStart == right.LocalStart &&
		left.LocalEnd == right.LocalEnd &&
		left.RatePolicyID == right.RatePolicyID &&
		left.RatePolicyMode == right.RatePolicyMode &&
		left.RatePolicyDownlinkBPS == right.RatePolicyDownlinkBPS &&
		left.RatePolicyUplinkBPS == right.RatePolicyUplinkBPS
}

func sameHost(left, right protocol.Host) bool {
	if left.Type != right.Type || left.Name != right.Name {
		return false
	}
	switch left.Type {
	case protocol.HostTypeIPv4, protocol.HostTypeIPv6:
		return left.IP.Equal(right.IP)
	default:
		return true
	}
}

func allBindingsActive(bindings map[BindingKey]BindingState) bool {
	if len(bindings) == 0 {
		return false
	}
	for _, binding := range bindings {
		if binding.Phase != BindingPhaseActive {
			return false
		}
	}
	return true
}
