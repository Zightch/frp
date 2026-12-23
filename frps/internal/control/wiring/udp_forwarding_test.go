package wiring

import (
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	controlruntime "github.com/zightch/frp/frps/internal/control/runtime"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestServerForwardsPublicUDPDatagramsAndReusesSession(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	remotePort := freeUDPPort(t)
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
								TunnelID:       10,
								MaxUDPSessions: 1,
								Protocol:       protocol.ProtocolUDP,
								TunnelFlags:    protocol.TunnelFlagEnabled,
								RemoteStart:    uint16(remotePort),
								RemoteEnd:      uint16(remotePort),
								LocalHost:      host,
								LocalStart:     5300,
								LocalEnd:       5300,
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

	clientConn, done, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer clientConn.Close()

	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}
	if len(configPush.Tunnels) != 1 || configPush.Tunnels[0].MaxUDPSessions != 0 {
		t.Fatal("frps limit leaked into config.push")
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)

	publicConn := dialUDPConn(t, remotePort)
	defer publicConn.Close()

	openFrame := writeUDPAndReadOpenFrame(t, clientConn, publicConn, []byte("hello"))
	if openFrame.Type != protocol.TypeUDPOpen {
		t.Fatalf("expected udp.open, got %s", openFrame.Type.String())
	}
	if openFrame.RequestID == 0 {
		t.Fatalf("udp.open requestId must be non-zero")
	}

	openMessage, err := protocol.UnmarshalUDPOpen(openFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal udp.open: %v", err)
	}
	localAddr := publicConn.LocalAddr().(*net.UDPAddr)
	if openMessage.TunnelID != 10 {
		t.Fatalf("unexpected udp.open tunnel id: %d", openMessage.TunnelID)
	}
	if openMessage.RemotePort != uint16(remotePort) {
		t.Fatalf("unexpected udp.open remote port: %d", openMessage.RemotePort)
	}
	if !openMessage.ClientAddr.IP.Equal(localAddr.IP.To4()) {
		t.Fatalf("unexpected udp.open client ip: %v", openMessage.ClientAddr.IP)
	}
	if openMessage.ClientAddr.Port != uint16(localAddr.Port) {
		t.Fatalf("unexpected udp.open client port: %d", openMessage.ClientAddr.Port)
	}
	if openMessage.IdleTimeoutMs != uint32(testUDPIdleTimeout/time.Millisecond) {
		t.Fatalf("unexpected udp.open idle timeout: %d", openMessage.IdleTimeoutMs)
	}

	firstDataFrame := readMessage(t, clientConn)
	if firstDataFrame.Type != protocol.TypeUDPData {
		t.Fatalf("expected first udp.data, got %s", firstDataFrame.Type.String())
	}
	if firstDataFrame.StreamID != openFrame.StreamID {
		t.Fatalf("unexpected first udp.data session id: got %d want %d", firstDataFrame.StreamID, openFrame.StreamID)
	}
	if string(firstDataFrame.Body) != "hello" {
		t.Fatalf("unexpected first udp.data payload: %q", string(firstDataFrame.Body))
	}

	if _, err := publicConn.Write([]byte("again")); err != nil {
		t.Fatalf("write second udp datagram: %v", err)
	}

	secondDataFrame := readMessage(t, clientConn)
	if secondDataFrame.Type != protocol.TypeUDPData {
		t.Fatalf("expected second udp.data, got %s", secondDataFrame.Type.String())
	}
	if secondDataFrame.StreamID != openFrame.StreamID {
		t.Fatalf("unexpected second udp.data session id: got %d want %d", secondDataFrame.StreamID, openFrame.StreamID)
	}
	if string(secondDataFrame.Body) != "again" {
		t.Fatalf("unexpected second udp.data payload: %q", string(secondDataFrame.Body))
	}

	writeMessage(t, clientConn, protocol.Frame{
		Type:     protocol.TypeUDPData,
		StreamID: openFrame.StreamID,
		Body:     []byte("world"),
	})

	if err := publicConn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatalf("set udp read deadline: %v", err)
	}
	buffer := make([]byte, 16)
	n, err := publicConn.Read(buffer)
	if err != nil {
		t.Fatalf("read udp response: %v", err)
	}
	if string(buffer[:n]) != "world" {
		t.Fatalf("unexpected udp response: %q", string(buffer[:n]))
	}

	other := dialUDPConn(t, remotePort)
	defer other.Close()
	if _, err := other.Write([]byte("new source")); err != nil {
		t.Fatal(err)
	}
	closeFrame := readMessage(t, clientConn)
	reason, err := protocol.UnmarshalUDPClose(closeFrame.Body)
	if err != nil || closeFrame.Type != protocol.TypeUDPClose || closeFrame.StreamID != openFrame.StreamID || reason.ReasonCode != protocol.CloseReasonAdminTerminated {
		t.Fatalf("expected eviction notification, got %v %v", closeFrame, err)
	}
	replacement := readMessage(t, clientConn)
	data := readMessage(t, clientConn)
	if replacement.Type != protocol.TypeUDPOpen || replacement.StreamID == openFrame.StreamID || data.Type != protocol.TypeUDPData || data.StreamID != replacement.StreamID || string(data.Body) != "new source" {
		t.Fatal("replacement UDP session was not opened correctly")
	}
	closeControlAndWait(t, clientConn, done)
}

