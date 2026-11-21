package observe

import (
	"syscall"
	"testing"

	controlruntime "github.com/zightch/frp/frps/internal/control/runtime"
	controlruntimestate "github.com/zightch/frp/frps/internal/control/runtime/state"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/testsupport"
)

func TestBuildProjectsAndSortsConstructedState(t *testing.T) {
	groups := []controlruntime.GroupRuntime{
		{
			ID:          2,
			Name:        "group-b",
			Enabled:     true,
			EffectiveIP: "127.0.0.1",
			Snapshot: controlruntime.ConfigSnapshot{
				Version: 1,
				Tunnels: []protocol.TunnelEntry{
					tunnel(9, protocol.ProtocolTCP, 22000, true),
				},
			},
		},
		{
			ID:          1,
			Name:        "group-a",
			Enabled:     true,
			EffectiveIP: "127.0.0.1",
			Snapshot: controlruntime.ConfigSnapshot{
				Version: 2,
				Tunnels: []protocol.TunnelEntry{
					tunnel(4, protocol.ProtocolTCP, 22000, true),
					tunnel(3, protocol.ProtocolTCP, 23000, false),
					tunnel(2, protocol.ProtocolUDP, 24000, true),
					tunnel(1, protocol.ProtocolTCP, 25000, true),
				},
			},
		},
	}
	sessions := []controlruntime.SessionSnapshot{
		{
			GroupID:   2,
			SessionID: 20,
			Config: controlruntimestate.ObservedConfigState{
				State: controlsession.NewState(2, 20),
				Group: groups[0],
			},
			State: controlsession.NewState(2, 20),
			Runtime: controlruntime.ObservedState{
				ListenersStarted: true,
				Generation:       1,
				ActiveTunnelIDs:  map[uint32]struct{}{9: {}},
				AttachedListeners: []controlruntime.ObservedListener{
					{TunnelID: 9, Protocol: "tcp", BindIP: "127.0.0.1", Port: 22000},
				},
				Connections: []controlruntime.ObservedConnection{
					{ConnectionID: 3, Kind: "tcp_stream", Protocol: "tcp", TunnelID: 9, RemotePort: 22000},
				},
			},
		},
		{
			GroupID:   1,
			SessionID: 10,
			Config: controlruntimestate.ObservedConfigState{
				State: controlsession.NewState(1, 10),
				Group: groups[1],
			},
			State: controlsession.NewState(1, 10),
			Runtime: controlruntime.ObservedState{
				ListenersStarted: true,
				Generation:       2,
				ActiveTunnelIDs:  map[uint32]struct{}{1: {}},
				AttachedListeners: []controlruntime.ObservedListener{
					{TunnelID: 1, Protocol: "tcp", BindIP: "127.0.0.1", Port: 25000},
				},
				Connections: []controlruntime.ObservedConnection{
					{ConnectionID: 2, Kind: "udp_session", Protocol: "udp", TunnelID: 2, RemotePort: 24000},
					{ConnectionID: 1, Kind: "tcp_stream", Protocol: "tcp", TunnelID: 1, RemotePort: 25000},
				},
			},
		},
	}

	state := Build(Input{
		Lifecycle: LifecycleSnapshot{
			ControlListenerOpen: true,
		},
		GroupSlots: map[int64]uint64{2: 20, 1: 10},
		Sessions:   sessions,
		Groups:     groups,
		RuntimeIssues: map[int64]controlruntime.RuntimeIssue{
			2: {
				Reason: `生效 IP "127.0.0.2" 当前不存在于本机，无法启动监听`,
				Kind:   controlruntime.RuntimeIssueKindEffectiveIPNotLocal,
			},
		},
	})

	if !state.ControlListenerOpen || len(state.GroupSlots) != 2 {
		t.Fatalf("unexpected lifecycle projection: %#v", state)
	}
	if len(state.Sessions) != 2 || state.Sessions[0].GroupID != 1 || state.Sessions[1].GroupID != 2 {
		t.Fatalf("sessions were not sorted by group/session: %#v", state.Sessions)
	}
	if len(state.Tunnels) != 5 {
		t.Fatalf("expected all tunnels to be projected, got %#v", state.Tunnels)
	}
	assertTunnel(t, state.Tunnels[0], 1, 1, "", "启用")
	assertTunnel(t, state.Tunnels[1], 1, 2, "effective_ip_not_local", "异常")
	assertTunnel(t, state.Tunnels[2], 1, 3, "", "禁用")
	assertTunnel(t, state.Tunnels[3], 1, 4, "", "启用")
	assertTunnel(t, state.Tunnels[4], 2, 9, "", "启用")
	if len(state.Listeners) != 2 || state.Listeners[0].GroupID != 1 || state.Listeners[1].GroupID != 2 {
		t.Fatalf("listeners were not projected and sorted: %#v", state.Listeners)
	}
	if len(state.MissingListeners) != 2 {
		t.Fatalf("expected missing listener projection for non-listening enabled tunnels, got %#v", state.MissingListeners)
	}
	if len(state.Connections) != 3 || state.Connections[0].GroupID != 1 || state.Connections[0].ConnectionID != 1 {
		t.Fatalf("connections were not projected and sorted: %#v", state.Connections)
	}
}

