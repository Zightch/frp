//go:build testhooks

package wiring

import (
	"context"
	"io"
	"log/slog"
	"net"
	"strconv"
	"testing"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	"github.com/zightch/frp/frps/internal/control/bind/bindtest"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/internal/testhooks"
	"github.com/zightch/frp/frps/pkg/protocol"
	sharedtestsupport "github.com/zightch/frp/frps/pkg/testsupport"
	"github.com/zightch/frp/frps/pkg/transport/transporttest"
)

func TestServerScenarioLateDelayedAckFromClosedSessionDoesNotPolluteReplacementSession(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")

	initialKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	replacementKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPortExcept(t, int(initialKey.Port)))}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	frameIO := transporttest.NewScriptedFrameIO()
	frameIO.AddRule(transporttest.ScriptedRule{
		ConnID:     "old-session",
		Direction:  sharedtestsupport.FrameDirectionClientToServer,
		FrameType:  protocol.TypeConfigAck,
		Occurrence: 1,
		Action:     sharedtestsupport.FrameActionDelay,
	})

	repo := &scriptedRuntimeRepository{
		group: scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 1, initialKey.Port)),
	}

	server := NewServer(
		Options{
			Repository:      repo,
			Network:         staticSnapshotReader{snapshot: localIPv4Snapshot("127.0.0.1")},
			ListenerFactory: listenerFactory,
			FrameIO:         frameIO,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	oldClient, oldDone, initialFrame := authenticateScriptedServerSession(t, server, frameIO, "old-session", tokenID, tokenHash)
	defer oldClient.Close()

	initialPush, err := protocol.UnmarshalConfigPush(initialFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	oldClient.writeConfigAck(t, initialFrame.RequestID, initialPush.ConfigVersion)

	pendingState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending != nil &&
			session.Pending.Version == 1 &&
			session.Pending.TunnelCount == 1 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, initialKey) == 0 &&
			handleCountForPort(observed, replacementKey) == 0
	})
	if pendingState.Server.GroupSlots[repo.group.ID] == 0 {
		t.Fatalf("expected pending old session to occupy group slot, got %#v", pendingState.Server.GroupSlots)
	}

	repo.SetGroup(scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 2, replacementKey.Port)))
	server.RefreshGroup(repo.group.ID)

	select {
	case <-oldDone:
	case <-time.After(2 * time.Second):
		t.Fatal("old pending session did not exit after refresh forced replacement")
	}

	stoppedState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		return len(observed.Server.Sessions) == 0 &&
			len(observed.Server.GroupSlots) == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, initialKey) == 0 &&
			handleCountForPort(observed, replacementKey) == 0
	})
	if len(stoppedState.Server.Listeners) != 0 {
		t.Fatalf("expected no listeners after old pending session closes, got %#v", stoppedState.Server.Listeners)
	}

	newClient, newDone, replacementFrame := authenticateScriptedServerSession(t, server, frameIO, "new-session", tokenID, tokenHash)
	defer newClient.Close()

	replacementPush, err := protocol.UnmarshalConfigPush(replacementFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal replacement config.push: %v", err)
	}
	if replacementPush.ConfigVersion != 2 || len(replacementPush.Tunnels) != 1 || replacementPush.Tunnels[0].RemoteStart != replacementKey.Port {
		t.Fatalf("unexpected replacement config.push: %#v", replacementPush)
	}
	newClient.writeConfigAck(t, replacementFrame.RequestID, replacementPush.ConfigVersion)

	runningState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.SnapshotVersion == 2 &&
			session.LastAckedConfigVersion == 2 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, initialKey) == 0 &&
			handleCountForPort(observed, replacementKey) == 1
	})
	runningSession := requireObservedSession(t, runningState.Server, repo.group.ID)
	if runningState.Server.GroupSlots[repo.group.ID] != runningSession.SessionID {
		t.Fatalf("expected replacement session to own group slot, got %#v", runningState.Server.GroupSlots)
	}

	if released := frameIO.ReleaseDelayed(transporttest.ReleaseFilter{
		ConnID:    "old-session",
		Direction: sharedtestsupport.FrameDirectionClientToServer,
		FrameType: protocol.TypeConfigAck.String(),
	}); released != 0 {
		t.Fatalf("expected delayed old config.ack to stay undeliverable after replacement, got %d", released)
	}
	assertNoExtraScriptedControlFrame(t, newClient, "expected no old-session config.ack to leak into replacement session")
	assertScriptedHeartbeatStillWorks(t, newClient)

	_ = newClient.Close()
	select {
	case <-newDone:
	case <-time.After(2 * time.Second):
		t.Fatal("replacement session did not exit")
	}
}

