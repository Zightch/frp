package runtime

import (
	"testing"

	controlruntimestate "github.com/zightch/frp/frps/internal/control/runtime/state"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func sampleSessionSnapshot(t *testing.T) SessionSnapshot {
	t.Helper()
	tunnels := []protocol.TunnelEntry{
		enabledTunnel(t, 1, protocol.ProtocolTCP, 8080, 8080),
		enabledTunnel(t, 2, protocol.ProtocolTCP, 9000, 9002),
		disabledTunnel(t, 3, protocol.ProtocolUDP, 7000, 7000),
	}
	return SessionSnapshot{
		GroupID:   11,
		SessionID: 22,
		Config: controlruntimestate.ObservedConfigState{
			Group: GroupRuntime{
				ID:          11,
				Name:        "group-a",
				Enabled:     true,
				EffectiveIP: "10.0.0.1",
				Snapshot:    ConfigSnapshot{Version: 3, Tunnels: tunnels},
			},
			State: controlsession.SessionState{
				Applied: &controlsession.AppliedRuntimeSnapshot{
					Snapshot: controlsession.DesiredRuntimeSnapshot{Version: 2},
				},
				Pending: &controlsession.PendingConfigPush{
					RequestID: 9,
					Snapshot: controlsession.DesiredRuntimeSnapshot{
						Version:     4,
						EffectiveIP: "10.0.0.9",
						Tunnels:     []controlsession.DesiredTunnelRuntime{{TunnelID: 1, Protocol: "tcp", Enabled: true}},
					},
				},
			},
		},
		RecoveryMode: observe.RecoveryModeListenerRecovery,
		Runtime: ObservedState{
			ListenersStarted:      true,
			Generation:            5,
			AttachedConfigVersion: 4,
			ActiveTunnelIDs:       map[uint32]struct{}{1: {}},
			ActiveStreamCount:     2,
			ActiveUDPSessionCount: 1,
			AttachedListeners: []ObservedListener{
				{TunnelID: 1, Protocol: "tcp", BindIP: "0.0.0.0", Port: 8080},
				{TunnelID: 2, Protocol: "tcp", BindIP: "0.0.0.0", Port: 9001},
			},
			Connections: []ObservedConnection{{
				ConnectionID:   100,
				Kind:           "tcp_stream",
				Protocol:       "tcp",
				TunnelID:       1,
				RemotePort:     8080,
				ClientAddr:     "1.2.3.4:5555",
				OpenedAtMs:     1000,
				LastActiveAtMs: 2000,
				IdleTimeoutMs:  3000,
			}},
		},
	}
}

func TestNewRuntimeSessionTargetProjectsSnapshot(t *testing.T) {
	target := NewRuntimeSessionTarget(sampleSessionSnapshot(t))

	if target.ID != (RuntimeSessionTargetID{GroupID: 11, SessionID: 22}) {
		t.Fatalf("会话 ID 错误: %#v", target.ID)
	}
	if target.EffectiveIP != "10.0.0.1" || target.Snapshot.Version != 3 {
		t.Fatalf("生效 IP/快照版本错误: %#v", target)
	}
	if target.LastAckedVersion != 2 {
		t.Fatalf("最后确认版本错误: %d", target.LastAckedVersion)
	}
	if target.Pending == nil || target.Pending.RequestID != 9 || target.Pending.Snapshot.Version != 4 || target.Pending.EffectiveIP != "10.0.0.9" {
		t.Fatalf("待定配置投影错误: %#v", target.Pending)
	}
	if target.RuntimeGeneration != 5 || !target.ListenersStarted || target.ActiveStreamCount != 2 || target.ActiveUDPCount != 1 {
		t.Fatalf("运行时字段投影错误: %#v", target)
	}
	if _, ok := target.ActiveTunnelIDs[1]; !ok || len(target.ActiveTunnelIDs) != 1 {
		t.Fatalf("活动隧道集合错误: %#v", target.ActiveTunnelIDs)
	}

	if len(target.Listeners) != 2 {
		t.Fatalf("监听器数量错误: %d", len(target.Listeners))
	}
	first := target.Listeners[0]
	if first.ID != (RuntimeTunnelTargetID{GroupID: 11, SessionID: 22, TunnelID: 1}) {
		t.Fatalf("监听器 ID 错误: %#v", first.ID)
	}
	if first.ConfigVersion != 4 || first.Kind != "tcp" || first.Port != 8080 {
		t.Fatalf("监听器字段错误: %#v", first)
	}
	if len(target.ListenersByTunnel[2]) != 1 {
		t.Fatalf("按隧道索引监听器错误: %#v", target.ListenersByTunnel)
	}

	// 隧道 2 只监听了 9001，缺失端口应为 9000 与 9002；禁用的隧道 3 不应出现。
	if len(target.MissingListeners) != 1 {
		t.Fatalf("缺失监听器数量错误: %#v", target.MissingListeners)
	}
	missing := target.MissingListeners[0]
	if missing.ID.TunnelID != 2 || missing.Protocol != "tcp" {
		t.Fatalf("缺失监听器字段错误: %#v", missing)
	}
	if len(missing.MissingPorts) != 2 || missing.MissingPorts[0] != 9000 || missing.MissingPorts[1] != 9002 {
		t.Fatalf("缺失端口错误: %#v", missing.MissingPorts)
	}
	if byTunnel, ok := target.MissingByTunnel[2]; !ok || len(byTunnel.MissingPorts) != 2 {
		t.Fatalf("按隧道索引缺失端口错误: %#v", target.MissingByTunnel)
	}

	if len(target.Connections) != 1 {
		t.Fatalf("连接数量错误: %d", len(target.Connections))
	}
	conn := target.Connections[0]
	if conn.ID != (RuntimeConnectionTargetID{GroupID: 11, SessionID: 22, ConnectionID: 100, Kind: "tcp_stream"}) {
		t.Fatalf("连接 ID 错误: %#v", conn.ID)
	}
	if conn.TunnelID != 1 || conn.RemotePort != 8080 || conn.ClientAddr != "1.2.3.4:5555" || conn.IdleTimeoutMs != 3000 {
		t.Fatalf("连接字段错误: %#v", conn)
	}
}

func TestBuildRuntimeMissingListenerTargets(t *testing.T) {
	id := RuntimeSessionTargetID{GroupID: 7, SessionID: 8}
	listeners := func(entries ...RuntimeListenerTarget) map[uint32][]RuntimeListenerTarget {
		result := make(map[uint32][]RuntimeListenerTarget)
		for _, entry := range entries {
			result[entry.ID.TunnelID] = append(result[entry.ID.TunnelID], entry)
		}
		return result
	}

	cases := []struct {
		name      string
		tunnels   []protocol.TunnelEntry
		listeners map[uint32][]RuntimeListenerTarget
		want      map[uint32][]uint16
	}{
		{
			name:      "禁用隧道不参与缺失计算",
			tunnels:   []protocol.TunnelEntry{disabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)},
			listeners: nil,
			want:      nil,
		},
		{
			name:      "单端口全部缺失",
			tunnels:   []protocol.TunnelEntry{enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)},
			listeners: nil,
			want:      map[uint32][]uint16{1: {8000}},
		},
		{
			name:    "范围端口部分缺失",
			tunnels: []protocol.TunnelEntry{enabledTunnel(t, 2, protocol.ProtocolTCP, 9000, 9003)},
			listeners: listeners(RuntimeListenerTarget{
				ID:   RuntimeTunnelTargetID{GroupID: 7, SessionID: 8, TunnelID: 2},
				Port: 9001,
			}),
			want: map[uint32][]uint16{2: {9000, 9002, 9003}},
		},
		{
			name:    "范围端口全部存在",
			tunnels: []protocol.TunnelEntry{enabledTunnel(t, 3, protocol.ProtocolTCP, 9100, 9101)},
			listeners: listeners(
				RuntimeListenerTarget{ID: RuntimeTunnelTargetID{TunnelID: 3}, Port: 9100},
				RuntimeListenerTarget{ID: RuntimeTunnelTargetID{TunnelID: 3}, Port: 9101},
			),
			want: nil,
		},
		{
			name: "多条隧道混合",
			tunnels: []protocol.TunnelEntry{
				enabledTunnel(t, 4, protocol.ProtocolUDP, 9200, 9200),
				enabledTunnel(t, 5, protocol.ProtocolTCP, 9300, 9301),
				disabledTunnel(t, 6, protocol.ProtocolTCP, 9400, 9400),
			},
			listeners: listeners(RuntimeListenerTarget{ID: RuntimeTunnelTargetID{TunnelID: 5}, Port: 9300}),
			want:      map[uint32][]uint16{4: {9200}, 5: {9301}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildRuntimeMissingListenerTargets(id, tc.tunnels, tc.listeners)
			if len(got) != len(tc.want) {
				t.Fatalf("缺失目标数量 = %d, 期望 %d: %#v", len(got), len(tc.want), got)
			}
			for _, target := range got {
				wantPorts, ok := tc.want[target.ID.TunnelID]
				if !ok {
					t.Fatalf("出现未预期的缺失隧道 %d: %#v", target.ID.TunnelID, got)
				}
				if target.ID.GroupID != id.GroupID || target.ID.SessionID != id.SessionID {
					t.Fatalf("缺失目标会话 ID 错误: %#v", target.ID)
				}
				if len(target.MissingPorts) != len(wantPorts) {
					t.Fatalf("隧道 %d 缺失端口 = %#v, 期望 %#v", target.ID.TunnelID, target.MissingPorts, wantPorts)
				}
				for i := range wantPorts {
					if target.MissingPorts[i] != wantPorts[i] {
						t.Fatalf("隧道 %d 缺失端口 = %#v, 期望 %#v", target.ID.TunnelID, target.MissingPorts, wantPorts)
					}
				}
			}
		})
	}
}

