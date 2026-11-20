package state

import (
	"testing"

	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/protocol"
)

// 本文件覆盖去镜像后的派生逻辑：ConcreteSessionState 只保存分组身份，
// Group / Pending / Recovery 的全部可观察结果都由 Control 按需派生。

func TestDerivedGroupConstructorInitialization(t *testing.T) {
	group := testGroup(7, "127.0.0.1", ConfigSnapshot{Version: 1, GeneratedAtMs: 100})
	passedSnapshot := ConfigSnapshot{Version: 9, GeneratedAtMs: 900, Tunnels: []protocol.TunnelEntry{testTCPEntry(10, 2000, 2000)}}
	session := NewConcreteSessionState(42, group, passedSnapshot, 2)

	current := session.CurrentGroup()
	if current.ID != 7 || current.Name != "group-7" || !current.Enabled {
		t.Fatalf("当前组应保留构造时的身份：%#v", current)
	}
	if current.Snapshot.Version != 9 || len(current.Snapshot.Tunnels) != 1 {
		t.Fatalf("当前组快照应来自构造时传入的 snapshot：%#v", current.Snapshot)
	}
	if current.EffectiveIP != "127.0.0.1" {
		t.Fatalf("当前组 EffectiveIP 不符：%q", current.EffectiveIP)
	}
	if desired := session.DesiredGroupRuntime(); desired.ID != 7 || desired.Snapshot.Version != 9 {
		t.Fatalf("期望组应来自 Control.Desired：%#v", desired)
	}

	configState, _ := session.ObserveState()
	if configState.PendingGroup.ID != 0 || configState.PendingGroup.Snapshot.Version != 0 {
		t.Fatalf("构造时不应派生 Pending：%#v", configState.PendingGroup)
	}
	if got := configState.RecoveryMode; got != observe.RecoveryModeRunning {
		t.Fatalf("构造时的恢复模式应由当前快照派生为 running，got %q", got)
	}
	if session.Control.Desired == nil || session.Control.Desired.Version != 9 {
		t.Fatalf("构造器应把配置写入 Control.Desired：%#v", session.Control.Desired)
	}
	if got := session.NextServerRequestID.Load(); got != InitialServerRequestID-1 {
		t.Fatalf("NextServerRequestID 初值不符：got %d", got)
	}
	if session.Runtime.Done == nil || session.Runtime.Listeners.TCP == nil ||
		session.Runtime.Listeners.UDP == nil || session.Runtime.Streams == nil ||
		session.Runtime.UDP.Sessions == nil || session.Runtime.UDP.Keys == nil {
		t.Fatalf("构造器应初始化运行时结构：%#v", session.Runtime)
	}
}

func TestDerivedCurrentGroupFollowsControl(t *testing.T) {
	original := testGroup(7, "127.0.0.1", ConfigSnapshot{Version: 1, GeneratedAtMs: 100})
	session := NewConcreteSessionState(42, original, original.Snapshot, 1)
	d2 := testDesiredRuntime(2, 200, "10.0.0.2",
		testDesiredTunnel(10, "tcp", true, 3000, 3000),
	)

	session.SyncControlState(controlsession.SessionState{Desired: &d2})

	current := session.CurrentGroup()
	if current.Snapshot.Version != 2 || current.EffectiveIP != "10.0.0.2" {
		t.Fatalf("当前组应跟随 Control.Desired：%#v", current)
	}
	if current.ID != 7 || current.Name != "group-7" {
		t.Fatalf("当前组身份不应由配置快照决定：%#v", current)
	}
	if desired := session.DesiredGroupRuntime(); desired.Snapshot.Version != 2 || desired.EffectiveIP != "10.0.0.2" {
		t.Fatalf("期望组应跟随 Control.Desired：%#v", desired)
	}

	// Control.Desired 缺失时，期望组回落到 Applied。
	applied := testDesiredRuntime(3, 300, "10.0.0.3",
		testDesiredTunnel(11, "tcp", true, 3100, 3100),
	)
	session.SyncControlState(controlsession.SessionState{
		Applied: &controlsession.AppliedRuntimeSnapshot{Snapshot: applied},
	})
	if desired := session.DesiredGroupRuntime(); desired.Snapshot.Version != 3 || desired.EffectiveIP != "10.0.0.3" {
		t.Fatalf("无 Desired 时期望组应回落 Applied：%#v", desired)
	}
}