func TestServerScenarioRefreshConfigPushWriteFailureDoesNotLeakPendingIntoReplacementSession(t *testing.T) {
	controller := testhooks.NewController()
	controller.AddBarrier("control.config_push.before_write", 2)
	restoreHooks := testhooks.Install(controller)
	defer restoreHooks()

	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")

	initialKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	replacementKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPortExcept(t, int(initialKey.Port)))}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	frameIO := transporttest.NewScriptedFrameIO()
	frameIO.AddRule(transporttest.ScriptedRule{
		ConnID:     "old-session",
		Direction:  sharedtestsupport.FrameDirectionServerToClient,
		FrameType:  protocol.TypeConfigPush,
		Occurrence: 2,
		Action:     sharedtestsupport.FrameActionError,
		Err:        net.ErrClosed,
	})

	repo := &scriptedRuntimeRepository{
		group: scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 1, initialKey.Port)),
	}

	server := NewServer(
		Options{
			Repository:      repo,
			Network:         staticSnapshotReader{snapshot: localIPv4Snapshot("127.0.0.1")},
			ListenerFactory: listenerFactory,
			FrameIO:         frameIO,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	oldClient, oldDone, initialFrame := authenticateScriptedServerSession(t, server, frameIO, "old-session", tokenID, tokenHash)
	defer oldClient.Close()

	initialPush, err := protocol.UnmarshalConfigPush(initialFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	oldClient.writeConfigAck(t, initialFrame.RequestID, initialPush.ConfigVersion)

	runningState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.SnapshotVersion == 1 &&
			session.LastAckedConfigVersion == 1 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, initialKey) == 1 &&
			handleCountForPort(observed, replacementKey) == 0
	})
	oldSession := requireObservedSession(t, runningState.Server, repo.group.ID)
	if runningState.Server.GroupSlots[repo.group.ID] != oldSession.SessionID {
		t.Fatalf("expected running old session to own group slot before refresh write failure, got %#v", runningState.Server.GroupSlots)
	}

	repo.SetGroup(scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 2, replacementKey.Port)))

	refreshDone := refreshGroupAsync(server, repo.group.ID)

	pushHit := waitForTestHookHit(t, controller, "control.config_push.before_write", 2)
	if got := pushHit.Fields["config_version"]; got != uint64(2) {
		t.Fatalf("expected refresh write-failure window to stage config version 2, got %#v", pushHit.Fields)
	}
	if got := pushHit.Fields["tunnel_count"]; got != 1 {
		t.Fatalf("expected refresh write-failure window to stage one tunnel, got %#v", pushHit.Fields)
	}

	pendingState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending != nil &&
			session.Pending.Version == 2 &&
			session.Pending.TunnelCount == 1 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModePendingFullConfig &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, initialKey) == 0 &&
			handleCountForPort(observed, replacementKey) == 0
	})
	pendingSession := requireObservedSession(t, pendingState.Server, repo.group.ID)
	if pendingSession.SessionID != oldSession.SessionID {
		t.Fatalf("expected failed refresh pending state to stay on original session, got %#v", pendingSession)
	}

	if !controller.Release("control.config_push.before_write", 2) {
		t.Fatal("release config_push.before_write[2] failed")
	}

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not return after config.push write failure")
	}

	select {
	case <-oldDone:
	case <-time.After(2 * time.Second):
		t.Fatal("old session did not exit after config.push write failure")
	}

	beforeCloseHit := waitForTestHookHit(t, controller, "control.listener.before_close", 1)
	afterCloseHit := waitForTestHookHit(t, controller, "control.listener.after_close", 1)
	expectedAddr := net.JoinHostPort(initialKey.IP, strconv.Itoa(int(initialKey.Port)))
	if got := beforeCloseHit.Fields["protocol"]; got != "tcp" {
		t.Fatalf("expected refresh failure close hook to target tcp listener, got %#v", beforeCloseHit.Fields)
	}
	if got := beforeCloseHit.Fields["addr"]; got != expectedAddr {
		t.Fatalf("expected refresh failure close hook to target %s, got %#v", expectedAddr, beforeCloseHit.Fields)
	}
	if got := afterCloseHit.Fields["addr"]; got != expectedAddr {
		t.Fatalf("expected refresh failure after_close hook to target %s, got %#v", expectedAddr, afterCloseHit.Fields)
	}

	stoppedState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		return len(observed.Server.Sessions) == 0 &&
			len(observed.Server.GroupSlots) == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, initialKey) == 0 &&
			handleCountForPort(observed, replacementKey) == 0
	})
	if len(stoppedState.Server.Listeners) != 0 {
		t.Fatalf("expected no listeners after refresh write failure closed old session, got %#v", stoppedState.Server.Listeners)
	}

	newClient, newDone, replacementFrame := authenticateScriptedServerSession(t, server, frameIO, "new-session", tokenID, tokenHash)
	defer newClient.Close()

	replacementPush, err := protocol.UnmarshalConfigPush(replacementFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal replacement config.push: %v", err)
	}
	if replacementPush.ConfigVersion != 2 || len(replacementPush.Tunnels) != 1 || replacementPush.Tunnels[0].RemoteStart != replacementKey.Port {
		t.Fatalf("unexpected replacement config.push after refresh write failure: %#v", replacementPush)
	}
	newClient.writeConfigAck(t, replacementFrame.RequestID, replacementPush.ConfigVersion)

	finalState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.SnapshotVersion == 2 &&
			session.LastAckedConfigVersion == 2 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, initialKey) == 0 &&
			handleCountForPort(observed, replacementKey) == 1
	})
	finalSession := requireObservedSession(t, finalState.Server, repo.group.ID)
	if finalSession.SessionID == oldSession.SessionID {
		t.Fatalf("expected replacement session after refresh write failure, got %#v", finalSession)
	}
	if finalSession.Pending != nil {
		t.Fatalf("expected no stale pending config after refresh write failure replacement, got %#v", finalSession)
	}
	if finalState.Server.GroupSlots[repo.group.ID] != finalSession.SessionID {
		t.Fatalf("expected replacement session to own group slot after refresh write failure, got %#v", finalState.Server.GroupSlots)
	}

	assertNoExtraScriptedControlFrame(t, newClient, "expected failed old config.push not to leak any extra frame into replacement session")
	assertScriptedHeartbeatStillWorks(t, newClient)

	_ = newClient.Close()
	select {
	case <-newDone:
	case <-time.After(2 * time.Second):
		t.Fatal("replacement session did not exit")
	}
}