func TestNewRuntimeSnapshotIndexSkipsInvalidSessions(t *testing.T) {
	sessions := []SessionSnapshot{
		{GroupID: 1, SessionID: 10},
		{GroupID: 2, SessionID: 0},
		{GroupID: 0, SessionID: 20},
		{GroupID: 3, SessionID: 30},
	}
	index := NewRuntimeSnapshotIndex(sessions)

	if got := index.SessionsList(); len(got) != 2 {
		t.Fatalf("有效会话数量 = %d, 期望 2: %#v", len(got), got)
	}
	if got, ok := index.Session(1); !ok || got.ID.SessionID != 10 {
		t.Fatalf("按组查询会话失败: %#v, %v", got, ok)
	}
	if got, ok := index.SessionByID(RuntimeSessionTargetID{GroupID: 3, SessionID: 30}); !ok || got.ID.GroupID != 3 {
		t.Fatalf("按 ID 查询会话失败: %#v, %v", got, ok)
	}
	if _, ok := index.Session(2); ok {
		t.Fatal("SessionID 为 0 的会话不应被索引")
	}
	if _, ok := index.Session(0); ok {
		t.Fatal("GroupID 为 0 的会话不应被索引")
	}
}

func TestRuntimeSnapshotIndexSelectNonListeningEnabledTunnels(t *testing.T) {
	tunnels := []protocol.TunnelEntry{
		enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000),
		enabledTunnel(t, 2, protocol.ProtocolTCP, 8001, 8001),
		disabledTunnel(t, 3, protocol.ProtocolTCP, 8002, 8002),
	}
	index := NewRuntimeSnapshotIndex([]SessionSnapshot{{
		GroupID:   1,
		SessionID: 10,
		Config: controlruntimestate.ObservedConfigState{
			Group: GroupRuntime{ID: 1, Enabled: true, Snapshot: ConfigSnapshot{Tunnels: tunnels}},
		},
		Runtime: ObservedState{ActiveTunnelIDs: map[uint32]struct{}{1: {}}},
	}})

	// 禁用组没有待启动隧道。
	if got := index.SelectNonListeningEnabledTunnels(GroupRuntime{ID: 1, Enabled: false, Snapshot: ConfigSnapshot{Tunnels: tunnels}}); len(got) != 0 {
		t.Fatalf("禁用组应返回空, 实际 %#v", got)
	}

	// 没有会话时返回全部启用隧道。
	noSession := index.SelectNonListeningEnabledTunnels(GroupRuntime{ID: 99, Enabled: true, Snapshot: ConfigSnapshot{Tunnels: tunnels}})
	if len(noSession) != 2 || noSession[0].TunnelID != 1 || noSession[1].TunnelID != 2 {
		t.Fatalf("无会话时应返回全部启用隧道, 实际 %#v", noSession)
	}

	// 有会话时排除活动隧道，并跳过禁用隧道。
	withSession := index.SelectNonListeningEnabledTunnels(GroupRuntime{ID: 1, Enabled: true, Snapshot: ConfigSnapshot{Tunnels: tunnels}})
	if len(withSession) != 1 || withSession[0].TunnelID != 2 {
		t.Fatalf("应只返回未监听且启用的隧道, 实际 %#v", withSession)
	}
}

