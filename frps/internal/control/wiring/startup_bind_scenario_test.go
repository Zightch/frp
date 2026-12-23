//go:build testhooks

package wiring

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	"github.com/zightch/frp/frps/internal/control/bind/bindtest"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/internal/testhooks"
	"github.com/zightch/frp/frps/pkg/protocol"
	sharedtestsupport "github.com/zightch/frp/frps/pkg/testsupport"
)

func TestServerScenarioReleasingBlockedStartupBindAfterClientDisconnectLeavesNoListenerLeak(t *testing.T) {
	controller := testhooks.NewController()
	controller.AddBarrier("control.listener.before_bind", 1)
	restoreHooks := testhooks.Install(controller)
	defer restoreHooks()

	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")

	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	repo := &scriptedRuntimeRepository{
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
		t.Fatalf("expected blocked bind to come from runtime_start, got %#v", bindHit.Fields)
	}

	_ = clientConn.Close()
	if !controller.Release("control.listener.before_bind", 1) {
		t.Fatal("release startup bind barrier failed")
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("session did not exit after client disconnect raced with blocked bind")
	}

	finalState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		return len(observed.Server.Sessions) == 0 &&
			len(observed.Server.GroupSlots) == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0
	})
	if len(finalState.Server.Listeners) != 0 {
		t.Fatalf("expected no listener leak after client disconnect race, got %#v", finalState.Server.Listeners)
	}
	assertNoListenerHandles(t, finalState, listenKey)
}

func TestServerScenarioSecondLoginRejectedWhileBlockedStartupBindActive(t *testing.T) {
	controller := testhooks.NewController()
	controller.AddBarrier("control.listener.before_bind", 1)
	restoreHooks := testhooks.Install(controller)
	defer restoreHooks()

	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")

	initialKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	replacementKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPortExcept(t, int(initialKey.Port)))}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	repo := &scriptedRuntimeRepository{
		group: scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 1, initialKey.Port)),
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

	oldConn, oldDone, initialFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer oldConn.Close()

	initialPush, err := protocol.UnmarshalConfigPush(initialFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	writeConfigAck(t, oldConn, initialFrame.RequestID, initialPush.ConfigVersion)

	bindHit := waitForTestHookHit(t, controller, "control.listener.before_bind", 1)
	if got := bindHit.Fields["kind"]; got != "runtime_start" {
		t.Fatalf("expected blocked startup bind to come from runtime_start, got %#v", bindHit.Fields)
	}
	if got := bindHit.Fields["port"]; got != initialKey.Port {
		t.Fatalf("expected blocked startup bind to target old port %d, got %#v", initialKey.Port, bindHit.Fields)
	}

	repo.SetGroup(scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 2, replacementKey.Port)))

	oldState := server.ObserveState()
	oldSessionID := oldState.GroupSlots[repo.group.ID]
	if oldSessionID == 0 {
		t.Fatalf("expected old session to own group slot while bind is blocked, got %#v", oldState.GroupSlots)
	}

	// 槽位被旧会话占用时，第二条登录直接收到 1107，不会影响旧会话或阻塞中的 bind。
	errorBody := authenticateServerSessionExpectError(t, server, tokenID, tokenHash)
	if errorBody.ErrorCode != protocol.ErrorCodeAuthClientLimitReached {
		t.Fatalf("expected second login to be rejected with 1107, got %#v", errorBody)
	}

	select {
	case <-oldDone:
		t.Fatal("old session exited after second login was rejected")
	default:
	}
	afterRejection := server.ObserveState()
	if got := afterRejection.GroupSlots[repo.group.ID]; got != oldSessionID {
		t.Fatalf("expected old session to keep group slot after rejected login, got %#v", afterRejection.GroupSlots)
	}
	if len(afterRejection.Sessions) != 1 || afterRejection.Sessions[0].SessionID != oldSessionID {
		t.Fatalf("expected only the old session to remain active, got %#v", afterRejection.Sessions)
	}
	if countObservedListeners(afterRejection, repo.group.ID, 7) != 0 {
		t.Fatalf("expected blocked bind to stay blocked after rejected login, got %#v", afterRejection.Listeners)
	}

	if !controller.Release("control.listener.before_bind", 1) {
		t.Fatal("release old blocked startup bind failed")
	}

	finalState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.SessionID == oldSessionID &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, initialKey) == 1 &&
			handleCountForPort(observed, replacementKey) == 0
	})
	if len(finalState.Server.Sessions) != 1 || finalState.Server.Sessions[0].SessionID != oldSessionID {
		t.Fatalf("expected old session to remain the only active session, got %#v", finalState.Server.Sessions)
	}

	assertHeartbeatStillWorks(t, oldConn)

	_ = oldConn.Close()
	select {
	case <-oldDone:
	case <-time.After(2 * time.Second):
		t.Fatal("old session did not exit")
	}
}

