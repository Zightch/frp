package client

import (
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestClientHandlesStreamOpenAndData(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo server: %v", err)
	}
	defer listener.Close()

	echoDone := make(chan struct{})
	go func() {
		defer close(echoDone)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		buffer := make([]byte, 16)
		n, err := conn.Read(buffer)
		if err != nil {
			return
		}
		_, _ = conn.Write(buffer[:n])
	}()

	workClient, workServer := net.Pipe()
	defer workClient.Close()
	defer workServer.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")

	state := newSessionState(1000)
	state.setSnapshot(protocol.ConfigPush{
		ConfigVersion: 1,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    7,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: 20000,
				RemoteEnd:   20000,
				LocalHost:   mustHost(t, "127.0.0.1"),
				LocalStart:  uint16(listener.Addr().(*net.TCPAddr).Port),
				LocalEnd:    uint16(listener.Addr().(*net.TCPAddr).Port),
			},
		},
	})

	openBody, err := protocol.MarshalStreamOpen(protocol.StreamOpen{
		TunnelID:   7,
		RemotePort: 20000,
		ClientAddr: protocol.SockAddr{
			IP:   net.ParseIP("203.0.113.10").To4(),
			Port: 54321,
		},
		OpenedAtMs: 1234,
	})
	if err != nil {
		t.Fatalf("marshal stream.open: %v", err)
	}
	_, errCh := startWorkMux(t, client, state, workClient)
	writeFrame(t, workServer, protocol.Frame{
		Type:      protocol.TypeStreamOpen,
		RequestID: 1,
		StreamID:  7,
		Body:      openBody,
	})

	openedFrame := readFrame(t, workServer)
	if openedFrame.Type != protocol.TypeStreamOpened {
		t.Fatalf("expected stream.opened, got %s", openedFrame.Type.String())
	}
	opened, err := protocol.UnmarshalStreamOpened(openedFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal stream.opened: %v", err)
	}
	if opened.Status != protocol.StatusOK {
		t.Fatalf("unexpected stream.opened status: %#v", opened)
	}

	writeFrame(t, workServer, protocol.Frame{
		Type:     protocol.TypeStreamData,
		StreamID: 7,
		Body:     []byte("hello"),
	})

	echoed := readFrame(t, workServer)
	if echoed.Type != protocol.TypeStreamData || string(echoed.Body) != "hello" {
		t.Fatalf("unexpected relayed frame: %#v", echoed)
	}

	writeFrame(t, workServer, protocol.Frame{
		Type:     protocol.TypeStreamClose,
		Flags:    protocol.StreamCloseFlagHalf,
		StreamID: 7,
		Body:     mustMarshalClientClose(t, protocol.CloseReasonEOF),
	})
	clientClose := readFrame(t, workServer)
	if clientClose.Type != protocol.TypeStreamClose || clientClose.Flags&protocol.StreamCloseFlagHalf == 0 {
		t.Fatalf("unexpected client close frame: %#v", clientClose)
	}

	_ = workServer.Close()
	select {
	case <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatal("work stream relay did not exit")
	}

	select {
	case <-echoDone:
	case <-time.After(2 * time.Second):
		t.Fatal("echo server did not exit")
	}
}

func TestClientRejectsStreamOpenForUnknownTunnel(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")

	state := newSessionState(1000)
	state.setSnapshot(protocol.ConfigPush{ConfigVersion: 1})

	openBody, err := protocol.MarshalStreamOpen(protocol.StreamOpen{
		TunnelID:   99,
		RemotePort: 20000,
		ClientAddr: protocol.SockAddr{
			IP:   net.ParseIP("203.0.113.10").To4(),
			Port: 54321,
		},
		OpenedAtMs: 1234,
	})
	if err != nil {
		t.Fatalf("marshal stream.open: %v", err)
	}

	_, errCh := startWorkMux(t, client, state, clientConn)
	writeFrame(t, serverConn, protocol.Frame{
		Type:      protocol.TypeStreamOpen,
		RequestID: 1,
		StreamID:  7,
		Body:      openBody,
	})

	openedFrame := readFrame(t, serverConn)
	if openedFrame.Type != protocol.TypeStreamOpened {
		t.Fatalf("expected stream.opened, got %s", openedFrame.Type.String())
	}
	opened, err := protocol.UnmarshalStreamOpened(openedFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal stream.opened: %v", err)
	}
	if opened.Status != protocol.StatusError {
		t.Fatalf("unexpected status: %d", opened.Status)
	}
	if opened.ErrorCode != protocol.ErrorCodeStreamTunnelNotFound {
		t.Fatalf("unexpected error code: %d", opened.ErrorCode)
	}
	if opened.Message != "tunnel 99 not found" {
		t.Fatalf("unexpected error message: %q", opened.Message)
	}

	select {
	case err := <-errCh:
		t.Fatalf("stream.open rejection should keep the work connection alive, got %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if state.activeStreams.Load() != 0 {
		t.Fatalf("unexpected active stream count: %d", state.activeStreams.Load())
	}
}