func TestServerScenarioDelayedOldHeartbeatAndErrorFramesDoNotAffectReplacementSession(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")

	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	frameIO := transporttest.NewScriptedFrameIO()
	frameIO.AddRule(transporttest.ScriptedRule{
		ConnID:     "old-session",
		Direction:  sharedtestsupport.FrameDirectionClientToServer,
		FrameType:  protocol.TypeHeartbeatPing,
		Occurrence: 1,
		Action:     sharedtestsupport.FrameActionDelay,
	})
	frameIO.AddRule(transporttest.ScriptedRule{
		ConnID:     "old-session",
		Direction:  sharedtestsupport.FrameDirectionServerToClient,
		FrameType:  protocol.TypeError,
		Occurrence: 1,
		Action:     sharedtestsupport.FrameActionDelay,
	})

	repo := &scriptedRuntimeRepository{
		group: scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 1, listenKey.Port)),
	}

	server := NewServer(
		Options{
			Repository:      repo,
			Network:         staticSnapshotReader{snapshot: localIPv4Snapshot("127.0.0.1")},
			ListenerFactory: listenerFactory,
			FrameIO:         frameIO,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	oldClient, oldDone, initialFrame := authenticateScriptedServerSession(t, server, frameIO, "old-session", tokenID, tokenHash)
	defer oldClient.Close()

	initialPush, err := protocol.UnmarshalConfigPush(initialFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	oldClient.writeConfigAck(t, initialFrame.RequestID, initialPush.ConfigVersion)

	runningState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.SnapshotVersion == 1 &&
			session.LastAckedConfigVersion == 1 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, listenKey) == 1
	})
	oldSession := requireObservedSession(t, runningState.Server, repo.group.ID)
	if runningState.Server.GroupSlots[repo.group.ID] != oldSession.SessionID {
		t.Fatalf("expected old session to own group slot before reconnect, got %#v", runningState.Server.GroupSlots)
	}

	oldClient.writeHeartbeatPing(t, 11)
	oldClient.writeConfigAck(t, initialFrame.RequestID, initialPush.ConfigVersion)

	select {
	case <-oldDone:
	case <-time.After(2 * time.Second):
		t.Fatal("old session did not exit after delayed heartbeat plus duplicate ack")
	}

	stoppedState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		return len(observed.Server.Sessions) == 0 &&
			len(observed.Server.GroupSlots) == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0
	})
	if len(stoppedState.Server.Listeners) != 0 {
		t.Fatalf("expected no listeners after old session exits, got %#v", stoppedState.Server.Listeners)
	}

	newClient, newDone, replacementFrame := authenticateScriptedServerSession(t, server, frameIO, "new-session", tokenID, tokenHash)
	defer newClient.Close()

	replacementPush, err := protocol.UnmarshalConfigPush(replacementFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal replacement config.push: %v", err)
	}
	if replacementPush.ConfigVersion != 1 || len(replacementPush.Tunnels) != 1 {
		t.Fatalf("unexpected replacement config.push: %#v", replacementPush)
	}
	newClient.writeConfigAck(t, replacementFrame.RequestID, replacementPush.ConfigVersion)

	replacementState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.SnapshotVersion == 1 &&
			session.LastAckedConfigVersion == 1 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, listenKey) == 1
	})
	replacementSession := requireObservedSession(t, replacementState.Server, repo.group.ID)
	if replacementState.Server.GroupSlots[repo.group.ID] != replacementSession.SessionID {
		t.Fatalf("expected replacement session to own group slot, got %#v", replacementState.Server.GroupSlots)
	}

	if released := frameIO.ReleaseDelayed(transporttest.ReleaseFilter{
		ConnID:    "old-session",
		Direction: sharedtestsupport.FrameDirectionClientToServer,
		FrameType: protocol.TypeHeartbeatPing.String(),
	}); released != 0 {
		t.Fatalf("expected delayed old heartbeat to stay undeliverable after replacement, got %d", released)
	}
	if released := frameIO.ReleaseDelayed(transporttest.ReleaseFilter{
		ConnID:    "old-session",
		Direction: sharedtestsupport.FrameDirectionServerToClient,
		FrameType: protocol.TypeError.String(),
	}); released != 0 {
		t.Fatalf("expected delayed old error frame to stay on closed old connection, got %d", released)
	}

	assertNoExtraScriptedControlFrame(t, newClient, "expected no delayed old-session frame to leak into replacement session")
	assertScriptedHeartbeatStillWorks(t, newClient)

	_ = newClient.Close()
	select {
	case <-newDone:
	case <-time.After(2 * time.Second):
		t.Fatal("replacement session did not exit")
	}
}

