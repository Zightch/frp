package wiring

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net"
	"testing"
	"time"

	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	controlruntime "github.com/zightch/frp/frps/internal/control/runtime"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/transport"
)

type connWithRemoteAddr struct {
	net.Conn
	remote net.Addr
}

func (c *connWithRemoteAddr) RemoteAddr() net.Addr {
	return c.remote
}

func writeMessage(t *testing.T, conn net.Conn, frame protocol.Frame) {
	t.Helper()

	frameBytes, err := frame.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	if err := transport.WriteFrame(conn, frameBytes, time.Second); err != nil {
		t.Fatalf("write frame: %v", err)
	}
}

func readMessage(t *testing.T, conn net.Conn) protocol.Frame {
	t.Helper()

	frameBytes, err := transport.ReadFrame(conn, time.Second)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	frame, err := protocol.ParseFrame(frameBytes)
	if err != nil {
		t.Fatalf("parse frame: %v", err)
	}
	return frame
}

func readMessageWithin(conn net.Conn, timeout time.Duration) (protocol.Frame, error) {
	frameBytes, err := transport.ReadFrame(conn, timeout)
	if err != nil {
		return protocol.Frame{}, err
	}
	return protocol.ParseFrame(frameBytes)
}

func waitForActiveGroupSession(t *testing.T, server *Server, groupID int64) *activeSession {
	t.Helper()

	deadline := time.Now().Add(time.Second)
	for {
		if active, ok := server.activeSession(groupID); ok && active != nil {
			return active
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for active group session %d", groupID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForInactiveGroupSession(t *testing.T, server *Server, groupID int64) {
	t.Helper()

	deadline := time.Now().Add(time.Second)
	for {
		if _, ok := server.activeSession(groupID); !ok && server.supervisor.GroupSlotRemoteEndpoint(groupID) == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for inactive group session %d", groupID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForIdleConfig(t *testing.T, session *sessionState) {
	t.Helper()

	deadline := time.Now().Add(time.Second)
	for {
		pendingRequestID, _ := session.ConfigAckState()
		if pendingRequestID == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for config ack to settle")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func performTransportHello(t *testing.T, clientConn net.Conn, tokenID [16]byte) {
	t.Helper()

	helloBody, err := protocol.MarshalTransportClientHello(protocol.TransportClientHello{
		ClientID: tokenID,
	})
	if err != nil {
		t.Fatalf("marshal transport.client_hello: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeTransportClientHello,
		RequestID: 1,
		Body:      helloBody,
	})

}

func authenticateServerSession(t *testing.T, server *Server, tokenID [16]byte, tokenHash [32]byte) (*connWithRemoteAddr, chan struct{}, protocol.Frame) {
	t.Helper()

	return authenticateServerSessionEventually(t, server, tokenID, tokenHash)
}

func authenticateServerSessionEventually(t *testing.T, server *Server, tokenID [16]byte, tokenHash [32]byte) (*connWithRemoteAddr, chan struct{}, protocol.Frame) {
	t.Helper()

	deadline := time.Now().Add(time.Second)
	var lastErr error
	for {
		clientConn, done, configFrame, err := tryAuthenticateServerSession(server, tokenID, tokenHash)
		if err == nil {
			return clientConn, done, configFrame
		}
		lastErr = err
		if time.Now().After(deadline) {
			t.Fatalf("authenticate session eventually failed: %v", lastErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func tryAuthenticateServerSession(server *Server, tokenID [16]byte, tokenHash [32]byte) (*connWithRemoteAddr, chan struct{}, protocol.Frame, error) {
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

	fail := func(err error) (*connWithRemoteAddr, chan struct{}, protocol.Frame, error) {
		_ = clientConn.Close()
		select {
		case <-done:
		case <-time.After(20 * time.Millisecond):
		}
		return nil, nil, protocol.Frame{}, err
	}

	writeFrame := func(frame protocol.Frame) error {
		frameBytes, err := frame.MarshalBinary()
		if err != nil {
			return err
		}
		return transport.WriteFrame(clientConn, frameBytes, time.Second)
	}

	readFrame := func() (protocol.Frame, error) {
		frameBytes, err := transport.ReadFrame(clientConn, time.Second)
		if err != nil {
			return protocol.Frame{}, err
		}
		return protocol.ParseFrame(frameBytes)
	}

	helloBody, err := protocol.MarshalTransportClientHello(protocol.TransportClientHello{
		ClientID: tokenID,
	})
	if err != nil {
		return fail(fmt.Errorf("marshal transport.client_hello: %w", err))
	}
	if err := writeFrame(protocol.Frame{
		Type:      protocol.TypeTransportClientHello,
		RequestID: 1,
		Body:      helloBody,
	}); err != nil {
		return fail(fmt.Errorf("write transport.client_hello: %w", err))
	}
	authBeginBody, err := protocol.MarshalAuthBegin(protocol.AuthBegin{
		ClientID:      tokenID,
		ClientVersion: "test-client",
		Hostname:      "node-1",
		OS:            protocol.OSLinux,
		Arch:          protocol.ArchAMD64,
	})
	if err != nil {
		return fail(fmt.Errorf("marshal auth.begin: %w", err))
	}
	if err := writeFrame(protocol.Frame{
		Type:      protocol.TypeAuthBegin,
		RequestID: 2,
		Body:      authBeginBody,
	}); err != nil {
		return fail(fmt.Errorf("write auth.begin: %w", err))
	}

	challengeFrame, err := readFrame()
	if err != nil {
		return fail(fmt.Errorf("read auth.challenge: %w", err))
	}
	if challengeFrame.Type != protocol.TypeAuthChallenge {
		return fail(fmt.Errorf("expected auth.challenge, got %s", challengeFrame.Type.String()))
	}
	challenge, err := protocol.UnmarshalAuthChallenge(challengeFrame.Body)
	if err != nil {
		return fail(fmt.Errorf("unmarshal auth.challenge: %w", err))
	}

	authFinishBody, err := protocol.MarshalAuthFinish(protocol.AuthFinish{
		Token: challenge.Token,
		Proof: protocol.ComputeAuthProof(tokenHash, challenge.Salt),
	})
	if err != nil {
		return fail(fmt.Errorf("marshal auth.finish: %w", err))
	}
	if err := writeFrame(protocol.Frame{
		Type:      protocol.TypeAuthFinish,
		RequestID: 3,
		Body:      authFinishBody,
	}); err != nil {
		return fail(fmt.Errorf("write auth.finish: %w", err))
	}

	helloFrame, err := readFrame()
	if err != nil {
		return fail(fmt.Errorf("read server.hello: %w", err))
	}
	if helloFrame.Type != protocol.TypeServerHello {
		return fail(fmt.Errorf("expected server.hello, got %s", helloFrame.Type.String()))
	}

	configFrame, err := readFrame()
	if err != nil {
		return fail(fmt.Errorf("read config.push: %w", err))
	}
	if configFrame.Type != protocol.TypeConfigPush {
		return fail(fmt.Errorf("expected config.push, got %s", configFrame.Type.String()))
	}

	return clientConn, done, configFrame, nil
}

func authenticateServerSessionExpectError(t *testing.T, server *Server, tokenID [16]byte, tokenHash [32]byte) protocol.ErrorBody {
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

	errorFrame := readMessage(t, clientConn)
	if errorFrame.Type != protocol.TypeError {
		t.Fatalf("expected error frame, got %s", errorFrame.Type.String())
	}
	errorBody, err := protocol.UnmarshalErrorBody(errorFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal error frame: %v", err)
	}

	closeControlAndWait(t, clientConn, done)

	return errorBody
}

func assertSessionHeartbeatStillWorks(t *testing.T, clientConn net.Conn) {
	t.Helper()

	pingBody, err := protocol.MarshalHeartbeatPing(protocol.HeartbeatPing{
		ClientUnixMs: uint64(time.Now().UTC().UnixMilli()),
	})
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
		t.Fatalf("unexpected heartbeat.pong: %#v", pongFrame)
	}
}

func writeConfigAck(t *testing.T, conn net.Conn, requestID uint32, version uint64) {
	t.Helper()

	configAckBody, err := protocol.MarshalConfigAck(protocol.ConfigAck{
		ConfigVersion: version,
		AppliedAtMs:   uint64(time.Now().UTC().UnixMilli()),
		Status:        protocol.StatusOK,
	})
	if err != nil {
		t.Fatalf("marshal config.ack: %v", err)
	}
	writeMessage(t, conn, protocol.Frame{
		Type:      protocol.TypeConfigAck,
		RequestID: requestID,
		Body:      configAckBody,
	})
}

func newTestSessionState(group controlrepo.GroupRuntime, snapshot controlrepo.ConfigSnapshot) *sessionState {
	return newSessionState(1, group, snapshot, 0)
}

func attachProjectedRuntimeSessionForTest(parent context.Context, supervisor *Supervisor, baseLogger *slog.Logger, conn net.Conn, session *sessionState) *controlsession.Agent {
	if supervisor == nil || conn == nil || session == nil {
		return nil
	}

	group, snapshot := session.CurrentGroupAndSnapshot()
	group.Snapshot = snapshot
	runtime := &runtimeExecutor{
		groupID: group.ID,
		conn:    conn,
		logger:  controlruntime.ScopedRuntimeLogger(baseLogger, session, group),
		session: session,
	}
	return supervisor.AttachSession(parent, session.ProjectedSessionState(conn), runtime)
}

func refreshGroupAsync(server *Server, groupID int64) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.RefreshGroup(groupID)
	}()
	return done
}

func closeControlAndWait(t *testing.T, clientConn net.Conn, done <-chan struct{}) {
	t.Helper()
	_ = clientConn.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server connection did not exit")
	}
}

func fixedTestToken() ([16]byte, [32]byte) {
	var tokenID [16]byte
	copy(tokenID[:], []byte("token-id-1234567"))

	var tokenSecret [32]byte
	copy(tokenSecret[:], []byte("0123456789abcdef0123456789abcdef"))
	return tokenID, sha256.Sum256(tokenSecret[:])
}

func mustParseTestHost(t *testing.T, value string) protocol.Host {
	t.Helper()

	host, err := protocol.ParseHost(value)
	if err != nil {
		t.Fatalf("parse host %q: %v", value, err)
	}
	return host
}
