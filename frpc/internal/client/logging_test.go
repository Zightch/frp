package client

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestNoteReconnectLogsOnlyOncePerReconnectCycle(t *testing.T) {
	buffer := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(buffer, &slog.HandlerOptions{Level: slog.LevelInfo}))
	client := New(testConfig(), logger, "test-client")

	client.noteReconnect(1, reconnectDelay, io.EOF)
	client.noteReconnect(2, reconnectDelay, io.EOF)
	client.noteReconnect(3, reconnectDelay, io.EOF)

	got := buffer.String()
	if strings.Count(got, "重连 frps 中...") != 1 {
		t.Fatalf("expected one reconnect log, got %q", got)
	}
	if strings.Contains(got, "第2次") || strings.Contains(got, "等待=") || strings.Contains(got, "error=") {
		t.Fatalf("expected attempt details to stay silent at info level, got %q", got)
	}

	client.markSessionActive()
	client.noteReconnect(4, reconnectDelay, io.EOF)
	if strings.Count(buffer.String(), "重连 frps 中...") != 2 {
		t.Fatalf("expected reconnect cycle to log again after recovery, got %q", buffer.String())
	}
}

func TestNoteReconnectLogsAttemptDetailsAtDebug(t *testing.T) {
	buffer := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(buffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	client := New(testConfig(), logger, "test-client")

	client.noteReconnect(1, reconnectDelay, io.EOF)
	client.noteReconnect(2, reconnectDelay, io.EOF)

	got := buffer.String()
	if !strings.Contains(got, "重连 frps 第2次") {
		t.Fatalf("expected attempt detail at debug level, got %q", got)
	}
}

func TestLogConfigAppliedUsesCompactMessages(t *testing.T) {
	buffer := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(buffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	client := New(testConfig(), logger, "test-client")

	client.logConfigApplied(protocol.ConfigPush{
		ConfigVersion: 7,
		Tunnels: []protocol.TunnelEntry{{
			TunnelID:    3,
			TunnelName:  "api",
			Protocol:    protocol.ProtocolTCP,
			TunnelFlags: protocol.TunnelFlagEnabled,
			RemoteStart: 17443,
			RemoteEnd:   17443,
			LocalHost:   mustHost(t, "127.0.0.1"),
			LocalStart:  18443,
			LocalEnd:    18443,
		}},
	}, configReloadSummary{
		addedTunnels:    1,
		replacedTunnels: 0,
		removedTunnels:  0,
	})

	got := buffer.String()
	if !strings.Contains(got, "领取配置 隧道数量1 启用1 +1 ~0 -0") {
		t.Fatalf("expected compact config summary, got %q", got)
	}
	if strings.Contains(got, "version=7") {
		t.Fatalf("did not expect config version in log, got %q", got)
	}
	if !strings.Contains(got, "隧道[api] 已启动 tcp 17443 -> 127.0.0.1:18443") {
		t.Fatalf("expected tunnel ready summary, got %q", got)
	}
}