func TestServerCleansUpIdleUDPSessionAndNotifiesClient(t *testing.T) {
	host := mustParseTestHost(t, "127.0.0.1")

	remotePort := freeUDPPort(t)
	server := NewServer(
		Options{
			Timeouts: testTimeouts(withControlTimeouts(5*time.Second, time.Second)),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	session := newSessionState(
		1,
		controlrepo.GroupRuntime{
			ID:          1,
			Name:        "group-a",
			EffectiveIP: system.AnyIPv4,
		},
		controlrepo.ConfigSnapshot{
			Tunnels: []protocol.TunnelEntry{
				{
					TunnelID:    10,
					Protocol:    protocol.ProtocolUDP,
					TunnelFlags: protocol.TunnelFlagEnabled,
					RemoteStart: uint16(remotePort),
					RemoteEnd:   uint16(remotePort),
					LocalHost:   host,
					LocalStart:  5300,
					LocalEnd:    5300,
				},
			},
		},
		0,
	)
	defer server.shutdownSession(session)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := server.ensureTunnelListeners(serverConn, logger, session); err != nil {
		t.Fatalf("ensure tunnel listeners: %v", err)
	}

	publicConn := dialUDPConn(t, remotePort)
	defer publicConn.Close()

	openFrame := writeUDPAndReadOpenFrame(t, clientConn, publicConn, []byte("hello"))
	if openFrame.Type != protocol.TypeUDPOpen {
		t.Fatalf("expected udp.open, got %s", openFrame.Type.String())
	}

	firstDataFrame := readMessage(t, clientConn)
	if firstDataFrame.Type != protocol.TypeUDPData {
		t.Fatalf("expected udp.data, got %s", firstDataFrame.Type.String())
	}

	udpSession := session.PublicUDPSession(openFrame.StreamID)
	if udpSession == nil {
		t.Fatal("expected udp session to exist")
	}
	udpSession.Touch(time.Now().Add(-testUDPIdleTimeout - 2*time.Second))

	closeFrame, err := readMessageWithin(clientConn, 2*time.Second)
	if err != nil {
		t.Fatalf("read udp.close: %v", err)
	}
	if closeFrame.Type != protocol.TypeUDPClose {
		t.Fatalf("expected udp.close, got %s", closeFrame.Type.String())
	}
	if closeFrame.StreamID != openFrame.StreamID {
		t.Fatalf("unexpected udp.close session id: got %d want %d", closeFrame.StreamID, openFrame.StreamID)
	}

	udpClose, err := protocol.UnmarshalUDPClose(closeFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal udp.close: %v", err)
	}
	if udpClose.ReasonCode != protocol.CloseReasonIdleTimeout || udpClose.Message != "udp session idle timeout" {
		t.Fatalf("unexpected udp.close body: %#v", udpClose)
	}
	if session.PublicUDPSession(openFrame.StreamID) != nil {
		t.Fatal("expected udp session to be removed after idle cleanup")
	}
}

func TestServerStartsListenersForEnabledUDPRangeTunnelAndUsesMatchedRemotePort(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	rangePort := freeUDPPortRange(t, 2)
	singlePort := freeUDPPortExcept(t, rangePort, rangePort+1)
	disabledPort := freeUDPPortExcept(t, rangePort, rangePort+1, singlePort)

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
								TunnelID:    10,
								Protocol:    protocol.ProtocolUDP,
								TunnelFlags: protocol.TunnelFlagEnabled,
								RemoteStart: uint16(singlePort),
								RemoteEnd:   uint16(singlePort),
								LocalHost:   host,
								LocalStart:  5300,
								LocalEnd:    5300,
							},
							{
								TunnelID:    11,
								Protocol:    protocol.ProtocolUDP,
								TunnelFlags: 0,
								RemoteStart: uint16(disabledPort),
								RemoteEnd:   uint16(disabledPort),
								LocalHost:   host,
								LocalStart:  5301,
								LocalEnd:    5301,
							},
							{
								TunnelID:    12,
								Protocol:    protocol.ProtocolUDP,
								TunnelFlags: protocol.TunnelFlagEnabled | protocol.TunnelFlagRange,
								RemoteStart: uint16(rangePort),
								RemoteEnd:   uint16(rangePort + 1),
								LocalHost:   host,
								LocalStart:  5302,
								LocalEnd:    5303,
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

	clientConn, done, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer clientConn.Close()

	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)

	singleConn := dialUDPConn(t, singlePort)
	defer singleConn.Close()

	singleOpenFrame := writeUDPAndReadOpenFrame(t, clientConn, singleConn, []byte("single"))
	if singleOpenFrame.Type != protocol.TypeUDPOpen {
		t.Fatalf("expected single udp.open, got %s", singleOpenFrame.Type.String())
	}
	singleOpen, err := protocol.UnmarshalUDPOpen(singleOpenFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal single udp.open: %v", err)
	}
	if singleOpen.TunnelID != 10 || singleOpen.RemotePort != uint16(singlePort) {
		t.Fatalf("unexpected single udp.open: %#v", singleOpen)
	}

	singleDataFrame := readMessage(t, clientConn)
	if singleDataFrame.Type != protocol.TypeUDPData {
		t.Fatalf("expected single udp.data, got %s", singleDataFrame.Type.String())
	}
	if singleDataFrame.StreamID != singleOpenFrame.StreamID || string(singleDataFrame.Body) != "single" {
		t.Fatalf("unexpected single udp.data: %#v", singleDataFrame)
	}

	rangeConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen udp client: %v", err)
	}
	defer rangeConn.Close()

	rangeClientAddr := rangeConn.LocalAddr().(*net.UDPAddr)

	firstOpenFrame := writeUDPToAndReadOpenFrame(
		t,
		clientConn,
		rangeConn,
		&net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: rangePort},
		[]byte("range-a"),
	)
	if firstOpenFrame.Type != protocol.TypeUDPOpen {
		t.Fatalf("expected first range udp.open, got %s", firstOpenFrame.Type.String())
	}
	firstOpen, err := protocol.UnmarshalUDPOpen(firstOpenFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal first range udp.open: %v", err)
	}
	if firstOpen.TunnelID != 12 || firstOpen.RemotePort != uint16(rangePort) {
		t.Fatalf("unexpected first range udp.open: %#v", firstOpen)
	}
	if !firstOpen.ClientAddr.IP.Equal(rangeClientAddr.IP.To4()) || firstOpen.ClientAddr.Port != uint16(rangeClientAddr.Port) {
		t.Fatalf("unexpected first range client addr: %#v", firstOpen.ClientAddr)
	}

	firstDataFrame := readMessage(t, clientConn)
	if firstDataFrame.Type != protocol.TypeUDPData {
		t.Fatalf("expected first range udp.data, got %s", firstDataFrame.Type.String())
	}
	if firstDataFrame.StreamID != firstOpenFrame.StreamID || string(firstDataFrame.Body) != "range-a" {
		t.Fatalf("unexpected first range udp.data: %#v", firstDataFrame)
	}

	secondOpenFrame := writeUDPToAndReadOpenFrame(
		t,
		clientConn,
		rangeConn,
		&net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: rangePort + 1},
		[]byte("range-b"),
	)
	if secondOpenFrame.Type != protocol.TypeUDPOpen {
		t.Fatalf("expected second range udp.open, got %s", secondOpenFrame.Type.String())
	}
	if secondOpenFrame.StreamID == firstOpenFrame.StreamID {
		t.Fatalf("expected distinct udp session ids for different remote ports, got %d", secondOpenFrame.StreamID)
	}
	secondOpen, err := protocol.UnmarshalUDPOpen(secondOpenFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal second range udp.open: %v", err)
	}
	if secondOpen.TunnelID != 12 || secondOpen.RemotePort != uint16(rangePort+1) {
		t.Fatalf("unexpected second range udp.open: %#v", secondOpen)
	}
	if !secondOpen.ClientAddr.IP.Equal(rangeClientAddr.IP.To4()) || secondOpen.ClientAddr.Port != uint16(rangeClientAddr.Port) {
		t.Fatalf("unexpected second range client addr: %#v", secondOpen.ClientAddr)
	}

	secondDataFrame := readMessage(t, clientConn)
	if secondDataFrame.Type != protocol.TypeUDPData {
		t.Fatalf("expected second range udp.data, got %s", secondDataFrame.Type.String())
	}
	if secondDataFrame.StreamID != secondOpenFrame.StreamID || string(secondDataFrame.Body) != "range-b" {
		t.Fatalf("unexpected second range udp.data: %#v", secondDataFrame)
	}

	closeControlAndWait(t, clientConn, done)
}

