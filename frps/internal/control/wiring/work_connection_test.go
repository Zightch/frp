package wiring

import (
	"crypto/sha256"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestServerAcceptsTCPWorkConnection(t *testing.T) {
	var tokenID [16]byte
	copy(tokenID[:], []byte("token-id-1234567"))

	var tokenSecret [32]byte
	copy(tokenSecret[:], []byte("0123456789abcdef0123456789abcdef"))
	tokenHash := sha256.Sum256(tokenSecret[:])

	host, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}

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
								TunnelFlags: protocol.TunnelFlagEnabled,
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

	controlConn, controlDone, hello, _ := loginControlSessionForTCPWorkTest(t, server, tokenID, tokenHash)
	defer func() {
		_ = controlConn.Close()
	}()

	clientConn, workDone := openTCPWorkConnForTest(t, server, hello)
	defer clientConn.Close()

	waitForTCPWorkCounts(t, server, hello.SessionID, 1, 0)
	session := server.runtimeExecutor(hello.SessionID).session

	workConn, ok := session.AcquireTCPWorkConn()
	if !ok || workConn == nil {
		t.Fatal("expected tcp work connection to be acquired")
	}
	waitForTCPWorkCounts(t, server, hello.SessionID, 0, 1)

	if !session.ReleaseTCPWorkConn(workConn) {
		t.Fatal("expected tcp work connection to be released")
	}
	waitForTCPWorkCounts(t, server, hello.SessionID, 1, 0)

	workConn, ok = session.AcquireTCPWorkConn()
	if !ok || workConn == nil {
		t.Fatal("expected tcp work connection to be re-acquired")
	}
	waitForTCPWorkCounts(t, server, hello.SessionID, 0, 1)

	if !session.RetireTCPWorkConn(workConn) {
		t.Fatal("expected tcp work connection to be retired")
	}
	waitForTCPWorkCounts(t, server, hello.SessionID, 0, 0)

	select {
	case <-workDone:
	case <-time.After(2 * time.Second):
		t.Fatal("tcp work connection did not exit")
	}

	_ = controlConn.Close()
	select {
	case <-controlDone:
	case <-time.After(2 * time.Second):
		t.Fatal("control connection did not exit")
	}
}

func TestServerRejectsTCPWorkConnectionWhenSessionMissing(t *testing.T) {
	server := NewServer(
		Options{
			Repository: stubRepository{},
			Timeouts:   testTimeouts(standardTimeouts()),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientRaw, serverRaw := net.Pipe()
	clientConn := &connWithRemoteAddr{
		Conn:   clientRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 10003},
	}
	serverConn := &connWithRemoteAddr{
		Conn:   serverRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 20003},
	}
	defer clientConn.Close()

	done := make(chan struct{})
	server.registerConn(serverConn)
	server.connWG.Add(1)
	go func() {
		defer close(done)
		server.handleConnection(serverConn)
	}()

	workHelloBody, err := protocol.MarshalTCPWorkHello(protocol.TCPWorkHello{
		SessionID: 999,
	})
	if err != nil {
		t.Fatalf("marshal tcp.work.hello: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeTCPWorkHello,
		RequestID: 1,
		Body:      workHelloBody,
	})

	errorFrame := readMessage(t, clientConn)
	if errorFrame.Type != protocol.TypeError {
		t.Fatalf("expected error frame, got %s", errorFrame.Type.String())
	}
	errorBody, err := protocol.UnmarshalErrorBody(errorFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal error body: %v", err)
	}
	if errorBody.ErrorCode != protocol.ErrorCodeAuthWorkFailed {
		t.Fatalf("unexpected error code: got %d want %d", errorBody.ErrorCode, protocol.ErrorCodeAuthWorkFailed)
	}
	if errorBody.Message != "tcp work auth failed" {
		t.Fatalf("unexpected error message: %q", errorBody.Message)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server connection did not exit")
	}
}

