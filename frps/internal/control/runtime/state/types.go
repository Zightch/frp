package state

import (
	"net"
	"sync"
	"sync/atomic"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	controlconfigsync "github.com/zightch/frp/frps/internal/control/protocol/configsync"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/observe"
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
// / desiredGroupLocked 按需派生，避免在 Control 之外再保存一份快照。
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
