package runtime

import (
	"testing"
	"time"

	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestTunnelIDForBinding(t *testing.T) {
	state := controlsession.SessionState{
		Applied: &controlsession.AppliedRuntimeSnapshot{
			Snapshot: controlsession.DesiredRuntimeSnapshot{
				Tunnels: []controlsession.DesiredTunnelRuntime{
					{TunnelID: 3, Protocol: "tcp", Enabled: true, RemoteStart: 1000, RemoteEnd: 1010},
					{TunnelID: 4, Protocol: "udp", Enabled: false, RemoteStart: 1000, RemoteEnd: 1010},
					{TunnelID: 5, Protocol: "udp", Enabled: true, RemoteStart: 2000, RemoteEnd: 2000},
				},
			},
		},
	}

	cases := []struct {
		name  string
		state controlsession.SessionState
		key   controlsession.BindingKey
		want  uint32
	}{
		{name: "没有已应用配置", state: controlsession.SessionState{}, key: controlsession.BindingKey{Protocol: "tcp", Port: 1005}, want: 0},
		{name: "范围端口起点", state: state, key: controlsession.BindingKey{Protocol: "tcp", Port: 1000}, want: 3},
		{name: "范围端口中间", state: state, key: controlsession.BindingKey{Protocol: "tcp", Port: 1005}, want: 3},
		{name: "范围端口终点", state: state, key: controlsession.BindingKey{Protocol: "tcp", Port: 1010}, want: 3},
		{name: "协议不匹配", state: state, key: controlsession.BindingKey{Protocol: "udp", Port: 1005}, want: 0},
		{name: "禁用隧道不匹配", state: state, key: controlsession.BindingKey{Protocol: "udp", Port: 1005}, want: 0},
		{name: "单端口 UDP 匹配", state: state, key: controlsession.BindingKey{Protocol: "udp", Port: 2000}, want: 5},
		{name: "端口越界", state: state, key: controlsession.BindingKey{Protocol: "tcp", Port: 2000}, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TunnelIDForBinding(tc.state, tc.key); got != tc.want {
				t.Fatalf("绑定 %#v 映射到隧道 %d, 期望 %d", tc.key, got, tc.want)
			}
		})
	}
}

type fakeActiveSession struct {
	active map[uint32]struct{}
}

func (fakeActiveSession) SessionID() uint64                             { return 1 }
func (s fakeActiveSession) ActiveRuntimeTunnelIDs() map[uint32]struct{} { return s.active }

type fakePlainSession struct{}

func (fakePlainSession) SessionID() uint64 { return 1 }

func TestActiveRuntimeTunnelIDsFromSession(t *testing.T) {
	if got := ActiveRuntimeTunnelIDsFromSession(nil); got != nil {
		t.Fatalf("nil 会话应返回 nil, 实际 %#v", got)
	}

	active := fakeActiveSession{active: map[uint32]struct{}{1: {}, 2: {}}}
	if got := ActiveRuntimeTunnelIDsFromSession(active); len(got) != 2 {
		t.Fatalf("实现活动隧道接口的会话应返回集合, 实际 %#v", got)
	}

	if got := ActiveRuntimeTunnelIDsFromSession(fakePlainSession{}); got != nil {
		t.Fatalf("未实现接口的会话应返回 nil, 实际 %#v", got)
	}
}

type fakeExecutorProvider struct {
	executors map[uint64]*RuntimeExecutor
}

func (p *fakeExecutorProvider) RuntimeExecutor(sessionID uint64) *RuntimeExecutor {
	return p.executors[sessionID]
}

func TestAwaitAuditedSessionRecoveryReturnsWithoutWork(t *testing.T) {
	targets := map[uint32]struct{}{1: {}}

	// 空依赖、空目标、缺失运行时或缺失会话都应立即返回。
	var nilProvider RuntimeExecutorProvider
	AwaitAuditedSessionRecovery(nilProvider, 1, targets)
	AwaitAuditedSessionRecovery(&fakeExecutorProvider{}, 1, nil)
	AwaitAuditedSessionRecovery(&fakeExecutorProvider{}, 1, targets)
	AwaitAuditedSessionRecovery(&fakeExecutorProvider{executors: map[uint64]*RuntimeExecutor{
		1: {Session: nil},
	}}, 1, targets)
}