func TestServerHandlesUDPControlFramesWithoutEndingSession(t *testing.T) {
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
								TunnelID:    10,
								Protocol:    protocol.ProtocolUDP,
								TunnelFlags: protocol.TunnelFlagEnabled,
								RemoteStart: 21000,
								RemoteEnd:   21000,
								LocalHost:   host,
								LocalStart:  5300,
								LocalEnd:    5300,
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

	clientConn, done, configFrame := authenticateServerSession(t, server, tokenID, tokenHash)
	defer clientConn.Close()

	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}
	writeConfigAck(t, clientConn, configFrame.RequestID, configPush.ConfigVersion)

	writeMessage(t, clientConn, protocol.Frame{
		Type:     protocol.TypeUDPData,
		StreamID: 77,
		Body:     []byte("hello"),
	})

	udpCloseFrame := readMessage(t, clientConn)
	if udpCloseFrame.Type != protocol.TypeUDPClose {
		t.Fatalf("expected udp.close, got %s", udpCloseFrame.Type.String())
	}
	udpClose, err := protocol.UnmarshalUDPClose(udpCloseFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal udp.close: %v", err)
	}
	if udpClose.ReasonCode != protocol.CloseReasonProtocolError || udpClose.Message != "udp session not found" {
		t.Fatalf("unexpected udp.close: %#v", udpClose)
	}

	udpCloseBody, err := protocol.MarshalUDPClose(protocol.UDPClose{
		ReasonCode: protocol.CloseReasonIdleTimeout,
		Initiator:  protocol.InitiatorFRPC,
		Message:    "cleanup",
	})
	if err != nil {
		t.Fatalf("marshal udp.close: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:     protocol.TypeUDPClose,
		StreamID: 77,
		Body:     udpCloseBody,
	})

	heartbeatBody, err := protocol.MarshalHeartbeatPing(protocol.HeartbeatPing{
		ClientUnixMs:           456,
		ActiveStreams:          0,
		ActiveUDPSessions:      0,
		LastAckedConfigVersion: configPush.ConfigVersion,
	})
	if err != nil {
		t.Fatalf("marshal heartbeat.ping: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeHeartbeatPing,
		RequestID: 3,
		Body:      heartbeatBody,
	})

	pongFrame := readMessage(t, clientConn)
	if pongFrame.Type != protocol.TypeHeartbeatPong || pongFrame.RequestID != 3 {
		t.Fatalf("unexpected heartbeat.pong frame: %#v", pongFrame)
	}

	closeControlAndWait(t, clientConn, done)
}

