//go:build testhooks

package wiring

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/clock"
	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	"github.com/zightch/frp/frps/internal/control/bind/bindtest"
	controlruntime "github.com/zightch/frp/frps/internal/control/runtime"
	"github.com/zightch/frp/frps/internal/testhooks"
	"github.com/zightch/frp/frps/pkg/protocol"
	sharedtestsupport "github.com/zightch/frp/frps/pkg/testsupport"
)

func TestServerScenarioRecoversNonListeningTunnelAfterPollingSeesOccupancyGone(t *testing.T) {
	controller := testhooks.NewController()
	restoreHooks := testhooks.Install(controller)
	defer restoreHooks()

	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	manual := clock.NewManual(time.Unix(0, 0))
	listenerFactory := bindtest.NewScriptedListenerFactory()
	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: 21001}
	listenerFactory.SetExternallyOccupied(listenKey, true)

	repo := &mutableRepository{
		group: scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 1, listenKey.Port)),
	}

	server := NewServer(
		Options{
			Repository:      repo,
			Network:         staticSnapshotReader{snapshot: localIPv4Snapshot("127.0.0.1")},
			Clock:           manual,
			Scheduler:       manual,
			ListenerFactory: listenerFactory,
			Timeouts:        testTimeouts(withRuntimeScanPoll(time.Second)),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	pollCtx, pollCancel := context.WithCancel(context.Background())
	defer pollCancel()
	server.startRuntimeIssuePolling(pollCtx)

	clientConn, done, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer clientConn.Close()

	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)

	blockedState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		tunnel := findObservedTunnel(observed.Server, repo.group.ID, 7)
		return session != nil &&
			strings.Contains(tunnel.RuntimeIssue, "端口冲突") &&
			tunnel.FinalStatus == "异常" &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0
	})

	blockedSession := requireObservedSession(t, blockedState.Server, repo.group.ID)
	blockedTunnel := requireObservedTunnel(t, blockedState.Server, repo.group.ID, 7)
	if blockedSession.Pending != nil {
		t.Fatalf("expected no pending config after startup bind failure, got %#v", blockedSession.Pending)
	}
	if blockedSession.LastAckedConfigVersion != 1 {
		t.Fatalf("expected startup ack to settle before polling recovery, got %#v", blockedSession)
	}
	if blockedTunnel.FinalStatus != "异常" || !strings.Contains(blockedTunnel.RuntimeIssue, "端口冲突") {
		t.Fatalf("unexpected blocked tunnel state: %#v", blockedTunnel)
	}
	if handleCountForPort(blockedState, listenKey) != 0 {
		t.Fatalf("expected no listener handle while port remains externally occupied, got %#v", blockedState.Listeners)
	}

	listenerFactory.SetExternallyOccupied(listenKey, false)
	manual.Advance(time.Second)
	manual.WaitIdle()
	waitForTestHook(t, controller, "runtime.scan.after_round", 1)

	recoveredState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		tunnel := findObservedTunnel(observed.Server, repo.group.ID, 7)
		return session != nil &&
			strings.TrimSpace(tunnel.RuntimeIssue) == "" &&
			tunnel.FinalStatus == "启用" &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, listenKey) == 1
	})

	recoveredSession := requireObservedSession(t, recoveredState.Server, repo.group.ID)
	recoveredTunnel := requireObservedTunnel(t, recoveredState.Server, repo.group.ID, 7)
	if recoveredSession.RecoveryMode != sharedtestsupport.RecoveryModeRunning {
		t.Fatalf("expected session to return to running after polling recovery, got %#v", recoveredSession)
	}
	if recoveredTunnel.FinalStatus != "启用" || recoveredTunnel.RuntimeIssue != "" {
		t.Fatalf("unexpected recovered tunnel state: %#v", recoveredTunnel)
	}
	if !listenerWorldHasCall(recoveredState, listenKey, controlbind.BindKindRuntimeStart) {
		t.Fatalf("expected polling recovery to start listener, got %#v", recoveredState.Listeners)
	}

	assertHeartbeatStillWorks(t, clientConn)

	closeControlAndWait(t, clientConn, done)
}

