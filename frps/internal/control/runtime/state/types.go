package state

import (
	"net"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	controlconfigsync "github.com/zightch/frp/frps/internal/control/protocol/configsync"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/tap"
	"github.com/zightch/frp/frps/pkg/transport"
)

const InitialServerRequestID = uint32(1 << 31)

type GroupRuntime = controldomainruntime.GroupRuntime
type ConfigSnapshot = controldomainruntime.ConfigSnapshot

var (
	ErrUnexpectedConfigAck   = controlconfigsync.ErrUnexpectedAck
	ErrConfigVersionMismatch = controlconfigsync.ErrVersionMismatch
)

type ConfigApplyResult struct {
	Group        GroupRuntime
	Snapshot     ConfigSnapshot
	RecoveryMode observe.RecoveryMode
}

type ListenerState struct {
	TCP     map[uint32][]net.Listener
	UDP     map[uint32][]controlbind.UDPListener
	Started bool
}

type UDPState struct {
	Sessions       map[uint32]*UDPSession
	Keys           map[string]uint32
	CleanupStarted bool
}

type RuntimeState struct {
	Done       chan struct{}
	Frozen     bool
	Generation uint64
	// AttachedConfigVersion 记录监听器挂载时使用的配置版本；
	// 与 Generation 同生命周期，空闲重置或冻结时清零。
	AttachedConfigVersion uint64
	Listeners             ListenerState
	Streams               map[uint32]*Stream
	UDP                   UDPState
}

// groupMeta 保存会话所属分组的身份与元数据。
//
// 配置快照（Version / GeneratedAtMs / Tunnels）不属于身份，统一由 Control
// 持有；需要完整 GroupRuntime 时通过 currentGroupLocked / pendingGroupLocked
// / desiredGroupLocked 按需派生，避免镜像字段与 Control 各自保存一份快照。
type groupMeta struct {
	ID               int64
	Name             string
	Enabled          bool
	EffectiveIP      string
	ClientSecretHash [32]byte
}

func groupMetaFromRuntime(group GroupRuntime) groupMeta {
	return groupMeta{
		ID:               group.ID,
		Name:             group.Name,
		Enabled:          group.Enabled,
		EffectiveIP:      group.EffectiveIP,
		ClientSecretHash: group.ClientSecretHash,
	}
}

func (m groupMeta) runtime() GroupRuntime {
	return GroupRuntime{
		ID:               m.ID,
		Name:             m.Name,
		Enabled:          m.Enabled,
		EffectiveIP:      m.EffectiveIP,
		ClientSecretHash: m.ClientSecretHash,
	}
}

func (m *groupMeta) update(group GroupRuntime) {
	*m = groupMetaFromRuntime(group)
}

type ConcreteSessionState struct {
	ID                  uint64
	ConnectedAtMs       uint64
	NextServerRequestID atomic.Uint32
	NextStreamID        atomic.Uint32
	ReadTimeout         time.Duration

	ControlMu sync.Mutex
	Control   controlsession.SessionState
	identity  groupMeta

	WriteMu     sync.Mutex
	RuntimeMu   sync.Mutex
	RuntimeIOMu sync.RWMutex
	Runtime     RuntimeState

	ShutdownOnce sync.Once
}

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

type Stream struct {
	ConfigVersion    uint64
	Conn             net.Conn
	Tunnel           protocol.TunnelEntry
	RemotePort       uint16
	ClientAddr       protocol.SockAddr
	OpenedAtMs       uint64
	OpenRequestID    uint32
	LastActiveUnixMs atomic.Int64
	BytesToBackend   atomic.Int64
	BytesToClient    atomic.Int64
	Captures         tap.Holder
	Ready            chan error
	ReadyOnce        sync.Once
	CloseOnce        sync.Once
}

