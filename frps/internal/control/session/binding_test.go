package session

import "testing"

func TestTunnelIDForBinding(t *testing.T) {
	state := SessionState{
		Applied: &AppliedRuntimeSnapshot{
			Snapshot: DesiredRuntimeSnapshot{
				Tunnels: []DesiredTunnelRuntime{
					{TunnelID: 3, Protocol: "tcp", Enabled: true, RemoteStart: 1000, RemoteEnd: 1010},
					{TunnelID: 4, Protocol: "udp", Enabled: false, RemoteStart: 1000, RemoteEnd: 1010},
					{TunnelID: 5, Protocol: "udp", Enabled: true, RemoteStart: 2000, RemoteEnd: 2000},
				},
			},
		},
	}

	cases := []struct {
		name  string
		state SessionState
		key   BindingKey
		want  uint32
	}{
		{name: "没有已应用配置", state: SessionState{}, key: BindingKey{Protocol: "tcp", Port: 1005}, want: 0},
		{name: "范围端口起点", state: state, key: BindingKey{Protocol: "tcp", Port: 1000}, want: 3},
		{name: "范围端口中间", state: state, key: BindingKey{Protocol: "tcp", Port: 1005}, want: 3},
		{name: "范围端口终点", state: state, key: BindingKey{Protocol: "tcp", Port: 1010}, want: 3},
		{name: "协议不匹配", state: state, key: BindingKey{Protocol: "udp", Port: 1005}, want: 0},
		{name: "禁用隧道不匹配", state: state, key: BindingKey{Protocol: "udp", Port: 1005}, want: 0},
		{name: "单端口 UDP 匹配", state: state, key: BindingKey{Protocol: "udp", Port: 2000}, want: 5},
		{name: "端口越界", state: state, key: BindingKey{Protocol: "tcp", Port: 2000}, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TunnelIDForBinding(tc.state, tc.key); got != tc.want {
				t.Fatalf("绑定 %#v 映射到隧道 %d, 期望 %d", tc.key, got, tc.want)
			}
		})
	}
}
