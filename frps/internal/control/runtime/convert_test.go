package runtime

import (
	"net"
	"testing"
	"time"

	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestProtocolValueAndName(t *testing.T) {
	valueCases := []struct {
		name  string
		input string
		want  uint8
	}{
		{name: "tcp 小写", input: "tcp", want: protocol.ProtocolTCP},
		{name: "tcp 带空白大写", input: "  TCP ", want: protocol.ProtocolTCP},
		{name: "udp", input: "udp", want: protocol.ProtocolUDP},
		{name: "udp 大写", input: "UDP", want: protocol.ProtocolUDP},
		{name: "未知协议", input: "icmp", want: 0},
		{name: "空字符串", input: "", want: 0},
	}
	for _, tc := range valueCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ProtocolValue(tc.input); got != tc.want {
				t.Fatalf("ProtocolValue(%q) = %d, 期望 %d", tc.input, got, tc.want)
			}
		})
	}

	nameCases := []struct {
		name  string
		input uint8
		want  string
	}{
		{name: "tcp", input: protocol.ProtocolTCP, want: "tcp"},
		{name: "udp", input: protocol.ProtocolUDP, want: "udp"},
		{name: "零值", input: 0, want: ""},
		{name: "未知值", input: 99, want: ""},
	}
	for _, tc := range nameCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ProtocolName(tc.input); got != tc.want {
				t.Fatalf("ProtocolName(%d) = %q, 期望 %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestDesiredTunnelsFromConfigMapsFieldsAndEnabledFlag(t *testing.T) {
	enabled := enabledTunnel(t, 3, protocol.ProtocolTCP, 17443, 17443)
	enabled.LocalStart = 18443
	enabled.LocalEnd = 18443
	enabled.RatePolicy = protocol.TunnelRatePolicy{
		PolicyID:    7,
		Mode:        protocol.RatePolicyModeShared,
		DownlinkBPS: 1_000_000,
		UplinkBPS:   2_000_000,
	}
	disabled := disabledTunnel(t, 4, protocol.ProtocolUDP, 18000, 18010)

	desired := DesiredTunnelsFromConfig([]protocol.TunnelEntry{enabled, disabled})
	if len(desired) != 2 {
		t.Fatalf("期望得到 2 条目标隧道, 实际 %d", len(desired))
	}

	got := desired[0]
	if !got.Enabled || got.TunnelID != 3 || got.Protocol != "tcp" {
		t.Fatalf("启用 TCP 隧道字段错误: %#v", got)
	}
	if got.LocalHost.String() != "127.0.0.1" || got.RemoteStart != 17443 || got.LocalEnd != 18443 {
		t.Fatalf("地址与端口字段错误: %#v", got)
	}
	if got.RatePolicyID != 7 || got.RatePolicyMode != protocol.RatePolicyModeShared ||
		got.RatePolicyDownlinkBPS != 1_000_000 || got.RatePolicyUplinkBPS != 2_000_000 {
		t.Fatalf("限速策略字段错误: %#v", got)
	}
	if desired[1].Enabled {
		t.Fatalf("禁用隧道不应标记为启用: %#v", desired[1])
	}
	if desired[1].Protocol != "udp" {
		t.Fatalf("UDP 协议名错误: %q", desired[1].Protocol)
	}
}

func TestDesiredRuntimeFromGroupAndSnapshot(t *testing.T) {
	snapshot := ConfigSnapshot{
		Version:       5,
		GeneratedAtMs: 1234,
		Tunnels:       []protocol.TunnelEntry{enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)},
	}
	group := GroupRuntime{ID: 9, Name: "g", Enabled: true, EffectiveIP: "10.0.0.1", Snapshot: snapshot}

	fromGroup := DesiredRuntimeFromGroup(group)
	if fromGroup.Version != 5 || fromGroup.GeneratedAtMs != 1234 || fromGroup.EffectiveIP != "10.0.0.1" {
		t.Fatalf("按组转换结果错误: %#v", fromGroup)
	}
	if len(fromGroup.Tunnels) != 1 || fromGroup.Tunnels[0].TunnelID != 1 {
		t.Fatalf("按组转换的隧道错误: %#v", fromGroup.Tunnels)
	}

	fromSnapshot := DesiredRuntimeFromSnapshot("10.0.0.2", snapshot)
	if fromSnapshot.EffectiveIP != "10.0.0.2" || fromSnapshot.Version != 5 {
		t.Fatalf("按快照转换结果错误: %#v", fromSnapshot)
	}
}