func TestServerRejectsTCPWorkConnectionWhenSecretMismatch(t *testing.T) {
	var tokenID [16]byte
	copy(tokenID[:], []byte("token-id-1234567"))

	var tokenSecret [32]byte
	copy(tokenSecret[:], []byte("0123456789abcdef0123456789abcdef"))
	tokenHash := sha256.Sum256(tokenSecret[:])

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
						Version:       1,
						GeneratedAtMs: 100,
					},
				},
			},
			Timeouts: testTimeouts(standardTimeouts()),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)
	controlConn, _, hello, _ := loginControlSessionForTCPWorkTest(t, server, tokenID, tokenHash)
	defer controlConn.Close()

	clientRaw, serverRaw := net.Pipe()
	clientConn := &connWithRemoteAddr{
		Conn:   clientRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 10004},
	}
	serverConn := &connWithRemoteAddr{
		Conn:   serverRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 20004},
	}
	defer clientConn.Close()

	done := make(chan struct{})
	server.registerConn(serverConn)
	server.connWG.Add(1)
	go func() {
		defer close(done)
		server.handleConnection(serverConn)
	}()

	workHelloBody, err := protocol.MarshalTCPWorkHello(protocol.TCPWorkHello{SessionID: hello.SessionID})
	if err != nil {
		t.Fatalf("marshal tcp.work.hello: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeTCPWorkHello,
		RequestID: 1,
		Body:      workHelloBody,
	})

	registerBody, err := protocol.MarshalTCPWorkRegister(protocol.TCPWorkRegister{WorkSecret: [32]byte{1, 2, 3}})
	if err != nil {
		t.Fatalf("marshal tcp.work.register: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeTCPWorkRegister,
		RequestID: 2,
		Body:      registerBody,
	})

	errorFrame := readMessage(t, clientConn)
	if errorFrame.Type != protocol.TypeError {
		t.Fatalf("expected error frame, got %s", errorFrame.Type.String())
	}
	errorBody, err := protocol.UnmarshalErrorBody(errorFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal error body: %v", err)
	}
	if errorBody.ErrorCode != protocol.ErrorCodeAuthWorkFailed || errorBody.Message != "tcp work auth failed" {
		t.Fatalf("unexpected error body: %#v", errorBody)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server connection did not exit")
	}
}

func TestServerShutdownSessionClosesBusyTCPWorkConnection(t *testing.T) {
	var tokenID [16]byte
	copy(tokenID[:], []byte("token-id-1234567"))

	var tokenSecret [32]byte
	copy(tokenSecret[:], []byte("0123456789abcdef0123456789abcdef"))
	tokenHash := sha256.Sum256(tokenSecret[:])

	host, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}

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
								TunnelFlags: protocol.TunnelFlagEnabled,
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

	controlConn, controlDone, hello, _ := loginControlSessionForTCPWorkTest(t, server, tokenID, tokenHash)
	defer func() {
		_ = controlConn.Close()
	}()

	clientConn, workDone := openTCPWorkConnForTest(t, server, hello)
	defer clientConn.Close()

	waitForTCPWorkCounts(t, server, hello.SessionID, 1, 0)
	session := server.runtimeExecutor(hello.SessionID).session

	workConn, ok := session.AcquireTCPWorkConn()
	if !ok || workConn == nil {
		t.Fatal("expected tcp work connection to be acquired")
	}
	waitForTCPWorkCounts(t, server, hello.SessionID, 0, 1)

	runtime := server.runtimeExecutor(hello.SessionID)
	if runtime == nil || runtime.session == nil {
		t.Fatal("expected runtime session")
	}
	server.shutdownSession(runtime.session)
	waitForTCPWorkCounts(t, server, hello.SessionID, 0, 0)

	select {
	case <-workDone:
	case <-time.After(2 * time.Second):
		t.Fatal("tcp work connection did not exit")
	}

	_ = controlConn.Close()
	select {
	case <-controlDone:
	case <-time.After(2 * time.Second):
		t.Fatal("control connection did not exit")
	}
}

