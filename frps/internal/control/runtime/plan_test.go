package runtime

import (
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	controllistener "github.com/zightch/frp/frps/internal/control/runtime/listener"
	"github.com/zightch/frp/frps/pkg/protocol"
)

type fakeStartPlanner struct {
	shuttingDown bool
	ip           string
	err          error
	resolveCalls []GroupRuntime
}

func (p *fakeStartPlanner) IsShuttingDown() bool { return p.shuttingDown }

func (p *fakeStartPlanner) ResolveGroupEffectiveIP(group GroupRuntime) (string, error) {
	p.resolveCalls = append(p.resolveCalls, group)
	if p.err != nil {
		return "", p.err
	}
	return p.ip, nil
}

type attachCall struct {
	configVersion uint64
	tunnelID      uint32
	tcp           []net.Listener
	udp           []controlbind.UDPListener
}

type fakeStartTarget struct {
	group       GroupRuntime
	snapshot    ConfigSnapshot
	conn        net.Conn
	logger      Logger
	done        bool
	canStart    bool
	active      map[uint32]struct{}
	attachOK    bool
	attachClean bool
	resetCalls  int
	attachCalls []attachCall
}

func newFakeStartTarget(group GroupRuntime, snapshot ConfigSnapshot) *fakeStartTarget {
	return &fakeStartTarget{
		group:    group,
		snapshot: snapshot,
		logger:   &recordingLogger{},
		canStart: true,
		attachOK: true,
	}
}

func (t *fakeStartTarget) SessionIsDone() bool                                { return t.done }
func (t *fakeStartTarget) SessionCanStartTunnelRuntime() bool                 { return t.canStart }
func (t *fakeStartTarget) SessionActiveRuntimeTunnelIDs() map[uint32]struct{} { return t.active }
func (t *fakeStartTarget) SessionResetRuntimeGenerationIfIdle()               { t.resetCalls++ }
func (t *fakeStartTarget) SessionHasActiveRuntimeListeners() bool             { return len(t.active) > 0 }
func (t *fakeStartTarget) Conn() net.Conn                                     { return t.conn }
func (t *fakeStartTarget) Logger() Logger                                     { return t.logger }
func (t *fakeStartTarget) Group() GroupRuntime                                { return t.group }
func (t *fakeStartTarget) Snapshot() ConfigSnapshot                           { return t.snapshot }

func (t *fakeStartTarget) SessionAttachTunnelListeners(configVersion uint64, tunnelID uint32, tcpListeners []net.Listener, udpListeners []controlbind.UDPListener) (bool, bool) {
	t.attachCalls = append(t.attachCalls, attachCall{
		configVersion: configVersion,
		tunnelID:      tunnelID,
		tcp:           tcpListeners,
		udp:           udpListeners,
	})
	return t.attachClean, t.attachOK
}

type issueRecord struct {
	tunnelID      uint32
	configVersion uint64
	reason        string
	kind          RuntimeIssueKind
}

type fakeRuntimeApplier struct {
	shuttingDown bool
	mu           sync.Mutex
	issues       []issueRecord
	startCalls   []TunnelListenerOperationContext
	startErr     map[uint32]error
	batches      map[uint32]controllistener.TunnelListenerBatch
	serveTCP     []TunnelRuntimeServeContext
	serveUDP     []TunnelRuntimeServeContext
	shutdowns    int
	udpCleanups  int
	serveTCPCh   chan TunnelRuntimeServeContext
	serveUDPCh   chan TunnelRuntimeServeContext
	udpCleanupCh chan struct{}
}

func (a *fakeRuntimeApplier) IsShuttingDown() bool { return a.shuttingDown }

func (a *fakeRuntimeApplier) RecordTunnelRuntimeIssueForConfig(tunnelID uint32, configVersion uint64, reason string, kind RuntimeIssueKind) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.issues = append(a.issues, issueRecord{tunnelID: tunnelID, configVersion: configVersion, reason: reason, kind: kind})
}