func TestConfigSnapshotFromDesiredPreservesVersionAndTunnels(t *testing.T) {
	snapshot := ConfigSnapshotFromDesired(controlsession.DesiredRuntimeSnapshot{
		Version:       6,
		GeneratedAtMs: 99,
		EffectiveIP:   "10.0.0.3",
		Tunnels: []controlsession.DesiredTunnelRuntime{{
			TunnelID:    2,
			TunnelName:  "web",
			Protocol:    "tcp",
			Enabled:     true,
			RemoteStart: 9000,
			RemoteEnd:   9000,
			LocalHost:   mustHost(t, "127.0.0.1"),
			LocalStart:  80,
			LocalEnd:    80,
		}},
	})

	if snapshot.Version != 6 || snapshot.GeneratedAtMs != 99 {
		t.Fatalf("版本字段错误: %#v", snapshot)
	}
	if len(snapshot.Tunnels) != 1 || snapshot.Tunnels[0].TunnelID != 2 {
		t.Fatalf("隧道字段错误: %#v", snapshot.Tunnels)
	}
	if snapshot.Tunnels[0].TunnelFlags&protocol.TunnelFlagEnabled == 0 {
		t.Fatalf("启用标记丢失: %#v", snapshot.Tunnels[0])
	}
}

func TestConfigTunnelsFromDesiredRangeFlagsAndZeroValues(t *testing.T) {
	tunnels := ConfigTunnelsFromDesired([]controlsession.DesiredTunnelRuntime{
		{
			TunnelID:    1,
			Protocol:    "tcp",
			Enabled:     false,
			RemoteStart: 1000,
			RemoteEnd:   1000,
			LocalHost:   mustHost(t, "127.0.0.1"),
			LocalStart:  80,
			LocalEnd:    80,
		},
		{
			TunnelID:    2,
			Protocol:    "udp",
			Enabled:     true,
			RemoteStart: 2000,
			RemoteEnd:   2005,
			LocalHost:   mustHost(t, "example.com"),
			LocalStart:  80,
			LocalEnd:    80,
		},
		{
			TunnelID:    3,
			Protocol:    "tcp",
			Enabled:     true,
			RemoteStart: 3000,
			RemoteEnd:   3000,
			LocalHost:   protocol.Host{}, // 直接使用零值主机，转换不再解析字符串
			LocalStart:  80,
			LocalEnd:    90,
		},
	})

	if len(tunnels) != 3 {
		t.Fatalf("期望 3 条隧道, 实际 %d", len(tunnels))
	}
	if tunnels[0].TunnelFlags&protocol.TunnelFlagEnabled != 0 {
		t.Fatalf("禁用隧道不应带启用标记: %#v", tunnels[0])
	}
	if tunnels[0].TunnelFlags&protocol.TunnelFlagRange != 0 {
		t.Fatalf("单端口隧道不应带范围标记: %#v", tunnels[0])
	}
	if tunnels[1].TunnelFlags&protocol.TunnelFlagRange == 0 {
		t.Fatalf("远程端口范围应带范围标记: %#v", tunnels[1])
	}
	if tunnels[1].Protocol != protocol.ProtocolUDP || tunnels[1].LocalHost.String() != "example.com" {
		t.Fatalf("UDP/域名转换错误: %#v", tunnels[1])
	}
	if tunnels[2].TunnelFlags&protocol.TunnelFlagRange == 0 {
		t.Fatalf("本地端口范围应带范围标记: %#v", tunnels[2])
	}
	if tunnels[2].LocalHost.Type != 0 {
		t.Fatalf("零值主机应保持零值: %#v", tunnels[2].LocalHost)
	}
}

