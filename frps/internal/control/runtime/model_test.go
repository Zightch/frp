package runtime

import (
	"net"
	"testing"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	controlruntimestate "github.com/zightch/frp/frps/internal/control/runtime/state"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestSessionSnapshotActiveRuntimeTunnelIDs(t *testing.T) {
	active := map[uint32]struct{}{1: {}, 2: {}}
	snapshot := SessionSnapshot{Runtime: ObservedState{ActiveTunnelIDs: active}}

	got := snapshot.ActiveRuntimeTunnelIDs()
	if len(got) != 2 {
		t.Fatalf("未冻结时应返回活动隧道集合, 实际 %#v", got)
	}

	frozen := SessionSnapshot{Runtime: ObservedState{Frozen: true, ActiveTunnelIDs: active}}
	if got := frozen.ActiveRuntimeTunnelIDs(); got != nil {
		t.Fatalf("冻结时应返回 nil, 实际 %#v", got)
	}
}

func TestSessionSnapshotActiveRuntimeGroup(t *testing.T) {
	tunnels := []protocol.TunnelEntry{
		enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000),
		enabledTunnel(t, 2, protocol.ProtocolTCP, 8001, 8001),
	}
	base := SessionSnapshot{
		Config: controlruntimestate.ObservedConfigState{
			Group: GroupRuntime{
				ID:          7,
				Name:        "g",
				EffectiveIP: "10.0.0.1",
				Snapshot:    ConfigSnapshot{Version: 4, Tunnels: tunnels},
			},
		},
	}

	if _, ok := base.ActiveRuntimeGroup(); ok {
		t.Fatal("没有活动隧道时不应返回组快照")
	}

	frozen := base
	frozen.Runtime = ObservedState{Frozen: true, ActiveTunnelIDs: map[uint32]struct{}{1: {}}}
	if _, ok := frozen.ActiveRuntimeGroup(); ok {
		t.Fatal("冻结时不应返回组快照")
	}

	active := base
	active.Runtime = ObservedState{ActiveTunnelIDs: map[uint32]struct{}{1: {}}}
	group, ok := active.ActiveRuntimeGroup()
	if !ok {
		t.Fatal("存在活动隧道时应返回组快照")
	}
	if group.Group.ID != 7 || group.Group.EffectiveIP != "10.0.0.1" || group.Group.Name != "g" {
		t.Fatalf("组字段投影错误: %#v", group.Group)
	}
	if group.Snapshot.Version != 4 || len(group.Snapshot.Tunnels) != 1 || group.Snapshot.Tunnels[0].TunnelID != 1 {
		t.Fatalf("快照应只保留活动隧道: %#v", group.Snapshot)
	}
	if len(group.Group.Snapshot.Tunnels) != 1 || group.Group.Snapshot.Tunnels[0].TunnelID != 1 {
		t.Fatalf("组内快照也应同步过滤: %#v", group.Group.Snapshot)
	}

	unknown := base
	unknown.Runtime = ObservedState{ActiveTunnelIDs: map[uint32]struct{}{99: {}}}
	if _, ok := unknown.ActiveRuntimeGroup(); ok {
		t.Fatal("活动隧道不在快照中时不应返回组快照")
	}
}

func TestCloseStartedTunnelListenersClosesAll(t *testing.T) {
	tcpA := newFakeTCPListener("127.0.0.1:8000")
	tcpB := newFakeTCPListener("127.0.0.1:8001")
	udp := newFakeUDPListener("127.0.0.1:9000")

	CloseStartedTunnelListeners([]net.Listener{tcpA, tcpB}, []controlbind.UDPListener{udp})

	if !tcpA.isClosed() || !tcpB.isClosed() {
		t.Fatalf("TCP 监听器应全部关闭: a=%v b=%v", tcpA.isClosed(), tcpB.isClosed())
	}
	if !udp.isClosed() {
		t.Fatal("UDP 监听器应关闭")
	}
}