func TestServerSecondClaimRejectedWhileOldSessionOwnsSlot(t *testing.T) {
	server := NewServer(
		Options{},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	group := controlrepo.GroupRuntime{ID: 1, Name: "group-a"}
	oldSession := newTestSessionState(group, controlrepo.ConfigSnapshot{Version: 1})
	oldSession.ID = 1
	newSession := newTestSessionState(group, controlrepo.ConfigSnapshot{Version: 2})
	newSession.ID = 2

	oldClient, oldServer := net.Pipe()
	defer oldClient.Close()
	defer oldServer.Close()
	newClient, newServer := net.Pipe()
	defer newClient.Close()
	defer newServer.Close()

	attachProjectedRuntimeSessionForTest(context.Background(), server.supervisor, server.logger, oldServer, oldSession)
	if state := server.ObserveState(); state.GroupSlots[group.ID] != oldSession.ID {
		t.Fatalf("expected old session to own group slot, got %#v", state.GroupSlots)
	}

	// 槽位被占用就拒绝，不区分 client_id：第二条登录拿不到槽位。
	if claim := server.supervisor.ClaimAuthenticatedGroupSlot(group.ID, newSession.ID, ""); claim.Accepted {
		t.Fatalf("expected second claim to be rejected, got %#v", claim)
	}

	state := server.ObserveState()
	if got := state.GroupSlots[group.ID]; got != oldSession.ID {
		t.Fatalf("expected old session to keep group slot, got %#v", state.GroupSlots)
	}
	if len(state.Sessions) != 1 || state.Sessions[0].SessionID != oldSession.ID {
		t.Fatalf("expected only the old session to remain active, got %#v", state.Sessions)
	}

	// 旧会话退出释放槽位后，后续登录才能认领。
	server.supervisor.DetachRuntime(oldSession.ID)
	server.supervisor.DispatchBySessionID(oldSession.ID, controlsession.ControlConnClosed{Reason: "runtime unregistered"})
	waitForInactiveGroupSession(t, server, group.ID)

	if claim := server.supervisor.ClaimAuthenticatedGroupSlot(group.ID, newSession.ID, ""); !claim.Accepted {
		t.Fatalf("expected claim to be accepted after old session released slot, got %#v", claim)
	}
}
