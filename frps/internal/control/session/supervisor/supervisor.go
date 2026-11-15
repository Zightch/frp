package supervisor

import (
	"context"
	"net"
	"sync"

	controlruntime "github.com/zightch/frp/frps/internal/control/runtime"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
)

// Runtime is the supervisor-facing handle for a live concrete runtime.
type Runtime interface {
	RuntimeGroupID() int64
	RuntimeConn() net.Conn
	RuntimeSession() controlruntime.SessionStateProjectionTarget
	RuntimeSnapshot() controlruntime.SessionSnapshot
}

type runtimeStateObserver interface {
	SyncControlState(state controlsession.SessionState)
}

// Snapshot is the supervisor's externally observable registry state.
type Snapshot struct {
	GroupSlots map[int64]uint64
	Sessions   []controlruntime.SessionSnapshot
}

// ActiveRuntime is the concrete runtime currently attached to a group.
type ActiveRuntime struct {
	Conn    net.Conn
	Session controlruntime.SessionStateProjectionTarget
	Runtime Runtime
}

type groupSlot struct {
	sessionID      uint64
	clientID       [16]byte
	remoteEndpoint string
}

// GroupSlotClaim describes the authenticated result of claiming a group slot.
type GroupSlotClaim struct {
	Accepted         bool
	OccupiedEndpoint string
}

// Supervisor owns session agents, runtime handles, group slots, and cancellation.
type Supervisor struct {
	executor controlsession.Executor

	mu               sync.RWMutex
	byGroup          map[int64]*controlsession.Agent
	bySession        map[uint64]*controlsession.Agent
	runtimeByGroup   map[int64]Runtime
	runtimeBySession map[uint64]Runtime
	groupSlots       map[int64]groupSlot
	cancelByID       map[uint64]context.CancelFunc
}

func New(executor controlsession.Executor) *Supervisor {
	return &Supervisor{
		executor:         executor,
		byGroup:          make(map[int64]*controlsession.Agent),
		bySession:        make(map[uint64]*controlsession.Agent),
		runtimeByGroup:   make(map[int64]Runtime),
		runtimeBySession: make(map[uint64]Runtime),
		groupSlots:       make(map[int64]groupSlot),
		cancelByID:       make(map[uint64]context.CancelFunc),
	}
}

func (s *Supervisor) AttachSession(parent context.Context, initial controlsession.SessionState, runtime Runtime) *controlsession.Agent {
	if s == nil {
		return nil
	}
	if parent == nil {
		parent = context.Background()
	}

	var agent *controlsession.Agent
	observer := func(state controlsession.SessionState) {
		if runtimeObserver, ok := runtime.(runtimeStateObserver); ok {
			runtimeObserver.SyncControlState(state)
		}
	}

	agent = controlsession.NewAgentWithObserver(initial, s.executor, observer)
	ctx, cancel := context.WithCancel(parent)

	s.mu.Lock()
	slot, slotReserved := s.groupSlots[initial.GroupID]
	switch {
	case !slotReserved:
		slot = groupSlot{sessionID: initial.SessionID, remoteEndpoint: runtimeRemoteEndpoint(runtime)}
		s.groupSlots[initial.GroupID] = slot
	case slot.sessionID != initial.SessionID:
		s.mu.Unlock()
		cancel()
		return nil
	}
	if slot.remoteEndpoint == "" {
		if remoteEndpoint := runtimeRemoteEndpoint(runtime); remoteEndpoint != "" {
			slot.remoteEndpoint = remoteEndpoint
			s.groupSlots[initial.GroupID] = slot
		}
	}
	replacedAgent := s.byGroup[initial.GroupID]
	if replacedAgent != nil && !slotReserved {
		if s.groupSlots[initial.GroupID].sessionID == initial.SessionID {
			delete(s.groupSlots, initial.GroupID)
		}
		s.mu.Unlock()
		cancel()
		return nil
	}
	if existing := s.bySession[initial.SessionID]; existing != nil {
		if !slotReserved && s.groupSlots[initial.GroupID].sessionID == initial.SessionID {
			delete(s.groupSlots, initial.GroupID)
		}
		s.mu.Unlock()
		cancel()
		return nil
	}
	s.byGroup[initial.GroupID] = agent
	s.bySession[initial.SessionID] = agent
	if runtime != nil {
		s.runtimeByGroup[initial.GroupID] = runtime
		s.runtimeBySession[initial.SessionID] = runtime
	}
	s.cancelByID[initial.SessionID] = cancel
	s.mu.Unlock()
	if replacedAgent != nil {
		_ = replacedAgent.Enqueue(controlsession.SessionTakeoverRequested{ReplacementSessionID: initial.SessionID})
	}

	observer(initial)

	go func() {
		agent.Run(ctx)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.byGroup[initial.GroupID] == agent {
			delete(s.byGroup, initial.GroupID)
			delete(s.runtimeByGroup, initial.GroupID)
			if s.groupSlots[initial.GroupID].sessionID == initial.SessionID {
				delete(s.groupSlots, initial.GroupID)
			}
		}
		if s.bySession[initial.SessionID] == agent {
			delete(s.bySession, initial.SessionID)
			delete(s.runtimeBySession, initial.SessionID)
		}
		delete(s.cancelByID, initial.SessionID)
	}()
	return agent
}

