package wiring

import (
	"crypto/sha256"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestServerRefreshGroupPushesUpdatedConfigToActiveSession(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")
	remotePort := freeTCPPort(t)

	repo := &mutableRepository{
		group: controlrepo.GroupRuntime{
			ID:               1,
			Name:             "group-a",
			Enabled:          true,
			EffectiveIP:      system.AnyIPv4,
			ClientSecretHash: tokenHash,
			Snapshot: controlrepo.ConfigSnapshot{
				Version:       1,
				GeneratedAtMs: 100,
			},
		},
	}

	server := NewServer(
		Options{
			Repository: repo,
			Network:    staticSnapshotReader{},
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, done, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)
	active := waitForActiveGroupSession(t, server, repo.group.ID)
	waitForIdleConfig(t, active.session)

	repo.group.Snapshot = controlrepo.ConfigSnapshot{
		Version:       2,
		GeneratedAtMs: 200,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    7,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: uint16(remotePort),
				RemoteEnd:   uint16(remotePort),
				LocalHost:   host,
				LocalStart:  2200,
				LocalEnd:    2200,
			},
		},
	}
	refreshDone := refreshGroupAsync(server, repo.group.ID)

	refreshedFrame := readMessage(t, clientConn)
	if refreshedFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected refreshed config.push, got %s", refreshedFrame.Type.String())
	}
	refreshedPush, err := protocol.UnmarshalConfigPush(refreshedFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal refreshed config.push: %v", err)
	}
	if refreshedPush.ConfigVersion != 2 {
		t.Fatalf("unexpected refreshed config version: %d", refreshedPush.ConfigVersion)
	}
	writeConfigAck(t, clientConn, refreshedFrame.RequestID, refreshedPush.ConfigVersion)
	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not complete")
	}

	pingBody, err := protocol.MarshalHeartbeatPing(protocol.HeartbeatPing{ClientUnixMs: 12345})
	if err != nil {
		t.Fatalf("marshal heartbeat.ping: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeHeartbeatPing,
		RequestID: 3,
		Body:      pingBody,
	})
	pongFrame := readMessage(t, clientConn)
	if pongFrame.Type != protocol.TypeHeartbeatPong || pongFrame.RequestID != 3 {
		t.Fatalf("unexpected heartbeat.pong after refresh: %#v", pongFrame)
	}

	closeControlAndWait(t, clientConn, done)
}

func TestServerRefreshGroupClosesSessionWhenConfigPushPending(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")
	remotePort := freeTCPPort(t)

	repo := &mutableRepository{
		group: controlrepo.GroupRuntime{
			ID:               1,
			Name:             "group-a",
			Enabled:          true,
			EffectiveIP:      system.AnyIPv4,
			ClientSecretHash: tokenHash,
			Snapshot: controlrepo.ConfigSnapshot{
				Version:       1,
				GeneratedAtMs: 100,
			},
		},
	}

	server := NewServer(
		Options{
			Repository: repo,
			Network:    staticSnapshotReader{},
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, done, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer clientConn.Close()

	waitForActiveGroupSession(t, server, repo.group.ID)
	repo.group.Snapshot = controlrepo.ConfigSnapshot{
		Version:       2,
		GeneratedAtMs: 200,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    7,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: uint16(remotePort),
				RemoteEnd:   uint16(remotePort),
				LocalHost:   host,
				LocalStart:  2200,
				LocalEnd:    2200,
			},
		},
	}

	server.RefreshGroup(repo.group.ID)

	if _, err := readMessageWithin(clientConn, 200*time.Millisecond); err == nil {
		t.Fatal("expected no replacement config while the previous config.push is still pending")
	} else if !isTimeoutError(err) {
		t.Fatalf("expected pending config wait to stay idle, got %v", err)
	}

	initialPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, initialPush.ConfigVersion)

	refreshedFrame := readMessage(t, clientConn)
	if refreshedFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected refreshed config.push, got %s", refreshedFrame.Type.String())
	}
	refreshedPush, err := protocol.UnmarshalConfigPush(refreshedFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal refreshed config.push: %v", err)
	}
	if refreshedPush.ConfigVersion != 2 {
		t.Fatalf("unexpected refreshed config version: %d", refreshedPush.ConfigVersion)
	}

	closeControlAndWait(t, clientConn, done)
}