type UDPSession struct {
	SessionID        uint32
	Tunnel           protocol.TunnelEntry
	TunnelID         uint32
	RemotePort       uint16
	ClientAddr       protocol.SockAddr
	PublicAddr       *net.UDPAddr
	Listener         controlbind.UDPListener
	OpenedAtMs       uint64
	IdleTimeout      time.Duration
	LastActiveUnixMs atomic.Int64
	ActiveTransfers  atomic.Int32
	BytesToBackend   atomic.Int64
	BytesToClient    atomic.Int64
	Captures         tap.Holder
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

func (s *Stream) SignalReady(err error) {
	if s == nil {
		return
	}
	s.ReadyOnce.Do(func() {
		s.Ready <- err
	})
}

func (s *Stream) Touch(now time.Time) {
	if s == nil {
		return
	}
	s.LastActiveUnixMs.Store(now.UTC().UnixMilli())
}

func (s *Stream) Close() {
	if s == nil {
		return
	}
	s.CloseOnce.Do(func() {
		_ = s.Conn.Close()
	})
}

func (s *Stream) ObservedConnection(streamID uint32) ObservedConnection {
	if s == nil {
		return ObservedConnection{}
	}
	return ObservedConnection{
		ConnectionID:   streamID,
		Kind:           ConnectionKindTCP,
		Protocol:       "tcp",
		TunnelID:       s.Tunnel.TunnelID,
		RemotePort:     s.RemotePort,
		ClientAddr:     SockAddrString(s.ClientAddr),
		LocalAddr:      netAddrString(s.Conn),
		OpenedAtMs:     s.OpenedAtMs,
		LastActiveAtMs: NonNegativeUnixMilli(s.LastActiveUnixMs.Load()),
		BytesToBackend: s.BytesToBackend.Load(),
		BytesToClient:  s.BytesToClient.Load(),
	}
}

func (s *UDPSession) Touch(now time.Time) {
	if s == nil {
		return
	}
	s.LastActiveUnixMs.Store(now.UTC().UnixMilli())
}

func (s *UDPSession) BeginTransfer() func() {
	if s == nil {
		return func() {}
	}

	s.ActiveTransfers.Add(1)
	return func() {
		s.ActiveTransfers.Add(-1)
	}
}

func (s *UDPSession) Key() string {
	if s == nil {
		return ""
	}
	ip := s.ClientAddr.IP
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	} else {
		ip = ip.To16()
	}
	return strconv.FormatUint(uint64(s.TunnelID), 10) +
		"|" + strconv.FormatUint(uint64(s.RemotePort), 10) +
		"|" + ip.String() +
		"|" + strconv.FormatUint(uint64(s.ClientAddr.Port), 10)
}

func (s *UDPSession) ObservedConnection() ObservedConnection {
	if s == nil {
		return ObservedConnection{}
	}
	return ObservedConnection{
		ConnectionID:   s.SessionID,
		Kind:           ConnectionKindUDP,
		Protocol:       "udp",
		TunnelID:       s.TunnelID,
		RemotePort:     s.RemotePort,
		ClientAddr:     SockAddrString(s.ClientAddr),
		LocalAddr:      udpListenerAddrString(s.Listener),
		OpenedAtMs:     s.OpenedAtMs,
		LastActiveAtMs: NonNegativeUnixMilli(s.LastActiveUnixMs.Load()),
		IdleTimeoutMs:  uint32(s.IdleTimeout / time.Millisecond),
		BytesToBackend: s.BytesToBackend.Load(),
		BytesToClient:  s.BytesToClient.Load(),
	}
}

func netAddrString(conn net.Conn) string {
	if conn == nil || conn.LocalAddr() == nil {
		return ""
	}
	return conn.LocalAddr().String()
}

func udpListenerAddrString(listener interface{ LocalAddr() net.Addr }) string {
	if listener == nil || listener.LocalAddr() == nil {
		return ""
	}
	return listener.LocalAddr().String()
}

func SockAddrString(addr protocol.SockAddr) string {
	if addr.IP == nil {
		return ""
	}
	return net.JoinHostPort(addr.IP.String(), strconv.Itoa(int(addr.Port)))
}

func NonNegativeUnixMilli(ms int64) uint64 {
	if ms < 0 {
		return 0
	}
	return uint64(ms)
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

func (s *ConcreteSessionState) DoneCh() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.Runtime.Done
}

func (s *ConcreteSessionState) CloseDone() {
	if s == nil || s.Runtime.Done == nil {
		return
	}
	s.ShutdownOnce.Do(func() {
		close(s.Runtime.Done)
	})
}

func (s *ConcreteSessionState) IsDone() bool {
	if s == nil || s.Runtime.Done == nil {
		return false
	}
	select {
	case <-s.Runtime.Done:
		return true
	default:
		return false
	}
}

func (s *ConcreteSessionState) SessionID() uint64 {
	if s == nil {
		return 0
	}
	return s.ID
}

func (s *ConcreteSessionState) ControlState() controlsession.SessionState {
	if s == nil {
		return controlsession.SessionState{}
	}
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return controlsession.Clone(s.Control)
}