func TestAwaitAuditedSessionRecoveryReturnsWhenRecovered(t *testing.T) {
	provider := &fakeExecutorProvider{executors: map[uint64]*RuntimeExecutor{
		1: {Session: fakeActiveSession{active: map[uint32]struct{}{1: {}, 2: {}}}},
	}}

	start := time.Now()
	AwaitAuditedSessionRecovery(provider, 1, map[uint32]struct{}{1: {}, 2: {}})
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("隧道已恢复时应立即返回, 实际耗时 %v", elapsed)
	}
}

func TestAwaitAuditedSessionRecoveryTimesOutWhenNotRecovered(t *testing.T) {
	provider := &fakeExecutorProvider{executors: map[uint64]*RuntimeExecutor{
		1: {Session: fakeActiveSession{active: map[uint32]struct{}{1: {}}}},
	}}

	start := time.Now()
	AwaitAuditedSessionRecovery(provider, 1, map[uint32]struct{}{1: {}, 2: {}})
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("未恢复时应等待到截止时间, 实际耗时 %v", elapsed)
	}
}

type fakeRecoveryDeps struct {
	states         map[uint64]controlsession.SessionState
	dispatchResult bool
	events         []Event
	executors      map[uint64]*RuntimeExecutor
}

func (d *fakeRecoveryDeps) SessionState(sessionID uint64) (controlsession.SessionState, bool) {
	state, ok := d.states[sessionID]
	return state, ok
}

func (d *fakeRecoveryDeps) DispatchBySessionID(sessionID uint64, event Event) bool {
	d.events = append(d.events, event)
	return d.dispatchResult
}

func (d *fakeRecoveryDeps) RuntimeExecutor(sessionID uint64) *RuntimeExecutor {
	return d.executors[sessionID]
}

func requestRecoveryState(t *testing.T, phase controlsession.RuntimePhase, bindings map[controlsession.BindingKey]controlsession.BindingState) controlsession.SessionState {
	t.Helper()
	return controlsession.SessionState{
		RuntimePhase: phase,
		Bindings:     bindings,
		Applied: &controlsession.AppliedRuntimeSnapshot{
			Snapshot: controlsession.DesiredRuntimeSnapshot{
				Tunnels: []controlsession.DesiredTunnelRuntime{
					{TunnelID: 3, Protocol: "tcp", Enabled: true, RemoteStart: 1000, RemoteEnd: 1010},
					{TunnelID: 4, Protocol: "udp", Enabled: true, RemoteStart: 2000, RemoteEnd: 2000},
				},
			},
		},
	}
}

func TestRequestAuditedSessionRuntimeRecoveryInvalidInputs(t *testing.T) {
	var nilDeps RuntimeAuditedSessionRecoveryDeps
	if err := RequestAuditedSessionRuntimeRecovery(nilDeps, 1, []protocol.TunnelEntry{{TunnelID: 1}}); err != nil {
		t.Fatalf("nil 依赖不应返回错误: %v", err)
	}

	deps := &fakeRecoveryDeps{}
	if err := RequestAuditedSessionRuntimeRecovery(deps, 0, []protocol.TunnelEntry{{TunnelID: 1}}); err != nil {
		t.Fatalf("sessionID 0 不应返回错误: %v", err)
	}
	if err := RequestAuditedSessionRuntimeRecovery(deps, 1, nil); err != nil {
		t.Fatalf("空目标不应返回错误: %v", err)
	}
	if len(deps.events) != 0 {
		t.Fatalf("无效输入不应派发事件: %#v", deps.events)
	}
}

func TestRequestAuditedSessionRuntimeRecoveryMissingState(t *testing.T) {
	deps := &fakeRecoveryDeps{states: map[uint64]controlsession.SessionState{}}
	if err := RequestAuditedSessionRuntimeRecovery(deps, 1, []protocol.TunnelEntry{{TunnelID: 3}}); err != nil {
		t.Fatalf("缺失会话状态不应返回错误: %v", err)
	}
	if len(deps.events) != 0 {
		t.Fatalf("缺失会话状态不应派发事件: %#v", deps.events)
	}
}

