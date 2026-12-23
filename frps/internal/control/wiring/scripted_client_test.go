//go:build testhooks

package wiring

import (
	"net"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/transport"
	"github.com/zightch/frp/frps/pkg/transport/transporttest"
)

type scriptedControlClient struct {
	conn      net.Conn
	frames    *transporttest.ScriptedFrameIO
	connID    string
	sessionID uint64
}

func authenticateScriptedServerSession(
	t *testing.T,
	server *Server,
	frames *transporttest.ScriptedFrameIO,
	connID string,
	tokenID [16]byte,
	tokenHash [32]byte,
) (*scriptedControlClient, chan struct{}, protocol.Frame) {
	t.Helper()

	clientConn, serverConn := frames.OpenConnPair(connID)
	client := &scriptedControlClient{
		conn:   clientConn,
		frames: frames,
		connID: connID,
	}

	done := make(chan struct{})
	server.registerConn(serverConn)
	server.connWG.Add(1)
	go func() {
		defer close(done)
		server.handleConnection(serverConn)
	}()

	client.performTransportHello(t, tokenID)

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
	client.writeMessage(t, protocol.Frame{
		Type:      protocol.TypeAuthBegin,
		RequestID: 2,
		Body:      authBeginBody,
	})

	challengeFrame := client.readMessage(t)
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
	client.writeMessage(t, protocol.Frame{
		Type:      protocol.TypeAuthFinish,
		RequestID: 3,
		Body:      authFinishBody,
	})

	helloFrame := client.readMessage(t)
	if helloFrame.Type != protocol.TypeServerHello {
		t.Fatalf("expected server.hello, got %s", helloFrame.Type.String())
	}
	hello, err := protocol.UnmarshalServerHello(helloFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal server.hello: %v", err)
	}
	client.sessionID = hello.SessionID

	configFrame := client.readMessage(t)
	if configFrame.Type != protocol.TypeConfigPush {
		t.Fatalf("expected config.push, got %s", configFrame.Type.String())
	}

	return client, done, configFrame
}

func (c *scriptedControlClient) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func (c *scriptedControlClient) writeConfigAck(t *testing.T, requestID uint32, version uint64) {
	t.Helper()

	body, err := protocol.MarshalConfigAck(protocol.ConfigAck{
		ConfigVersion: version,
		AppliedAtMs:   uint64(time.Now().UTC().UnixMilli()),
		Status:        protocol.StatusOK,
	})
	if err != nil {
		t.Fatalf("marshal config.ack: %v", err)
	}
	c.writeMessage(t, protocol.Frame{
		Type:      protocol.TypeConfigAck,
		RequestID: requestID,
		Body:      body,
	})
}

func (c *scriptedControlClient) performTransportHello(t *testing.T, tokenID [16]byte) {
	t.Helper()

	helloBody, err := protocol.MarshalTransportClientHello(protocol.TransportClientHello{
		ClientID: tokenID,
	})
	if err != nil {
		t.Fatalf("marshal transport.client_hello: %v", err)
	}
	c.writeMessage(t, protocol.Frame{
		Type:      protocol.TypeTransportClientHello,
		RequestID: 1,
		Body:      helloBody,
	})

}

func (c *scriptedControlClient) writeHeartbeatPing(t *testing.T, requestID uint32) {
	t.Helper()

	body, err := protocol.MarshalHeartbeatPing(protocol.HeartbeatPing{
		ClientUnixMs: uint64(time.Now().UTC().UnixMilli()),
	})
	if err != nil {
		t.Fatalf("marshal heartbeat.ping: %v", err)
	}
	c.writeMessage(t, protocol.Frame{
		Type:      protocol.TypeHeartbeatPing,
		RequestID: requestID,
		Body:      body,
	})
}

func (c *scriptedControlClient) writeMessage(t *testing.T, frame protocol.Frame) {
	t.Helper()

	if c == nil || c.frames == nil {
		t.Fatal("scripted control client is not initialized")
	}
	frameBytes, err := frame.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	if err := c.frames.WriteFrame(c.conn, frameBytes, time.Second, transport.FrameContext{
		Side:      transport.FrameSideClient,
		ConnID:    c.connID,
		SessionID: c.sessionID,
	}); err != nil {
		t.Fatalf("write scripted frame: %v", err)
	}
}

func (c *scriptedControlClient) readMessage(t *testing.T) protocol.Frame {
	t.Helper()

	frame, err := c.readMessageWithin(time.Second)
	if err != nil {
		t.Fatalf("read scripted frame: %v", err)
	}
	return frame
}

func (c *scriptedControlClient) readMessageWithin(timeout time.Duration) (protocol.Frame, error) {
	if c == nil || c.frames == nil {
		return protocol.Frame{}, net.ErrClosed
	}
	frameBytes, err := c.frames.ReadFrame(c.conn, timeout, transport.FrameContext{
		Side:      transport.FrameSideClient,
		ConnID:    c.connID,
		SessionID: c.sessionID,
	})
	if err != nil {
		return protocol.Frame{}, err
	}
	return protocol.ParseFrame(frameBytes)
}

func assertNoExtraScriptedControlFrame(t *testing.T, client *scriptedControlClient, message string) {
	t.Helper()

	if frame, err := client.readMessageWithin(200 * time.Millisecond); err == nil {
		t.Fatalf("%s, got %s", message, frame.Type.String())
	} else if !isTimeoutError(err) {
		t.Fatalf("expected scripted control connection to stay idle, got %v", err)
	}
}

func assertScriptedHeartbeatStillWorks(t *testing.T, client *scriptedControlClient) {
	t.Helper()

	client.writeHeartbeatPing(t, 91)
	pongFrame := client.readMessage(t)
	if pongFrame.Type != protocol.TypeHeartbeatPong || pongFrame.RequestID != 91 {
		t.Fatalf("unexpected heartbeat.pong on scripted control connection: %#v", pongFrame)
	}
}