func TestDerivedNoConfigRetainsCurrentGroup(t *testing.T) {
	original := testGroup(7, "127.0.0.1", ConfigSnapshot{
		Version:       1,
		GeneratedAtMs: 100,
		Tunnels:       []protocol.TunnelEntry{testTCPEntry(10, 2000, 2000)},
	})
	session := NewConcreteSessionState(42, original, original.Snapshot, 1)

	session.SyncControlState(controlsession.SessionState{})

	current := session.CurrentGroup()
	if current.ID != 7 || current.Snapshot.Version != 1 || current.EffectiveIP != "127.0.0.1" {
		t.Fatalf("无配置时当前组应保留上一次配置：%#v", current)
	}
	if session.ControlState().Desired == nil {
		t.Fatal("无配置状态应继承 Control 中已有的配置快照")
	}
	configState, _ := session.ObserveState()
	if configState.PendingGroup.ID != 0 || configState.PendingGroup.Snapshot.Version != 0 {
		t.Fatalf("无 pending 时不应派生 Pending：%#v", configState.PendingGroup)
	}
	if configState.RecoveryMode != observe.RecoveryModeRunning {
		t.Fatalf("无 pending 时恢复模式应由当前快照派生为 running，got %q", configState.RecoveryMode)
	}
}

func TestDerivedPendingClearResetsState(t *testing.T) {
	original := testGroup(7, "127.0.0.1", ConfigSnapshot{Version: 1, GeneratedAtMs: 100})
	session := NewConcreteSessionState(42, original, original.Snapshot, 1)
	d2 := testDesiredRuntime(2, 200, "127.0.0.1",
		testDesiredTunnel(10, "tcp", true, 3000, 3000),
	)
	session.SyncControlState(controlsession.SessionState{
		Desired: &d2,
		Applied: &controlsession.AppliedRuntimeSnapshot{Snapshot: d2},
		Pending: &controlsession.PendingConfigPush{RequestID: 5, Snapshot: d2},
	})
	if config, _ := session.ObserveState(); config.PendingGroup.Snapshot.Version != 2 {
		t.Fatalf("pending 应被派生：%#v", config.PendingGroup)
	}
	if got := session.RecoveryModeValue(); got != observe.RecoveryModePendingFullConfig {
		t.Fatalf("pending 阶段恢复模式不符：got %q", got)
	}

	session.SyncControlState(controlsession.SessionState{
		Desired: &d2,
		Applied: &controlsession.AppliedRuntimeSnapshot{Snapshot: d2},
	})

	config, _ := session.ObserveState()
	if config.PendingGroup.ID != 0 || config.PendingGroup.Snapshot.Version != 0 || len(config.PendingGroup.Snapshot.Tunnels) != 0 {
		t.Fatalf("pending 清空后不应再派生 Pending：%#v", config.PendingGroup)
	}
	if config.RecoveryMode != observe.RecoveryModeRunning {
		t.Fatalf("pending 清空后恢复模式应由 applied 快照派生为 running，got %q", config.RecoveryMode)
	}
	if requestID, version := session.ConfigAckState(); requestID != 0 || version != 2 {
		t.Fatalf("pending 清空后 ConfigAckState 应回落到当前快照版本，got (%d,%d)", requestID, version)
	}
}