func TestServerScenarioKeepsRuntimeIssueUntilSamePortFlappingReallyRecovers(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: 21003}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	listenerFactory.SetExternallyOccupied(listenKey, true)

	repo := &mutableRepository{
		group: scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 1, listenKey.Port)),
	}

	server := NewServer(
		Options{
			Repository:      repo,
			Network:         staticSnapshotReader{snapshot: localIPv4Snapshot("127.0.0.1")},
			ListenerFactory: listenerFactory,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, done, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer clientConn.Close()

	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)

	blockedState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		tunnel := findObservedTunnel(observed.Server, repo.group.ID, 7)
		return tunnel != nil &&
			strings.Contains(tunnel.RuntimeIssue, "端口冲突") &&
			tunnel.FinalStatus == "异常" &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0
	})

	blockedTunnel := requireObservedTunnel(t, blockedState.Server, repo.group.ID, 7)
	if blockedTunnel.FinalStatus != "异常" || !strings.Contains(blockedTunnel.RuntimeIssue, "端口冲突") {
		t.Fatalf("unexpected startup blocked tunnel state: %#v", blockedTunnel)
	}

	controller := testhooks.NewController()
	controller.AddBarrier("control.listener.before_bind", 1)
	controller.AddBarrier("control.listener.before_bind", 2)
	restoreHooks := testhooks.Install(controller)
	defer restoreHooks()

	listenerFactory.SetExternallyOccupied(listenKey, false)
	firstScanDone := make(chan error, 1)
	go func() {
		firstScanDone <- server.scanNonListeningTunnelRuntimeIssues(context.Background())
	}()

	startHit := waitForTestHookHit(t, controller, "control.listener.before_bind", 1)
	if got := startHit.Fields["kind"]; got != "runtime_start" {
		t.Fatalf("expected recovery bind to be runtime_start, got %#v", startHit.Fields)
	}

	heldIssues := server.TunnelRuntimeIssues()
	if !strings.Contains(heldIssues[7], "端口冲突") {
		t.Fatalf("expected runtime issue to stay visible until listener recovery succeeds, got %#v", heldIssues)
	}
	heldListenerState := listenerFactory.ObserveState()
	if len(heldListenerState.Handles) != 0 {
		t.Fatalf("expected listener handles to stay down while recovery bind is blocked, got %#v", heldListenerState.Handles)
	}

	listenerFactory.SetExternallyOccupied(listenKey, true)
	if !controller.Release("control.listener.before_bind", 1) {
		t.Fatal("release runtime_start barrier failed")
	}

	select {
	case err := <-firstScanDone:
		if err != nil {
			t.Fatalf("first flapping scan failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("first flapping scan did not complete")
	}

	firstFlapState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		tunnel := findObservedTunnel(observed.Server, repo.group.ID, 7)
		return tunnel != nil &&
			strings.Contains(tunnel.RuntimeIssue, "端口冲突") &&
			tunnel.FinalStatus == "异常" &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0
	})
	if !strings.Contains(requireObservedTunnel(t, firstFlapState.Server, repo.group.ID, 7).RuntimeIssue, "端口冲突") {
		t.Fatalf("expected runtime issue after start lost race to external occupancy, got %#v", firstFlapState.Server.Tunnels)
	}

	server.runtimeRetries = controlruntime.NewTunnelRetryTracker()
	if err := server.scanNonListeningTunnelRuntimeIssues(context.Background()); err != nil {
		t.Fatalf("second flapping scan failed: %v", err)
	}

	secondFlapState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		tunnel := findObservedTunnel(observed.Server, repo.group.ID, 7)
		return tunnel != nil &&
			strings.Contains(tunnel.RuntimeIssue, "端口冲突") &&
			tunnel.FinalStatus == "异常" &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0
	})
	if !strings.Contains(requireObservedTunnel(t, secondFlapState.Server, repo.group.ID, 7).RuntimeIssue, "端口冲突") {
		t.Fatalf("expected runtime issue to survive repeated occupied scans, got %#v", secondFlapState.Server.Tunnels)
	}

	listenerFactory.SetExternallyOccupied(listenKey, false)
	server.runtimeRetries = controlruntime.NewTunnelRetryTracker()
	if err := server.scanNonListeningTunnelRuntimeIssues(context.Background()); err != nil {
		t.Fatalf("final recovery scan failed: %v", err)
	}

	recoveredState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		tunnel := findObservedTunnel(observed.Server, repo.group.ID, 7)
		return session != nil &&
			strings.TrimSpace(tunnel.RuntimeIssue) == "" &&
			tunnel.FinalStatus == "启用" &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, listenKey) == 1
	})

	recoveredSession := requireObservedSession(t, recoveredState.Server, repo.group.ID)
	recoveredTunnel := requireObservedTunnel(t, recoveredState.Server, repo.group.ID, 7)
	if recoveredSession.RecoveryMode != sharedtestsupport.RecoveryModeRunning {
		t.Fatalf("expected session to return to running after occupancy flap stops, got %#v", recoveredSession)
	}
	if recoveredTunnel.FinalStatus != "启用" || recoveredTunnel.RuntimeIssue != "" {
		t.Fatalf("unexpected recovered tunnel state after occupancy flap: %#v", recoveredTunnel)
	}
	if issues := server.TunnelRuntimeIssues(); len(issues) != 0 {
		t.Fatalf("expected runtime issues to clear only after real listener recovery, got %#v", issues)
	}

	assertHeartbeatStillWorks(t, clientConn)

	closeControlAndWait(t, clientConn, done)
}

