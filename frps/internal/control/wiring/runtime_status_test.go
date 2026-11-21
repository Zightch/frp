package wiring

import (
	"context"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	"github.com/zightch/frp/frps/internal/control/bind/bindtest"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	controlruntime "github.com/zightch/frp/frps/internal/control/runtime"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/internal/system/network"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestServerEnsureTunnelListenersRecordsAndClearsRuntimeIssueOnBindFailure(t *testing.T) {
	host, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}

	blockedPort := freeTCPPort(t)
	healthyPort := freeTCPPortExcept(t, blockedPort)
	blocker, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(blockedPort)))
	if err != nil {
		t.Fatalf("listen blocker: %v", err)
	}

	server := NewServer(
		Options{
			Timeouts: testTimeouts(withControlTimeouts(5*time.Second, time.Second)),
			Network: staticSnapshotReader{
				snapshot: network.Snapshot{
					AvailableIPs: []network.IPAddress{
						{Addr: "127.0.0.1", Family: network.FamilyIPv4},
					},
				},
			},
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	session := newTestSessionState(controlrepo.GroupRuntime{
		ID:          1,
		Name:        "group-a",
		EffectiveIP: "127.0.0.1",
	}, controlrepo.ConfigSnapshot{
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    7,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: uint16(blockedPort),
				RemoteEnd:   uint16(blockedPort),
				LocalHost:   host,
				LocalStart:  22,
				LocalEnd:    22,
			},
			{
				TunnelID:    8,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: uint16(healthyPort),
				RemoteEnd:   uint16(healthyPort),
				LocalHost:   host,
				LocalStart:  23,
				LocalEnd:    23,
			},
		},
	})
	defer server.shutdownSession(session)

	if err := server.ensureTunnelListeners(serverConn, slog.New(slog.NewTextHandler(io.Discard, nil)), session); err != nil {
		t.Fatalf("ensure tunnel listeners with partial bind failure: %v", err)
	}
	issues := server.TunnelRuntimeIssues()
	if reason := issues[7]; !strings.Contains(reason, "端口冲突") {
		t.Fatalf("unexpected recorded runtime issue: %#v", issues)
	}
	if reason := issues[8]; reason != "" {
		t.Fatalf("unexpected runtime issue for healthy tunnel: %#v", issues)
	}
	if len(session.Runtime.Listeners.TCP[7]) != 0 {
		t.Fatalf("unexpected listeners started for blocked tunnel: %#v", session.Runtime.Listeners.TCP[7])
	}
	if len(session.Runtime.Listeners.TCP[8]) != 1 {
		t.Fatalf("expected healthy tunnel listener to start, got %#v", session.Runtime.Listeners.TCP[8])
	}

	_ = blocker.Close()

	if err := server.ensureTunnelListeners(serverConn, slog.New(slog.NewTextHandler(io.Discard, nil)), session); err != nil {
		t.Fatalf("ensure tunnel listeners after unblocking: %v", err)
	}
	if issues := server.TunnelRuntimeIssues(); len(issues) != 0 {
		t.Fatalf("expected runtime issues to clear after successful listener start: %#v", issues)
	}
	if len(session.Runtime.Listeners.TCP[7]) != 1 {
		t.Fatalf("expected recovered tunnel listener to start, got %#v", session.Runtime.Listeners.TCP[7])
	}
	if len(session.Runtime.Listeners.TCP[8]) != 1 {
		t.Fatalf("expected healthy tunnel listener to remain active, got %#v", session.Runtime.Listeners.TCP[8])
	}
}

