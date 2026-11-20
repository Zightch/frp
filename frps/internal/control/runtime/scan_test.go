package runtime

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestShouldRecoverScannedActiveSessionConfig(t *testing.T) {
	nonEmpty := ConfigSnapshot{Tunnels: []protocol.TunnelEntry{enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)}}
	cases := []struct {
		name        string
		current     ConfigSnapshot
		next        ConfigSnapshot
		sameRuntime bool
		want        bool
	}{
		{name: "运行时相同不恢复", current: ConfigSnapshot{}, next: nonEmpty, sameRuntime: true, want: false},
		{name: "当前已有隧道不恢复", current: nonEmpty, next: nonEmpty, want: false},
		{name: "下一快照为空不恢复", current: ConfigSnapshot{}, next: ConfigSnapshot{}, want: false},
		{name: "当前为空且下一快照有隧道则恢复", current: ConfigSnapshot{}, next: nonEmpty, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ShouldRecoverScannedActiveSessionConfig(tc.current, tc.next, tc.sameRuntime); got != tc.want {
				t.Fatalf("结果 = %v, 期望 %v", got, tc.want)
			}
		})
	}
}

func TestCollectKnownTunnelIDs(t *testing.T) {
	groups := []GroupRuntime{
		{Snapshot: ConfigSnapshot{Tunnels: []protocol.TunnelEntry{{TunnelID: 1}, {TunnelID: 2}}}},
		{Snapshot: ConfigSnapshot{Tunnels: []protocol.TunnelEntry{{TunnelID: 3}}}},
	}
	known := CollectKnownTunnelIDs(groups)
	if len(known) != 3 {
		t.Fatalf("已知隧道数量 = %d, 期望 3: %#v", len(known), known)
	}
	for _, tunnelID := range []int64{1, 2, 3} {
		if _, ok := known[tunnelID]; !ok {
			t.Fatalf("缺少隧道 %d: %#v", tunnelID, known)
		}
	}

	empty := CollectKnownTunnelIDs(nil)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("空输入应返回空集合: %#v", empty)
	}
}

func TestGroupEffectiveIPStartErrorFormatting(t *testing.T) {
	cause := errors.New("parse failed")
	cases := []struct {
		name string
		err  *GroupEffectiveIPStartError
		want string
	}{
		{name: "nil", err: nil, want: ""},
		{name: "无效 IP", err: &GroupEffectiveIPStartError{EffectiveIP: "bad", Kind: GroupEffectiveIPStartErrorInvalid, Cause: cause}, want: `group effective_ip "bad" is invalid: parse failed`},
		{name: "非本机 IP", err: &GroupEffectiveIPStartError{EffectiveIP: "10.0.0.2", Kind: GroupEffectiveIPStartErrorNotLocal}, want: `group effective_ip "10.0.0.2" is not a current local IP`},
		{name: "未知类型无原因", err: &GroupEffectiveIPStartError{EffectiveIP: "x"}, want: `group effective_ip "x" failed`},
		{name: "未知类型有原因", err: &GroupEffectiveIPStartError{EffectiveIP: "x", Cause: cause}, want: `group effective_ip "x" failed: parse failed`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.want {
				t.Fatalf("错误文本 = %q, 期望 %q", got, tc.want)
			}
		})
	}

	wrapped := &GroupEffectiveIPStartError{EffectiveIP: "x", Cause: cause}
	if !errors.Is(wrapped, cause) {
		t.Fatal("Unwrap 应返回底层原因")
	}
	var nilErr *GroupEffectiveIPStartError
	if nilErr.Unwrap() != nil {
		t.Fatal("nil 错误的 Unwrap 应返回 nil")
	}
}

func TestBuildGroupEffectiveIPRuntimeReason(t *testing.T) {
	group := GroupRuntime{EffectiveIP: "10.0.0.1"}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "类型化非本机错误使用组生效 IP",
			err:  &GroupEffectiveIPStartError{EffectiveIP: "10.0.0.2", Kind: GroupEffectiveIPStartErrorNotLocal},
			want: `生效 IP "10.0.0.1" 当前不存在于本机，无法启动监听`,
		},
		{
			name: "类型化无效错误",
			err:  &GroupEffectiveIPStartError{EffectiveIP: "bad", Kind: GroupEffectiveIPStartErrorInvalid},
			want: `生效 IP "10.0.0.1" 无效，无法启动监听`,
		},
		{
			name: "按文本识别非本机错误",
			err:  errors.New("NOT A CURRENT LOCAL IP"),
			want: `生效 IP "10.0.0.1" 当前不存在于本机，无法启动监听`,
		},
		{
			name: "按文本识别无效错误",
			err:  errors.New("address is invalid"),
			want: `生效 IP "10.0.0.1" 无效，无法启动监听`,
		},
		{
			name: "其他错误保留原始信息",
			err:  errors.New("socket busy"),
			want: `生效 IP "10.0.0.1" 无法启动监听: socket busy`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := BuildGroupEffectiveIPRuntimeReason(group, tc.err); got != tc.want {
				t.Fatalf("原因 = %q, 期望 %q", got, tc.want)
			}
		})
	}
}

func TestBuildInitialStartupRejectedReason(t *testing.T) {
	group := GroupRuntime{EffectiveIP: "10.0.0.1"}
	cases := []struct {
		name     string
		err      error
		want     string
		wantBool bool
	}{
		{
			name:     "非本机 IP 可拒绝",
			err:      &GroupEffectiveIPStartError{EffectiveIP: "10.0.0.2", Kind: GroupEffectiveIPStartErrorNotLocal},
			want:     `生效 IP "10.0.0.1" 当前不存在于本机，请联系管理员解决`,
			wantBool: true,
		},
		{
			name:     "无效 IP 可拒绝",
			err:      &GroupEffectiveIPStartError{EffectiveIP: "bad", Kind: GroupEffectiveIPStartErrorInvalid},
			want:     `生效 IP "10.0.0.1" 无效，请联系管理员解决`,
			wantBool: true,
		},
		{
			name:     "包装后的类型化错误仍可拒绝",
			err:      fmt.Errorf("start: %w", &GroupEffectiveIPStartError{EffectiveIP: "10.0.0.2", Kind: GroupEffectiveIPStartErrorNotLocal}),
			want:     `生效 IP "10.0.0.1" 当前不存在于本机，请联系管理员解决`,
			wantBool: true,
		},
		{
			name:     "未知类型不可拒绝",
			err:      &GroupEffectiveIPStartError{EffectiveIP: "x"},
			want:     "",
			wantBool: false,
		},
		{
			name:     "普通错误不可拒绝",
			err:      errors.New("boom"),
			want:     "",
			wantBool: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, ok := BuildInitialStartupRejectedReason(group, tc.err)
			if ok != tc.wantBool {
				t.Fatalf("可拒绝标记 = %v, 期望 %v", ok, tc.wantBool)
			}
			if reason != tc.want {
				t.Fatalf("原因 = %q, 期望 %q", reason, tc.want)
			}
			if tc.wantBool && !strings.Contains(reason, group.EffectiveIP) {
				t.Fatalf("原因应包含组生效 IP: %q", reason)
			}
		})
	}
}