// applyRuntimeSnapshotToGroup 把 Control 中的配置快照投影到组身份上。
// EffectiveIP 为空时保留组身份自带的地址，与旧的镜像合并规则一致。
func applyRuntimeSnapshotToGroup(group *GroupRuntime, snapshot controlsession.DesiredRuntimeSnapshot) {
	group.Snapshot = controldomainruntime.ConfigSnapshotFromDesired(snapshot)
	if snapshot.EffectiveIP != "" {
		group.EffectiveIP = snapshot.EffectiveIP
	}
}

// currentGroupLocked 返回当前生效配置对应的组视图：Applied 优先，其次 Desired。
// Control 没有配置时返回纯身份 + 空快照。调用方必须持有 ControlMu。
func (s *ConcreteSessionState) currentGroupLocked() GroupRuntime {
	group := s.identity.runtime()
	if s.Control.Applied != nil {
		applyRuntimeSnapshotToGroup(&group, s.Control.Applied.Snapshot)
	} else if s.Control.Desired != nil {
		applyRuntimeSnapshotToGroup(&group, *s.Control.Desired)
	}
	return group
}

// pendingGroupLocked 返回待确认配置对应的组视图；没有 pending 时返回零值。
func (s *ConcreteSessionState) pendingGroupLocked() GroupRuntime {
	if s.Control.Pending == nil {
		return GroupRuntime{}
	}
	group := s.identity.runtime()
	applyRuntimeSnapshotToGroup(&group, s.Control.Pending.Snapshot)
	return group
}

// desiredGroupLocked 返回最近一次下发的期望配置视图。
func (s *ConcreteSessionState) desiredGroupLocked() GroupRuntime {
	group := s.identity.runtime()
	if s.Control.Desired != nil {
		applyRuntimeSnapshotToGroup(&group, *s.Control.Desired)
	} else if s.Control.Applied != nil {
		applyRuntimeSnapshotToGroup(&group, s.Control.Applied.Snapshot)
	}
	return group
}

// recoveryModeLocked 按 pending 优先、否则 applied 的规则派生恢复模式。
func (s *ConcreteSessionState) recoveryModeLocked() observe.RecoveryMode {
	if s.Control.Pending != nil {
		return controldomainruntime.PendingRecoveryModeForSnapshot(
			controldomainruntime.ConfigSnapshotFromDesired(s.Control.Pending.Snapshot),
		)
	}
	return controldomainruntime.AppliedRecoveryModeForSnapshot(s.currentGroupLocked().Snapshot)
}

func (s *ConcreteSessionState) syncControlStateLocked(state controlsession.SessionState) {
	if state.Desired == nil && state.Applied == nil && state.Pending == nil {
		// 调用方没有提供任何配置快照。镜像字段删除后，ProjectedSessionState
		// 等路径依赖 Control 中保留的配置做兜底，因此这里只继承配置，其余
		// 控制面字段仍按传入状态重置。
		state.Desired = s.Control.Desired
		state.Applied = s.Control.Applied
		state.Pending = s.Control.Pending
	}
	s.Control = controlsession.Clone(state)
}

func (s *ConcreteSessionState) SyncControlState(state controlsession.SessionState) {
	if s == nil {
		return
	}
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	s.syncControlStateLocked(state)
}

func (s *ConcreteSessionState) ApplyControlEvent(event controlsession.Event) controlsession.SessionState {
	state := s.ControlState()
	next := controlsession.Advance(state, event)
	s.SyncControlState(next)
	return controlsession.Clone(next)
}

func (s *ConcreteSessionState) DesiredGroupRuntime() GroupRuntime {
	if s == nil {
		return GroupRuntime{}
	}
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.desiredGroupLocked()
}

func (s *ConcreteSessionState) PrepareDesiredGroupUpdate(group GroupRuntime) controlsession.DesiredRuntimeUpdated {
	if s == nil {
		return controlsession.DesiredRuntimeUpdated{}
	}

	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.prepareDesiredGroupUpdateLocked(group)
}

func (s *ConcreteSessionState) prepareDesiredGroupUpdateLocked(group GroupRuntime) controlsession.DesiredRuntimeUpdated {
	// 只更新分组的身份与元数据；配置快照仍由随后的 DesiredRuntimeUpdated
	// 事件写入 Control，避免在 Control 之外再保存一份快照。
	s.identity.update(group)
	return controlsession.DesiredRuntimeUpdated{
		Snapshot: controldomainruntime.DesiredRuntimeFromGroup(group),
	}
}