func TestSessionFreezeTunnelRuntimeClosesBusyTCPWorkConnectionsOnly(t *testing.T) {
	session := newTestSessionState(
		controlrepo.GroupRuntime{ID: 1, Name: "group-a", EffectiveIP: system.AnyIPv4},
		controlrepo.ConfigSnapshot{Version: 1},
	)

	busyClient, busyServer := net.Pipe()
	defer busyClient.Close()
	busyHandle := registerTestWorkConn(t, session, busyServer)

	idleClient, idleServer := net.Pipe()
	defer idleClient.Close()
	idleHandle := registerTestWorkConn(t, session, idleServer)

	acquired, ok := session.AcquireTCPWorkConn()
	if !ok || acquired == nil {
		t.Fatal("expected busy work connection to be acquired")
	}

	idleBefore, busyBefore := session.tcpWork.Counts()
	if idleBefore != 1 || busyBefore != 1 {
		t.Fatalf("unexpected pool counts before freeze: idle=%d busy=%d", idleBefore, busyBefore)
	}

	session.FreezeTunnelRuntime()

	idleAfter, busyAfter := session.tcpWork.Counts()
	if idleAfter != 1 || busyAfter != 0 {
		t.Fatalf("unexpected pool counts after freeze: idle=%d busy=%d", idleAfter, busyAfter)
	}

	select {
	case <-busyHandle.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("busy work connection did not close on freeze")
	}

	select {
	case <-idleHandle.Done():
		t.Fatal("idle work connection should remain open across freeze")
	default:
	}
}

