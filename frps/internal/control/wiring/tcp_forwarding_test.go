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

func TestServerForwardsTCPStream(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	remotePort := freeTCPPort(t)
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
								RemoteStart: uint16(remotePort),
								RemoteEnd:   uint16(remotePort),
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

	controlConn, controlDone, hello, configFrame := loginControlSessionForTCPWorkTest(t, server, tokenID, tokenHash)
	defer controlConn.Close()

	workConn, workDone := openTCPWorkConnForTest(t, server, hello)
	defer workConn.Close()
	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}

	writeConfigAck(t, controlConn, configFrame.RequestID, configPush.ConfigVersion)

	publicConn := waitForTCPDial(t, remotePort)
	defer publicConn.Close()

	streamOpenFrame := waitForTCPWorkStreamOpen(t, workConn)
	streamOpen, err := protocol.UnmarshalStreamOpen(streamOpenFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal stream.open: %v", err)
	}
	if streamOpen.TunnelID != 7 {
		t.Fatalf("unexpected tunnel id: %d", streamOpen.TunnelID)
	}

	writeTCPWorkStreamOpened(t, workConn, streamOpenFrame, protocol.StreamOpened{Status: protocol.StatusOK})

	if _, err := publicConn.Write([]byte("hello")); err != nil {
		t.Fatalf("write public Conn: %v", err)
	}

	forwarded := readMessage(t, workConn)
	if forwarded.Type != protocol.TypeStreamData || string(forwarded.Body) != "hello" {
		t.Fatalf("unexpected forwarded frame: %#v", forwarded)
	}

	writeMessage(t, workConn, protocol.Frame{
		Type:     protocol.TypeStreamData,
		StreamID: streamOpenFrame.StreamID,
		Body:     []byte("world"),
	})

	var response [5]byte
	if _, err := io.ReadFull(publicConn, response[:]); err != nil {
		t.Fatalf("read public Conn: %v", err)
	}
	if string(response[:]) != "world" {
		t.Fatalf("unexpected public response: %q", string(response[:]))
	}

	_ = publicConn.Close()
	closeFrame := readMessage(t, workConn)
	if closeFrame.Type != protocol.TypeStreamClose || closeFrame.Flags&protocol.StreamCloseFlagHalf == 0 {
		t.Fatalf("unexpected close frame: %#v", closeFrame)
	}
	writeMessage(t, workConn, protocol.Frame{
		Type:     protocol.TypeStreamClose,
		Flags:    protocol.StreamCloseFlagHalf,
		StreamID: streamOpenFrame.StreamID,
		Body:     mustMarshalClose(t, protocol.CloseReasonEOF),
	})

	select {
	case <-workDone:
		t.Fatal("tcp work connection should stay alive for reuse")
	case <-time.After(200 * time.Millisecond):
	}

	secondPublicConn := waitForTCPDial(t, remotePort)
	defer secondPublicConn.Close()
	secondOpenFrame := waitForTCPWorkStreamOpen(t, workConn)
	writeTCPWorkStreamOpened(t, workConn, secondOpenFrame, protocol.StreamOpened{Status: protocol.StatusOK})

	if _, err := secondPublicConn.Write([]byte("again")); err != nil {
		t.Fatalf("write second public Conn: %v", err)
	}
	secondForwarded := readMessage(t, workConn)
	if secondForwarded.Type != protocol.TypeStreamData || string(secondForwarded.Body) != "again" {
		t.Fatalf("unexpected second forwarded frame: %#v", secondForwarded)
	}
	_ = secondPublicConn.Close()
	secondClose := readMessage(t, workConn)
	if secondClose.Type != protocol.TypeStreamClose || secondClose.Flags&protocol.StreamCloseFlagHalf == 0 {
		t.Fatalf("unexpected second close frame: %#v", secondClose)
	}
	writeMessage(t, workConn, protocol.Frame{
		Type:     protocol.TypeStreamClose,
		Flags:    protocol.StreamCloseFlagHalf,
		StreamID: secondOpenFrame.StreamID,
		Body:     mustMarshalClose(t, protocol.CloseReasonEOF),
	})

	_ = controlConn.Close()
	select {
	case <-workDone:
	case <-time.After(2 * time.Second):
		t.Fatal("tcp work connection did not exit after session close")
	}
	select {
	case <-controlDone:
	case <-time.After(2 * time.Second):
		t.Fatal("server connection did not exit")
	}
}