func (a *fakeRuntimeApplier) ClearUnknownTunnelRuntimeIssues(map[int64]struct{}) {}

func (a *fakeRuntimeApplier) StartTunnelListeners(opCtx TunnelListenerOperationContext) (controllistener.TunnelListenerBatch, error) {
	a.mu.Lock()
	a.startCalls = append(a.startCalls, opCtx)
	a.mu.Unlock()

	if err := a.startErr[opCtx.Tunnel.TunnelID]; err != nil {
		return controllistener.TunnelListenerBatch{}, err
	}
	return a.batches[opCtx.Tunnel.TunnelID], nil
}

func (a *fakeRuntimeApplier) NewTunnelRuntimeServeContext(opCtx TunnelListenerOperationContext, session SessionRuntimeStartTarget, remotePort uint16) TunnelRuntimeServeContext {
	return TunnelRuntimeServeContext{
		Session:    session,
		Tunnel:     opCtx.Tunnel,
		RemotePort: remotePort,
	}
}

func (a *fakeRuntimeApplier) ShutdownSession(SessionRuntimeStartTarget) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.shutdowns++
}

func (a *fakeRuntimeApplier) ServeUDPIdleCleanup(net.Conn, Logger, SessionRuntimeStartTarget) {
	a.mu.Lock()
	a.udpCleanups++
	a.mu.Unlock()
	if a.udpCleanupCh != nil {
		a.udpCleanupCh <- struct{}{}
	}
}

func (a *fakeRuntimeApplier) ServeTunnelListener(serve TunnelRuntimeServeContext, listener net.Listener) {
	a.mu.Lock()
	a.serveTCP = append(a.serveTCP, serve)
	a.mu.Unlock()
	if a.serveTCPCh != nil {
		a.serveTCPCh <- serve
	}
}

func (a *fakeRuntimeApplier) ServeUDPTunnelListener(serve TunnelRuntimeServeContext, listener controlbind.UDPListener) {
	a.mu.Lock()
	a.serveUDP = append(a.serveUDP, serve)
	a.mu.Unlock()
	if a.serveUDPCh != nil {
		a.serveUDPCh <- serve
	}
}

func (a *fakeRuntimeApplier) issueRecordsFor(tunnelID uint32) []issueRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	records := make([]issueRecord, 0)
	for _, record := range a.issues {
		if record.tunnelID == tunnelID {
			records = append(records, record)
		}
	}
	return records
}