func TestServerScenarioKeepsSessionAliveWhenPortBecomesOccupiedRightAfterStartupAck(t *testing.T) {
	controller := testhooks.NewController()
	controller.AddBarrier("control.listener.before_bind", 1)
	restoreHooks := testhooks.Install(controller)
	defer restoreHooks()

	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: 21021}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	repo := &mutableRepository{
		group: scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 1, listenKey.Port)),
	}

	server := NewServer(
		Options{
			Repository:      repo,
			Network:         staticSnapshotReader{snapshot: localIPv4Snapshot("127.0.0.1")},
			ListenerFactory: listenerFactory,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, done, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer clientConn.Close()

	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)

	bindHit := waitForTestHookHit(t, controller, "control.listener.before_bind", 1)
	if got := bindHit.Fields["kind"]; got != "runtime_start" {
		t.Fatalf("expected initial startup bind barrier to come from runtime_start, got %#v", bindHit.Fields)
	}

	preFaultState := sharedtestsupport.ObservedState{Server: server.ObserveState()}
	preFaultSession := requireObservedSession(t, preFaultState.Server, repo.group.ID)
	if preFaultSession.Pending != nil {
		t.Fatalf("expected pending config to clear before startup bind begins, got %#v", preFaultSession.Pending)
	}
	if preFaultSession.LastAckedConfigVersion != 1 {
		t.Fatalf("expected startup ack to be accepted before bind barrier, got %#v", preFaultSession)
	}

	listenerFactory.SetExternallyOccupied(listenKey, true)
	if !controller.Release("control.listener.before_bind", 1) {
		t.Fatal("release control.listener.before_bind[1] failed")
	}

	failedState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		tunnel := findObservedTunnel(observed.Server, repo.group.ID, 7)
		return session != nil &&
			strings.Contains(tunnel.RuntimeIssue, "端口冲突") &&
			tunnel.FinalStatus == "异常" &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0
	})

	failedSession := requireObservedSession(t, failedState.Server, repo.group.ID)
	failedTunnel := requireObservedTunnel(t, failedState.Server, repo.group.ID, 7)
	if failedSession.Pending != nil {
		t.Fatalf("expected no pending config after immediate startup occupancy fault, got %#v", failedSession.Pending)
	}
	if failedState.Server.GroupSlots[repo.group.ID] != failedSession.SessionID {
		t.Fatalf("expected group slot to stay occupied by active session, got %#v", failedState.Server.GroupSlots)
	}
	if failedTunnel.FinalStatus != "异常" || !strings.Contains(failedTunnel.RuntimeIssue, "端口冲突") {
		t.Fatalf("unexpected tunnel state after immediate occupancy fault: %#v", failedTunnel)
	}

	assertHeartbeatStillWorks(t, clientConn)

	closeControlAndWait(t, clientConn, done)
}