func (s *ConcreteSessionState) PreviewAcceptedConfig(requestID uint32, version uint64) (ConfigApplyResult, error) {
	if s == nil {
		return ConfigApplyResult{}, ErrUnexpectedConfigAck
	}

	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	if s.Control.Pending == nil || requestID != s.Control.Pending.RequestID {
		return ConfigApplyResult{}, ErrUnexpectedConfigAck
	}
	if version != s.Control.Pending.Snapshot.Version {
		return ConfigApplyResult{}, ErrConfigVersionMismatch
	}

	group := s.pendingGroupLocked()
	return ConfigApplyResult{
		Group:        group,
		Snapshot:     group.Snapshot,
		RecoveryMode: s.recoveryModeLocked(),
	}, nil
}

func (s *ConcreteSessionState) NextRequestID() uint32 {
	requestID := s.NextServerRequestID.Add(1)
	if requestID == 0 {
		s.NextServerRequestID.Store(InitialServerRequestID - 1)
		requestID = s.NextServerRequestID.Add(1)
	}
	return requestID
}

func (s *ConcreteSessionState) NextTunnelStreamID() uint32 {
	streamID := s.NextStreamID.Add(1)
	if streamID == 0 {
		streamID = s.NextStreamID.Add(1)
	}
	return streamID
}

func (s *ConcreteSessionState) HasRuntimeListenersLocked() bool {
	for _, listeners := range s.Runtime.Listeners.TCP {
		if len(listeners) > 0 {
			return true
		}
	}
	for _, listeners := range s.Runtime.Listeners.UDP {
		if len(listeners) > 0 {
			return true
		}
	}
	return false
}

func (s *ConcreteSessionState) ResetRuntimeGenerationIfIdle() {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	if s.HasRuntimeListenersLocked() {
		return
	}
	s.Runtime.Listeners.Started = false
	s.Runtime.Generation = 0
	s.Runtime.AttachedConfigVersion = 0
}

func (s *ConcreteSessionState) AttachTunnelListeners(configVersion uint64, tunnelID uint32, tcpListeners []net.Listener, udpListeners []controlbind.UDPListener) (bool, bool) {
	s.ControlMu.Lock()
	desiredVersion := s.desiredGroupLocked().Snapshot.Version
	if desiredVersion == 0 {
		desiredVersion = s.currentGroupLocked().Snapshot.Version
	}
	s.ControlMu.Unlock()

	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	if s.Runtime.Frozen {
		return false, false
	}
	if desiredVersion != 0 && desiredVersion != configVersion {
		return false, false
	}
	if s.Runtime.Generation != 0 && s.Runtime.Generation != configVersion {
		return false, false
	}
	if len(s.Runtime.Listeners.TCP[tunnelID]) > 0 || len(s.Runtime.Listeners.UDP[tunnelID]) > 0 {
		return false, false
	}

	if len(tcpListeners) > 0 {
		s.Runtime.Listeners.TCP[tunnelID] = append(s.Runtime.Listeners.TCP[tunnelID], tcpListeners...)
	}
	if len(udpListeners) > 0 {
		s.Runtime.Listeners.UDP[tunnelID] = append(s.Runtime.Listeners.UDP[tunnelID], udpListeners...)
	}

	if s.HasRuntimeListenersLocked() {
		s.Runtime.Listeners.Started = true
		s.Runtime.Generation = configVersion
		s.Runtime.AttachedConfigVersion = configVersion
	} else {
		s.Runtime.Listeners.Started = false
		s.Runtime.Generation = 0
		s.Runtime.AttachedConfigVersion = 0
	}

	startUDPCleanup := len(udpListeners) > 0 && !s.Runtime.UDP.CleanupStarted
	if startUDPCleanup {
		s.Runtime.UDP.CleanupStarted = true
	}
	return startUDPCleanup, true
}

func (s *ConcreteSessionState) AddPublicStream(streamID uint32, stream *Stream, configVersion uint64) bool {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	if s.Runtime.Frozen || !s.Runtime.Listeners.Started || s.Runtime.Generation != configVersion {
		return false
	}
	s.Runtime.Streams[streamID] = stream
	return true
}

func (s *ConcreteSessionState) CanServeRuntimeIO(configVersion uint64) bool {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	return !s.Runtime.Frozen && s.Runtime.Listeners.Started && s.Runtime.Generation == configVersion
}