func TestRuntimeSnapshotIndexSelectTunnelsProjectsIssueAndListeners(t *testing.T) {
	tunnels := []protocol.TunnelEntry{
		enabledTunnel(t, 1, protocol.ProtocolTCP, 8080, 8080),
		enabledTunnel(t, 2, protocol.ProtocolTCP, 9000, 9002),
	}
	index := NewRuntimeSnapshotIndex([]SessionSnapshot{{
		GroupID:   1,
		SessionID: 10,
		Config: controlruntimestate.ObservedConfigState{
			Group: GroupRuntime{ID: 1, Enabled: true, Snapshot: ConfigSnapshot{Version: 3, Tunnels: tunnels}},
		},
		Runtime: ObservedState{
			Generation:            4,
			AttachedConfigVersion: 3,
			ActiveTunnelIDs:       map[uint32]struct{}{1: {}},
			AttachedListeners:     []ObservedListener{{TunnelID: 1, Protocol: "tcp", BindIP: "0.0.0.0", Port: 8080}},
		},
	}})

	group := GroupRuntime{ID: 1, Snapshot: ConfigSnapshot{Version: 3, Tunnels: tunnels}}
	targets := index.SelectTunnels(
		[]GroupRuntime{group, {ID: 2, Snapshot: ConfigSnapshot{Tunnels: []protocol.TunnelEntry{enabledTunnel(t, 9, protocol.ProtocolUDP, 7000, 7000)}}}},
		map[int64]RuntimeIssue{1: {Reason: "  bind failed  ", Kind: "issue"}},
		func(tunnel protocol.TunnelEntry, reason string) (string, string) {
			if reason == "" {
				return "running", ""
			}
			return "failed", "status:" + reason
		},
		func(issue RuntimeIssue) string {
			if issue.Kind == "" {
				return "none"
			}
			return string(issue.Kind)
		},
	)

	if len(targets) != 3 {
		t.Fatalf("目标数量 = %d, 期望 3: %#v", len(targets), targets)
	}

	first := targets[0]
	if first.ID != (RuntimeTunnelTargetID{GroupID: 1, SessionID: 10, TunnelID: 1}) {
		t.Fatalf("目标 ID 错误: %#v", first.ID)
	}
	if first.RuntimeIssue != "bind failed" || first.RuntimeKind != "issue" {
		t.Fatalf("运行时问题投影错误: %#v", first)
	}
	if first.FinalStatus != "failed" || first.FinalReason != "status:bind failed" {
		t.Fatalf("最终状态投影错误: %#v", first)
	}
	if len(first.Listeners) != 1 || first.Listeners[0].Port != 8080 || first.Listeners[0].ConfigVersion != 3 {
		t.Fatalf("监听器投影错误: %#v", first.Listeners)
	}

	second := targets[1]
	if len(second.MissingPorts) != 3 || second.MissingPorts[0] != 9000 || second.MissingPorts[2] != 9002 {
		t.Fatalf("缺失端口投影错误: %#v", second.MissingPorts)
	}
	if second.RuntimeIssue != "" || second.RuntimeKind != "none" || second.FinalStatus != "running" {
		t.Fatalf("无问题隧道投影错误: %#v", second)
	}

	noSession := targets[2]
	if noSession.ID.SessionID != 0 {
		t.Fatalf("无会话目标不应带 SessionID: %#v", noSession.ID)
	}
	if len(noSession.Listeners) != 0 || len(noSession.MissingPorts) != 0 {
		t.Fatalf("无会话目标不应带监听器信息: %#v", noSession)
	}
}