func TestDerivedPrepareDesiredGroupUpdateUpdatesIdentityOnly(t *testing.T) {
	snapshot := ConfigSnapshot{Version: 1, GeneratedAtMs: 100, Tunnels: []protocol.TunnelEntry{testTCPEntry(10, 3000, 3000)}}
	original := testGroup(7, "127.0.0.1", snapshot)
	session := NewConcreteSessionState(42, original, snapshot, 1)

	next := original
	next.Name = "renamed"
	session.PrepareDesiredGroupUpdate(next)

	current := session.CurrentGroup()
	if current.Name != "renamed" {
		t.Fatalf("PrepareDesiredGroupUpdate 应立即更新组身份：%#v", current)
	}
	if current.Snapshot.Version != 1 {
		t.Fatalf("PrepareDesiredGroupUpdate 不应改写 Control 的快照：%#v", current.Snapshot)
	}
	if session.Control.Pending != nil {
		t.Fatalf("PrepareDesiredGroupUpdate 不应创建 Control.Pending：%#v", session.Control.Pending)
	}
	if got := session.RecoveryModeValue(); got != observe.RecoveryModeRunning {
		t.Fatalf("无 pending 时恢复模式应按当前快照派生：got %q", got)
	}

	// 新快照要先经 Control 才可见；Prepare 只换身份。
	moved := next
	moved.Snapshot = ConfigSnapshot{Version: 2, GeneratedAtMs: 200, Tunnels: snapshot.Tunnels}
	moved.Name = "desired-only"
	session.PrepareDesiredGroupUpdate(moved)
	current = session.CurrentGroup()
	if current.Name != "desired-only" || current.Snapshot.Version != 1 {
		t.Fatalf("Prepare 只更新身份，快照仍由 Control 持有：%#v", current)
	}
	if desired := session.DesiredGroupRuntime(); desired.Name != "desired-only" || desired.Snapshot.Version != 1 {
		t.Fatalf("期望组也只应反映身份变化：%#v", desired)
	}

	d2 := controldomainruntime.DesiredRuntimeFromGroup(moved)
	session.SyncControlState(controlsession.SessionState{Desired: &d2})
	if current := session.CurrentGroup(); current.Snapshot.Version != 2 {
		t.Fatalf("事件写入 Control 后当前快照应更新：%#v", current)
	}
}

func TestDerivedPrepareDesiredGroupUpdateUpdatesPendingIdentity(t *testing.T) {
	session, desired := testPendingSession(t, 2, testTCPEntry(10, 3000, 3000), testTCPEntry(11, 3100, 3100))
	next := GroupRuntime{
		ID:          7,
		Name:        "pending-renamed",
		Enabled:     true,
		EffectiveIP: "127.0.0.1",
		Snapshot:    controldomainruntime.ConfigSnapshotFromDesired(desired),
	}
	session.PrepareDesiredGroupUpdate(next)

	config, _ := session.ObserveState()
	if config.PendingGroup.Name != "pending-renamed" || config.PendingGroup.Snapshot.Version != 2 {
		t.Fatalf("匹配 pending 时应更新派生身份并保留 pending 快照：%#v", config.PendingGroup)
	}
	if config.RecoveryMode != observe.RecoveryModePendingFullConfig {
		t.Fatalf("匹配 pending 时恢复模式应为 pending_full_config，got %q", config.RecoveryMode)
	}
	if session.Control.Pending == nil || session.Control.Pending.RequestID != 5 {
		t.Fatalf("PrepareDesiredGroupUpdate 不应替换 Control.Pending：%#v", session.Control.Pending)
	}

	// 不匹配的新配置只更新身份，不改写 Control.Pending 中的快照。
	session.PrepareDesiredGroupUpdate(GroupRuntime{
		ID:          7,
		Name:        "other",
		Enabled:     true,
		EffectiveIP: "127.0.0.1",
		Snapshot:    ConfigSnapshot{Version: 3, GeneratedAtMs: 300},
	})
	config, _ = session.ObserveState()
	if config.PendingGroup.Snapshot.Version != 2 || config.PendingGroup.Name != "other" {
		t.Fatalf("不匹配配置不应改写 pending 快照，但身份已更新：%#v", config.PendingGroup)
	}
	if config.RecoveryMode != observe.RecoveryModePendingFullConfig {
		t.Fatalf("pending 未变化时恢复模式应保持：got %q", config.RecoveryMode)
	}
}

