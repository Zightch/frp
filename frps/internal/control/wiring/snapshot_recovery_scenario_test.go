//go:build testhooks

package wiring

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	"github.com/zightch/frp/frps/internal/control/bind/bindtest"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/internal/testhooks"
	"github.com/zightch/frp/frps/pkg/protocol"
	sharedtestsupport "github.com/zightch/frp/frps/pkg/testsupport"
)

func TestServerScenarioDeduplicatesMatchingRefreshAndScanRecoveryPush(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	listenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	repo := &scriptedRuntimeRepository{
		group: scenarioGroup(tokenHash, controlrepo.ConfigSnapshot{
			Version:       1,
			GeneratedAtMs: 100,
		}),
	}
	listenerFactory := bindtest.NewScriptedListenerFactory()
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
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	if configPush.ConfigVersion != 1 || len(configPush.Tunnels) != 0 {
		t.Fatalf("unexpected initial empty config.push: %#v", configPush)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)

	active := waitForActiveGroupSession(t, server, repo.group.ID)
	waitForIdleConfig(t, active.session)

	controller := testhooks.NewController()
	controller.AddBarrier("control.config_push.before_write", 1)
	restoreHooks := testhooks.Install(controller)
	defer restoreHooks()

	repo.SetGroup(scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 2, listenKey.Port)))

	scanDone := make(chan error, 1)
	go func() {
		scanDone <- server.scanNonListeningTunnelRuntimeIssues(context.Background())
	}()

	pushHit := waitForTestHookHit(t, controller, "control.config_push.before_write", 1)
	if got := pushHit.Fields["config_version"]; got != uint64(2) {
		t.Fatalf("expected scan recovery to push version 2, got %#v", pushHit.Fields)
	}
	if got := pushHit.Fields["tunnel_count"]; got != 1 {
		t.Fatalf("expected scan recovery to push one tunnel, got %#v", pushHit.Fields)
	}

	refreshDone := refreshGroupAsync(server, repo.group.ID)

	if !controller.Release("control.config_push.before_write", 1) {
		t.Fatal("release config_push.before_write barrier failed")
	}

	recoveredFrame := readMessage(t, clientConn)
	if recoveredFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected recovered config.push, got %s", recoveredFrame.Type.String())
	}
	recoveredPush, err := protocol.UnmarshalConfigPush(recoveredFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal recovered config.push: %v", err)
	}
	if recoveredPush.ConfigVersion != 2 || len(recoveredPush.Tunnels) != 1 {
		t.Fatalf("unexpected recovered config.push: %#v", recoveredPush)
	}

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not deduplicate against matching pending config")
	}

	writeConfigAck(t, clientConn, recoveredFrame.RequestID, recoveredPush.ConfigVersion)

	select {
	case err := <-scanDone:
		if err != nil {
			t.Fatalf("scan recovery failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("scan recovery did not complete")
	}
	waitForIdleConfig(t, active.session)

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
	if finalSession.Pending != nil || finalSession.SnapshotVersion != 2 || finalSession.LastAckedConfigVersion != 2 {
		t.Fatalf("unexpected final session after deduplicated recovery: %#v", finalSession)
	}
	if hits := controller.Hits("control.config_push.before_write"); len(hits) != 1 {
		t.Fatalf("expected exactly one recovery config.push, got %#v", hits)
	}

	if frame, err := readMessageWithin(clientConn, 200*time.Millisecond); err == nil {
		t.Fatalf("expected no duplicate frame after deduplicated recovery, got %s", frame.Type.String())
	} else if !isTimeoutError(err) {
		t.Fatalf("expected idle connection after deduplicated recovery, got %v", err)
	}

	assertHeartbeatStillWorks(t, clientConn)

	closeControlAndWait(t, clientConn, done)
}

func TestServerScenarioIgnoresStaleScanSnapshotAfterRefreshAdvancesVersion(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	oldHost, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}
	newHost, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}

	oldListenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPort(t))}
	newListenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: uint16(freeTCPPortExcept(t, int(oldListenKey.Port)))}
	repo := &scriptedRuntimeRepository{
		group: scenarioGroup(tokenHash, controlrepo.ConfigSnapshot{
			Version:       1,
			GeneratedAtMs: 100,
		}),
		listStarted: make(chan struct{}, 1),
		allowList:   make(chan struct{}),
	}
	listenerFactory := bindtest.NewScriptedListenerFactory()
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
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	if configPush.ConfigVersion != 1 || len(configPush.Tunnels) != 0 {
		t.Fatalf("unexpected initial empty config.push: %#v", configPush)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)

	active := waitForActiveGroupSession(t, server, repo.group.ID)
	waitForIdleConfig(t, active.session)

	controller := testhooks.NewController()
	restoreHooks := testhooks.Install(controller)
	defer restoreHooks()

	repo.SetGroup(controlrepo.GroupRuntime{
		ID:               1,
		Name:             "group-a",
		Enabled:          true,
		EffectiveIP:      "127.0.0.1",
		ClientSecretHash: tokenHash,
		Snapshot: controlrepo.ConfigSnapshot{
			Version:       2,
			GeneratedAtMs: 200,
			Tunnels: []protocol.TunnelEntry{
				{
					TunnelID:    7,
					Protocol:    protocol.ProtocolTCP,
					TunnelFlags: protocol.TunnelFlagEnabled,
					RemoteStart: oldListenKey.Port,
					RemoteEnd:   oldListenKey.Port,
					LocalHost:   oldHost,
					LocalStart:  2200,
					LocalEnd:    2200,
				},
			},
		},
	})

	scanDone := make(chan error, 1)
	go func() {
		scanDone <- server.scanNonListeningTunnelRuntimeIssues(context.Background())
	}()

	select {
	case <-repo.listStarted:
	case <-time.After(time.Second):
		t.Fatal("scan did not reach repository list")
	}

	repo.SetGroup(controlrepo.GroupRuntime{
		ID:               1,
		Name:             "group-a",
		Enabled:          true,
		EffectiveIP:      "127.0.0.1",
		ClientSecretHash: tokenHash,
		Snapshot: controlrepo.ConfigSnapshot{
			Version:       3,
			GeneratedAtMs: 300,
			Tunnels: []protocol.TunnelEntry{
				{
					TunnelID:    8,
					Protocol:    protocol.ProtocolTCP,
					TunnelFlags: protocol.TunnelFlagEnabled,
					RemoteStart: newListenKey.Port,
					RemoteEnd:   newListenKey.Port,
					LocalHost:   newHost,
					LocalStart:  2300,
					LocalEnd:    2300,
				},
			},
		},
	})

	refreshDone := refreshGroupAsync(server, repo.group.ID)

	refreshedFrame := readMessage(t, clientConn)
	if refreshedFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected refreshed config.push, got %s", refreshedFrame.Type.String())
	}
	refreshedPush, err := protocol.UnmarshalConfigPush(refreshedFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal refreshed config.push: %v", err)
	}
	if refreshedPush.ConfigVersion != 3 || len(refreshedPush.Tunnels) != 1 || refreshedPush.Tunnels[0].TunnelID != 8 {
		t.Fatalf("expected refresh to advance directly to version 3, got %#v", refreshedPush)
	}
	writeConfigAck(t, clientConn, refreshedFrame.RequestID, refreshedPush.ConfigVersion)

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not complete")
	}
	waitForIdleConfig(t, active.session)

	repo.ReleaseList()

	select {
	case err := <-scanDone:
		if err != nil {
			t.Fatalf("stale scan failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("stale scan did not complete")
	}

	finalState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.Pending == nil &&
			session.SnapshotVersion == 3 &&
			session.LastAckedConfigVersion == 3 &&
			session.RecoveryMode == sharedtestsupport.RecoveryModeRunning &&
			countObservedListeners(observed.Server, repo.group.ID, 8) == 1 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 0 &&
			handleCountForPort(observed, newListenKey) == 1 &&
			handleCountForPort(observed, oldListenKey) == 0
	})

	finalSession := requireObservedSession(t, finalState.Server, repo.group.ID)
	if finalSession.SnapshotVersion != 3 || finalSession.LastAckedConfigVersion != 3 {
		t.Fatalf("unexpected final session after stale scan: %#v", finalSession)
	}
	if hits := controller.Hits("control.config_push.before_write"); len(hits) != 1 {
		t.Fatalf("expected only refresh to push config, got %#v", hits)
	}

	if frame, err := readMessageWithin(clientConn, 200*time.Millisecond); err == nil {
		t.Fatalf("expected no stale config.push after refresh advanced snapshot, got %s", frame.Type.String())
	} else if !isTimeoutError(err) {
		t.Fatalf("expected idle connection after stale scan, got %v", err)
	}

	assertHeartbeatStillWorks(t, clientConn)

	closeControlAndWait(t, clientConn, done)
}