func TestRuntimeSessionTargetPendingAndObservedState(t *testing.T) {
	target := NewRuntimeSessionTarget(sampleSessionSnapshot(t))
	if !target.HasPendingConfig() {
		t.Fatal("存在 RequestID 非零的待定配置时应返回 true")
	}

	observed := target.ObservedState()
	if observed.GroupID != 11 || observed.SessionID != 22 || observed.EffectiveIP != "10.0.0.1" {
		t.Fatalf("观测状态基础字段错误: %#v", observed)
	}
	if observed.SnapshotVersion != 3 || observed.SnapshotTunnelCount != 3 || observed.LastAckedConfigVersion != 2 {
		t.Fatalf("观测状态快照字段错误: %#v", observed)
	}
	if observed.RuntimeFrozen || !observed.ListenersStarted || observed.RuntimeGeneration != 5 {
		t.Fatalf("观测状态运行时字段错误: %#v", observed)
	}
	if observed.RecoveryMode != observe.RecoveryModeListenerRecovery || observed.ActiveStreams != 2 || observed.ActiveUDPSessions != 1 {
		t.Fatalf("观测状态恢复/连接字段错误: %#v", observed)
	}
	if observed.Pending == nil || observed.Pending.RequestID != 9 || observed.Pending.Version != 4 ||
		observed.Pending.TunnelCount != 1 || observed.Pending.EffectiveIP != "10.0.0.9" {
		t.Fatalf("观测状态待定字段错误: %#v", observed.Pending)
	}

	withoutPending := target
	withoutPending.Pending = nil
	if withoutPending.HasPendingConfig() {
		t.Fatal("没有待定配置时应返回 false")
	}
	if withoutPending.ObservedState().Pending != nil {
		t.Fatal("没有待定配置时观测状态不应含待定字段")
	}
}