func TestDesiredSnapshotHasEnabledTunnels(t *testing.T) {
	cases := []struct {
		name     string
		snapshot controlsession.DesiredRuntimeSnapshot
		want     bool
	}{
		{name: "空快照", snapshot: controlsession.DesiredRuntimeSnapshot{}, want: false},
		{name: "只有禁用隧道", snapshot: controlsession.DesiredRuntimeSnapshot{Tunnels: []controlsession.DesiredTunnelRuntime{{Enabled: false}}}, want: false},
		{name: "存在启用隧道", snapshot: controlsession.DesiredRuntimeSnapshot{Tunnels: []controlsession.DesiredTunnelRuntime{{Enabled: false}, {Enabled: true}}}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DesiredSnapshotHasEnabledTunnels(tc.snapshot); got != tc.want {
				t.Fatalf("结果 = %v, 期望 %v", got, tc.want)
			}
		})
	}
}

func TestSessionReadTimeoutUsesMinimumFloor(t *testing.T) {
	cases := []struct {
		name      string
		heartbeat time.Duration
		minimum   time.Duration
		want      time.Duration
	}{
		{name: "三倍心跳高于下限", heartbeat: 2 * time.Second, minimum: 5 * time.Second, want: 6 * time.Second},
		{name: "三倍心跳低于下限", heartbeat: time.Second, minimum: 5 * time.Second, want: 5 * time.Second},
		{name: "零心跳取最小值", heartbeat: 0, minimum: 3 * time.Second, want: 3 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SessionReadTimeout(tc.heartbeat, tc.minimum); got != tc.want {
				t.Fatalf("结果 = %v, 期望 %v", got, tc.want)
			}
		})
	}
}

func TestRuntimeSnapshotForGroupAndEmptySnapshot(t *testing.T) {
	tunnels := []protocol.TunnelEntry{enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)}
	snapshot := ConfigSnapshot{Version: 3, Tunnels: tunnels}

	enabled := RuntimeSnapshotForGroup(GroupRuntime{Enabled: true, Snapshot: snapshot})
	if len(enabled.Tunnels) != 1 || enabled.Version != 3 {
		t.Fatalf("启用组应保留隧道: %#v", enabled)
	}

	disabled := RuntimeSnapshotForGroup(GroupRuntime{Enabled: false, Snapshot: snapshot})
	if len(disabled.Tunnels) != 0 {
		t.Fatalf("禁用组不应保留隧道: %#v", disabled)
	}
	if disabled.Version != 3 {
		t.Fatalf("清空隧道不应改变版本: %#v", disabled)
	}

	emptied := EmptyConfigSnapshot(snapshot)
	if len(emptied.Tunnels) != 0 || emptied.Version != 3 {
		t.Fatalf("空快照应只清空隧道并保留版本: %#v", emptied)
	}
}

func TestRecoveryModeForSnapshot(t *testing.T) {
	nonEmpty := ConfigSnapshot{Tunnels: []protocol.TunnelEntry{enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)}}
	cases := []struct {
		name     string
		snapshot ConfigSnapshot
		pending  observe.RecoveryMode
		applied  observe.RecoveryMode
	}{
		{name: "空配置", snapshot: ConfigSnapshot{}, pending: observe.RecoveryModePendingEmptyConfig, applied: observe.RecoveryModeEmptyConfig},
		{name: "非空配置", snapshot: nonEmpty, pending: observe.RecoveryModePendingFullConfig, applied: observe.RecoveryModeRunning},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PendingRecoveryModeForSnapshot(tc.snapshot); got != tc.pending {
				t.Fatalf("待定恢复模式 = %q, 期望 %q", got, tc.pending)
			}
			if got := AppliedRecoveryModeForSnapshot(tc.snapshot); got != tc.applied {
				t.Fatalf("已应用恢复模式 = %q, 期望 %q", got, tc.applied)
			}
		})
	}
}

