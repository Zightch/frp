package client

import (
	"testing"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestSameTunnelExecutionDetectsExecutionChanges(t *testing.T) {
	base := protocol.TunnelEntry{
		TunnelName:  "web",
		TunnelID:    7,
		Protocol:    protocol.ProtocolTCP,
		TunnelFlags: protocol.TunnelFlagEnabled,
		RemoteStart: 20000,
		RemoteEnd:   20000,
		LocalHost:   mustHost(t, "127.0.0.1"),
		LocalStart:  8080,
		LocalEnd:    8080,
	}

	same := base
	if !sameTunnelExecution(base, same) {
		t.Fatal("expected identical tunnel execution to match")
	}

	renamed := base
	renamed.TunnelName = "api"
	if sameTunnelExecution(base, renamed) {
		t.Fatal("expected tunnel name change to invalidate execution equality")
	}

	retargeted := base
	retargeted.LocalHost = mustHost(t, "127.0.0.2")
	if sameTunnelExecution(base, retargeted) {
		t.Fatal("expected local host change to invalidate execution equality")
	}

	reported := base
	reported.RemoteStart = 20001
	reported.RemoteEnd = 20001
	if sameTunnelExecution(base, reported) {
		t.Fatal("expected remote port change to invalidate execution equality")
	}
}

// setSnapshot 仅用于测试：直接写入会话快照，避免为测试保留生产 API。
func (s *sessionState) setSnapshot(snapshot protocol.ConfigPush) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.snapshot = snapshot
}