func TestServerScenarioShrinksToEmptyConfigWhenEffectiveIPBecomesInvalidRightAfterStartupAck(t *testing.T) {
	controller := testhooks.NewController()
	controller.AddBarrier("control.listener.before_bind", 1)
	restoreHooks := testhooks.Install(controller)
	defer restoreHooks()

	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: 21031}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	repo := &mutableRepository{
		group: scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 1, listenKey.Port)),
	}
	network := &mutableSnapshotReader{
		snapshot: localIPv4Snapshot("127.0.0.1"),
	}

	server := NewServer(
		Options{
			Repository:      repo,
			Network:         network,
			ListenerFactory: listenerFactory,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, done, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer clientConn.Close()

	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)

	bindHit := waitForTestHookHit(t, controller, "control.listener.before_bind", 1)
	if got := bindHit.Fields["kind"]; got != "runtime_start" {
		t.Fatalf("expected initial startup bind barrier to come from runtime_start, got %#v", bindHit.Fields)
	}
	waitForActiveGroupSession(t, server, repo.group.ID)

	active, ok := server.activeSession(repo.group.ID)
	if !ok || active == nil || active.session == nil {
		t.Fatalf("active session for group %d not found", repo.group.ID)
	}

	repo.group.EffectiveIP = "127.0.0.2"
	repo.group.Snapshot = scenarioTCPSnapshot(host, 2, listenKey.Port)

	refreshDone := refreshGroupAsync(server, repo.group.ID)

	emptyFrame := readMessage(t, clientConn)
	if emptyFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected empty config.push, got %s", emptyFrame.Type.String())
	}
	emptyPush, err := protocol.UnmarshalConfigPush(emptyFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal empty config.push: %v", err)
	}
	if emptyPush.ConfigVersion != 2 || len(emptyPush.Tunnels) != 0 {
		t.Fatalf("unexpected empty config.push after immediate effective_ip fault: %#v", emptyPush)
	}

	pendingState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending != nil &&
			session.Pending.Version == 2 &&
			session.Pending.TunnelCount == 0 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModePendingEmptyConfig
	})

	pendingSession := requireObservedSession(t, pendingState.Server, repo.group.ID)
	if pendingSession.Pending == nil || pendingSession.Pending.Version != 2 || pendingSession.Pending.TunnelCount != 0 {
		t.Fatalf("unexpected pending empty config state: %#v", pendingSession)
	}

	if !controller.Release("control.listener.before_bind", 1) {
		t.Fatal("release control.listener.before_bind[1] failed")
	}
	writeConfigAck(t, clientConn, emptyFrame.RequestID, emptyPush.ConfigVersion)

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not complete")
	}
	waitForIdleConfig(t, active.session)

	finalState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		tunnel := findObservedTunnel(observed.Server, repo.group.ID, 7)
		return session != nil &&
			session.Pending == nil &&
			session.SnapshotVersion == 2 &&
			session.SnapshotTunnelCount == 0 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeEmptyConfig &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0 &&
			strings.Contains(tunnel.RuntimeIssue, "当前不存在于本机") &&
			tunnel.FinalStatus == "异常"
	})

	finalSession := requireObservedSession(t, finalState.Server, repo.group.ID)
	finalTunnel := requireObservedTunnel(t, finalState.Server, repo.group.ID, 7)
	if finalSession.SnapshotTunnelCount != 0 || finalSession.RecoveryMode != sharedtestsupport.RecoveryModeEmptyConfig {
		t.Fatalf("unexpected session state after immediate effective_ip fault: %#v", finalSession)
	}
	if !strings.Contains(finalTunnel.RuntimeIssue, "当前不存在于本机") || finalTunnel.FinalStatus != "异常" {
		t.Fatalf("unexpected tunnel state after immediate effective_ip fault: %#v", finalTunnel)
	}

	assertHeartbeatStillWorks(t, clientConn)

	closeControlAndWait(t, clientConn, done)
}