func TestSameConfigSnapshotComparisons(t *testing.T) {
	base := ConfigSnapshot{
		Version:       2,
		GeneratedAtMs: 100,
		Tunnels:       []protocol.TunnelEntry{enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)},
	}

	if !SamePushedConfigSnapshot(base, base) {
		t.Fatal("相同快照应判定为相同")
	}
	versionChanged := base
	versionChanged.Version = 3
	if SamePushedConfigSnapshot(base, versionChanged) {
		t.Fatal("版本不同不应判定为相同")
	}
	generatedChanged := base
	generatedChanged.GeneratedAtMs = 101
	if SamePushedConfigSnapshot(base, generatedChanged) {
		t.Fatal("生成时间不同不应判定为相同")
	}
	tunnelChanged := base
	tunnelChanged.Tunnels = []protocol.TunnelEntry{enabledTunnel(t, 1, protocol.ProtocolTCP, 8001, 8001)}
	if SamePushedConfigSnapshot(base, tunnelChanged) {
		t.Fatal("隧道不同不应判定为相同")
	}
	if SameRuntimeSnapshot(base, versionChanged) != true {
		t.Fatal("运行时快照比较不应受版本号影响")
	}
	if SameRuntimeSnapshot(base, tunnelChanged) {
		t.Fatal("隧道不同应判定为运行时快照不同")
	}
}

func TestSameTunnelEntriesAndEntry(t *testing.T) {
	left := enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8010)
	right := left
	right.TunnelFlags |= protocol.TunnelFlagRange // 范围标记不参与相等比较

	if !SameTunnelEntries(nil, []protocol.TunnelEntry{}) {
		t.Fatal("nil 与空切片应判定为相同")
	}
	if !SameTunnelEntries([]protocol.TunnelEntry{left}, []protocol.TunnelEntry{right}) {
		t.Fatal("仅范围标记不同应判定为相同")
	}
	if SameTunnelEntries([]protocol.TunnelEntry{left}, nil) {
		t.Fatal("长度不同不应判定为相同")
	}

	changed := left
	changed.Revision = 2
	if SameTunnelEntry(left, changed) {
		t.Fatal("修订号不同不应判定为相同")
	}
	changed = left
	changed.RatePolicy = protocol.TunnelRatePolicy{PolicyID: 3}
	if SameTunnelEntry(left, changed) {
		t.Fatal("限速策略不同不应判定为相同")
	}
}

func TestSameHost(t *testing.T) {
	cases := []struct {
		name  string
		left  protocol.Host
		right protocol.Host
		want  bool
	}{
		{name: "相同 IPv4", left: protocol.Host{Type: protocol.HostTypeIPv4, IP: net.IPv4(127, 0, 0, 1)}, right: protocol.Host{Type: protocol.HostTypeIPv4, IP: net.IPv4(127, 0, 0, 1)}, want: true},
		{name: "不同 IPv4", left: protocol.Host{Type: protocol.HostTypeIPv4, IP: net.IPv4(127, 0, 0, 1)}, right: protocol.Host{Type: protocol.HostTypeIPv4, IP: net.IPv4(127, 0, 0, 2)}, want: false},
		{name: "相同域名", left: protocol.Host{Type: protocol.HostTypeDNS, Name: "example.com"}, right: protocol.Host{Type: protocol.HostTypeDNS, Name: "example.com"}, want: true},
		{name: "不同域名", left: protocol.Host{Type: protocol.HostTypeDNS, Name: "a.example"}, right: protocol.Host{Type: protocol.HostTypeDNS, Name: "b.example"}, want: false},
		{name: "类型不同", left: protocol.Host{Type: protocol.HostTypeDNS, Name: "example.com"}, right: protocol.Host{Type: protocol.HostTypeIPv4, IP: net.IPv4(1, 2, 3, 4)}, want: false},
		{name: "零值主机", left: protocol.Host{}, right: protocol.Host{}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SameHost(tc.left, tc.right); got != tc.want {
				t.Fatalf("结果 = %v, 期望 %v", got, tc.want)
			}
		})
	}
}