func TestServerClosesPublicTCPConnectionWhenNoIdleWorkConn(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	remotePort := freeTCPPort(t)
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
								RemoteStart: uint16(remotePort),
								RemoteEnd:   uint16(remotePort),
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

	controlConn, controlDone, _, configFrame := loginControlSessionForTCPWorkTest(t, server, tokenID, tokenHash)
	defer controlConn.Close()

	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}
	writeConfigAck(t, controlConn, configFrame.RequestID, configPush.ConfigVersion)

	active, ok := server.activeSession(1)
	if !ok || active == nil {
		waitForActiveGroupSession(t, server, 1)
		active, ok = server.activeSession(1)
	}
	if !ok || active == nil {
		t.Fatal("active session not found")
	}
	waitForIdleConfig(t, active.session)

	publicConn := waitForTCPDial(t, remotePort)
	defer publicConn.Close()

	if frame, err := readMessageWithin(controlConn, 200*time.Millisecond); err == nil {
		t.Fatalf("unexpected control frame without idle work conn: %s", frame.Type.String())
	} else if !isTimeoutError(err) {
		t.Fatalf("unexpected control connection result without idle work conn: %v", err)
	}

	waitForReadSideClose(t, publicConn)

	deadline := time.Now().Add(time.Second)
	for {
		_, runtimeState := active.session.ObserveState()
		if runtimeState.ActiveStreamCount == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected no active tcp streams after work-pool miss, got %d", runtimeState.ActiveStreamCount)
		}
		time.Sleep(10 * time.Millisecond)
	}

	_ = controlConn.Close()
	select {
	case <-controlDone:
	case <-time.After(2 * time.Second):
		t.Fatal("server connection did not exit")
	}
}