func TestRuntimeSessionTargetObservedCollections(t *testing.T) {
	target := NewRuntimeSessionTarget(sampleSessionSnapshot(t))

	listeners := target.ObservedListeners()
	if len(listeners) != 2 || listeners[0].GroupID != 11 || listeners[0].SessionID != 22 {
		t.Fatalf("监听器观测状态错误: %#v", listeners)
	}
	if listeners[0].TunnelID != 1 || listeners[0].Port != 8080 || listeners[0].ConfigVersion != 4 || listeners[0].Kind != "tcp" {
		t.Fatalf("监听器观测字段错误: %#v", listeners[0])
	}

	missing := target.ObservedMissingListeners()
	if len(missing) != 1 || missing[0].TunnelID != 2 || missing[0].Protocol != "tcp" {
		t.Fatalf("缺失监听器观测状态错误: %#v", missing)
	}
	// 返回的端口切片应复制，修改结果不应影响原目标。
	missing[0].MissingPorts[0] = 1111
	if target.MissingListeners[0].MissingPorts[0] != 9000 {
		t.Fatalf("缺失端口应被复制, 原值被改写: %#v", target.MissingListeners[0].MissingPorts)
	}

	connections := target.ObservedConnections()
	if len(connections) != 1 || connections[0].GroupID != 11 || connections[0].SessionID != 22 {
		t.Fatalf("连接观测状态错误: %#v", connections)
	}
	if connections[0].ConnectionID != 100 || connections[0].Kind != "tcp_stream" || connections[0].Protocol != "tcp" {
		t.Fatalf("连接观测字段错误: %#v", connections[0])
	}
}

func TestRuntimeTunnelTargetObservedState(t *testing.T) {
	target := RuntimeTunnelTarget{
		ID:           RuntimeTunnelTargetID{GroupID: 1, SessionID: 2, TunnelID: 3},
		RuntimeIssue: "issue",
		RuntimeKind:  "kind",
		FinalStatus:  "failed",
		FinalReason:  "reason",
	}
	observed := target.ObservedState()
	if observed.GroupID != 1 || observed.TunnelID != 3 || observed.RuntimeIssue != "issue" ||
		observed.RuntimeKind != "kind" || observed.FinalStatus != "failed" || observed.FinalReason != "reason" {
		t.Fatalf("隧道观测状态错误: %#v", observed)
	}
}

func TestEnabledTunnelWrappers(t *testing.T) {
	tunnels := []protocol.TunnelEntry{
		enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000),
		disabledTunnel(t, 2, protocol.ProtocolTCP, 8001, 8001),
		enabledTunnel(t, 3, protocol.ProtocolTCP, 8002, 8002),
	}

	enabled := EnabledTunnels(ConfigSnapshot{Tunnels: tunnels})
	if len(enabled) != 2 || enabled[0].TunnelID != 1 || enabled[1].TunnelID != 3 {
		t.Fatalf("启用隧道过滤错误: %#v", enabled)
	}

	nonListening := SelectNonListeningEnabledTunnels(tunnels, map[uint32]struct{}{1: {}})
	if len(nonListening) != 1 || nonListening[0].TunnelID != 3 {
		t.Fatalf("未监听隧道过滤错误: %#v", nonListening)
	}
}
