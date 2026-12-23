package client

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestClientReadLoopHandlesUDPOpenAndClose(t *testing.T) {
	serverConn, state := openTestUDPSession(t, singleUDPTunnel(t, 5300), 33)
	deadline := time.Now().Add(time.Second)
	for state.activeUDPSessions.Load() != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("udp session was not registered")
		}
		time.Sleep(10 * time.Millisecond)
	}

	closeTestUDPSession(t, serverConn, state, 33)
}

func TestClientReadLoopForwardsUDPDatagramsToMappedRangeLocalService(t *testing.T) {
	testUDPForwarding(t, true)
}

func TestClientReadLoopForwardsUDPDatagramsToLocalService(t *testing.T) {
	testUDPForwarding(t, false)
}

func singleUDPTunnel(t *testing.T, port uint16) protocol.TunnelEntry {
	t.Helper()
	return protocol.TunnelEntry{
		TunnelID:    9,
		Protocol:    protocol.ProtocolUDP,
		TunnelFlags: protocol.TunnelFlagEnabled,
		RemoteStart: 21000,
		RemoteEnd:   21000,
		LocalHost:   mustHost(t, "127.0.0.1"),
		LocalStart:  port,
		LocalEnd:    port,
	}
}

func testUDPForwarding(t *testing.T, mappedRange bool) {
	t.Helper()
	localServer, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1").To4(), Port: 0})
	if err != nil {
		t.Fatalf("listen udp echo server: %v", err)
	}
	defer localServer.Close()

	// The echo socket is bound before the test publishes its target port.
	tunnel := singleUDPTunnel(t, uint16(localServer.LocalAddr().(*net.UDPAddr).Port))
	streamID := uint32(33)
	ping, pong := "ping", "pong"
	if mappedRange {
		tunnel.TunnelID = 10
		tunnel.TunnelFlags |= protocol.TunnelFlagRange
		tunnel.RemoteStart, tunnel.RemoteEnd = 22000, 22001
		tunnel.LocalStart = tunnel.LocalEnd - 1
		streamID = 44
		ping, pong = "ping-range", "pong-range"
	}
	serverDone := make(chan error, 1)
	go func() {
		buffer := make([]byte, protocol.MaxDataBodyLen)
		_ = localServer.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, addr, err := localServer.ReadFromUDP(buffer)
		if err != nil {
			serverDone <- err
			return
		}
		if string(buffer[:n]) != ping {
			serverDone <- fmt.Errorf("unexpected udp request payload: %q", string(buffer[:n]))
			return
		}
		if _, err := localServer.WriteToUDP([]byte(pong), addr); err != nil {
			serverDone <- err
			return
		}
		serverDone <- nil
	}()

	serverConn, state := openTestUDPSession(t, tunnel, streamID)
	writeFrame(t, serverConn, protocol.Frame{
		Type:     protocol.TypeUDPData,
		StreamID: streamID,
		Body:     []byte(ping),
	})

	responseFrame := readFrame(t, serverConn)
	if responseFrame.Type != protocol.TypeUDPData {
		t.Fatalf("expected udp.data, got %s", responseFrame.Type.String())
	}
	if responseFrame.StreamID != streamID {
		t.Fatalf("unexpected udp session id: %d", responseFrame.StreamID)
	}
	if string(responseFrame.Body) != pong {
		t.Fatalf("unexpected udp response payload: %q", string(responseFrame.Body))
	}

	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatalf("udp local server: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("udp local server did not exit")
	}

	closeTestUDPSession(t, serverConn, state, streamID)
}

func TestClientRejectsUDPDataForUnknownSession(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")

	state := newSessionState(1000)

	errCh := make(chan error, 1)
	go func() {
		errCh <- client.handleUDPData(clientConn, state, protocol.Frame{
			Type:     protocol.TypeUDPData,
			StreamID: 55,
			Body:     []byte("hello"),
		})
	}()

	closeFrame := readFrame(t, serverConn)
	if closeFrame.Type != protocol.TypeUDPClose {
		t.Fatalf("expected udp.close, got %s", closeFrame.Type.String())
	}
	closeMessage, err := protocol.UnmarshalUDPClose(closeFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal udp.close: %v", err)
	}
	if closeMessage.ReasonCode != protocol.CloseReasonProtocolError || closeMessage.Message != "udp session not found" {
		t.Fatalf("unexpected udp.close: %#v", closeMessage)
	}

	if err := <-errCh; err != nil {
		t.Fatalf("handle udp.data: %v", err)
	}
}

func openTestUDPSession(t *testing.T, tunnel protocol.TunnelEntry, streamID uint32) (net.Conn, *sessionState) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	t.Cleanup(func() { _ = serverConn.Close() })

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")

	state := newSessionState(1000)
	state.setSnapshot(protocol.ConfigPush{
		ConfigVersion: 1,
		Tunnels:       []protocol.TunnelEntry{tunnel},
	})

	ctx, cancel := context.WithCancel(context.Background())

	readDone := make(chan error, 1)
	go func() {
		readDone <- client.readLoop(ctx, clientConn, state)
	}()

	t.Cleanup(func() {
		cancel()
		_ = clientConn.Close()

		select {
		case err := <-readDone:
			if err != nil && !isNetClosed(err) {
				t.Fatalf("read loop: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("read loop did not exit")
		}
	})
	openBody, err := protocol.MarshalUDPOpen(protocol.UDPOpen{
		TunnelID:      tunnel.TunnelID,
		RemotePort:    tunnel.RemoteEnd,
		ClientAddr:    protocol.SockAddr{IP: net.ParseIP("203.0.113.11").To4(), Port: 40001},
		IdleTimeoutMs: 30000,
	})
	if err != nil {
		t.Fatalf("marshal udp.open: %v", err)
	}
	writeFrame(t, serverConn, protocol.Frame{
		Type:      protocol.TypeUDPOpen,
		RequestID: 7,
		StreamID:  streamID,
		Body:      openBody,
	})

	return serverConn, state
}

func closeTestUDPSession(t *testing.T, serverConn net.Conn, state *sessionState, streamID uint32) {
	t.Helper()
	closeBody, err := protocol.MarshalUDPClose(protocol.UDPClose{
		ReasonCode: protocol.CloseReasonIdleTimeout,
		Initiator:  protocol.InitiatorFRPS,
		Message:    "cleanup",
	})
	if err != nil {
		t.Fatalf("marshal udp.close: %v", err)
	}
	writeFrame(t, serverConn, protocol.Frame{
		Type:     protocol.TypeUDPClose,
		StreamID: streamID,
		Body:     closeBody,
	})

	deadline := time.Now().Add(time.Second)
	for state.activeUDPSessions.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("udp session was not closed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
