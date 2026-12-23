package wiring

import (
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/internal/system/network"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestServerEnsureTunnelListenersUsesGroupEffectiveIP(t *testing.T) {
	host := mustParseTestHost(t, "127.0.0.1")

	remotePort := freeTCPPort(t)
	server := NewServer(
		Options{
			Timeouts: testTimeouts(withControlTimeouts(5*time.Second, time.Second)),
			Network: staticSnapshotReader{
				snapshot: network.Snapshot{
					AvailableIPs: []network.IPAddress{
						{Addr: "127.0.0.1", Family: network.FamilyIPv4},
					},
				},
			},
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	session := newTestSessionState(controlrepo.GroupRuntime{
		ID:          1,
		Name:        "group-a",
		EffectiveIP: "127.0.0.1",
	}, controlrepo.ConfigSnapshot{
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
	})
	defer server.shutdownSession(session)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := server.ensureTunnelListeners(serverConn, logger, session); err != nil {
		t.Fatalf("ensure tunnel listeners: %v", err)
	}

	listeners := session.Runtime.Listeners.TCP[7]
	if len(listeners) != 1 {
		t.Fatalf("unexpected listener count: %d", len(listeners))
	}

	boundHost, _, err := net.SplitHostPort(listeners[0].Addr().String())
	if err != nil {
		t.Fatalf("split listener addr: %v", err)
	}
	if boundHost != "127.0.0.1" {
		t.Fatalf("unexpected listener bind host: got %q want %q", boundHost, "127.0.0.1")
	}
}

func TestServerEnsureTunnelListenersRejectsMissingLocalEffectiveIP(t *testing.T) {
	host := mustParseTestHost(t, "127.0.0.1")

	remotePort := freeTCPPort(t)
	server := NewServer(
		Options{
			Timeouts: testTimeouts(withControlTimeouts(5*time.Second, time.Second)),
			Network: staticSnapshotReader{
				snapshot: network.Snapshot{
					AvailableIPs: []network.IPAddress{
						{Addr: "10.0.0.9", Family: network.FamilyIPv4},
					},
				},
			},
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	session := newTestSessionState(controlrepo.GroupRuntime{
		ID:          1,
		Name:        "group-a",
		EffectiveIP: "127.0.0.1",
	}, controlrepo.ConfigSnapshot{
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
	})

	err := server.ensureTunnelListeners(serverConn, slog.New(slog.NewTextHandler(io.Discard, nil)), session)
	if err == nil {
		t.Fatal("expected missing local effective_ip to be rejected")
	}
	if !strings.Contains(err.Error(), "当前不存在于本机") {
		t.Fatalf("unexpected error: %v", err)
	}
	if reason := server.TunnelRuntimeIssues()[7]; !strings.Contains(reason, "当前不存在于本机") {
		t.Fatalf("expected runtime issue for missing effective_ip, got %#v", server.TunnelRuntimeIssues())
	}
}

func TestServerResolveGroupEffectiveIPAllowsSpecialIPv6WithoutSnapshot(t *testing.T) {
	server := NewServer(
		Options{
			Timeouts: testTimeouts(withControlTimeouts(5*time.Second, time.Second)),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)

	bindIP, err := server.resolveGroupEffectiveIP(controlrepo.GroupRuntime{EffectiveIP: system.AnyIPv6})
	if err != nil {
		t.Fatalf("resolve group effective_ip: %v", err)
	}
	if bindIP != system.AnyIPv6 {
		t.Fatalf("unexpected bind ip: got %q want %q", bindIP, system.AnyIPv6)
	}
}

func TestServerStartsTunnelListenerOnlyAfterConfigAckAndStopsOnShutdown(t *testing.T) {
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

	assertTCPDialFails(t, remotePort)

	writeConfigAck(t, controlConn, configFrame.RequestID, configPush.ConfigVersion)

	publicConn := waitForTCPDial(t, remotePort)
	streamOpenFrame := waitForTCPWorkStreamOpen(t, workConn)

	writeTCPWorkStreamOpened(t, workConn, streamOpenFrame, protocol.StreamOpened{
		Status:    protocol.StatusError,
		ErrorCode: protocol.ErrorCodeStreamLocalDialFailed,
		Message:   "reject for test cleanup",
	})
	_ = publicConn.Close()

	select {
	case <-workDone:
		t.Fatal("tcp work connection should stay idle after a rejected stream")
	case <-time.After(200 * time.Millisecond):
	}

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

	assertTCPDialFails(t, remotePort)
}

func TestServerRejectsInitialConfigAckWhenEffectiveIPIsNotCurrentLocalIP(t *testing.T) {
	tokenID, tokenHash := fixedTestToken()

	host := mustParseTestHost(t, "127.0.0.1")

	server := NewServer(
		Options{
			Repository: stubRepository{
				group: controlrepo.GroupRuntime{
					ID:               1,
					Name:             "group-a",
					Enabled:          true,
					EffectiveIP:      "127.0.0.2",
					ClientSecretHash: tokenHash,
					Snapshot: controlrepo.ConfigSnapshot{
						Version:       99,
						GeneratedAtMs: 1234,
						Tunnels: []protocol.TunnelEntry{
							{
								TunnelID:    7,
								Protocol:    protocol.ProtocolTCP,
								TunnelFlags: protocol.TunnelFlagEnabled,
								RemoteStart: 21001,
								RemoteEnd:   21001,
								LocalHost:   host,
								LocalStart:  22,
								LocalEnd:    22,
							},
						},
					},
				},
			},
			Timeouts: testTimeouts(standardTimeouts()),
			Network: staticSnapshotReader{
				snapshot: network.Snapshot{
					AvailableIPs: []network.IPAddress{
						{Addr: "127.0.0.1", Family: network.FamilyIPv4},
					},
				},
			},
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

	errorFrame := readMessage(t, clientConn)
	if errorFrame.Type != protocol.TypeError {
		t.Fatalf("expected error frame, got %s", errorFrame.Type.String())
	}
	errorBody, err := protocol.UnmarshalErrorBody(errorFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal error frame: %v", err)
	}
	if errorBody.ErrorCode != protocol.ErrorCodeConfigApplyFailed {
		t.Fatalf("unexpected error code: %d", errorBody.ErrorCode)
	}
	if !strings.Contains(errorBody.Message, "当前不存在于本机") || !strings.Contains(errorBody.Message, "请联系管理员解决") {
		t.Fatalf("unexpected error message: %q", errorBody.Message)
	}

	if reason := server.TunnelRuntimeIssues()[7]; !strings.Contains(reason, "当前不存在于本机") {
		t.Fatalf("expected runtime issue for missing local effective_ip, got %#v", server.TunnelRuntimeIssues())
	}

	if _, err := readMessageWithin(clientConn, time.Second); err == nil {
		t.Fatal("expected server to close the initial session after rejecting startup")
	} else if !errorsIsEOFOrClosed(err) {
		t.Fatalf("unexpected read error after startup rejection: %v", err)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server connection did not exit")
	}
}