func (s *Supervisor) DispatchBySessionID(sessionID uint64, event controlsession.Event) bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	agent := s.bySession[sessionID]
	s.mu.RUnlock()
	if agent == nil {
		return false
	}
	return agent.Enqueue(event)
}

func (s *Supervisor) NotifyNetworkChange() {
	if s == nil {
		return
	}

	s.mu.RLock()
	agents := make([]*controlsession.Agent, 0, len(s.bySession))
	for _, agent := range s.bySession {
		agents = append(agents, agent)
	}
	s.mu.RUnlock()

	for _, agent := range agents {
		_ = agent.Enqueue(controlsession.NetworkSnapshotChanged{})
	}
}

func (s *Supervisor) SessionState(sessionID uint64) (controlsession.SessionState, bool) {
	if s == nil {
		return controlsession.SessionState{}, false
	}
	s.mu.RLock()
	runtime := s.runtimeBySession[sessionID]
	agent := s.bySession[sessionID]
	s.mu.RUnlock()
	if runtime != nil {
		return runtime.RuntimeSnapshot().State, true
	}
	if agent != nil {
		return agent.State(), true
	}
	return controlsession.SessionState{}, false
}

func (s *Supervisor) Runtime(sessionID uint64) Runtime {
	if s == nil || sessionID == 0 {
		return nil
	}
	s.mu.RLock()
	runtime := s.runtimeBySession[sessionID]
	s.mu.RUnlock()
	return runtime
}

func (s *Supervisor) DetachRuntime(sessionID uint64) {
	if s == nil || sessionID == 0 {
		return
	}

	s.mu.Lock()
	runtime := s.runtimeBySession[sessionID]
	if runtime != nil {
		delete(s.runtimeBySession, sessionID)
		groupID := runtime.RuntimeGroupID()
		if active := s.runtimeByGroup[groupID]; active != nil {
			session := active.RuntimeSession()
			if session != nil && session.SessionID() == sessionID {
				delete(s.runtimeByGroup, groupID)
			}
		}
		if s.groupSlots[groupID].sessionID == sessionID {
			delete(s.groupSlots, groupID)
		}
	}
	s.mu.Unlock()
}

func (s *Supervisor) ActiveRuntime(groupID int64) (ActiveRuntime, bool) {
	if s == nil || groupID <= 0 {
		return ActiveRuntime{}, false
	}

	s.mu.RLock()
	runtime := s.runtimeByGroup[groupID]
	s.mu.RUnlock()
	if runtime == nil || runtime.RuntimeConn() == nil || runtime.RuntimeSession() == nil {
		return ActiveRuntime{}, false
	}
	return ActiveRuntime{
		Conn:    runtime.RuntimeConn(),
		Session: runtime.RuntimeSession(),
		Runtime: runtime,
	}, true
}

func (s *Supervisor) ActiveSession(groupID int64) (*controlruntime.ActiveSession, bool) {
	active, ok := s.ActiveRuntime(groupID)
	if !ok {
		return nil, false
	}
	state, ok := s.SessionState(active.Session.SessionID())
	if !ok {
		return nil, false
	}
	return &controlruntime.ActiveSession{
		Conn:    active.Conn,
		Session: &state,
	}, true
}

func (s *Supervisor) ActiveRuntimeGroups(exclude controlruntime.SessionStateProjectionTarget) []controlruntime.RuntimeGroupSnapshot {
	snapshot := s.Snapshot(exclude)
	if len(snapshot.Sessions) == 0 {
		return nil
	}

	result := make([]controlruntime.RuntimeGroupSnapshot, 0, len(snapshot.Sessions))
	for _, session := range snapshot.Sessions {
		group, ok := session.ActiveRuntimeGroup()
		if !ok {
			continue
		}
		result = append(result, group)
	}
	return result
}