func TestPlanSessionRuntimeStart(t *testing.T) {
	tunnelA := enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)
	tunnelB := enabledTunnel(t, 2, protocol.ProtocolTCP, 8001, 8001)
	tunnelDisabled := disabledTunnel(t, 3, protocol.ProtocolTCP, 8002, 8002)

	cases := []struct {
		name             string
		shuttingDown     bool
		sessionDone      bool
		cannotStart      bool
		tunnels          []protocol.TunnelEntry
		active           map[uint32]struct{}
		resolveErr       error
		wantBlocked      bool
		wantActive       bool
		wantTargetIDs    []uint32
		wantClearIDs     []uint32
		wantBindIP       string
		wantBindErr      bool
		wantResolveCalls int
	}{
		{
			name:         "服务关停时阻断",
			shuttingDown: true,
			tunnels:      []protocol.TunnelEntry{tunnelA},
			wantBlocked:  true,
		},
		{
			name:        "会话结束时阻断",
			sessionDone: true,
			tunnels:     []protocol.TunnelEntry{tunnelA},
			wantBlocked: true,
		},
		{
			name:        "会话不允许启动时阻断",
			cannotStart: true,
			tunnels:     []protocol.TunnelEntry{tunnelA},
			wantBlocked: true,
		},
		{
			name:             "空快照不阻断也不解析 IP",
			tunnels:          nil,
			wantResolveCalls: 0,
		},
		{
			name:             "全部隧道待启动",
			tunnels:          []protocol.TunnelEntry{tunnelA, tunnelB},
			wantTargetIDs:    []uint32{1, 2},
			wantClearIDs:     nil,
			wantBindIP:       "10.0.0.1",
			wantResolveCalls: 1,
		},
		{
			name:             "活动隧道从目标中排除并清理问题",
			tunnels:          []protocol.TunnelEntry{tunnelA, tunnelB},
			active:           map[uint32]struct{}{1: {}},
			wantActive:       true,
			wantTargetIDs:    []uint32{2},
			wantClearIDs:     []uint32{1},
			wantBindIP:       "10.0.0.1",
			wantResolveCalls: 1,
		},
		{
			name:             "禁用隧道清理问题但不作为目标",
			tunnels:          []protocol.TunnelEntry{tunnelA, tunnelDisabled},
			wantTargetIDs:    []uint32{1},
			wantClearIDs:     []uint32{3},
			wantBindIP:       "10.0.0.1",
			wantResolveCalls: 1,
		},
		{
			name:         "全部隧道已活动",
			tunnels:      []protocol.TunnelEntry{tunnelA},
			active:       map[uint32]struct{}{1: {}},
			wantActive:   true,
			wantClearIDs: []uint32{1},
		},
		{
			name:             "解析生效 IP 失败",
			tunnels:          []protocol.TunnelEntry{tunnelA},
			resolveErr:       errors.New("not local"),
			wantTargetIDs:    []uint32{1},
			wantBindErr:      true,
			wantResolveCalls: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			group := GroupRuntime{ID: 5, Enabled: true, EffectiveIP: "10.0.0.1"}
			snapshot := ConfigSnapshot{Version: 2, Tunnels: tc.tunnels}
			target := newFakeStartTarget(group, snapshot)
			target.done = tc.sessionDone
			target.canStart = !tc.cannotStart
			target.active = tc.active
			planner := &fakeStartPlanner{shuttingDown: tc.shuttingDown, ip: "10.0.0.1", err: tc.resolveErr}

			plan := PlanSessionRuntimeStart(planner, target)

			if plan.Blocked != tc.wantBlocked {
				t.Fatalf("Blocked = %v, 期望 %v", plan.Blocked, tc.wantBlocked)
			}
			if plan.ActiveRuntime != tc.wantActive {
				t.Fatalf("ActiveRuntime = %v, 期望 %v", plan.ActiveRuntime, tc.wantActive)
			}
			if plan.Group.ID != 5 || plan.Snapshot.Version != 2 {
				t.Fatalf("计划基础字段错误: %#v", plan)
			}
			if tc.wantBlocked {
				if len(planner.resolveCalls) != 0 {
					t.Fatalf("阻断时不应解析 IP: %#v", planner.resolveCalls)
				}
				return
			}
			if got := tunnelIDs(plan.TargetTunnels); !sameIDs(got, tc.wantTargetIDs) {
				t.Fatalf("目标隧道 = %#v, 期望 %#v", got, tc.wantTargetIDs)
			}
			if got := uint32SetToSlice(plan.ClearIssueTunnelIDs); !sameIDs(got, tc.wantClearIDs) {
				t.Fatalf("需清理问题隧道 = %#v, 期望 %#v", got, tc.wantClearIDs)
			}
			if (plan.BindErr != nil) != tc.wantBindErr {
				t.Fatalf("BindErr = %v, 期望存在=%v", plan.BindErr, tc.wantBindErr)
			}
			if plan.BindIP != tc.wantBindIP {
				t.Fatalf("BindIP = %q, 期望 %q", plan.BindIP, tc.wantBindIP)
			}
			if len(planner.resolveCalls) != tc.wantResolveCalls {
				t.Fatalf("解析 IP 调用次数 = %d, 期望 %d", len(planner.resolveCalls), tc.wantResolveCalls)
			}
		})
	}
}