func (s *ConcreteSessionState) LockRuntimeIOWrite(configVersion uint64) bool {
	s.WriteMu.Lock()
	s.RuntimeIOMu.RLock()
	if !s.CanServeRuntimeIO(configVersion) {
		s.RuntimeIOMu.RUnlock()
		s.WriteMu.Unlock()
		return false
	}
	return true
}

func (s *ConcreteSessionState) UnlockRuntimeIOWrite() {
	s.RuntimeIOMu.RUnlock()
	s.WriteMu.Unlock()
}

func (s *ConcreteSessionState) PublicStream(streamID uint32) *Stream {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	return s.Runtime.Streams[streamID]
}

func (s *ConcreteSessionState) ClosePublicStream(streamID uint32) bool {
	s.RuntimeMu.Lock()
	stream, ok := s.Runtime.Streams[streamID]
	if ok {
		delete(s.Runtime.Streams, streamID)
	}
	s.RuntimeMu.Unlock()
	if !ok {
		return false
	}

	stream.SignalReady(net.ErrClosed)
	stream.Close()
	return true
}

func (s *ConcreteSessionState) FreezeTunnelRuntime() ([]net.Listener, []controlbind.UDPListener, map[uint32]*Stream, []*UDPSession) {
	s.RuntimeIOMu.Lock()
	defer s.RuntimeIOMu.Unlock()
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()

	s.Runtime.Frozen = true
	s.Runtime.Listeners.Started = false
	s.Runtime.Generation = 0
	s.Runtime.AttachedConfigVersion = 0

	listeners := make([]net.Listener, 0, len(s.Runtime.Listeners.TCP))
	for tunnelID, tunnelListeners := range s.Runtime.Listeners.TCP {
		delete(s.Runtime.Listeners.TCP, tunnelID)
		listeners = append(listeners, tunnelListeners...)
	}
	udpListeners := make([]controlbind.UDPListener, 0, len(s.Runtime.Listeners.UDP))
	for tunnelID, tunnelListeners := range s.Runtime.Listeners.UDP {
		delete(s.Runtime.Listeners.UDP, tunnelID)
		udpListeners = append(udpListeners, tunnelListeners...)
	}
	streams := make(map[uint32]*Stream, len(s.Runtime.Streams))
	for streamID, stream := range s.Runtime.Streams {
		delete(s.Runtime.Streams, streamID)
		streams[streamID] = stream
	}
	udpSessions := make([]*UDPSession, 0, len(s.Runtime.UDP.Sessions))
	for sessionID, udpSession := range s.Runtime.UDP.Sessions {
		delete(s.Runtime.UDP.Sessions, sessionID)
		udpSessions = append(udpSessions, udpSession)
	}
	for key := range s.Runtime.UDP.Keys {
		delete(s.Runtime.UDP.Keys, key)
	}

	return listeners, udpListeners, streams, udpSessions
}

func (s *ConcreteSessionState) AllowTunnelRuntimeStart() {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	s.Runtime.Frozen = false
}

func (s *ConcreteSessionState) BindPublicUDPSession(udpSession *UDPSession, configVersion uint64) (*UDPSession, bool) {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()

	if s.Runtime.Frozen || !s.Runtime.Listeners.Started || s.Runtime.Generation != configVersion {
		return nil, false
	}

	key := udpSession.Key()
	if sessionID, exists := s.Runtime.UDP.Keys[key]; exists {
		if existing := s.Runtime.UDP.Sessions[sessionID]; existing != nil {
			return existing, false
		}
		delete(s.Runtime.UDP.Keys, key)
	}
	if _, exists := s.Runtime.UDP.Sessions[udpSession.SessionID]; exists {
		return s.Runtime.UDP.Sessions[udpSession.SessionID], false
	}
	s.Runtime.UDP.Sessions[udpSession.SessionID] = udpSession
	s.Runtime.UDP.Keys[key] = udpSession.SessionID
	return udpSession, true
}

func (s *ConcreteSessionState) PublicUDPSession(sessionID uint32) *UDPSession {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	return s.Runtime.UDP.Sessions[sessionID]
}

func (s *ConcreteSessionState) ClosePublicUDPSession(sessionID uint32) bool {
	s.RuntimeMu.Lock()
	udpSession, ok := s.Runtime.UDP.Sessions[sessionID]
	if ok {
		delete(s.Runtime.UDP.Sessions, sessionID)
		delete(s.Runtime.UDP.Keys, udpSession.Key())
	}
	s.RuntimeMu.Unlock()
	return ok
}