func (s *Supervisor) ReserveGroupSlot(groupID int64, sessionID uint64) bool {
	return s.ReserveGroupSlotWithRemoteEndpoint(groupID, sessionID, "")
}

func (s *Supervisor) ReserveGroupSlotWithRemoteEndpoint(groupID int64, sessionID uint64, remoteEndpoint string) bool {
	if s == nil || groupID <= 0 || sessionID == 0 {
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.groupSlots[groupID]; ok {
		return false
	}
	s.groupSlots[groupID] = groupSlot{sessionID: sessionID, remoteEndpoint: remoteEndpoint}
	return true
}

// ClaimAuthenticatedGroupSlot atomically accepts a free slot or replaces a stale
// session authenticated with the same client identity.
// ClaimAuthenticatedGroupSlot 为一次成功认证的登录认领分组槽位。
//
// 槽位被占用就拒绝，不区分 client_id：每个分组同时只允许一条在线会话，
// 第二条登录（包括同一个 client_id 的重连）一律回 1107。旧会话退出时
// ReleaseGroupSlot 会释放槽位，重连才有位置。
func (s *Supervisor) ClaimAuthenticatedGroupSlot(groupID int64, sessionID uint64, clientID [16]byte, remoteEndpoint string) GroupSlotClaim {
	if s == nil || groupID <= 0 || sessionID == 0 {
		return GroupSlotClaim{}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if occupied, ok := s.groupSlots[groupID]; ok {
		return GroupSlotClaim{OccupiedEndpoint: occupied.remoteEndpoint}
	}
	s.groupSlots[groupID] = groupSlot{
		sessionID:      sessionID,
		clientID:       clientID,
		remoteEndpoint: remoteEndpoint,
	}
	return GroupSlotClaim{Accepted: true}
}

func (s *Supervisor) ReleaseGroupSlot(groupID int64, sessionID uint64) {
	if s == nil || groupID <= 0 || sessionID == 0 {
		return
	}

	s.mu.Lock()
	if s.groupSlots[groupID].sessionID == sessionID {
		delete(s.groupSlots, groupID)
	}
	s.mu.Unlock()
}

func (s *Supervisor) GroupSlotRemoteEndpoint(groupID int64) string {
	if s == nil || groupID <= 0 {
		return ""
	}

	s.mu.RLock()
	remoteEndpoint := s.groupSlots[groupID].remoteEndpoint
	s.mu.RUnlock()
	return remoteEndpoint
}

func (s *Supervisor) Snapshot(exclude controlruntime.SessionStateProjectionTarget) Snapshot {
	if s == nil {
		return Snapshot{}
	}

	var excludeSessionID uint64
	if exclude != nil {
		excludeSessionID = exclude.SessionID()
	}

	s.mu.RLock()
	groupSlots := make(map[int64]uint64, len(s.groupSlots))
	for groupID, slot := range s.groupSlots {
		groupSlots[groupID] = slot.sessionID
	}
	entries := make([]struct {
		runtime Runtime
	}, 0, len(s.runtimeBySession))
	for _, runtime := range s.runtimeBySession {
		if runtime == nil {
			continue
		}
		session := runtime.RuntimeSession()
		if session == nil || session.SessionID() == excludeSessionID {
			continue
		}
		entries = append(entries, struct {
			runtime Runtime
		}{
			runtime: runtime,
		})
	}
	s.mu.RUnlock()

	snapshots := make([]controlruntime.SessionSnapshot, 0, len(entries))
	for _, entry := range entries {
		snapshots = append(snapshots, entry.runtime.RuntimeSnapshot())
	}

	return Snapshot{
		GroupSlots: groupSlots,
		Sessions:   snapshots,
	}
}

func (s *Supervisor) Shutdown() {
	if s == nil {
		return
	}

	s.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.cancelByID))
	agents := make([]*controlsession.Agent, 0, len(s.bySession))
	for _, cancel := range s.cancelByID {
		cancels = append(cancels, cancel)
	}
	for _, agent := range s.bySession {
		agents = append(agents, agent)
	}
	s.mu.Unlock()

	for _, agent := range agents {
		agent.Stop()
	}
	for _, cancel := range cancels {
		cancel()
	}
}

func runtimeRemoteEndpoint(runtime Runtime) string {
	if runtime == nil || runtime.RuntimeConn() == nil {
		return ""
	}
	return addrRemoteEndpoint(runtime.RuntimeConn().RemoteAddr())
}

func addrRemoteEndpoint(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	return addr.String()
}