func TestApplySessionRuntimeStartPlanBlockedAndEmpty(t *testing.T) {
	t.Run("阻断计划不产生副作用", func(t *testing.T) {
		target := newFakeStartTarget(GroupRuntime{ID: 1}, ConfigSnapshot{})
		applier := &fakeRuntimeApplier{}
		err := ApplySessionRuntimeStartPlan(applier, target, SessionRuntimeStartPlan{Blocked: true})
		if err != nil {
			t.Fatalf("阻断计划不应返回错误: %v", err)
		}
		if target.resetCalls != 0 || len(applier.startCalls) != 0 || len(applier.issues) != 0 {
			t.Fatalf("阻断计划不应产生副作用: reset=%d starts=%d issues=%#v", target.resetCalls, len(applier.startCalls), applier.issues)
		}
	})

	t.Run("空快照重置空闲运行时", func(t *testing.T) {
		target := newFakeStartTarget(GroupRuntime{ID: 1}, ConfigSnapshot{Version: 3})
		applier := &fakeRuntimeApplier{}
		err := ApplySessionRuntimeStartPlan(applier, target, SessionRuntimeStartPlan{
			Group:    GroupRuntime{ID: 1},
			Snapshot: ConfigSnapshot{Version: 3},
		})
		if err != nil {
			t.Fatalf("空快照不应返回错误: %v", err)
		}
		if target.resetCalls != 1 {
			t.Fatalf("空快照应重置运行时 generation, 调用次数=%d", target.resetCalls)
		}
		if len(applier.startCalls) != 0 {
			t.Fatalf("空快照不应启动监听: %#v", applier.startCalls)
		}
	})
}

func TestApplySessionRuntimeStartPlanClearsIssuesWithoutTargets(t *testing.T) {
	tunnel := disabledTunnel(t, 9, protocol.ProtocolTCP, 9000, 9000)
	target := newFakeStartTarget(GroupRuntime{ID: 1}, ConfigSnapshot{Version: 3, Tunnels: []protocol.TunnelEntry{tunnel}})
	applier := &fakeRuntimeApplier{}

	err := ApplySessionRuntimeStartPlan(applier, target, SessionRuntimeStartPlan{
		Group:               GroupRuntime{ID: 1},
		Snapshot:            ConfigSnapshot{Version: 3, Tunnels: []protocol.TunnelEntry{tunnel}},
		ClearIssueTunnelIDs: []uint32{4, 5},
	})
	if err != nil {
		t.Fatalf("清理问题不应返回错误: %v", err)
	}
	if len(applier.startCalls) != 0 {
		t.Fatalf("没有目标隧道时不应启动监听: %#v", applier.startCalls)
	}
	for _, tunnelID := range []uint32{4, 5} {
		records := applier.issueRecordsFor(tunnelID)
		if len(records) != 1 || records[0].reason != "" || records[0].configVersion != 3 || records[0].kind != RuntimeIssueKindNone {
			t.Fatalf("隧道 %d 的问题清理记录错误: %#v", tunnelID, records)
		}
	}
}