func TestSessionAcquireTCPWorkConnWaitUnblocksOnRegister(t *testing.T) {
	session := newTestSessionState(
		controlrepo.GroupRuntime{ID: 1, Name: "group-a", EffectiveIP: system.AnyIPv4},
		controlrepo.ConfigSnapshot{Version: 1},
	)

	type acquireResult struct {
		conn *tcpWorkConnHandle
		ok   bool
	}
	resultCh := make(chan acquireResult, 1)
	go func() {
		conn, ok := session.AcquireTCPWorkConnWait(500 * time.Millisecond)
		resultCh <- acquireResult{conn: conn, ok: ok}
	}()

	time.Sleep(30 * time.Millisecond)

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	handle := registerTestWorkConn(t, session, serverConn)

	select {
	case result := <-resultCh:
		if !result.ok || result.conn == nil {
			t.Fatal("expected delayed tcp work connection acquire to succeed")
		}
		if result.conn == nil || result.conn.Conn() != serverConn {
			t.Fatal("expected acquired connection to match registered connection")
		}
		if !session.RetireTCPWorkConn(result.conn) {
			t.Fatal("expected acquired work connection to retire")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for delayed tcp work acquire")
	}

	select {
	case <-handle.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("delayed work connection did not close")
	}
}

func TestSessionAcquireTCPWorkConnWaitTimesOutWhenPoolEmpty(t *testing.T) {
	session := newTestSessionState(
		controlrepo.GroupRuntime{ID: 1, Name: "group-a", EffectiveIP: system.AnyIPv4},
		controlrepo.ConfigSnapshot{Version: 1},
	)

	startedAt := time.Now()
	conn, ok := session.AcquireTCPWorkConnWait(100 * time.Millisecond)
	if ok || conn != nil {
		t.Fatal("expected empty tcp work pool acquire to time out")
	}
	if waited := time.Since(startedAt); waited < 80*time.Millisecond {
		t.Fatalf("expected acquire wait to block briefly, got %v", waited)
	}
}

func TestServerDoesNotExposeTCPWorkConnBeforeReadyWriteCompletes(t *testing.T) {
	var tokenID [16]byte
	copy(tokenID[:], []byte("token-id-1234567"))

	var tokenSecret [32]byte
	copy(tokenSecret[:], []byte("0123456789abcdef0123456789abcdef"))
	tokenHash := sha256.Sum256(tokenSecret[:])

	host, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}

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
								TunnelFlags: protocol.TunnelFlagEnabled,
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

	controlConn, controlDone, hello, _ := loginControlSessionForTCPWorkTest(t, server, tokenID, tokenHash)
	defer func() {
		_ = controlConn.Close()
	}()
	session := server.runtimeExecutor(hello.SessionID).session

	clientRaw, serverRaw := net.Pipe()
	clientConn := &connWithRemoteAddr{
		Conn:   clientRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 10012},
	}
	serverConn := &writeNotifyConn{
		Conn:             serverRaw,
		remote:           &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 20012},
		targetWriteCount: 1,
		writeStarted:     make(chan struct{}),
	}
	defer clientConn.Close()

	workDone := make(chan struct{})
	server.registerConn(serverConn)
	server.connWG.Add(1)
	go func() {
		defer close(workDone)
		server.handleConnection(serverConn)
	}()

	workHelloBody, err := protocol.MarshalTCPWorkHello(protocol.TCPWorkHello{
		SessionID: hello.SessionID,
	})
	if err != nil {
		t.Fatalf("marshal tcp.work.hello: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeTCPWorkHello,
		RequestID: 1,
		Body:      workHelloBody,
	})

	registerBody, err := protocol.MarshalTCPWorkRegister(protocol.TCPWorkRegister{
		WorkSecret: hello.TCPWorkSecret,
	})
	if err != nil {
		t.Fatalf("marshal tcp.work.register: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeTCPWorkRegister,
		RequestID: 2,
		Body:      registerBody,
	})

	select {
	case <-serverConn.writeStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for tcp.work.ready write to start")
	}

	if workConn, ok := session.AcquireTCPWorkConn(); ok || workConn != nil {
		t.Fatal("expected work connection to remain unavailable before ready write completes")
	}
	idle, busy := session.tcpWork.Counts()
	if idle != 0 || busy != 0 {
		t.Fatalf("unexpected pool counts before ready completes: idle=%d busy=%d", idle, busy)
	}

	readyFrame := readMessage(t, clientConn)
	if readyFrame.Type != protocol.TypeTCPWorkReady || readyFrame.RequestID != 2 {
		t.Fatalf("unexpected tcp.work.ready frame: %#v", readyFrame)
	}
	if _, err := protocol.UnmarshalTCPWorkReady(readyFrame.Body); err != nil {
		t.Fatalf("unmarshal tcp.work.ready: %v", err)
	}

	waitForTCPWorkCounts(t, server, hello.SessionID, 1, 0)
	workConn, ok := session.AcquireTCPWorkConn()
	if !ok || workConn == nil {
		t.Fatal("expected work connection to become available after ready completes")
	}
	if !session.RetireTCPWorkConn(workConn) {
		t.Fatal("expected work connection to retire")
	}

	select {
	case <-workDone:
	case <-time.After(2 * time.Second):
		t.Fatal("tcp work connection did not exit")
	}

	_ = controlConn.Close()
	select {
	case <-controlDone:
	case <-time.After(2 * time.Second):
		t.Fatal("control connection did not exit")
	}
}

func loginControlSessionForTCPWorkTest(t *testing.T, server *Server, tokenID [16]byte, tokenHash [32]byte) (*connWithRemoteAddr, chan struct{}, protocol.ServerHello, protocol.Frame) {
	t.Helper()

	clientRaw, serverRaw := net.Pipe()
	clientConn := &connWithRemoteAddr{
		Conn:   clientRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 10001},
	}
	serverConn := &connWithRemoteAddr{
		Conn:   serverRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 20001},
	}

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
	if helloFrame.Type != protocol.TypeServerHello {
		t.Fatalf("expected server.hello, got %s", helloFrame.Type.String())
	}
	hello, err := protocol.UnmarshalServerHello(helloFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal server.hello: %v", err)
	}
	if hello.TCPWorkPoolSize != defaultTCPWorkPoolSize {
		t.Fatalf("unexpected tcp work pool size: got %d want %d", hello.TCPWorkPoolSize, defaultTCPWorkPoolSize)
	}

	configFrame := readMessage(t, clientConn)
	if configFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected config.push, got %s", configFrame.Type.String())
	}

	return clientConn, done, hello, configFrame
}

