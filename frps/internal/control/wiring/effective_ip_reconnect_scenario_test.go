//go:build testhooks

package wiring

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	"github.com/zightch/frp/frps/internal/control/bind/bindtest"
	"github.com/zightch/frp/frps/pkg/protocol"
	sharedtestsupport "github.com/zightch/frp/frps/pkg/testsupport"
)

func TestServerScenarioReconnectAfterEmptyConfigClearsOldRuntimeIssueAndListeners(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	port := uint16(freeTCPPort(t))
	initialListenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: port}
	recoveredListenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.2", Port: port}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	repo := &mutableRepository{
		group: scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 1, port)),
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

	firstConn, firstDone, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer firstConn.Close()

	initialPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	writeConfigAck(t, firstConn, configFrame.RequestID, initialPush.ConfigVersion)

	runningState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			session.SnapshotVersion == 1 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, initialListenKey) == 1
	})

	firstSession := requireObservedSession(t, runningState.Server, repo.group.ID)
	firstSessionID := firstSession.SessionID

	repo.group.EffectiveIP = "127.0.0.2"
	repo.group.Snapshot = scenarioTCPSnapshot(host, 2, port)

	refreshDone := refreshGroupAsync(server, repo.group.ID)

	emptyFrame := readMessage(t, firstConn)
	if emptyFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected empty config.push, got %s", emptyFrame.Type.String())
	}
	emptyPush, err := protocol.UnmarshalConfigPush(emptyFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal empty config.push: %v", err)
	}
	if emptyPush.ConfigVersion != 2 || len(emptyPush.Tunnels) != 0 {
		t.Fatalf("unexpected empty config.push: %#v", emptyPush)
	}
	writeConfigAck(t, firstConn, emptyFrame.RequestID, emptyPush.ConfigVersion)

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not complete")
	}

	emptyState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		tunnel := findObservedTunnel(observed.Server, repo.group.ID, 7)
		return session != nil &&
			session.Pending == nil &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeEmptyConfig &&
			session.SnapshotVersion == 2 &&
			session.SnapshotTunnelCount == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, initialListenKey) == 0 &&
			handleCountForPort(observed, recoveredListenKey) == 0 &&
			tunnel != nil &&
			strings.Contains(tunnel.RuntimeIssue, "当前不存在于本机")
	})

	emptySession := requireObservedSession(t, emptyState.Server, repo.group.ID)
	if emptyState.Server.GroupSlots[repo.group.ID] != emptySession.SessionID {
		t.Fatalf("expected empty-config session to keep group slot, got %#v", emptyState.Server.GroupSlots)
	}

	network.setSnapshot(localIPv4Snapshot("127.0.0.1", "127.0.0.2"))

	_ = firstConn.Close()
	select {
	case <-firstDone:
	case <-time.After(2 * time.Second):
		t.Fatal("empty-config session did not exit")
	}

	stoppedState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		return len(observed.Server.Sessions) == 0 &&
			len(observed.Server.GroupSlots) == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, initialListenKey) == 0 &&
			handleCountForPort(observed, recoveredListenKey) == 0
	})
	if len(stoppedState.Server.Listeners) != 0 {
		t.Fatalf("expected no attached listeners after old empty-config session exit, got %#v", stoppedState.Server.Listeners)
	}

	secondConn, secondDone, secondConfigFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer secondConn.Close()

	secondPush, err := protocol.UnmarshalConfigPush(secondConfigFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal replacement config.push: %v", err)
	}
	if secondPush.ConfigVersion != 2 || len(secondPush.Tunnels) != 1 {
		t.Fatalf("unexpected replacement config.push: %#v", secondPush)
	}
	writeConfigAck(t, secondConn, secondConfigFrame.RequestID, secondPush.ConfigVersion)

	finalState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		tunnel := findObservedTunnel(observed.Server, repo.group.ID, 7)
		return session != nil &&
			session.Pending == nil &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			session.SnapshotVersion == 2 &&
			session.LastAckedConfigVersion == 2 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, initialListenKey) == 0 &&
			handleCountForPort(observed, recoveredListenKey) == 1 &&
			tunnel != nil &&
			strings.TrimSpace(tunnel.RuntimeIssue) == "" &&
			tunnel.FinalStatus == "启用"
	})

	finalSession := requireObservedSession(t, finalState.Server, repo.group.ID)
	if finalSession.SessionID == firstSessionID {
		t.Fatalf("expected reconnect to create a new session, got %#v", finalSession)
	}
	if finalState.Server.GroupSlots[repo.group.ID] != finalSession.SessionID {
		t.Fatalf("expected group slot to belong to replacement session, got %#v", finalState.Server.GroupSlots)
	}
	if issues := server.TunnelRuntimeIssues(); len(issues) != 0 {
		t.Fatalf("expected stale runtime issue to clear after reconnect, got %#v", issues)
	}

	assertHeartbeatStillWorks(t, secondConn)

	_ = secondConn.Close()
	select {
	case <-secondDone:
	case <-time.After(2 * time.Second):
		t.Fatal("replacement session did not exit")
	}
}

