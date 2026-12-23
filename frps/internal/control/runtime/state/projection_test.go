package state

import (
	"net"
	"testing"
	"testing/synctest"

	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/protocol"
)

// TestSyncControlStateProjectsControl 覆盖 SyncControlState 在
// Desired/Applied/Pending 各种组合下对外投影出的可观察结果。
func TestSyncControlStateProjectsControl(t *testing.T) {
	baseSnapshot := ConfigSnapshot{
		Version:       1,
		GeneratedAtMs: 100,
		Tunnels:       []protocol.TunnelEntry{testTCPEntry(10, 3000, 3000)},
	}
	base := testGroup(7, "127.0.0.1", baseSnapshot)

	d10 := testDesiredRuntime(10, 1000, "10.0.0.10",
		testDesiredTunnel(11, "tcp", true, 3100, 3100),
		testDesiredTunnel(12, "udp", true, 3200, 3200),
	)
	d20 := testDesiredRuntime(20, 2000, "10.0.0.20",
		testDesiredTunnel(10, "tcp", true, 3000, 3000),
	)
	d30 := testDesiredRuntime(30, 3000, "10.0.0.30",
		testDesiredTunnel(20, "tcp", true, 3300, 3300),
		testDesiredTunnel(21, "tcp", true, 3400, 3400),
		testDesiredTunnel(22, "udp", true, 3500, 3500),
	)
	dEmpty40 := testDesiredRuntime(40, 4000, "10.0.0.40")

	applied10 := &controlsession.AppliedRuntimeSnapshot{Snapshot: d10}
	appliedEmpty40 := &controlsession.AppliedRuntimeSnapshot{Snapshot: dEmpty40}

	tests := []struct {
		name               string
		state              controlsession.SessionState
		wantGroupVersion   uint64
		wantGroupIP        string
		wantGroupTunnels   int
		wantPending        bool
		wantPendingVersion uint64
		wantPendingIP      string
		wantPendingTunnels int
		wantRecovery       observe.RecoveryMode
		wantLastAcked      uint64
		wantAckRequestID   uint32
		wantAckVersion     uint64
	}{
		{
			name:               "仅 desired 时按 desired 投影 Group",
			state:              controlsession.SessionState{GroupID: 7, SessionID: 42, Desired: &d20},
			wantGroupVersion:   20,
			wantGroupIP:        "10.0.0.20",
			wantGroupTunnels:   1,
			wantRecovery:       observe.RecoveryModeRunning,
			wantLastAcked:      0,
			wantAckVersion:     20,
			wantPendingVersion: 0,
		},
		{
			name:               "desired 与 applied 并存时 Group 跟随 applied",
			state:              controlsession.SessionState{GroupID: 7, SessionID: 42, Desired: &d20, Applied: applied10},
			wantGroupVersion:   10,
			wantGroupIP:        "10.0.0.10",
			wantGroupTunnels:   2,
			wantRecovery:       observe.RecoveryModeRunning,
			wantLastAcked:      10,
			wantAckVersion:     10,
			wantPendingVersion: 0,
		},
		{
			name:               "pending 存在时投影 PendingGroup 与 Pending 恢复模式",
			state:              controlsession.SessionState{GroupID: 7, SessionID: 42, Desired: &d20, Applied: applied10, Pending: &controlsession.PendingConfigPush{RequestID: 99, Snapshot: d30}},
			wantGroupVersion:   10,
			wantGroupIP:        "10.0.0.10",
			wantGroupTunnels:   2,
			wantPending:        true,
			wantPendingVersion: 30,
			wantPendingIP:      "10.0.0.30",
			wantPendingTunnels: 3,
			wantRecovery:       observe.RecoveryModePendingFullConfig,
			wantLastAcked:      10,
			wantAckRequestID:   99,
			wantAckVersion:     30,
		},
		{
			name:               "pending 为空快照时进入待定空配置恢复模式",
			state:              controlsession.SessionState{GroupID: 7, SessionID: 42, Desired: &d20, Applied: applied10, Pending: &controlsession.PendingConfigPush{RequestID: 77, Snapshot: dEmpty40}},
			wantGroupVersion:   10,
			wantGroupIP:        "10.0.0.10",
			wantGroupTunnels:   2,
			wantPending:        true,
			wantPendingVersion: 40,
			wantPendingIP:      "10.0.0.40",
			wantPendingTunnels: 0,
			wantRecovery:       observe.RecoveryModePendingEmptyConfig,
			wantLastAcked:      10,
			wantAckRequestID:   77,
			wantAckVersion:     40,
		},
		{
			name:             "切换到空快照后 Group 与恢复模式同步清空",
			state:            controlsession.SessionState{GroupID: 7, SessionID: 42, Desired: &d20, Applied: appliedEmpty40},
			wantGroupVersion: 40,
			wantGroupIP:      "10.0.0.40",
			wantGroupTunnels: 0,
			wantRecovery:     observe.RecoveryModeEmptyConfig,
			wantLastAcked:    40,
			wantAckVersion:   40,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			session := NewConcreteSessionState(42, base, base.Snapshot, 1)
			session.SyncControlState(tc.state)

			control := session.ControlState()
			if tc.state.Desired != nil {
				if control.Desired == nil || control.Desired.Version != tc.state.Desired.Version {
					t.Fatalf("ControlState().Desired 版本不符：got %#v，want %d", control.Desired, tc.state.Desired.Version)
				}
			} else if control.Desired != nil {
				t.Fatalf("期望 ControlState().Desired 为空，got %#v", control.Desired)
			}

			group := session.CurrentGroup()
			if group.ID != 7 {
				t.Fatalf("Group ID 不符：got %d，want 7", group.ID)
			}
			if group.Snapshot.Version != tc.wantGroupVersion {
				t.Fatalf("Group.Snapshot.Version 不符：got %d，want %d", group.Snapshot.Version, tc.wantGroupVersion)
			}
			if group.EffectiveIP != tc.wantGroupIP {
				t.Fatalf("Group.EffectiveIP 不符：got %q，want %q", group.EffectiveIP, tc.wantGroupIP)
			}
			if len(group.Snapshot.Tunnels) != tc.wantGroupTunnels {
				t.Fatalf("Group 隧道数量不符：got %d，want %d", len(group.Snapshot.Tunnels), tc.wantGroupTunnels)
			}

			configState, _ := session.ObserveState()
			if configState.Group.Snapshot.Version != tc.wantGroupVersion {
				t.Fatalf("ObserveState Group 版本不符：got %d，want %d", configState.Group.Snapshot.Version, tc.wantGroupVersion)
			}
			if tc.wantPending {
				if configState.PendingGroup.Snapshot.Version != tc.wantPendingVersion {
					t.Fatalf("PendingGroup 版本不符：got %d，want %d", configState.PendingGroup.Snapshot.Version, tc.wantPendingVersion)
				}
				if configState.PendingGroup.EffectiveIP != tc.wantPendingIP {
					t.Fatalf("PendingGroup EffectiveIP 不符：got %q，want %q", configState.PendingGroup.EffectiveIP, tc.wantPendingIP)
				}
				if len(configState.PendingGroup.Snapshot.Tunnels) != tc.wantPendingTunnels {
					t.Fatalf("PendingGroup 隧道数量不符：got %d，want %d", len(configState.PendingGroup.Snapshot.Tunnels), tc.wantPendingTunnels)
				}
			} else if configState.PendingGroup.Snapshot.Version != 0 || len(configState.PendingGroup.Snapshot.Tunnels) != 0 {
				t.Fatalf("期望 PendingGroup 清空，got %#v", configState.PendingGroup)
			}

			if got := session.RecoveryModeValue(); got != tc.wantRecovery {
				t.Fatalf("RecoveryMode 不符：got %q，want %q", got, tc.wantRecovery)
			}
			if got := session.LastAckedConfigVersion(); got != tc.wantLastAcked {
				t.Fatalf("LastAckedConfigVersion 不符：got %d，want %d", got, tc.wantLastAcked)
			}
			if got := session.HasPendingConfig(); got != tc.wantPending {
				t.Fatalf("HasPendingConfig 不符：got %v，want %v", got, tc.wantPending)
			}
			requestID, version := session.ConfigAckState()
			if requestID != tc.wantAckRequestID || version != tc.wantAckVersion {
				t.Fatalf("ConfigAckState 不符：got (%d,%d)，want (%d,%d)", requestID, version, tc.wantAckRequestID, tc.wantAckVersion)
			}

			observed := configState.RuntimeObservedConfig()
			if observed.Snapshot.Version != tc.wantGroupVersion {
				t.Fatalf("RuntimeObservedConfig 快照版本不符：got %d，want %d", observed.Snapshot.Version, tc.wantGroupVersion)
			}
			if observed.EffectiveIP != tc.wantGroupIP {
				t.Fatalf("RuntimeObservedConfig EffectiveIP 不符：got %q，want %q", observed.EffectiveIP, tc.wantGroupIP)
			}
			if observed.LastAckedConfigVersion != tc.wantLastAcked {
				t.Fatalf("RuntimeObservedConfig LastAckedConfigVersion 不符：got %d，want %d", observed.LastAckedConfigVersion, tc.wantLastAcked)
			}
			if !tc.wantPending {
				if observed.Pending != nil {
					t.Fatalf("期望 RuntimeObservedConfig.Pending 为空，got %#v", observed.Pending)
				}
				return
			}
			if observed.Pending == nil {
				t.Fatal("期望 RuntimeObservedConfig.Pending 非空")
			}
			if observed.Pending.RequestID != tc.wantAckRequestID ||
				observed.Pending.Snapshot.Version != tc.wantPendingVersion ||
				observed.Pending.EffectiveIP != tc.wantPendingIP ||
				len(observed.Pending.Snapshot.Tunnels) != tc.wantPendingTunnels {
				t.Fatalf("RuntimeObservedConfig.Pending 不符：got %#v", observed.Pending)
			}
		})
	}
}

