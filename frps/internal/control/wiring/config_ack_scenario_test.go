//go:build testhooks

package wiring

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	"github.com/zightch/frp/frps/internal/control/bind/bindtest"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/pkg/protocol"
	sharedtestsupport "github.com/zightch/frp/frps/pkg/testsupport"
)

func TestServerScenarioRejectsOutOfOrderRecoveryAckWithoutLeavingPendingOrListeners(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")

	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	repo := &scriptedRuntimeRepository{
		group: scenarioGroup(tokenHash, controlrepo.ConfigSnapshot{
			Version:       1,
			GeneratedAtMs: 100,
		}),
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

	clientConn, done, initialFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer clientConn.Close()

	initialPush, err := protocol.UnmarshalConfigPush(initialFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	if initialPush.ConfigVersion != 1 || len(initialPush.Tunnels) != 0 {
		t.Fatalf("unexpected initial empty config.push: %#v", initialPush)
	}
	writeConfigAck(t, clientConn, initialFrame.RequestID, initialPush.ConfigVersion)
	waitForActiveGroupSession(t, server, repo.group.ID)

	active, ok := server.activeSession(repo.group.ID)
	if !ok || active == nil || active.session == nil {
		t.Fatalf("active session for group %d not found", repo.group.ID)
	}
	waitForIdleConfig(t, active.session)

	repo.SetGroup(scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 2, listenKey.Port)))

	refreshDone := refreshGroupAsync(server, repo.group.ID)

	recoveryFrame := readMessage(t, clientConn)
	if recoveryFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected recovery config.push, got %s", recoveryFrame.Type.String())
	}
	recoveryPush, err := protocol.UnmarshalConfigPush(recoveryFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal recovery config.push: %v", err)
	}
	if recoveryPush.ConfigVersion != 2 || len(recoveryPush.Tunnels) != 1 {
		t.Fatalf("unexpected recovery config.push: %#v", recoveryPush)
	}

	writeMessage(t, clientConn, buildConfigAckFrame(t, recoveryFrame.RequestID, 0, 1, protocol.StatusOK, ""))

	errorFrame := readMessage(t, clientConn)
	if errorFrame.Type != protocol.TypeError {
		t.Fatalf("expected error frame for out-of-order ack, got %s", errorFrame.Type.String())
	}
	errorBody, err := protocol.UnmarshalErrorBody(errorFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal error frame: %v", err)
	}
	if errorBody.ErrorCode != protocol.ErrorCodeProtocolBadBody || !strings.Contains(errorBody.Message, "config.ack version mismatch") {
		t.Fatalf("unexpected out-of-order ack error: %#v", errorBody)
	}

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not complete before stale ack shutdown")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("session did not exit after out-of-order ack")
	}

	stoppedState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		return len(observed.Server.Sessions) == 0 &&
			len(observed.Server.GroupSlots) == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0
	})
	if len(stoppedState.Server.Listeners) != 0 {
		t.Fatalf("expected no listeners after out-of-order ack closes session, got %#v", stoppedState.Server.Listeners)
	}

	replacementConn, replacementDone, replacementFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer replacementConn.Close()

	replacementPush, err := protocol.UnmarshalConfigPush(replacementFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal replacement config.push: %v", err)
	}
	if replacementPush.ConfigVersion != 2 || len(replacementPush.Tunnels) != 1 {
		t.Fatalf("unexpected replacement config.push: %#v", replacementPush)
	}
	writeConfigAck(t, replacementConn, replacementFrame.RequestID, replacementPush.ConfigVersion)

	finalState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.SnapshotVersion == 2 &&
			session.LastAckedConfigVersion == 2 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, listenKey) == 1
	})
	finalSession := requireObservedSession(t, finalState.Server, repo.group.ID)
	if finalState.Server.GroupSlots[repo.group.ID] != finalSession.SessionID {
		t.Fatalf("expected replacement session to own group slot after stale ack shutdown, got %#v", finalState.Server.GroupSlots)
	}

	assertHeartbeatStillWorks(t, replacementConn)

	_ = replacementConn.Close()
	select {
	case <-replacementDone:
	case <-time.After(2 * time.Second):
		t.Fatal("replacement session did not exit")
	}
}

func TestServerScenarioRejectsDuplicateRefreshAckWithoutLeavingListenersOrPending(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")

	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	repo := &scriptedRuntimeRepository{
		group: scenarioGroup(tokenHash, controlrepo.ConfigSnapshot{
			Version:       1,
			GeneratedAtMs: 100,
		}),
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

	clientConn, done, initialFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer clientConn.Close()

	initialPush, err := protocol.UnmarshalConfigPush(initialFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	writeConfigAck(t, clientConn, initialFrame.RequestID, initialPush.ConfigVersion)
	waitForActiveGroupSession(t, server, repo.group.ID)

	active, ok := server.activeSession(repo.group.ID)
	if !ok || active == nil || active.session == nil {
		t.Fatalf("active session for group %d not found", repo.group.ID)
	}
	waitForIdleConfig(t, active.session)

	repo.SetGroup(scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 2, listenKey.Port)))

	refreshDone := refreshGroupAsync(server, repo.group.ID)

	refreshFrame := readMessage(t, clientConn)
	if refreshFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected refresh config.push, got %s", refreshFrame.Type.String())
	}
	refreshPush, err := protocol.UnmarshalConfigPush(refreshFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal refresh config.push: %v", err)
	}
	if refreshPush.ConfigVersion != 2 || len(refreshPush.Tunnels) != 1 {
		t.Fatalf("unexpected refresh config.push: %#v", refreshPush)
	}
	writeConfigAck(t, clientConn, refreshFrame.RequestID, refreshPush.ConfigVersion)

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not complete")
	}

	runningState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.SnapshotVersion == 2 &&
			session.LastAckedConfigVersion == 2 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, listenKey) == 1
	})
	runningSession := requireObservedSession(t, runningState.Server, repo.group.ID)
	if runningState.Server.GroupSlots[repo.group.ID] != runningSession.SessionID {
		t.Fatalf("expected running refresh session to keep group slot, got %#v", runningState.Server.GroupSlots)
	}

	writeConfigAck(t, clientConn, refreshFrame.RequestID, refreshPush.ConfigVersion)

	errorFrame := readMessage(t, clientConn)
	if errorFrame.Type != protocol.TypeError {
		t.Fatalf("expected duplicate refresh ack to yield error frame, got %s", errorFrame.Type.String())
	}
	errorBody, err := protocol.UnmarshalErrorBody(errorFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal duplicate refresh ack error: %v", err)
	}
	if errorBody.ErrorCode != protocol.ErrorCodeProtocolBadBody || !strings.Contains(errorBody.Message, "unexpected config.ack requestId") {
		t.Fatalf("unexpected duplicate refresh ack error: %#v", errorBody)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("session did not exit after duplicate refresh ack")
	}

	stoppedState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		return len(observed.Server.Sessions) == 0 &&
			len(observed.Server.GroupSlots) == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0
	})
	if len(stoppedState.Server.Listeners) != 0 {
		t.Fatalf("expected no listeners after duplicate refresh ack closes session, got %#v", stoppedState.Server.Listeners)
	}
}
