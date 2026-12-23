package wiring

import (
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestServerAuthenticateAndHeartbeat(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	server := NewServer(
		Options{
			Repository: stubRepository{
				group: controlrepo.GroupRuntime{
					ID:               1,
					Name:             "group-a",
					Enabled:          true,
					EffectiveIP:      system.AnyIPv4,
					ClientSecretHash: tokenHash,
					Snapshot: controlrepo.ConfigSnapshot{
						Version:       99,
						GeneratedAtMs: 1234,
						Tunnels: []protocol.TunnelEntry{
							{
								TunnelID:    7,
								Protocol:    protocol.ProtocolTCP,
								TunnelFlags: 0,
								RemoteStart: 20000,
								RemoteEnd:   20000,
								LocalHost:   host,
								LocalStart:  22,
								LocalEnd:    22,
							},
						},
					},
				},
			},
			Timeouts: testTimeouts(standardTimeouts()),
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
	if helloFrame.Type != protocol.TypeServerHello || helloFrame.RequestID != 3 {
		t.Fatalf("unexpected server.hello frame: %#v", helloFrame)
	}

	configFrame := readMessage(t, clientConn)
	if configFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected config.push, got %s", configFrame.Type.String())
	}
	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}
	if configPush.ConfigVersion != 99 {
		t.Fatalf("unexpected config version: %d", configPush.ConfigVersion)
	}

	configAckBody, err := protocol.MarshalConfigAck(protocol.ConfigAck{
		ConfigVersion: configPush.ConfigVersion,
		AppliedAtMs:   uint64(time.Now().UTC().UnixMilli()),
		Status:        protocol.StatusOK,
	})
	if err != nil {
		t.Fatalf("marshal config.ack: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeConfigAck,
		RequestID: configFrame.RequestID,
		Body:      configAckBody,
	})

	heartbeatBody, err := protocol.MarshalHeartbeatPing(protocol.HeartbeatPing{
		ClientUnixMs:           123,
		ActiveStreams:          0,
		ActiveUDPSessions:      0,
		LastAckedConfigVersion: configPush.ConfigVersion,
	})
	if err != nil {
		t.Fatalf("marshal heartbeat.ping: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeHeartbeatPing,
		RequestID: 4,
		Body:      heartbeatBody,
	})

	pongFrame := readMessage(t, clientConn)
	if pongFrame.Type != protocol.TypeHeartbeatPong || pongFrame.RequestID != 4 {
		t.Fatalf("unexpected heartbeat.pong frame: %#v", pongFrame)
	}

	closeControlAndWait(t, clientConn, done)
}

func TestServerRejectsInvalidToken(t *testing.T) {
	server := NewServer(
		Options{
			Repository: stubRepository{err: controlrepo.ErrGroupNotFound},
			Timeouts:   testTimeouts(withControlTimeouts(time.Second, time.Second)),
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

	var tokenID [16]byte
	copy(tokenID[:], []byte("token-id-1234567"))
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

	// An unknown client must still receive a challenge so the failure is indistinguishable.
	challengeFrame := readMessage(t, clientConn)
	if challengeFrame.Type != protocol.TypeAuthChallenge {
		t.Fatalf("expected auth.challenge for unknown client, got %s", challengeFrame.Type.String())
	}

	authFinishBody, err := protocol.MarshalAuthFinish(protocol.AuthFinish{
		Token: []byte("bogus-token"),
		Proof: [64]byte{1, 2, 3},
	})
	if err != nil {
		t.Fatalf("marshal auth.finish: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeAuthFinish,
		RequestID: 3,
		Body:      authFinishBody,
	})

	errorFrame := readMessage(t, clientConn)
	if errorFrame.Type != protocol.TypeError {
		t.Fatalf("expected error frame, got %s", errorFrame.Type.String())
	}
	errorBody, err := protocol.UnmarshalErrorBody(errorFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal error frame: %v", err)
	}
	if errorBody.ErrorCode != protocol.ErrorCodeAuthFailed {
		t.Fatalf("unexpected error code: %d", errorBody.ErrorCode)
	}

	closeControlAndWait(t, clientConn, done)
}

func TestServerSameClientLoginRejectedWhileOnline(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	server := NewServer(
		Options{
			Repository: stubRepository{
				group: controlrepo.GroupRuntime{
					ID:               1,
					Name:             "group-a",
					Enabled:          true,
					EffectiveIP:      system.AnyIPv4,
					ClientSecretHash: tokenHash,
					Snapshot: controlrepo.ConfigSnapshot{
						Version:       99,
						GeneratedAtMs: 1234,
						Tunnels: []protocol.TunnelEntry{
							{
								TunnelID:    7,
								Protocol:    protocol.ProtocolTCP,
								TunnelFlags: 0,
								RemoteStart: 20000,
								RemoteEnd:   20000,
								LocalHost:   host,
								LocalStart:  22,
								LocalEnd:    22,
							},
						},
					},
				},
			},
			Timeouts: testTimeouts(standardTimeouts()),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	firstConn, firstDone, _ := authenticateServerSession(t, server, tokenID, tokenHash)

	secondClientRaw, secondServerRaw := net.Pipe()
	secondClientConn := &connWithRemoteAddr{
		Conn:   secondClientRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.2"), Port: 10002},
	}
	secondServerConn := &connWithRemoteAddr{
		Conn:   secondServerRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.2"), Port: 20002},
	}

	secondDone := make(chan struct{})
	server.registerConn(secondServerConn)
	server.connWG.Add(1)
	go func() {
		defer close(secondDone)
		server.handleConnection(secondServerConn)
	}()

	performTransportHello(t, secondClientConn, tokenID)

	authBeginBody, err := protocol.MarshalAuthBegin(protocol.AuthBegin{
		ClientID:      tokenID,
		ClientVersion: "test-client-2",
		Hostname:      "node-2",
		OS:            protocol.OSLinux,
		Arch:          protocol.ArchAMD64,
	})
	if err != nil {
		t.Fatalf("marshal auth.begin: %v", err)
	}
	writeMessage(t, secondClientConn, protocol.Frame{
		Type:      protocol.TypeAuthBegin,
		RequestID: 2,
		Body:      authBeginBody,
	})

	challengeFrame := readMessage(t, secondClientConn)
	if challengeFrame.Type != protocol.TypeAuthChallenge {
		t.Fatalf("expected auth.challenge, got %s", challengeFrame.Type.String())
	}
	challenge, err := protocol.UnmarshalAuthChallenge(challengeFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal auth.challenge: %v", err)
	}

	authFinishBody, err := protocol.MarshalAuthFinish(protocol.AuthFinish{
		Token: challenge.Token,
		Proof: protocol.ComputeAuthProof(tokenHash, challenge.Salt),
	})
	if err != nil {
		t.Fatalf("marshal auth.finish: %v", err)
	}
	writeMessage(t, secondClientConn, protocol.Frame{
		Type:      protocol.TypeAuthFinish,
		RequestID: 3,
		Body:      authFinishBody,
	})

	errorFrame := readMessage(t, secondClientConn)
	if errorFrame.Type != protocol.TypeError {
		t.Fatalf("expected error frame for duplicate login, got %s", errorFrame.Type.String())
	}
	errorBody, err := protocol.UnmarshalErrorBody(errorFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal error body: %v", err)
	}
	if errorBody.ErrorCode != protocol.ErrorCodeAuthClientLimitReached {
		t.Fatalf("unexpected error code: %d", errorBody.ErrorCode)
	}

	// 第一条会话必须保持在线：同 client_id 的第二条登录不抢占槽位。
	select {
	case <-firstDone:
		t.Fatal("first session exited after duplicate login")
	case <-time.After(100 * time.Millisecond):
	}
	if got := server.ObserveState().GroupSlots[1]; got == 0 {
		t.Fatal("group slot was released by duplicate login")
	}

	_ = secondClientConn.Close()
	select {
	case <-secondDone:
	case <-time.After(2 * time.Second):
		t.Fatal("rejected server connection did not exit")
	}

	_ = firstConn.Close()
	waitForInactiveGroupSession(t, server, 1)
}