// TestSyncControlStateClearsPendingAndRecomputesRecovery 覆盖 pending 被确认后清空的分支。
func TestSyncControlStateClearsPendingAndRecomputesRecovery(t *testing.T) {
	base := testGroup(7, "127.0.0.1", ConfigSnapshot{
		Version:       1,
		GeneratedAtMs: 100,
		Tunnels:       []protocol.TunnelEntry{testTCPEntry(10, 3000, 3000)},
	})
	d5 := testDesiredRuntime(5, 500, "127.0.0.1",
		testDesiredTunnel(10, "tcp", true, 3000, 3000),
	)
	applied5 := &controlsession.AppliedRuntimeSnapshot{Snapshot: d5}
	pendingState := controlsession.SessionState{GroupID: 7, SessionID: 42,
		Desired: &d5,
		Applied: applied5,
		Pending: &controlsession.PendingConfigPush{RequestID: 8, Snapshot: d5},
	}

	session := NewConcreteSessionState(42, base, base.Snapshot, 1)
	session.SyncControlState(pendingState)
	if !session.HasPendingConfig() {
		t.Fatal("期望此时存在 pending 配置")
	}
	if got := session.RecoveryModeValue(); got != observe.RecoveryModePendingFullConfig {
		t.Fatalf("pending 阶段恢复模式不符：got %q", got)
	}

	acknowledged := pendingState
	acknowledged.Pending = nil
	session.SyncControlState(acknowledged)

	if session.HasPendingConfig() {
		t.Fatal("pending 已清空，但 HasPendingConfig 仍为 true")
	}
	configState, _ := session.ObserveState()
	if configState.PendingGroup.Snapshot.Version != 0 || len(configState.PendingGroup.Snapshot.Tunnels) != 0 {
		t.Fatalf("pending 清空后 PendingGroup 应为零值，got %#v", configState.PendingGroup)
	}
	if got := session.RecoveryModeValue(); got != observe.RecoveryModeRunning {
		t.Fatalf("pending 清空后恢复模式应为 running，got %q", got)
	}
	if requestID, version := session.ConfigAckState(); requestID != 0 || version != 5 {
		t.Fatalf("pending 清空后 ConfigAckState 应回落到 Group 版本，got (%d,%d)", requestID, version)
	}
}