func TestServerRefreshGroupBlocksReplacementSessionUntilRefreshCompletes(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()
	host := mustParseTestHost(t, "127.0.0.1")
	remotePort := freeTCPPort(t)

	repo := &blockingRepository{
		group: controlrepo.GroupRuntime{
			ID:               1,
			Name:             "group-a",
			Enabled:          true,
			EffectiveIP:      system.AnyIPv4,
			ClientSecretHash: tokenHash,
			Snapshot: controlrepo.ConfigSnapshot{
				Version:       1,
				GeneratedAtMs: 100,
			},
		},
		loadByIDStarted: make(chan struct{}, 1),
		allowLoadByID:   make(chan struct{}),
	}

	server := NewServer(
		Options{
			Repository: repo,
			Network:    staticSnapshotReader{},
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, done, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)
	active := waitForActiveGroupSession(t, server, repo.group.ID)
	waitForIdleConfig(t, active.session)

	repo.group.Snapshot = controlrepo.ConfigSnapshot{
		Version:       2,
		GeneratedAtMs: 200,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    7,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: uint16(remotePort),
				RemoteEnd:   uint16(remotePort),
				LocalHost:   host,
				LocalStart:  2200,
				LocalEnd:    2200,
			},
		},
	}

	refreshDone := refreshGroupAsync(server, repo.group.ID)

	select {
	case <-repo.loadByIDStarted:
	case <-time.After(time.Second):
		t.Fatal("refresh did not reach repository load")
	}

	_ = clientConn.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stale session did not exit")
	}
	waitForInactiveGroupSession(t, server, repo.group.ID)

	replacementClientConn, replacementDone, replacementConfigFrame := authenticateServerSessionEventually(t, server, tokenID, tokenHash)
	defer replacementClientConn.Close()

	close(repo.allowLoadByID)

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not complete")
	}

	if _, err := protocol.UnmarshalConfigPush(replacementConfigFrame.Body); err != nil {
		t.Fatalf("unmarshal replacement config.push: %v", err)
	}
	replacementPush, err := protocol.UnmarshalConfigPush(replacementConfigFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal replacement config.push: %v", err)
	}
	if replacementPush.ConfigVersion != 2 {
		t.Fatalf("unexpected replacement config version: %d", replacementPush.ConfigVersion)
	}
	writeConfigAck(t, replacementClientConn, replacementConfigFrame.RequestID, replacementPush.ConfigVersion)

	pingBody, err := protocol.MarshalHeartbeatPing(protocol.HeartbeatPing{ClientUnixMs: 12345})
	if err != nil {
		t.Fatalf("marshal replacement heartbeat.ping: %v", err)
	}
	writeMessage(t, replacementClientConn, protocol.Frame{
		Type:      protocol.TypeHeartbeatPing,
		RequestID: 3,
		Body:      pingBody,
	})
	pongFrame := readMessage(t, replacementClientConn)
	if pongFrame.Type != protocol.TypeHeartbeatPong || pongFrame.RequestID != 3 {
		t.Fatalf("unexpected replacement heartbeat.pong: %#v", pongFrame)
	}

	_ = replacementClientConn.Close()
	select {
	case <-replacementDone:
	case <-time.After(2 * time.Second):
		t.Fatal("replacement session did not exit")
	}
}

func TestServerRefreshGroupKeepsSessionAliveAfterKeyResetUntilNextLogin(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	repo := &mutableRepository{
		group: controlrepo.GroupRuntime{
			ID:               1,
			Name:             "group-a",
			Enabled:          true,
			EffectiveIP:      system.AnyIPv4,
			ClientSecretHash: tokenHash,
			Snapshot: controlrepo.ConfigSnapshot{
				Version:       1,
				GeneratedAtMs: 100,
			},
		},
	}

	server := NewServer(
		Options{
			Repository: repo,
			Network:    staticSnapshotReader{},
			Timeouts:   testTimeouts(standardTimeouts()),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, done, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal initial config.push: %v", err)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)
	active := waitForActiveGroupSession(t, server, repo.group.ID)
	waitForIdleConfig(t, active.session)

	var rotatedSecret [32]byte
	copy(rotatedSecret[:], []byte("fedcba9876543210fedcba9876543210"))
	rotatedHash := sha256.Sum256(rotatedSecret[:])
	repo.group.ClientSecretHash = rotatedHash

	server.RefreshGroup(repo.group.ID)

	if _, err := readMessageWithin(clientConn, 200*time.Millisecond); err == nil {
		t.Fatal("expected no control frame when only the login key changes")
	} else if !isTimeoutError(err) {
		t.Fatalf("expected active session to stay idle after key reset, got %v", err)
	}
	assertSessionHeartbeatStillWorks(t, clientConn)

	activeGroup := active.session.CurrentGroup()
	if activeGroup.ClientSecretHash != rotatedHash {
		t.Fatal("expected active session runtime to refresh to the rotated client secret hash")
	}

	closeControlAndWait(t, clientConn, done)
	waitForInactiveGroupSession(t, server, 1)

	errorBody := authenticateServerSessionExpectError(t, server, tokenID, tokenHash)
	if errorBody.ErrorCode != protocol.ErrorCodeAuthFailed {
		t.Fatalf("unexpected login error code with stale key: %d", errorBody.ErrorCode)
	}
	if !strings.Contains(errorBody.Message, "login failed") {
		t.Fatalf("unexpected login error message with stale key: %q", errorBody.Message)
	}

	replacementConn, replacementDone, _ := authenticateServerSession(t, server, tokenID, rotatedHash)
	_ = replacementConn.Close()
	select {
	case <-replacementDone:
	case <-time.After(2 * time.Second):
		t.Fatal("replacement server connection did not exit")
	}
}