func TestServerEnsureTunnelListenersRecordsCrossGroupBindConflict(t *testing.T) {
	host, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}

	remotePort := freeTCPPort(t)
	healthyPort := freeTCPPortExcept(t, remotePort)
	server := NewServer(
		Options{
			Timeouts: testTimeouts(withControlTimeouts(5*time.Second, time.Second)),
			Network: staticSnapshotReader{
				snapshot: network.Snapshot{
					AvailableIPs: []network.IPAddress{
						{Addr: "127.0.0.1", Family: network.FamilyIPv4},
					},
				},
			},
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	otherSession := newTestSessionState(controlrepo.GroupRuntime{
		ID:          2,
		Name:        "group-b",
		EffectiveIP: system.AnyIPv4,
	}, controlrepo.ConfigSnapshot{
		Version: 1,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    8,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: uint16(remotePort),
				RemoteEnd:   uint16(remotePort),
				LocalHost:   host,
				LocalStart:  22,
				LocalEnd:    22,
			},
		},
	})
	otherClientConn, otherServerConn := net.Pipe()
	defer otherClientConn.Close()
	defer otherServerConn.Close()
	defer server.shutdownSession(otherSession)
	if err := server.ensureTunnelListeners(otherServerConn, slog.New(slog.NewTextHandler(io.Discard, nil)), otherSession); err != nil {
		t.Fatalf("start active group listeners: %v", err)
	}
	attachProjectedRuntimeSessionForTest(context.Background(), server.supervisor, server.logger, otherServerConn, otherSession)
	defer func() {
		server.supervisor.DetachRuntime(otherSession.ID)
		otherSession.ApplyControlEvent(controlsession.ControlConnClosed{Reason: "runtime unregistered"})
		server.supervisor.DispatchBySessionID(otherSession.ID, controlsession.ControlConnClosed{Reason: "runtime unregistered"})
	}()

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	currentSession := newTestSessionState(controlrepo.GroupRuntime{
		ID:          1,
		Name:        "group-a",
		EffectiveIP: system.AnyIPv4,
	}, controlrepo.ConfigSnapshot{
		Version: 1,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    7,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: uint16(remotePort),
				RemoteEnd:   uint16(remotePort),
				LocalHost:   host,
				LocalStart:  22,
				LocalEnd:    22,
			},
			{
				TunnelID:    9,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: uint16(healthyPort),
				RemoteEnd:   uint16(healthyPort),
				LocalHost:   host,
				LocalStart:  23,
				LocalEnd:    23,
			},
		},
	})
	defer server.shutdownSession(currentSession)

	if err := server.ensureTunnelListeners(serverConn, slog.New(slog.NewTextHandler(io.Discard, nil)), currentSession); err != nil {
		t.Fatalf("ensure tunnel listeners with active-group conflict: %v", err)
	}

	issues := server.TunnelRuntimeIssues()
	reason := issues[7]
	if !strings.Contains(reason, "端口冲突") || !strings.Contains(reason, "本进程") {
		t.Fatalf("unexpected recorded runtime issue: %#v", issues)
	}
	if reason := issues[9]; reason != "" {
		t.Fatalf("unexpected runtime issue for healthy tunnel: %#v", issues)
	}
	if len(currentSession.Runtime.Listeners.TCP[7]) != 0 {
		t.Fatalf("unexpected listeners started for conflicted tunnel: %#v", currentSession.Runtime.Listeners.TCP[7])
	}
	if len(currentSession.Runtime.Listeners.TCP[9]) != 1 {
		t.Fatalf("expected healthy tunnel listener to start, got %#v", currentSession.Runtime.Listeners.TCP[9])
	}
}