func (s *ConcreteSessionState) TakeIdlePublicUDPSessions(now time.Time) []*UDPSession {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()

	idleSessions := make([]*UDPSession, 0)
	for sessionID, udpSession := range s.Runtime.UDP.Sessions {
		if udpSession.ActiveTransfers.Load() != 0 {
			continue
		}
		lastActiveUnixMs := udpSession.LastActiveUnixMs.Load()
		if lastActiveUnixMs == 0 {
			continue
		}
		lastActive := time.UnixMilli(lastActiveUnixMs).UTC()
		if now.Before(lastActive) || now.Sub(lastActive) < udpSession.IdleTimeout {
			continue
		}
		delete(s.Runtime.UDP.Sessions, sessionID)
		delete(s.Runtime.UDP.Keys, udpSession.Key())
		idleSessions = append(idleSessions, udpSession)
	}
	return idleSessions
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

func (s *ConcreteSessionState) ActiveRuntimeTunnelIDs() map[uint32]struct{} {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	if s.Runtime.Frozen {
		return nil
	}
	return s.ActiveRuntimeTunnelIDsLocked()
}

func (s *ConcreteSessionState) ActiveRuntimeTunnelIDsLocked() map[uint32]struct{} {
	active := make(map[uint32]struct{})
	for tunnelID, listeners := range s.Runtime.Listeners.TCP {
		if len(listeners) == 0 {
			continue
		}
		active[tunnelID] = struct{}{}
	}
	for tunnelID, listeners := range s.Runtime.Listeners.UDP {
		if len(listeners) == 0 {
			continue
		}
		active[tunnelID] = struct{}{}
	}
	if len(active) == 0 {
		return nil
	}
	return active
}

func (s *ConcreteSessionState) HasActiveRuntimeListeners() bool {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	if s.Runtime.Frozen {
		return false
	}
	return s.HasRuntimeListenersLocked()
}

func (s *ConcreteSessionState) CanStartTunnelRuntime() bool {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	return !s.Runtime.Frozen
}

func (s *ConcreteSessionState) CurrentGroupID() int64 {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.currentGroupLocked().ID
}

func (s *ConcreteSessionState) CurrentGroup() GroupRuntime {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.currentGroupLocked()
}

func (s *ConcreteSessionState) CurrentGroupAndSnapshot() (GroupRuntime, ConfigSnapshot) {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	group := s.currentGroupLocked()
	return group, group.Snapshot
}

func (s *ConcreteSessionState) CurrentSnapshot() ConfigSnapshot {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.currentGroupLocked().Snapshot
}

func (s *ConcreteSessionState) RecoveryModeValue() observe.RecoveryMode {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.recoveryModeLocked()
}

func (s *ConcreteSessionState) ConfigAckState() (uint32, uint64) {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	if s.Control.Pending == nil {
		return 0, s.currentGroupLocked().Snapshot.Version
	}
	return s.Control.Pending.RequestID, s.Control.Pending.Snapshot.Version
}

func (s *ConcreteSessionState) LastAckedConfigVersion() uint64 {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	if s.Control.Applied == nil {
		return 0
	}
	return s.Control.Applied.Snapshot.Version
}

func (s *ConcreteSessionState) HasPendingConfig() bool {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.Control.Pending != nil
}

func NewConcreteSessionState(id uint64, group GroupRuntime, snapshot ConfigSnapshot, readTimeout time.Duration) *ConcreteSessionState {
	session := &ConcreteSessionState{
		ID:            id,
		ConnectedAtMs: uint64(time.Now().UTC().UnixMilli()),
		ReadTimeout:   readTimeout,
		identity:      groupMetaFromRuntime(group),
	}
	session.Control = controlsession.NewState(group.ID, id)
	desiredGroup := group
	desiredGroup.Snapshot = snapshot
	desired := controldomainruntime.DesiredRuntimeFromGroup(desiredGroup)
	session.Control.Desired = &desired
	session.Runtime.Done = make(chan struct{})
	session.Runtime.Listeners.TCP = make(map[uint32][]net.Listener)
	session.Runtime.Listeners.UDP = make(map[uint32][]controlbind.UDPListener)
	session.Runtime.Streams = make(map[uint32]*Stream)
	session.Runtime.UDP.Sessions = make(map[uint32]*UDPSession)
	session.Runtime.UDP.Keys = make(map[string]uint32)
	session.NextServerRequestID.Store(InitialServerRequestID - 1)
	return session
}