func TestRequestAuditedSessionRuntimeRecoveryClosesOneBindingPerTunnel(t *testing.T) {
	bindings := map[controlsession.BindingKey]controlsession.BindingState{
		{Protocol: "tcp", EffectiveIP: "0.0.0.0", Port: 1000}: {},
		{Protocol: "tcp", EffectiveIP: "0.0.0.0", Port: 1001}: {},
		{Protocol: "udp", EffectiveIP: "0.0.0.0", Port: 2000}: {},
	}
	deps := &fakeRecoveryDeps{
		states: map[uint64]controlsession.SessionState{
			1: requestRecoveryState(t, controlsession.RuntimePhaseActive, bindings),
		},
		dispatchResult: true,
	}

	if err := RequestAuditedSessionRuntimeRecovery(deps, 1, []protocol.TunnelEntry{{TunnelID: 3}}); err != nil {
		t.Fatalf("请求恢复失败: %v", err)
	}
	if len(deps.events) != 1 {
		t.Fatalf("同一隧道只应派发一次关闭事件, 实际 %#v", deps.events)
	}
	closed, ok := deps.events[0].(controlsession.BindingClosed)
	if !ok {
		t.Fatalf("事件类型应为 BindingClosed, 实际 %T", deps.events[0])
	}
	if closed.Key.Port != 1000 && closed.Key.Port != 1001 {
		t.Fatalf("关闭的绑定应属于目标隧道, 实际 %#v", closed.Key)
	}
	if closed.Reason != "runtime audit detected missing listener" {
		t.Fatalf("关闭原因错误: %q", closed.Reason)
	}
}

func TestRequestAuditedSessionRuntimeRecoveryFallsBackToReconcile(t *testing.T) {
	cases := []struct {
		name     string
		phase    controlsession.RuntimePhase
		bindings map[controlsession.BindingKey]controlsession.BindingState
		dispatch bool
	}{
		{
			name:  "活动阶段但没有目标绑定",
			phase: controlsession.RuntimePhaseActive,
			bindings: map[controlsession.BindingKey]controlsession.BindingState{
				{Protocol: "udp", EffectiveIP: "0.0.0.0", Port: 2000}: {},
			},
			dispatch: true,
		},
		{
			name:  "非活动阶段",
			phase: controlsession.RuntimePhaseBinding,
			bindings: map[controlsession.BindingKey]controlsession.BindingState{
				{Protocol: "tcp", EffectiveIP: "0.0.0.0", Port: 1000}: {},
			},
			dispatch: true,
		},
		{
			name:     "派发失败仍尝试请求协调",
			phase:    controlsession.RuntimePhaseActive,
			bindings: nil,
			dispatch: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := &fakeRecoveryDeps{
				states: map[uint64]controlsession.SessionState{
					1: requestRecoveryState(t, tc.phase, tc.bindings),
				},
				dispatchResult: tc.dispatch,
			}
			if err := RequestAuditedSessionRuntimeRecovery(deps, 1, []protocol.TunnelEntry{{TunnelID: 3}}); err != nil {
				t.Fatalf("请求恢复失败: %v", err)
			}
			if len(deps.events) != 1 {
				t.Fatalf("应派发一次协调请求, 实际 %#v", deps.events)
			}
			reconcile, ok := deps.events[0].(controlsession.ReconcileRequested)
			if !ok {
				t.Fatalf("事件类型应为 ReconcileRequested, 实际 %T", deps.events[0])
			}
			if reconcile.Reason != "runtime_audit_recover" {
				t.Fatalf("协调原因错误: %q", reconcile.Reason)
			}
		})
	}
}

func TestRequestAuditedSessionRuntimeRecoveryIgnoresDisabledTunnelBindings(t *testing.T) {
	// 目标隧道为 3，但绑定只落在隧道 4（未请求恢复），因此应退化为协调请求。
	bindings := map[controlsession.BindingKey]controlsession.BindingState{
		{Protocol: "udp", EffectiveIP: "0.0.0.0", Port: 2000}: {},
	}
	deps := &fakeRecoveryDeps{
		states: map[uint64]controlsession.SessionState{
			1: requestRecoveryState(t, controlsession.RuntimePhaseActive, bindings),
		},
		dispatchResult: true,
	}
	if err := RequestAuditedSessionRuntimeRecovery(deps, 1, []protocol.TunnelEntry{{TunnelID: 3}}); err != nil {
		t.Fatalf("请求恢复失败: %v", err)
	}
	if _, ok := deps.events[0].(controlsession.ReconcileRequested); !ok {
		t.Fatalf("应退化为协调请求, 实际 %#v", deps.events)
	}
}