func TestServerScanNonListeningTunnelRuntimeIssuesRecordsEffectiveIPFailureForEnabledTunnels(t *testing.T) {
	host, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}

	repo := &mutableRepository{
		group: controlrepo.GroupRuntime{
			ID:          1,
			Name:        "group-a",
			Enabled:     true,
			EffectiveIP: "127.0.0.2",
			Snapshot: controlrepo.ConfigSnapshot{
				Tunnels: []protocol.TunnelEntry{
					{
						TunnelID:    7,
						Protocol:    protocol.ProtocolTCP,
						TunnelFlags: protocol.TunnelFlagEnabled,
						RemoteStart: 21001,
						RemoteEnd:   21001,
						LocalHost:   host,
						LocalStart:  22,
						LocalEnd:    22,
					},
					{
						TunnelID:    8,
						Protocol:    protocol.ProtocolUDP,
						TunnelFlags: protocol.TunnelFlagEnabled,
						RemoteStart: 22001,
						RemoteEnd:   22001,
						LocalHost:   host,
						LocalStart:  53,
						LocalEnd:    53,
					},
				},
			},
		},
	}

	server := NewServer(
		Options{
			Repository: repo,
			Network: staticSnapshotReader{
				snapshot: network.Snapshot{
					AvailableIPs: []network.IPAddress{
						{Addr: "127.0.0.1", Family: network.FamilyIPv4},
					},
				},
			},
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	if err := server.scanNonListeningTunnelRuntimeIssues(context.Background()); err != nil {
		t.Fatalf("scan runtime issues with missing effective_ip: %v", err)
	}

	issues := server.TunnelRuntimeIssues()
	for _, tunnelID := range []int64{7, 8} {
		reason := issues[tunnelID]
		if !strings.Contains(reason, "当前不存在于本机") || !strings.Contains(reason, "无法启动监听") {
			t.Fatalf("unexpected recorded effective_ip runtime issue: %#v", issues)
		}
	}
}

func TestServerScanNonListeningTunnelRuntimeIssuesScansActivePartialGroupAndRecoversTunnel(t *testing.T) {
	host, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}

	blockedPort := freeTCPPort(t)
	healthyPort := freeTCPPortExcept(t, blockedPort)
	blocker, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(blockedPort)))
	if err != nil {
		t.Fatalf("listen blocker: %v", err)
	}

	group := controlrepo.GroupRuntime{
		ID:          1,
		Name:        "group-a",
		Enabled:     true,
		EffectiveIP: "127.0.0.1",
		Snapshot: controlrepo.ConfigSnapshot{
			Version: 1,
			Tunnels: []protocol.TunnelEntry{
				{
					TunnelID:    7,
					Protocol:    protocol.ProtocolTCP,
					TunnelFlags: protocol.TunnelFlagEnabled,
					RemoteStart: uint16(blockedPort),
					RemoteEnd:   uint16(blockedPort),
					LocalHost:   host,
					LocalStart:  22,
					LocalEnd:    22,
				},
				{
					TunnelID:    8,
					Protocol:    protocol.ProtocolTCP,
					TunnelFlags: protocol.TunnelFlagEnabled,
					RemoteStart: uint16(healthyPort),
					RemoteEnd:   uint16(healthyPort),
					LocalHost:   host,
					LocalStart:  23,
					LocalEnd:    23,
				},
			},
		},
	}
	repo := runtimeScanRepository{groups: []controlrepo.GroupRuntime{group}}

	server := NewServer(
		Options{
			Repository: repo,
			Network: staticSnapshotReader{
				snapshot: network.Snapshot{
					AvailableIPs: []network.IPAddress{
						{Addr: "127.0.0.1", Family: network.FamilyIPv4},
					},
				},
			},
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	session := newTestSessionState(
		controlrepo.GroupRuntime{
			ID:          group.ID,
			Name:        group.Name,
			Enabled:     group.Enabled,
			EffectiveIP: group.EffectiveIP,
		},
		group.Snapshot,
	)
	sessionGroup := controlrepo.GroupRuntime{
		ID:          group.ID,
		Name:        group.Name,
		Enabled:     group.Enabled,
		EffectiveIP: group.EffectiveIP,
		Snapshot:    group.Snapshot,
	}
	state := controlsession.NewState(sessionGroup.ID, session.ID)
	desired := controlruntime.DesiredRuntimeFromGroup(sessionGroup)
	state.Desired = &desired
	state.Applied = &controlsession.AppliedRuntimeSnapshot{Snapshot: desired}
	state.Conn = controlsession.ControlConnState{Attached: true, ConnID: "test-conn"}
	state.Phase = controlsession.SessionPhaseOnline
	state.RuntimePhase = controlsession.RuntimePhaseBinding
	session.SyncControlState(state)
	defer server.shutdownSession(session)

	if err := server.ensureTunnelListeners(serverConn, slog.New(slog.NewTextHandler(io.Discard, nil)), session); err != nil {
		t.Fatalf("ensure tunnel listeners with partial bind failure: %v", err)
	}
	attachProjectedRuntimeSessionForTest(context.Background(), server.supervisor, server.logger, serverConn, session)
	defer func() {
		server.supervisor.DetachRuntime(session.ID)
		session.ApplyControlEvent(controlsession.ControlConnClosed{Reason: "runtime unregistered"})
		server.supervisor.DispatchBySessionID(session.ID, controlsession.ControlConnClosed{Reason: "runtime unregistered"})
	}()

	if len(session.Runtime.Listeners.TCP[7]) != 0 {
		t.Fatalf("unexpected listeners started for blocked tunnel: %#v", session.Runtime.Listeners.TCP[7])
	}
	if len(session.Runtime.Listeners.TCP[8]) != 1 {
		t.Fatalf("expected healthy tunnel listener to start, got %#v", session.Runtime.Listeners.TCP[8])
	}

	server.RecordTunnelRuntimeIssueForConfig(7, group.Snapshot.Version, "", controlruntime.RuntimeIssueKindNone)
	if issues := server.TunnelRuntimeIssues(); len(issues) != 0 {
		t.Fatalf("expected runtime issues to be cleared before polling, got %#v", issues)
	}

	if err := server.scanNonListeningTunnelRuntimeIssues(context.Background()); err != nil {
		t.Fatalf("scan runtime issues for active partial group: %v", err)
	}
	if reason := server.TunnelRuntimeIssues()[7]; !strings.Contains(reason, "端口冲突") {
		t.Fatalf("expected polling to re-detect blocked tunnel issue, got %#v", server.TunnelRuntimeIssues())
	}
	if kind := server.tunnelRuntimeIssueSnapshot()[7].Kind; kind != controlruntime.RuntimeIssueKindBindConflict {
		t.Fatalf("expected polling to record bind conflict kind, got %q", kind)
	}
	if len(session.Runtime.Listeners.TCP[7]) != 0 {
		t.Fatalf("unexpected listeners started for still-blocked tunnel: %#v", session.Runtime.Listeners.TCP[7])
	}

	_ = blocker.Close()

	server.runtimeRetries = controlruntime.NewTunnelRetryTracker()
	if err := server.scanNonListeningTunnelRuntimeIssues(context.Background()); err != nil {
		t.Fatalf("scan runtime issues after active-group recovery: %v", err)
	}
	if issues := server.TunnelRuntimeIssues(); len(issues) != 0 {
		t.Fatalf("expected runtime issues to clear after active-group recovery: %#v", issues)
	}
	if len(session.Runtime.Listeners.TCP[7]) != 1 {
		t.Fatalf("expected polling to recover blocked tunnel listener, got %#v", session.Runtime.Listeners.TCP[7])
	}
	if len(session.Runtime.Listeners.TCP[8]) != 1 {
		t.Fatalf("expected healthy tunnel listener to remain active, got %#v", session.Runtime.Listeners.TCP[8])
	}
}

type runtimeScanRepository struct {
	groups []controlrepo.GroupRuntime
	err    error
}

func (r runtimeScanRepository) LoadGroupRuntimeByClientID(_ context.Context, _ [16]byte) (controlrepo.GroupRuntime, error) {
	if r.err != nil {
		return controlrepo.GroupRuntime{}, r.err
	}
	if len(r.groups) == 0 {
		return controlrepo.GroupRuntime{}, controlrepo.ErrGroupNotFound
	}
	return r.groups[0], nil
}

func (r runtimeScanRepository) LoadGroupRuntimeByID(_ context.Context, groupID int64) (controlrepo.GroupRuntime, error) {
	if r.err != nil {
		return controlrepo.GroupRuntime{}, r.err
	}
	for _, group := range r.groups {
		if group.ID == groupID {
			return group, nil
		}
	}
	return controlrepo.GroupRuntime{}, controlrepo.ErrGroupNotFound
}

func (r runtimeScanRepository) ListGroupRuntimes(_ context.Context) ([]controlrepo.GroupRuntime, error) {
	if r.err != nil {
		return nil, r.err
	}
	groups := make([]controlrepo.GroupRuntime, 0, len(r.groups))
	groups = append(groups, r.groups...)
	return groups, nil
}

func TestServerScanBacksOffRepeatedTunnelRecoveryAttempts(t *testing.T) {
	host, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}

	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	factory := bindtest.NewScriptedListenerFactory()
	factory.SetExternallyOccupied(listenKey, true)

	group := controlrepo.GroupRuntime{
		ID:          1,
		Name:        "group-a",
		Enabled:     true,
		EffectiveIP: "127.0.0.1",
		Snapshot: controlrepo.ConfigSnapshot{
			Version: 1,
			Tunnels: []protocol.TunnelEntry{
				{
					TunnelID:    7,
					Protocol:    protocol.ProtocolTCP,
					TunnelFlags: protocol.TunnelFlagEnabled,
					RemoteStart: listenKey.Port,
					RemoteEnd:   listenKey.Port,
					LocalHost:   host,
					LocalStart:  22,
					LocalEnd:    22,
				},
			},
		},
	}
	repo := runtimeScanRepository{groups: []controlrepo.GroupRuntime{group}}

	server := NewServer(
		Options{
			Repository: repo,
			Network: staticSnapshotReader{snapshot: network.Snapshot{
				AvailableIPs: []network.IPAddress{{Addr: "127.0.0.1", Family: network.FamilyIPv4}},
			}},
			ListenerFactory: factory,
			Timeouts:        testTimeouts(withRuntimeScanPoll(time.Hour)),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	session := newTestSessionState(
		controlrepo.GroupRuntime{ID: group.ID, Name: group.Name, Enabled: group.Enabled, EffectiveIP: group.EffectiveIP},
		group.Snapshot,
	)
	state := controlsession.NewState(group.ID, session.ID)
	desired := controlruntime.DesiredRuntimeFromGroup(group)
	state.Desired = &desired
	state.Applied = &controlsession.AppliedRuntimeSnapshot{Snapshot: desired}
	state.Conn = controlsession.ControlConnState{Attached: true, ConnID: "test-conn"}
	state.Phase = controlsession.SessionPhaseOnline
	state.RuntimePhase = controlsession.RuntimePhaseBinding
	session.SyncControlState(state)
	defer server.shutdownSession(session)

	if err := server.ensureTunnelListeners(serverConn, slog.New(slog.NewTextHandler(io.Discard, nil)), session); err != nil {
		t.Fatalf("ensure tunnel listeners with occupied port: %v", err)
	}
	attachProjectedRuntimeSessionForTest(context.Background(), server.supervisor, server.logger, serverConn, session)
	defer func() {
		server.supervisor.DetachRuntime(session.ID)
		session.ApplyControlEvent(controlsession.ControlConnClosed{Reason: "runtime unregistered"})
		server.supervisor.DispatchBySessionID(session.ID, controlsession.ControlConnClosed{Reason: "runtime unregistered"})
	}()

	callsBefore := len(factory.Calls())
	if err := server.scanNonListeningTunnelRuntimeIssues(context.Background()); err != nil {
		t.Fatalf("first recovery scan: %v", err)
	}
	waitForValue(t, func() int { return len(factory.Calls()) }, callsBefore+1)

	if err := server.scanNonListeningTunnelRuntimeIssues(context.Background()); err != nil {
		t.Fatalf("second recovery scan: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if calls := len(factory.Calls()); calls != callsBefore+1 {
		t.Fatalf("expected the second scan to respect backoff, got %d calls", calls)
	}

	server.runtimeRetries.Forget([]protocol.TunnelEntry{{TunnelID: 7}})
	if err := server.scanNonListeningTunnelRuntimeIssues(context.Background()); err != nil {
		t.Fatalf("third recovery scan: %v", err)
	}
	waitForValue(t, func() int { return len(factory.Calls()) }, callsBefore+2)
}

func waitForValue(t *testing.T, read func() int, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if read() >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for value %d, got %d", want, read())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