func TestRuntimeIssueKindReadsStoredKind(t *testing.T) {
	cases := []struct {
		name  string
		issue controlruntime.RuntimeIssue
		want  string
	}{
		{name: "空问题", issue: controlruntime.RuntimeIssue{}, want: ""},
		{name: "生效 IP 无效", issue: controlruntime.RuntimeIssue{Kind: controlruntime.RuntimeIssueKindEffectiveIPInvalid}, want: "effective_ip_invalid"},
		{name: "生效 IP 非本机", issue: controlruntime.RuntimeIssue{Kind: controlruntime.RuntimeIssueKindEffectiveIPNotLocal}, want: "effective_ip_not_local"},
		{name: "端口冲突", issue: controlruntime.RuntimeIssue{Kind: controlruntime.RuntimeIssueKindBindConflict}, want: "runtime_bind_conflict"},
		{name: "监听失败", issue: controlruntime.RuntimeIssue{Kind: controlruntime.RuntimeIssueKindBindError}, want: "runtime_bind_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RuntimeIssueKind(tc.issue); got != tc.want {
				t.Fatalf("RuntimeIssueKind(%#v) = %q, want %q", tc.issue, got, tc.want)
			}
		})
	}
}

func TestRuntimeIssueKindIgnoresChineseReasonText(t *testing.T) {
	store := controlruntime.NewIssueStore()

	// 真实的端口冲突错误在记录时由结构化错误判定一次。
	store.RecordForConfig(1, 1, "listen tcp: address already in use", controlruntime.IssueKindForError(syscall.EADDRINUSE))
	if got := RuntimeIssueKind(store.Snapshot()[1]); got != "runtime_bind_conflict" {
		t.Fatalf("端口冲突错误应记录为冲突分类, 实际 %q", got)
	}

	// 反例：文案包含“端口冲突”，但记录的分类不是冲突，观测必须保持记录值。
	store.RecordForConfig(2, 1, "端口冲突: bind tcp 10002", controlruntime.RuntimeIssueKindBindError)
	if got := RuntimeIssueKind(store.Snapshot()[2]); got != "runtime_bind_error" {
		t.Fatalf("中文文案不应参与分类判定, 实际 %q", got)
	}
}

func tunnel(id uint32, proto uint8, port uint16, enabled bool) protocol.TunnelEntry {
	entry := protocol.TunnelEntry{
		TunnelID:    id,
		Protocol:    proto,
		RemoteStart: port,
		RemoteEnd:   port,
	}
	if enabled {
		entry.TunnelFlags = protocol.TunnelFlagEnabled
	}
	return entry
}

func assertTunnel(t *testing.T, tunnel testsupport.TunnelObservedState, groupID int64, tunnelID uint32, runtimeKind, finalStatus string) {
	t.Helper()
	if tunnel.GroupID != groupID ||
		tunnel.TunnelID != tunnelID ||
		tunnel.RuntimeKind != runtimeKind ||
		tunnel.FinalStatus != finalStatus {
		t.Fatalf("unexpected tunnel projection: %#v", tunnel)
	}
}