func TestServerScenarioReconnectAfterPendingRecoveryPushDropsOldPendingConfig(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	port := uint16(freeTCPPort(t))
	initialListenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: port}
	recoveredListenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.2", Port: port}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	repo := &mutableRepository{
		group: scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 1, port)),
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

	firstConn, firstDone, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer firstConn.Close()

	initialPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	writeConfigAck(t, firstConn, configFrame.RequestID, initialPush.ConfigVersion)

	waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			session.SnapshotVersion == 1 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, initialListenKey) == 1
	})

	repo.group.EffectiveIP = "127.0.0.2"
	repo.group.Snapshot = scenarioTCPSnapshot(host, 2, port)

	refreshDone := refreshGroupAsync(server, repo.group.ID)

	emptyFrame := readMessage(t, firstConn)
	if emptyFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected empty config.push, got %s", emptyFrame.Type.String())
	}
	emptyPush, err := protocol.UnmarshalConfigPush(emptyFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal empty config.push: %v", err)
	}
	if emptyPush.ConfigVersion != 2 || len(emptyPush.Tunnels) != 0 {
		t.Fatalf("unexpected empty config.push: %#v", emptyPush)
	}
	writeConfigAck(t, firstConn, emptyFrame.RequestID, emptyPush.ConfigVersion)

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not complete")
	}

	emptyState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeEmptyConfig &&
			session.SnapshotVersion == 2 &&
			session.SnapshotTunnelCount == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, initialListenKey) == 0 &&
			handleCountForPort(observed, recoveredListenKey) == 0
	})

	firstSession := requireObservedSession(t, emptyState.Server, repo.group.ID)
	firstSessionID := firstSession.SessionID

	network.setSnapshot(localIPv4Snapshot("127.0.0.1", "127.0.0.2"))

	scanDone := make(chan error, 1)
	go func() {
		scanDone <- server.scanNonListeningTunnelRuntimeIssues(context.Background())
	}()

	recoveredFrame := readMessage(t, firstConn)
	if recoveredFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected recovery config.push, got %s", recoveredFrame.Type.String())
	}
	recoveredPush, err := protocol.UnmarshalConfigPush(recoveredFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal recovery config.push: %v", err)
	}
	if recoveredPush.ConfigVersion != 2 || len(recoveredPush.Tunnels) != 1 {
		t.Fatalf("unexpected recovery config.push: %#v", recoveredPush)
	}

	pendingState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending != nil &&
			session.Pending.Version == 2 &&
			session.Pending.TunnelCount == 1 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModePendingFullConfig &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, initialListenKey) == 0 &&
			handleCountForPort(observed, recoveredListenKey) == 0
	})

	pendingSession := requireObservedSession(t, pendingState.Server, repo.group.ID)
	if pendingSession.SessionID != firstSessionID {
		t.Fatalf("expected pending recovery config to belong to original session, got %#v", pendingSession)
	}

	_ = firstConn.Close()
	select {
	case <-firstDone:
	case <-time.After(2 * time.Second):
		t.Fatal("original session with pending recovery config did not exit")
	}

	select {
	case err := <-scanDone:
		if err != nil {
			t.Fatalf("scan runtime issues after reconnect prep: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("scan did not complete")
	}

	stoppedState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		return len(observed.Server.Sessions) == 0 &&
			len(observed.Server.GroupSlots) == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, initialListenKey) == 0 &&
			handleCountForPort(observed, recoveredListenKey) == 0
	})
	if len(stoppedState.Server.Listeners) != 0 {
		t.Fatalf("expected no attached listeners after pending recovery session exit, got %#v", stoppedState.Server.Listeners)
	}

	secondConn, secondDone, secondConfigFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer secondConn.Close()

	secondPush, err := protocol.UnmarshalConfigPush(secondConfigFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal replacement config.push: %v", err)
	}
	if secondPush.ConfigVersion != 2 || len(secondPush.Tunnels) != 1 {
		t.Fatalf("unexpected replacement config.push: %#v", secondPush)
	}
	writeConfigAck(t, secondConn, secondConfigFrame.RequestID, secondPush.ConfigVersion)

	finalState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			session.SnapshotVersion == 2 &&
			session.LastAckedConfigVersion == 2 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, initialListenKey) == 0 &&
			handleCountForPort(observed, recoveredListenKey) == 1
	})

	finalSession := requireObservedSession(t, finalState.Server, repo.group.ID)
	if finalSession.SessionID == firstSessionID {
		t.Fatalf("expected replacement session after old pending config disconnect, got %#v", finalSession)
	}
	if finalSession.Pending != nil {
		t.Fatalf("expected old pending config not to leak into replacement session, got %#v", finalSession)
	}
	if finalState.Server.GroupSlots[repo.group.ID] != finalSession.SessionID {
		t.Fatalf("expected group slot to move to replacement session, got %#v", finalState.Server.GroupSlots)
	}
	if issues := server.TunnelRuntimeIssues(); len(issues) != 0 {
		t.Fatalf("expected runtime issues to be clear after replacement session recovery, got %#v", issues)
	}

	assertHeartbeatStillWorks(t, secondConn)

	_ = secondConn.Close()
	select {
	case <-secondDone:
	case <-time.After(2 * time.Second):
		t.Fatal("replacement session did not exit")
	}
}