func TestServerScenarioUsesFreshSnapshotWhenRepositoryChangesDuringLoginHandshake(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	oldListenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: 21011}
	newListenKey := controlbind.ListenKey{Protocol: "tcp", IP: "127.0.0.1", Port: 21012}
	repo := &mutableRepository{
		group: scenarioGroup(tokenHash, scenarioTCPSnapshot(host, 1, oldListenKey.Port)),
	}
	listenerFactory := bindtest.NewScriptedListenerFactory()

	server := NewServer(
		Options{
			Repository:      repo,
			Network:         staticSnapshotReader{snapshot: localIPv4Snapshot("127.0.0.1")},
			ListenerFactory: listenerFactory,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientRaw, serverRaw := net.Pipe()
	clientConn := &connWithRemoteAddr{
		Conn:   clientRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 10001},
	}
	serverConn := &connWithRemoteAddr{
		Conn:   serverRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 20001},
	}
	defer clientConn.Close()

	done := make(chan struct{})
	server.registerConn(serverConn)
	server.connWG.Add(1)
	go func() {
		defer close(done)
		server.handleConnection(serverConn)
	}()

	performTransportHello(t, clientConn, tokenID)

	authBeginBody, err := protocol.MarshalAuthBegin(protocol.AuthBegin{
		ClientID:      tokenID,
		ClientVersion: "test-client",
		Hostname:      "node-1",
		OS:            protocol.OSLinux,
		Arch:          protocol.ArchAMD64,
	})
	if err != nil {
		t.Fatalf("marshal auth.begin: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeAuthBegin,
		RequestID: 2,
		Body:      authBeginBody,
	})

	challengeFrame := readMessage(t, clientConn)
	if challengeFrame.Type != protocol.TypeAuthChallenge {
		t.Fatalf("expected auth.challenge, got %s", challengeFrame.Type.String())
	}
	challenge, err := protocol.UnmarshalAuthChallenge(challengeFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal auth.challenge: %v", err)
	}

	repo.group.Snapshot = controlrepo.ConfigSnapshot{
		Version:       2,
		GeneratedAtMs: 200,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    7,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: newListenKey.Port,
				RemoteEnd:   newListenKey.Port,
				LocalHost:   host,
				LocalStart:  2300,
				LocalEnd:    2300,
			},
		},
	}

	authFinishBody, err := protocol.MarshalAuthFinish(protocol.AuthFinish{
		Token: challenge.Token,
		Proof: protocol.ComputeAuthProof(tokenHash, challenge.Salt),
	})
	if err != nil {
		t.Fatalf("marshal auth.finish: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeAuthFinish,
		RequestID: 3,
		Body:      authFinishBody,
	})

	helloFrame := readMessage(t, clientConn)
	if helloFrame.Type != protocol.TypeServerHello {
		t.Fatalf("expected server.hello, got %s", helloFrame.Type.String())
	}

	configFrame := readMessage(t, clientConn)
	if configFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected config.push, got %s", configFrame.Type.String())
	}
	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}
	if configPush.ConfigVersion != 2 {
		t.Fatalf("expected refreshed login snapshot version 2, got %#v", configPush)
	}
	if len(configPush.Tunnels) != 1 || configPush.Tunnels[0].RemoteStart != newListenKey.Port {
		t.Fatalf("expected login snapshot to use updated tunnel set, got %#v", configPush.Tunnels)
	}

	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)

	finalState := waitForObservedState(t, server, listenerFactory, func(observed sharedtestsupport.ObservedState) bool {
		session := findObservedSession(observed.Server, repo.group.ID)
		return session != nil &&
			session.SnapshotVersion == 2 &&
			session.LastAckedConfigVersion == 2 &&
			countObservedListeners(observed.Server, repo.group.ID, 7) == 1 &&
			handleCountForPort(observed, newListenKey) == 1
	})

	finalSession := requireObservedSession(t, finalState.Server, repo.group.ID)
	if finalSession.SnapshotVersion != 2 || finalSession.LastAckedConfigVersion != 2 {
		t.Fatalf("expected active session to settle on refreshed login snapshot, got %#v", finalSession)
	}
	if handleCountForPort(finalState, oldListenKey) != 0 {
		t.Fatalf("expected stale login listener to stay absent, got %#v", finalState.Listeners)
	}
	if observedListenerPort(finalState.Server, repo.group.ID, 7) != newListenKey.Port {
		t.Fatalf("expected only refreshed login listener port to be active, got %#v", finalState.Server.Listeners)
	}

	assertHeartbeatStillWorks(t, clientConn)

	closeControlAndWait(t, clientConn, done)
}