func TestServerFreezeGroupRuntimeDropsBufferedUDPData(t *testing.T) {
	server := NewServer(
		Options{
			Timeouts: testTimeouts(withControlTimeouts(5*time.Second, time.Second)),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	controlClient, controlServer := net.Pipe()
	defer controlClient.Close()
	defer controlServer.Close()

	listener, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	defer listener.Close()

	session := newTestSessionState(
		controlrepo.GroupRuntime{ID: 1, Name: "group-a", EffectiveIP: system.AnyIPv4},
		controlrepo.ConfigSnapshot{Version: 1},
	)

	tunnel := protocol.TunnelEntry{
		TunnelID:    8,
		Protocol:    protocol.ProtocolUDP,
		TunnelFlags: protocol.TunnelFlagEnabled,
	}
	remotePort := uint16(listener.LocalAddr().(*net.UDPAddr).Port)
	clientAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 53000}
	udpSession := newPublicUDPSession(9, tunnel, remotePort, listener, clientAddr, testUDPIdleTimeout, time.Now().UTC())

	session.RuntimeMu.Lock()
	session.Runtime.Listeners.Started = true
	session.Runtime.Generation = 1
	session.Runtime.UDP.Sessions[udpSession.SessionID] = udpSession
	session.Runtime.UDP.Keys[udpSession.Key()] = udpSession.SessionID
	session.RuntimeMu.Unlock()

	session.WriteMu.Lock()

	forwardDone := make(chan error, 1)
	go func() {
		forwardDone <- server.handlePublicUDPDatagram(
			tunnelRuntimeServeContext{
				logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
				session:    session,
				runtimeIO:  newSessionRuntimeIOWriter(server, controlServer, session, 1),
				tunnel:     tunnel,
				remotePort: remotePort,
			},
			listener,
			clientAddr,
			[]byte("late"),
		)
	}()

	listeners, udpListeners, _, udpSessions := session.FreezeTunnelRuntime()
	controlruntime.CloseStartedTunnelListeners(listeners, udpListeners)

	session.WriteMu.Unlock()

	closeDone := make(chan error, 1)
	go func() {
		for _, capturedUDPSession := range udpSessions {
			if err := server.sendUDPClose(controlServer, session, capturedUDPSession.SessionID, protocol.CloseReasonAdminTerminated, "reload in progress"); err != nil {
				closeDone <- err
				return
			}
		}
		closeDone <- nil
	}()

	closeFrame := readMessage(t, controlClient)
	if closeFrame.Type != protocol.TypeUDPClose {
		t.Fatalf("expected udp.close after freeze, got %s", closeFrame.Type.String())
	}

	if frame, err := readMessageWithin(controlClient, 200*time.Millisecond); err == nil {
		t.Fatalf("expected buffered udp payload to be dropped after freeze, got %s", frame.Type.String())
	} else if !isTimeoutError(err) {
		t.Fatalf("expected buffered udp read to time out, got %v", err)
	}

	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("send udp.close after freeze: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("udp.close send did not complete")
	}

	select {
	case err := <-forwardDone:
		if err != nil {
			t.Fatalf("forward buffered udp payload: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("udp forward goroutine did not exit")
	}
}