func TestDerivedZeroGroupUsesIdentityAfterPrepare(t *testing.T) {
	session := NewConcreteSessionState(42, GroupRuntime{}, ConfigSnapshot{}, 1)
	target := testGroup(7, "127.0.0.1", ConfigSnapshot{Version: 1, GeneratedAtMs: 100})
	session.PrepareDesiredGroupUpdate(target)

	current := session.CurrentGroup()
	if current.ID != 7 || current.Name != "group-7" {
		t.Fatalf("Prepare 后应使用新身份：%#v", current)
	}
	if current.Snapshot.Version != 0 {
		t.Fatalf("尚未写入 Control 时快照应为空：%#v", current.Snapshot)
	}

	d3 := testDesiredRuntime(3, 300, "10.0.0.3",
		testDesiredTunnel(10, "tcp", true, 3000, 3000),
	)
	session.SyncControlState(controlsession.SessionState{Desired: &d3})
	current = session.CurrentGroup()
	if current.ID != 7 || current.Snapshot.Version != 3 || current.EffectiveIP != "10.0.0.3" {
		t.Fatalf("身份与配置应合并派生：%#v", current)
	}
}

func TestDerivedPendingRecoveryModes(t *testing.T) {
	original := testGroup(7, "127.0.0.1", ConfigSnapshot{Version: 1, GeneratedAtMs: 100})
	session := NewConcreteSessionState(42, original, original.Snapshot, 1)

	full := testDesiredRuntime(2, 200, "127.0.0.1", testDesiredTunnel(10, "tcp", true, 3000, 3000))
	session.SyncControlState(controlsession.SessionState{Pending: &controlsession.PendingConfigPush{RequestID: 1, Snapshot: full}})
	if got := session.RecoveryModeValue(); got != observe.RecoveryModePendingFullConfig {
		t.Fatalf("非空 pending 应进入 pending_full_config，got %q", got)
	}

	empty := testDesiredRuntime(3, 300, "127.0.0.1")
	session.SyncControlState(controlsession.SessionState{Pending: &controlsession.PendingConfigPush{RequestID: 2, Snapshot: empty}})
	if got := session.RecoveryModeValue(); got != observe.RecoveryModePendingEmptyConfig {
		t.Fatalf("空 pending 应进入 pending_empty_config，got %q", got)
	}
}

func TestDerivedEmptyControlState(t *testing.T) {
	session := &ConcreteSessionState{identity: groupMetaFromRuntime(testGroup(7, "10.1.1.1", ConfigSnapshot{}))}

	current := session.CurrentGroup()
	if current.ID != 7 || current.EffectiveIP != "10.1.1.1" || current.Snapshot.Version != 0 {
		t.Fatalf("Control 无配置时应返回身份 + 空快照：%#v", current)
	}
	if got := session.RecoveryModeValue(); got != observe.RecoveryModeEmptyConfig {
		t.Fatalf("空快照应派生空配置恢复模式，got %q", got)
	}
	if requestID, version := session.ConfigAckState(); requestID != 0 || version != 0 {
		t.Fatalf("空快照 ConfigAckState 应为 (0,0)，got (%d,%d)", requestID, version)
	}
	if _, err := (*ConcreteSessionState)(nil).PreviewAcceptedConfig(1, 1); err != ErrUnexpectedConfigAck {
		t.Fatalf("空会话预览应返回 ErrUnexpectedConfigAck，got %v", err)
	}
}