func TestApplySessionRuntimeStartPlanBindErrorRecordsAllEnabledTunnels(t *testing.T) {
	tunnelA := enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)
	tunnelB := enabledTunnel(t, 2, protocol.ProtocolTCP, 8001, 8001)
	tunnelDisabled := disabledTunnel(t, 3, protocol.ProtocolTCP, 8002, 8002)
	group := GroupRuntime{ID: 5, EffectiveIP: "10.0.0.9"}
	target := newFakeStartTarget(group, ConfigSnapshot{Version: 4})
	applier := &fakeRuntimeApplier{}

	err := ApplySessionRuntimeStartPlan(applier, target, SessionRuntimeStartPlan{
		Group:    group,
		Snapshot: ConfigSnapshot{Version: 4, Tunnels: []protocol.TunnelEntry{tunnelA, tunnelB, tunnelDisabled}},
		BindErr:  errors.New("not a current local ip"),
	})
	if err == nil {
		t.Fatal("生效 IP 错误应返回错误")
	}
	if !strings.Contains(err.Error(), "10.0.0.9") {
		t.Fatalf("错误信息应包含生效 IP: %v", err)
	}
	if len(applier.startCalls) != 0 {
		t.Fatalf("生效 IP 错误时不应启动监听: %#v", applier.startCalls)
	}

	for _, tunnelID := range []uint32{1, 2} {
		records := applier.issueRecordsFor(tunnelID)
		if len(records) != 1 || records[0].reason == "" || records[0].configVersion != 4 || records[0].kind != RuntimeIssueKindEffectiveIPNotLocal {
			t.Fatalf("隧道 %d 应记录生效 IP 问题: %#v", tunnelID, records)
		}
	}
	if records := applier.issueRecordsFor(3); len(records) != 0 {
		t.Fatalf("禁用隧道不应记录生效 IP 问题: %#v", records)
	}
}