// TestControlStateReturnsClonedState 验证 ControlState 返回深拷贝，外部修改不影响会话。
func TestControlStateReturnsClonedState(t *testing.T) {
	base := testGroup(7, "127.0.0.1", ConfigSnapshot{Version: 1, GeneratedAtMs: 100})
	d2 := testDesiredRuntime(2, 200, "127.0.0.1",
		testDesiredTunnel(10, "tcp", true, 3000, 3000),
	)
	session := NewConcreteSessionState(42, base, base.Snapshot, 1)
	session.SyncControlState(controlsession.SessionState{GroupID: 7, SessionID: 42, Desired: &d2})

	first := session.ControlState()
	if first.Desired == nil || len(first.Desired.Tunnels) != 1 {
		t.Fatalf("ControlState 未包含期望的 desired：%#v", first.Desired)
	}
	first.Desired.Tunnels[0].TunnelName = "被外部篡改"

	second := session.ControlState()
	if second.Desired == nil || second.Desired.Tunnels[0].TunnelName == "被外部篡改" {
		t.Fatalf("ControlState 返回了共享的切片，内部状态被外部修改：%#v", second.Desired)
	}
}

func TestAgentPendingLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		snapshot := ConfigSnapshot{
			Version:       1,
			GeneratedAtMs: 100,
			Tunnels:       []protocol.TunnelEntry{testTCPEntry(10, 3000, 3000)},
		}
		base := testGroup(7, "127.0.0.1", snapshot)
		session := NewConcreteSessionState(42, base, snapshot, 1)

		agent := controlsession.NewAgentWithObserver(session.ControlState(), nil, session.SyncControlState)
		go agent.Run(t.Context())
		defer func() {
			agent.Enqueue(controlsession.ControlConnClosed{})
			<-agent.Done()
		}()
		apply := func(event controlsession.Event) controlsession.SessionState {
			t.Helper()
			if !agent.Enqueue(event) {
				t.Fatal("agent rejected event")
			}
			synctest.Wait()
			return session.ControlState()
		}
		attached := apply(controlsession.SessionAttached{ConnID: "conn-1"})
		if attached.Pending == nil || attached.Pending.RequestID != 1 {
			t.Fatalf("attach 后应生成 requestID=1 的 pending，got %#v", attached.Pending)
		}
		if !session.HasPendingConfig() {
			t.Fatal("attach 后会话应报告存在 pending")
		}
		if requestID, version := session.ConfigAckState(); requestID != 1 || version != 1 {
			t.Fatalf("attach 后 ConfigAckState 不符：got (%d,%d)", requestID, version)
		}
		if config := session.ControlState(); !config.Conn.Attached || config.Conn.ConnID != "conn-1" {
			t.Fatalf("attach 后控制连接状态不符：%#v", config.Conn)
		}

		appliedState := apply(controlsession.ConfigAckReceived{RequestID: 1, ConfigVersion: 1})
		if appliedState.Pending != nil {
			t.Fatalf("ack 后 pending 应清空，got %#v", appliedState.Pending)
		}
		if appliedState.Applied == nil || appliedState.Applied.Snapshot.Version != 1 {
			t.Fatalf("ack 后 applied 版本不符：%#v", appliedState.Applied)
		}
		if appliedState.Phase != controlsession.SessionPhaseOnline {
			t.Fatalf("ack 后阶段应为 online，got %d", appliedState.Phase)
		}
		if session.HasPendingConfig() {
			t.Fatal("ack 后不应再报告 pending")
		}
		if got := session.LastAckedConfigVersion(); got != 1 {
			t.Fatalf("ack 后 last acked 版本不符：got %d", got)
		}
		if got := session.RecoveryModeValue(); got != observe.RecoveryModeRunning {
			t.Fatalf("ack 后恢复模式应为 running，got %q", got)
		}

		d2 := testDesiredRuntime(2, 200, "127.0.0.1",
			testDesiredTunnel(10, "tcp", true, 3000, 3000),
			testDesiredTunnel(11, "tcp", true, 3100, 3100),
		)
		updated := apply(controlsession.DesiredRuntimeUpdated{Snapshot: d2})
		if updated.Pending == nil || updated.Pending.RequestID != 2 || updated.Pending.Snapshot.Version != 2 {
			t.Fatalf("新 desired 后应生成 requestID=2 的 pending，got %#v", updated.Pending)
		}
		if updated.Applied == nil || updated.Applied.Snapshot.Version != 1 {
			t.Fatalf("新 desired 未确认前 applied 应保持 v1，got %#v", updated.Applied)
		}
		configState, _ := session.ObserveState()
		if configState.Group.Snapshot.Version != 1 {
			t.Fatalf("新 desired 未确认前 Group 应保持 applied v1，got %d", configState.Group.Snapshot.Version)
		}
		if configState.PendingGroup.Snapshot.Version != 2 {
			t.Fatalf("新 desired 后 PendingGroup 应为 v2，got %d", configState.PendingGroup.Snapshot.Version)
		}
		if got := session.RecoveryModeValue(); got != observe.RecoveryModePendingFullConfig {
			t.Fatalf("新 desired 待确认时恢复模式不符：got %q", got)
		}
	})
}