func TestServerStartsListenersForEnabledTCPRangeTunnelAndUsesMatchedRemotePort(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	rangePort := freeTCPPortRange(t, 2)
	allowedPort := freeTCPPortExcept(t, rangePort, rangePort+1)
	disabledPort := freeTCPPortExcept(t, rangePort, rangePort+1, allowedPort)
	udpPort := freeUDPPortExcept(t, rangePort, rangePort+1, allowedPort, disabledPort)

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
								RemoteStart: uint16(allowedPort),
								RemoteEnd:   uint16(allowedPort),
								LocalHost:   host,
								LocalStart:  22,
								LocalEnd:    22,
							},
							{
								TunnelID:    8,
								Protocol:    protocol.ProtocolTCP,
								TunnelFlags: 0,
								RemoteStart: uint16(disabledPort),
								RemoteEnd:   uint16(disabledPort),
								LocalHost:   host,
								LocalStart:  23,
								LocalEnd:    23,
							},
							{
								TunnelID:    9,
								Protocol:    protocol.ProtocolTCP,
								TunnelFlags: protocol.TunnelFlagEnabled | protocol.TunnelFlagRange,
								RemoteStart: uint16(rangePort),
								RemoteEnd:   uint16(rangePort + 1),
								LocalHost:   host,
								LocalStart:  24,
								LocalEnd:    25,
							},
							{
								TunnelID:    10,
								Protocol:    protocol.ProtocolUDP,
								TunnelFlags: protocol.TunnelFlagEnabled,
								RemoteStart: uint16(udpPort),
								RemoteEnd:   uint16(udpPort),
								LocalHost:   host,
								LocalStart:  26,
								LocalEnd:    26,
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

	controlConn, controlDone, hello, configFrame := loginControlSessionForTCPWorkTest(t, server, tokenID, tokenHash)
	defer controlConn.Close()

	singleWorkConn, singleWorkDone := openTCPWorkConnForTest(t, server, hello)
	defer singleWorkConn.Close()
	rangeWorkConn, rangeWorkDone := openTCPWorkConnForTest(t, server, hello)
	defer rangeWorkConn.Close()

	configPush, err := protocol.UnmarshalConfigPush(configFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal config.push: %v", err)
	}
	writeConfigAck(t, controlConn, configFrame.RequestID, configPush.ConfigVersion)

	assertTCPDialFails(t, disabledPort)
	assertTCPDialFails(t, udpPort)

	singleConn := waitForTCPDial(t, allowedPort)
	singleOpenFrame := waitForTCPWorkStreamOpen(t, singleWorkConn)
	singleOpen, err := protocol.UnmarshalStreamOpen(singleOpenFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal single stream.open: %v", err)
	}
	if singleOpen.TunnelID != 7 || singleOpen.RemotePort != uint16(allowedPort) {
		t.Fatalf("unexpected single stream.open: %#v", singleOpen)
	}

	writeTCPWorkStreamOpened(t, singleWorkConn, singleOpenFrame, protocol.StreamOpened{
		Status:    protocol.StatusError,
		ErrorCode: protocol.ErrorCodeStreamLocalDialFailed,
		Message:   "reject for test cleanup",
	})
	_ = singleConn.Close()
	select {
	case <-singleWorkDone:
		t.Fatal("single tcp work connection should stay idle after a rejected stream")
	case <-time.After(200 * time.Millisecond):
	}

	rangeConn := waitForTCPDial(t, rangePort+1)
	rangeOpenFrame := waitForTCPWorkStreamOpen(t, rangeWorkConn)
	rangeOpen, err := protocol.UnmarshalStreamOpen(rangeOpenFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal range stream.open: %v", err)
	}
	if rangeOpen.TunnelID != 9 {
		t.Fatalf("unexpected range tunnel id: %d", rangeOpen.TunnelID)
	}
	if rangeOpen.RemotePort != uint16(rangePort+1) {
		t.Fatalf("unexpected range remote port: got %d want %d", rangeOpen.RemotePort, rangePort+1)
	}

	writeTCPWorkStreamOpened(t, rangeWorkConn, rangeOpenFrame, protocol.StreamOpened{
		Status:    protocol.StatusError,
		ErrorCode: protocol.ErrorCodeStreamLocalDialFailed,
		Message:   "reject for test cleanup",
	})
	_ = rangeConn.Close()
	select {
	case <-rangeWorkDone:
		t.Fatal("range tcp work connection should stay idle after a rejected stream")
	case <-time.After(200 * time.Millisecond):
	}

	_ = controlConn.Close()
	select {
	case <-singleWorkDone:
	case <-time.After(2 * time.Second):
		t.Fatal("single tcp work connection did not exit after session close")
	}
	select {
	case <-rangeWorkDone:
	case <-time.After(2 * time.Second):
		t.Fatal("range tcp work connection did not exit after session close")
	}
	select {
	case <-controlDone:
	case <-time.After(2 * time.Second):
		t.Fatal("server connection did not exit")
	}
}

func waitForTCPWorkStreamOpen(t *testing.T, conn net.Conn) protocol.Frame {
	t.Helper()

	frame := readMessage(t, conn)
	if frame.Type != protocol.TypeStreamOpen {
		t.Fatalf("expected stream.open on tcp work connection, got %s", frame.Type.String())
	}
	return frame
}

func writeTCPWorkStreamOpened(t *testing.T, conn net.Conn, openFrame protocol.Frame, opened protocol.StreamOpened) {
	t.Helper()

	body, err := protocol.MarshalStreamOpened(opened)
	if err != nil {
		t.Fatalf("marshal stream.opened: %v", err)
	}
	writeMessage(t, conn, protocol.Frame{
		Type:      protocol.TypeStreamOpened,
		RequestID: openFrame.RequestID,
		StreamID:  openFrame.StreamID,
		Body:      body,
	})
}