func openTCPWorkConnForTest(t *testing.T, server *Server, hello protocol.ServerHello) (*connWithRemoteAddr, chan struct{}) {
	t.Helper()

	clientRaw, serverRaw := net.Pipe()
	clientConn := &connWithRemoteAddr{
		Conn:   clientRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 10002},
	}
	serverConn := &connWithRemoteAddr{
		Conn:   serverRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 20002},
	}

	workDone := make(chan struct{})
	server.registerConn(serverConn)
	server.connWG.Add(1)
	go func() {
		defer close(workDone)
		server.handleConnection(serverConn)
	}()

	workHelloBody, err := protocol.MarshalTCPWorkHello(protocol.TCPWorkHello{
		SessionID: hello.SessionID,
	})
	if err != nil {
		t.Fatalf("marshal tcp.work.hello: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeTCPWorkHello,
		RequestID: 1,
		Body:      workHelloBody,
	})

	registerBody, err := protocol.MarshalTCPWorkRegister(protocol.TCPWorkRegister{
		WorkSecret: hello.TCPWorkSecret,
	})
	if err != nil {
		t.Fatalf("marshal tcp.work.register: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeTCPWorkRegister,
		RequestID: 2,
		Body:      registerBody,
	})

	readyFrame := readMessage(t, clientConn)
	if readyFrame.Type != protocol.TypeTCPWorkReady || readyFrame.RequestID != 2 {
		t.Fatalf("unexpected tcp.work.ready frame: %#v", readyFrame)
	}
	if _, err := protocol.UnmarshalTCPWorkReady(readyFrame.Body); err != nil {
		t.Fatalf("unmarshal tcp.work.ready: %v", err)
	}

	return clientConn, workDone
}

type writeNotifyConn struct {
	net.Conn
	remote           net.Addr
	targetWriteCount int
	writeStarted     chan struct{}

	mu         sync.Mutex
	writeCount int
	once       sync.Once
}

func (c *writeNotifyConn) RemoteAddr() net.Addr {
	return c.remote
}

func (c *writeNotifyConn) Write(payload []byte) (int, error) {
	c.mu.Lock()
	c.writeCount++
	if c.writeCount == c.targetWriteCount {
		c.once.Do(func() {
			close(c.writeStarted)
		})
	}
	c.mu.Unlock()
	return c.Conn.Write(payload)
}

func waitForTCPWorkCounts(t *testing.T, server *Server, sessionID uint64, wantIdle int, wantBusy int) {
	t.Helper()

	deadline := time.Now().Add(time.Second)
	for {
		session := server.runtimeExecutor(sessionID).session
		if session == nil {
			idle, busy, ok := 0, 0, false
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for tcp work counts idle=%d busy=%d, got idle=%d busy=%d ok=%v", wantIdle, wantBusy, idle, busy, ok)
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		idle, busy := session.tcpWork.Counts()
		if idle == wantIdle && busy == wantBusy {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for tcp work counts idle=%d busy=%d, got idle=%d busy=%d", wantIdle, wantBusy, idle, busy)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// registerTestWorkConn 用给定连接注册一条只有池状态的 work 连接，
// 不启动真实读循环。
func registerTestWorkConn(t *testing.T, session *sessionState, conn net.Conn) *tcpWorkConnHandle {
	t.Helper()
	mux := newWorkConnMux(session, func(protocol.Frame) error { return nil })
	handle, err := newTCPWorkConnHandle(conn, mux)
	if err != nil {
		t.Fatalf("new tcp work handle: %v", err)
	}
	if err := session.RegisterTCPWorkConn(handle); err != nil {
		t.Fatalf("register tcp work connection: %v", err)
	}
	return handle
}