// TestRuntimeObservedConfigUsesPendingGroupAndFallback 覆盖 PendingGroup 有值与非零 ID 回退两条分支。
func TestRuntimeObservedConfigUsesPendingGroupAndFallback(t *testing.T) {
	applied := &controlsession.AppliedRuntimeSnapshot{
		Snapshot: testDesiredRuntime(3, 300, "127.0.0.1"),
	}
	groupSnapshot := ConfigSnapshot{Version: 4, GeneratedAtMs: 400}
	d9 := testDesiredRuntime(9, 900, "5.6.7.8",
		testDesiredTunnel(10, "tcp", true, 3000, 3000),
		testDesiredTunnel(11, "udp", true, 3100, 3100),
	)
	pending := &controlsession.PendingConfigPush{RequestID: 7, Snapshot: d9}

	t.Run("PendingGroup 有值时优先使用其快照", func(t *testing.T) {
		configState := ObservedConfigState{
			State:        controlsession.SessionState{Applied: applied, Pending: pending},
			Group:        GroupRuntime{EffectiveIP: "9.9.9.9", Snapshot: groupSnapshot},
			PendingGroup: GroupRuntime{ID: 7, EffectiveIP: "1.2.3.4", Snapshot: ConfigSnapshot{Version: 9, GeneratedAtMs: 900, Tunnels: []protocol.TunnelEntry{testTCPEntry(10, 3000, 3000)}}},
		}
		config := configState.RuntimeObservedConfig()
		if config.EffectiveIP != "9.9.9.9" || config.Snapshot.Version != 4 {
			t.Fatalf("RuntimeObservedConfig 主配置不符：%#v", config)
		}
		if config.LastAckedConfigVersion != 3 {
			t.Fatalf("LastAckedConfigVersion 不符：got %d", config.LastAckedConfigVersion)
		}
		if config.Pending == nil {
			t.Fatal("期望 Pending 非空")
		}
		if config.Pending.RequestID != 7 || config.Pending.Snapshot.Version != 9 || config.Pending.EffectiveIP != "1.2.3.4" {
			t.Fatalf("Pending 应使用 PendingGroup 快照：%#v", config.Pending)
		}
		if len(config.Pending.Snapshot.Tunnels) != 1 {
			t.Fatalf("Pending 应使用 PendingGroup 的 1 条隧道，got %d", len(config.Pending.Snapshot.Tunnels))
		}
	})

	t.Run("PendingGroup ID 为零时从 Control.Pending 回退重建", func(t *testing.T) {
		configState := ObservedConfigState{
			State:        controlsession.SessionState{Pending: pending},
			Group:        GroupRuntime{EffectiveIP: "9.9.9.9", Snapshot: groupSnapshot},
			PendingGroup: GroupRuntime{},
		}
		config := configState.RuntimeObservedConfig()
		if config.Pending == nil {
			t.Fatal("期望回退分支仍产出 Pending")
		}
		if config.Pending.Snapshot.Version != 9 || config.Pending.EffectiveIP != "5.6.7.8" {
			t.Fatalf("回退分支未从 Control.Pending 重建配置：%#v", config.Pending)
		}
		wantSnapshot := controldomainruntime.ConfigSnapshotFromDesired(d9)
		if len(config.Pending.Snapshot.Tunnels) != len(wantSnapshot.Tunnels) {
			t.Fatalf("回退分支隧道数量不符：got %d，want %d", len(config.Pending.Snapshot.Tunnels), len(wantSnapshot.Tunnels))
		}
		if config.LastAckedConfigVersion != 0 {
			t.Fatalf("无 applied 时 LastAckedConfigVersion 应为 0，got %d", config.LastAckedConfigVersion)
		}
	})

	t.Run("无 pending 时不产出 Pending", func(t *testing.T) {
		config := (ObservedConfigState{
			State: controlsession.SessionState{Applied: applied},
			Group: GroupRuntime{EffectiveIP: "127.0.0.1", Snapshot: groupSnapshot},
		}).RuntimeObservedConfig()
		if config.Pending != nil {
			t.Fatalf("期望 Pending 为空，got %#v", config.Pending)
		}
		if config.LastAckedConfigVersion != 3 {
			t.Fatalf("LastAckedConfigVersion 不符：got %d", config.LastAckedConfigVersion)
		}
	})
}