func TestApplySessionRuntimeStartPlanStartsAndServesListeners(t *testing.T) {
	tunnel := enabledTunnel(t, 7, protocol.ProtocolTCP, 18080, 18080)
	tcpListener := newFakeTCPListener("127.0.0.1:18080")
	udpListener := newFakeUDPListener("127.0.0.1:18080")
	group := GroupRuntime{ID: 1}
	target := newFakeStartTarget(group, ConfigSnapshot{Version: 3, Tunnels: []protocol.TunnelEntry{tunnel}})
	target.active = map[uint32]struct{}{7: {}}
	target.attachClean = true
	target.attachOK = true
	applier := &fakeRuntimeApplier{
		batches: map[uint32]controllistener.TunnelListenerBatch{
			7: {
				TCPListeners: []net.Listener{tcpListener},
				TCPRuntimes:  []controllistener.TCPTunnelListener{{Tunnel: tunnel, RemotePort: 18080, Listener: tcpListener}},
				UDPListeners: []controlbind.UDPListener{udpListener},
				UDPRuntimes:  []controllistener.UDPTunnelListener{{Tunnel: tunnel, RemotePort: 18080, Listener: udpListener}},
			},
		},
		serveTCPCh:   make(chan TunnelRuntimeServeContext, 1),
		serveUDPCh:   make(chan TunnelRuntimeServeContext, 1),
		udpCleanupCh: make(chan struct{}, 1),
	}

	err := ApplySessionRuntimeStartPlan(applier, target, SessionRuntimeStartPlan{
		Group:               group,
		Snapshot:            ConfigSnapshot{Version: 3, Tunnels: []protocol.TunnelEntry{tunnel}},
		TargetTunnels:       []protocol.TunnelEntry{tunnel},
		ClearIssueTunnelIDs: []uint32{7},
		BindIP:              "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("应用启动计划失败: %v", err)
	}

	if len(applier.startCalls) != 1 {
		t.Fatalf("启动监听调用次数 = %d, 期望 1", len(applier.startCalls))
	}
	startCall := applier.startCalls[0]
	if startCall.GroupID != 1 || startCall.ConfigVersion != 3 || startCall.Tunnel.TunnelID != 7 {
		t.Fatalf("启动上下文错误: %#v", startCall)
	}
	if startCall.BindIP != "127.0.0.1" || startCall.Kind != BindKindRuntimeStart {
		t.Fatalf("启动上下文绑定信息错误: %#v", startCall)
	}

	records := applier.issueRecordsFor(7)
	if len(records) == 0 {
		t.Fatal("成功启动后应清理隧道问题")
	}
	for _, record := range records {
		if record.reason != "" || record.configVersion != 3 {
			t.Fatalf("成功启动后问题记录应为空原因/当前版本: %#v", records)
		}
	}

	if len(target.attachCalls) != 1 {
		t.Fatalf("挂载监听器调用次数 = %d, 期望 1", len(target.attachCalls))
	}
	attach := target.attachCalls[0]
	if attach.configVersion != 3 || attach.tunnelID != 7 || len(attach.tcp) != 1 || len(attach.udp) != 1 {
		t.Fatalf("挂载监听器参数错误: %#v", attach)
	}

	select {
	case serve := <-applier.serveTCPCh:
		if serve.RemotePort != 18080 || serve.Tunnel.TunnelID != 7 {
			t.Fatalf("TCP 服务上下文错误: %#v", serve)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未启动 TCP 监听服务")
	}
	select {
	case serve := <-applier.serveUDPCh:
		if serve.RemotePort != 18080 || serve.Tunnel.TunnelID != 7 {
			t.Fatalf("UDP 服务上下文错误: %#v", serve)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未启动 UDP 监听服务")
	}
	select {
	case <-applier.udpCleanupCh:
	case <-time.After(2 * time.Second):
		t.Fatal("未启动 UDP 空闲清理")
	}

	if applier.shutdowns != 0 {
		t.Fatalf("正常流程不应关闭会话, 实际 %d 次", applier.shutdowns)
	}
}

func TestApplySessionRuntimeStartPlanStartErrorContinues(t *testing.T) {
	tunnelA := enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)
	tunnelB := enabledTunnel(t, 2, protocol.ProtocolTCP, 8001, 8001)
	group := GroupRuntime{ID: 1}
	target := newFakeStartTarget(group, ConfigSnapshot{Version: 3, Tunnels: []protocol.TunnelEntry{tunnelA, tunnelB}})
	applier := &fakeRuntimeApplier{
		startErr: map[uint32]error{1: errors.New("bind failed")},
	}

	err := ApplySessionRuntimeStartPlan(applier, target, SessionRuntimeStartPlan{
		Group:         group,
		Snapshot:      ConfigSnapshot{Version: 3, Tunnels: []protocol.TunnelEntry{tunnelA, tunnelB}},
		TargetTunnels: []protocol.TunnelEntry{tunnelA, tunnelB},
		BindIP:        "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("单条隧道启动失败不应中止整个计划: %v", err)
	}
	if len(applier.startCalls) != 2 {
		t.Fatalf("应继续尝试后续隧道, 启动调用=%d", len(applier.startCalls))
	}
	records := applier.issueRecordsFor(1)
	if len(records) != 1 || records[0].reason != "bind failed" || records[0].configVersion != 3 || records[0].kind != RuntimeIssueKindBindError {
		t.Fatalf("失败隧道应记录系统绑定错误: %#v", records)
	}
	if len(target.attachCalls) != 1 || target.attachCalls[0].tunnelID != 2 {
		t.Fatalf("成功隧道仍应挂载监听器: %#v", target.attachCalls)
	}
}

func TestApplySessionRuntimeStartPlanAttachFailureClosesListeners(t *testing.T) {
	tunnel := enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)
	tcpListener := newFakeTCPListener("127.0.0.1:8000")
	udpListener := newFakeUDPListener("127.0.0.1:8000")
	group := GroupRuntime{ID: 1}
	target := newFakeStartTarget(group, ConfigSnapshot{Version: 3, Tunnels: []protocol.TunnelEntry{tunnel}})
	target.attachOK = false
	applier := &fakeRuntimeApplier{
		batches: map[uint32]controllistener.TunnelListenerBatch{
			1: {
				TCPListeners: []net.Listener{tcpListener},
				UDPListeners: []controlbind.UDPListener{udpListener},
			},
		},
		serveTCPCh: make(chan TunnelRuntimeServeContext, 1),
		serveUDPCh: make(chan TunnelRuntimeServeContext, 1),
	}

	err := ApplySessionRuntimeStartPlan(applier, target, SessionRuntimeStartPlan{
		Group:         group,
		Snapshot:      ConfigSnapshot{Version: 3, Tunnels: []protocol.TunnelEntry{tunnel}},
		TargetTunnels: []protocol.TunnelEntry{tunnel},
		BindIP:        "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("挂载失败应安静返回: %v", err)
	}
	if !tcpListener.isClosed() || !udpListener.isClosed() {
		t.Fatalf("挂载失败后应关闭已启动的监听器: tcp=%v udp=%v", tcpListener.isClosed(), udpListener.isClosed())
	}
	if len(applier.serveTCP) != 0 || len(applier.serveUDP) != 0 {
		t.Fatalf("挂载失败后不应启动服务: tcp=%d udp=%d", len(applier.serveTCP), len(applier.serveUDP))
	}
}

func TestApplySessionRuntimeStartPlanShutdownAfterAttach(t *testing.T) {
	tunnel := enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)
	group := GroupRuntime{ID: 1}
	target := newFakeStartTarget(group, ConfigSnapshot{Version: 3, Tunnels: []protocol.TunnelEntry{tunnel}})
	applier := &fakeRuntimeApplier{shuttingDown: true}

	err := ApplySessionRuntimeStartPlan(applier, target, SessionRuntimeStartPlan{
		Group:         group,
		Snapshot:      ConfigSnapshot{Version: 3, Tunnels: []protocol.TunnelEntry{tunnel}},
		TargetTunnels: []protocol.TunnelEntry{tunnel},
		BindIP:        "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("挂载后关停不应返回错误: %v", err)
	}
	if applier.shutdowns != 1 {
		t.Fatalf("挂载后检测到关停应关闭会话, 实际 %d 次", applier.shutdowns)
	}
	if len(applier.serveTCP) != 0 || len(applier.serveUDP) != 0 {
		t.Fatalf("关停后不应启动服务: tcp=%d udp=%d", len(applier.serveTCP), len(applier.serveUDP))
	}
}

func TestCollectRuntimeIssueClearTunnelIDs(t *testing.T) {
	tunnelA := enabledTunnel(t, 1, protocol.ProtocolTCP, 8000, 8000)
	tunnelB := enabledTunnel(t, 2, protocol.ProtocolTCP, 8001, 8001)
	tunnelDisabled := disabledTunnel(t, 3, protocol.ProtocolTCP, 8002, 8002)

	cases := []struct {
		name    string
		tunnels []protocol.TunnelEntry
		active  map[uint32]struct{}
		want    []uint32
	}{
		{name: "空输入", tunnels: nil, active: nil, want: nil},
		{name: "禁用隧道总是清理", tunnels: []protocol.TunnelEntry{tunnelDisabled}, active: nil, want: []uint32{3}},
		{name: "活动隧道清理", tunnels: []protocol.TunnelEntry{tunnelA, tunnelB}, active: map[uint32]struct{}{2: {}}, want: []uint32{2}},
		{name: "启用且未活动不清理", tunnels: []protocol.TunnelEntry{tunnelA}, active: nil, want: nil},
		{name: "混合顺序保持输入顺序", tunnels: []protocol.TunnelEntry{tunnelDisabled, tunnelA, tunnelB}, active: map[uint32]struct{}{1: {}}, want: []uint32{3, 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CollectRuntimeIssueClearTunnelIDs(tc.tunnels, tc.active)
			if !sameIDs(got, tc.want) {
				t.Fatalf("清理隧道 = %#v, 期望 %#v", got, tc.want)
			}
		})
	}
}

func tunnelIDs(tunnels []protocol.TunnelEntry) []uint32 {
	ids := make([]uint32, 0, len(tunnels))
	for _, tunnel := range tunnels {
		ids = append(ids, tunnel.TunnelID)
	}
	return ids
}

func uint32SetToSlice(values []uint32) []uint32 {
	return append([]uint32(nil), values...)
}

func sameIDs(left, right []uint32) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