func TestServerScenarioReleasingBlockedStartupBindAfterDisableRefreshDoesNotAttachStaleListener(t *testing.T) {
	controller := testhooks.NewController()
	controller.AddBarrier("control.config_ack.before_accept", 2)
	controller.AddBarrier("control.listener.before_bind", 1)
	restoreHooks := testhooks.Install(controller)
	defer restoreHooks()

	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")

	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	repo := &scriptedRuntimeRepository{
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
		t.Fatalf("expected blocked bind to come from runtime_start, got %#v", bindHit.Fields)
	}

	repo.SetGroup(controlrepo.GroupRuntime{
		ID:               1,
		Name:             "group-a",
		Enabled:          false,
		EffectiveIP:      "127.0.0.1",
		ClientSecretHash: tokenHash,
		Snapshot:         scenarioTCPSnapshot(host, 2, listenKey.Port),
	})

	refreshDone := refreshGroupAsync(server, repo.group.ID)

	emptyFrame := readMessage(t, clientConn)
	if emptyFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected disable refresh to push empty config, got %s", emptyFrame.Type.String())
	}
	emptyPush, err := protocol.UnmarshalConfigPush(emptyFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal disable empty config.push: %v", err)
	}
	if emptyPush.ConfigVersion != 2 || len(emptyPush.Tunnels) != 0 {
		t.Fatalf("unexpected disable empty config.push: %#v", emptyPush)
	}

	pendingState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending != nil &&
			session.Pending.Version == 2 &&
			session.Pending.TunnelCount == 0 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModePendingEmptyConfig &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0
	})
	if pendingState.Server.GroupSlots[repo.group.ID] == 0 {
		t.Fatalf("expected disable refresh to keep group slot while empty config is pending, got %#v", pendingState.Server.GroupSlots)
	}

	if !controller.Release("control.listener.before_bind", 1) {
		t.Fatal("release blocked startup bind after disable refresh failed")
	}
	writeConfigAck(t, clientConn, emptyFrame.RequestID, emptyPush.ConfigVersion)
	waitForTestHook(t, controller, "control.config_ack.before_accept", 2)
	if !controller.Release("control.config_ack.before_accept", 2) {
		t.Fatal("release disable refresh config_ack.before_accept barrier failed")
	}

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("disable refresh did not complete")
	}

	finalState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.SnapshotVersion == 2 &&
			session.SnapshotTunnelCount == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0
	})
	finalSession := requireObservedSession(t, finalState.Server, repo.group.ID)
	if finalState.Server.GroupSlots[repo.group.ID] != finalSession.SessionID {
		t.Fatalf("expected disabled session to keep group slot, got %#v", finalState.Server.GroupSlots)
	}
	assertNoListenerHandles(t, finalState, listenKey)
	assertHeartbeatStillWorks(t, clientConn)

	_ = clientConn.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("disabled session did not exit")
	}
}

func TestServerScenarioReleasingBlockedStartupBindAfterGroupDeletionLeavesNoListenerLeak(t *testing.T) {
	controller := testhooks.NewController()
	controller.AddBarrier("control.listener.before_bind", 1)
	restoreHooks := testhooks.Install(controller)
	defer restoreHooks()

	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")

	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	listenerFactory := bindtest.NewScriptedListenerFactory()
	repo := &deletableRuntimeRepository{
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
		t.Fatalf("expected blocked bind to come from runtime_start, got %#v", bindHit.Fields)
	}

	repo.Delete()
	server.RefreshGroup(repo.group.ID)

	if !controller.Release("control.listener.before_bind", 1) {
		t.Fatal("release blocked startup bind after group deletion failed")
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("session did not exit after group deletion raced with blocked bind")
	}

	finalState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		return len(observed.Server.Sessions) == 0 &&
			len(observed.Server.GroupSlots) == 0 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, listenKey) == 0
	})
	if len(finalState.Server.Listeners) != 0 {
		t.Fatalf("expected no listeners after group deletion race, got %#v", finalState.Server.Listeners)
	}
	assertNoListenerHandles(t, finalState, listenKey)
}

type deletableRuntimeRepository struct {
	mu      sync.RWMutex
	group   controlrepo.GroupRuntime
	deleted bool
}

func (r *deletableRuntimeRepository) LoadGroupRuntimeByClientID(_ context.Context, _ [16]byte) (controlrepo.GroupRuntime, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.deleted {
		return controlrepo.GroupRuntime{}, controlrepo.ErrGroupNotFound
	}
	return cloneGroupRuntimeForTest(r.group), nil
}

func (r *deletableRuntimeRepository) LoadGroupRuntimeByID(_ context.Context, _ int64) (controlrepo.GroupRuntime, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.deleted {
		return controlrepo.GroupRuntime{}, controlrepo.ErrGroupNotFound
	}
	return cloneGroupRuntimeForTest(r.group), nil
}

func (r *deletableRuntimeRepository) ListGroupRuntimes(_ context.Context) ([]controlrepo.GroupRuntime, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.deleted {
		return nil, nil
	}
	return []controlrepo.GroupRuntime{cloneGroupRuntimeForTest(r.group)}, nil
}

func (r *deletableRuntimeRepository) Delete() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deleted = true
}