// TestProjectedSessionStatePhases 覆盖 ProjectedSessionState 的阶段投影与连接信息。
func TestProjectedSessionStatePhases(t *testing.T) {
	tunnel := testTCPEntry(10, 2000, 2000)
	snapshot := ConfigSnapshot{Version: 7, GeneratedAtMs: 700, Tunnels: []protocol.TunnelEntry{tunnel}}
	group := testGroup(7, "127.0.0.1", snapshot)

	t.Run("空指针返回零值", func(t *testing.T) {
		var session *ConcreteSessionState
		if got := session.ProjectedSessionState(nil); got.GroupID != 0 || got.SessionID != 0 {
			t.Fatalf("空指针应返回零值，got %#v", got)
		}
	})

	t.Run("未附着监听器时处于 binding", func(t *testing.T) {
		session := NewConcreteSessionState(42, group, snapshot, 1)
		state := session.ProjectedSessionState(nil)
		if state.GroupID != 7 || state.SessionID != 42 {
			t.Fatalf("会话标识不符：%#v", state)
		}
		if state.Phase != controlsession.SessionPhaseHandshaking {
			t.Fatalf("初始控制阶段应保持 handshaking，got %d", state.Phase)
		}
		if state.Conn.Attached {
			t.Fatal("未传入连接时不应标记 attached")
		}
		if len(state.Bindings) != 1 {
			t.Fatalf("应投影 1 个绑定，got %#v", state.Bindings)
		}
		binding, ok := state.Bindings[controlsession.BindingKey{Protocol: "tcp", EffectiveIP: "127.0.0.1", Port: 2000}]
		if !ok || binding.Phase != controlsession.BindingPhaseClosed {
			t.Fatalf("绑定投影不符：%#v", state.Bindings)
		}
		if state.RuntimePhase != controlsession.RuntimePhaseBinding {
			t.Fatalf("未监听时应为 binding，got %d", state.RuntimePhase)
		}
		if state.Desired == nil || state.Desired.Version != 7 {
			t.Fatalf("应回填 desired：%#v", state.Desired)
		}
	})

	t.Run("控制状态为零时回填 group 与在线阶段", func(t *testing.T) {
		session := NewConcreteSessionState(42, group, snapshot, 1)
		session.SyncControlState(controlsession.SessionState{})
		state := session.ProjectedSessionState(&recordingConn{
			local:  fakeAddr("127.0.0.1:4000"),
			remote: fakeAddr("198.51.100.1:5000"),
			connID: "conn-42",
		})
		if state.GroupID != 7 || state.SessionID != 42 {
			t.Fatalf("零控制状态下应回填 group 与会话标识：%#v", state)
		}
		if state.Phase != controlsession.SessionPhaseHandshaking {
			t.Fatalf("零控制状态会重建 NewState，阶段应为 handshaking，got %d", state.Phase)
		}
		if !state.Conn.Attached || state.Conn.ConnID != "conn-42" {
			t.Fatalf("连接信息不符：%#v", state.Conn)
		}
		if state.Desired == nil || state.Desired.Version != 7 {
			t.Fatalf("应从 Group 回填 desired：%#v", state.Desired)
		}
	})

	t.Run("阶段未知时提升为在线", func(t *testing.T) {
		session := NewConcreteSessionState(42, group, snapshot, 1)
		session.SyncControlState(controlsession.SessionState{
			GroupID:   7,
			SessionID: 42,
			Phase:     controlsession.SessionPhaseUnknown,
			Desired:   desiredPtr(testDesiredRuntime(7, 700, "127.0.0.1")),
		})
		state := session.ProjectedSessionState(nil)
		if state.Phase != controlsession.SessionPhaseOnline {
			t.Fatalf("未知阶段应提升为 online，got %d", state.Phase)
		}
		if state.RuntimePhase != controlsession.RuntimePhaseEmpty {
			t.Fatalf("无启用隧道时应为 empty，got %d", state.RuntimePhase)
		}
	})

	t.Run("监听器全部激活后进入 active", func(t *testing.T) {
		session := NewConcreteSessionState(42, group, snapshot, 1)
		if _, attached := session.AttachTunnelListeners(7, 10, []net.Listener{fakeListener{addr: fakeAddr("127.0.0.1:2000")}}, nil); !attached {
			t.Fatal("期望监听器附着成功")
		}
		state := session.ProjectedSessionState(nil)
		binding := state.Bindings[controlsession.BindingKey{Protocol: "tcp", EffectiveIP: "127.0.0.1", Port: 2000}]
		if binding.Phase != controlsession.BindingPhaseActive {
			t.Fatalf("激活的隧道绑定应为 active：%#v", binding)
		}
		if state.RuntimePhase != controlsession.RuntimePhaseActive {
			t.Fatalf("全部绑定激活应为 active，got %d", state.RuntimePhase)
		}
	})

	t.Run("监听器已启动但目标隧道缺失时进入 recovering", func(t *testing.T) {
		session := NewConcreteSessionState(42, group, snapshot, 1)
		if _, attached := session.AttachTunnelListeners(7, 99, []net.Listener{fakeListener{addr: fakeAddr("127.0.0.1:2999")}}, nil); !attached {
			t.Fatal("期望监听器附着成功")
		}
		state := session.ProjectedSessionState(nil)
		if state.RuntimePhase != controlsession.RuntimePhaseRecovering {
			t.Fatalf("监听器已启动但绑定未激活时应为 recovering，got %d", state.RuntimePhase)
		}
	})

	t.Run("冻结后进入 blocked", func(t *testing.T) {
		session := NewConcreteSessionState(42, group, snapshot, 1)
		if _, attached := session.AttachTunnelListeners(7, 10, []net.Listener{fakeListener{addr: fakeAddr("127.0.0.1:2000")}}, nil); !attached {
			t.Fatal("期望监听器附着成功")
		}
		session.FreezeTunnelRuntime()
		state := session.ProjectedSessionState(nil)
		if state.RuntimePhase != controlsession.RuntimePhaseBlocked {
			t.Fatalf("冻结后应为 blocked，got %d", state.RuntimePhase)
		}
	})

	t.Run("禁用隧道不产生绑定且阶段为空", func(t *testing.T) {
		disabledSnapshot := ConfigSnapshot{Version: 8, GeneratedAtMs: 800, Tunnels: []protocol.TunnelEntry{testDisabledEntry(10, 2000)}}
		disabledGroup := testGroup(7, "127.0.0.1", disabledSnapshot)
		session := NewConcreteSessionState(42, disabledGroup, disabledSnapshot, 1)
		state := session.ProjectedSessionState(nil)
		if len(state.Bindings) != 0 {
			t.Fatalf("禁用隧道不应产生绑定：%#v", state.Bindings)
		}
		if state.RuntimePhase != controlsession.RuntimePhaseEmpty {
			t.Fatalf("无启用隧道时应为 empty，got %d", state.RuntimePhase)
		}
	})
}

func desiredPtr(snapshot controlsession.DesiredRuntimeSnapshot) *controlsession.DesiredRuntimeSnapshot {
	return &snapshot
}
