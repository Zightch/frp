package state

import (
	"errors"
	"testing"

	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func testPendingSession(t *testing.T, version uint64, tunnels ...protocol.TunnelEntry) (*ConcreteSessionState, controlsession.DesiredRuntimeSnapshot) {
	t.Helper()
	snapshot := ConfigSnapshot{Version: 1, GeneratedAtMs: 100, Tunnels: []protocol.TunnelEntry{testTCPEntry(10, 3000, 3000)}}
	base := testGroup(7, "127.0.0.1", snapshot)
	session := NewConcreteSessionState(42, base, snapshot, 1)

	desiredTunnels := make([]controlsession.DesiredTunnelRuntime, 0, len(tunnels))
	for _, tunnel := range tunnels {
		desiredTunnels = append(desiredTunnels, controlsession.DesiredTunnelRuntime{
			TunnelID:    tunnel.TunnelID,
			TunnelName:  tunnel.TunnelName,
			Protocol:    controldomainruntime.ProtocolName(tunnel.Protocol),
			Enabled:     tunnel.TunnelFlags&protocol.TunnelFlagEnabled != 0,
			RemoteStart: tunnel.RemoteStart,
			RemoteEnd:   tunnel.RemoteEnd,
			LocalHost:   tunnel.LocalHost.String(),
			LocalStart:  tunnel.LocalStart,
			LocalEnd:    tunnel.LocalEnd,
		})
	}
	desired := testDesiredRuntime(version, version*100, "127.0.0.1", desiredTunnels...)
	applied := testDesiredRuntime(1, 100, "127.0.0.1", testDesiredTunnel(10, "tcp", true, 3000, 3000))
	session.SyncControlState(controlsession.SessionState{
		Desired: &desired,
		Applied: &controlsession.AppliedRuntimeSnapshot{Snapshot: applied},
		Pending: &controlsession.PendingConfigPush{RequestID: 5, Snapshot: desired},
	})
	return session, desired
}

// TestPrepareDesiredGroupUpdate 覆盖配置推送事务的返回值与 Control 层约束。
//
// PrepareDesiredGroupUpdate 当前只同步更新镜像字段（Group/DesiredGroup/Pending/
// Recovery），这些镜像副作用集中断言在 mirror_fields_test.go。本测试只断言去镜像
// 重构后仍应成立的返回值与 Control 层不变量。
func TestPrepareDesiredGroupUpdate(t *testing.T) {
	t.Run("返回待推送的 runtime 快照", func(t *testing.T) {
		snapshot := ConfigSnapshot{
			Version:       1,
			GeneratedAtMs: 100,
			Tunnels:       []protocol.TunnelEntry{testTCPEntry(10, 3000, 3000)},
		}
		base := testGroup(7, "127.0.0.1", snapshot)
		session := NewConcreteSessionState(42, base, snapshot, 1)

		next := base
		next.Name = "renamed"
		next.EffectiveIP = "10.9.9.9"
		event := session.PrepareDesiredGroupUpdate(next)

		if event.Snapshot.Version != 1 || event.Snapshot.GeneratedAtMs != 100 {
			t.Fatalf("返回快照版本信息不符：%#v", event.Snapshot)
		}
		if event.Snapshot.EffectiveIP != "10.9.9.9" {
			t.Fatalf("返回快照应携带新 IP，got %q", event.Snapshot.EffectiveIP)
		}
		if len(event.Snapshot.Tunnels) != 1 || event.Snapshot.Tunnels[0].TunnelID != 10 {
			t.Fatalf("返回快照隧道转换不符：%#v", event.Snapshot.Tunnels)
		}
	})

	t.Run("存在匹配 pending 时不新建 pending 也不改变确认目标", func(t *testing.T) {
		session, desired := testPendingSession(t, 2, testTCPEntry(10, 3000, 3000), testTCPEntry(11, 3100, 3100))
		next := GroupRuntime{
			ID:          7,
			Name:        "pending-refresh",
			Enabled:     true,
			EffectiveIP: "10.0.0.7",
			Snapshot:    controldomainruntime.ConfigSnapshotFromDesired(desired),
		}

		event := session.PrepareDesiredGroupUpdate(next)
		if event.Snapshot.Version != 2 {
			t.Fatalf("返回快照版本不符：got %d", event.Snapshot.Version)
		}
		// 同一时刻只允许一个未确认 pending：Prepare 不改变确认目标。
		if requestID, version := session.ConfigAckState(); requestID != 5 || version != 2 {
			t.Fatalf("Prepare 不应改变 pending 确认目标：got (%d,%d)", requestID, version)
		}
		if !session.HasPendingConfig() {
			t.Fatal("Prepare 不应清除已有 pending")
		}
	})

	t.Run("存在不匹配 pending 时确认目标保持不变", func(t *testing.T) {
		session, _ := testPendingSession(t, 2, testTCPEntry(10, 3000, 3000), testTCPEntry(11, 3100, 3100))
		next := GroupRuntime{ID: 7, Name: "newer", Enabled: true, EffectiveIP: "127.0.0.1", Snapshot: ConfigSnapshot{Version: 3, GeneratedAtMs: 300}}

		session.PrepareDesiredGroupUpdate(next)

		if requestID, version := session.ConfigAckState(); requestID != 5 || version != 2 {
			t.Fatalf("不匹配时 pending 确认目标应保持不变：got (%d,%d)", requestID, version)
		}
		if !session.HasPendingConfig() {
			t.Fatal("不匹配的新配置不应清除已有 pending")
		}
	})

	t.Run("空指针安全返回零事件", func(t *testing.T) {
		var session *ConcreteSessionState
		if event := session.PrepareDesiredGroupUpdate(GroupRuntime{}); event.Snapshot.Version != 0 {
			t.Fatalf("空会话应返回零事件，got %#v", event)
		}
	})
}

// TestPreviewAcceptedConfig 覆盖配置确认预览的成功与错误分支。
func TestPreviewAcceptedConfig(t *testing.T) {
	session, desired := testPendingSession(t, 2, testTCPEntry(10, 3000, 3000), testTCPEntry(11, 3100, 3100))
	_ = desired

	if _, err := session.PreviewAcceptedConfig(6, 2); !errors.Is(err, ErrUnexpectedConfigAck) {
		t.Fatalf("requestID 不匹配应返回 ErrUnexpectedConfigAck，got %v", err)
	}
	if _, err := session.PreviewAcceptedConfig(5, 3); !errors.Is(err, ErrConfigVersionMismatch) {
		t.Fatalf("版本不匹配应返回 ErrConfigVersionMismatch，got %v", err)
	}

	result, err := session.PreviewAcceptedConfig(5, 2)
	if err != nil {
		t.Fatalf("匹配的 ack 不应报错：%v", err)
	}
	if result.Snapshot.Version != 2 || len(result.Snapshot.Tunnels) != 2 {
		t.Fatalf("预览快照不符：%#v", result.Snapshot)
	}
	if result.Group.ID != 7 || result.Group.Name != "group-7" {
		t.Fatalf("预览 Group 应来自 PendingGroup：%#v", result.Group)
	}
	if result.RecoveryMode != observe.RecoveryModePendingFullConfig {
		t.Fatalf("预览恢复模式不符：got %q", result.RecoveryMode)
	}

	t.Run("无 pending 时返回 ErrUnexpectedConfigAck", func(t *testing.T) {
		base := testGroup(7, "127.0.0.1", ConfigSnapshot{Version: 1})
		fresh := NewConcreteSessionState(42, base, base.Snapshot, 1)
		if _, err := fresh.PreviewAcceptedConfig(1, 1); !errors.Is(err, ErrUnexpectedConfigAck) {
			t.Fatalf("无 pending 时应返回 ErrUnexpectedConfigAck，got %v", err)
		}
	})

	t.Run("PendingGroup ID 为零时从 Control.Pending 回退", func(t *testing.T) {
		zeroBase := GroupRuntime{}
		fresh := NewConcreteSessionState(42, zeroBase, ConfigSnapshot{}, 1)
		pending := testDesiredRuntime(2, 200, "10.2.2.2",
			testDesiredTunnel(10, "tcp", true, 3000, 3000),
			testDesiredTunnel(11, "tcp", true, 3100, 3100),
		)
		fresh.SyncControlState(controlsession.SessionState{
			Desired: &pending,
			Pending: &controlsession.PendingConfigPush{RequestID: 5, Snapshot: pending},
		})

		result, err := fresh.PreviewAcceptedConfig(5, 2)
		if err != nil {
			t.Fatalf("回退分支不应报错：%v", err)
		}
		if result.Group.ID != 0 {
			t.Fatalf("零 ID 会话的预览 Group ID 应为 0，got %d", result.Group.ID)
		}
		if result.Snapshot.Version != 2 || len(result.Snapshot.Tunnels) != 2 {
			t.Fatalf("回退分支应从 Control.Pending 重建快照：%#v", result.Snapshot)
		}
		if result.Group.EffectiveIP != "10.2.2.2" {
			t.Fatalf("回退分支 EffectiveIP 不符：got %q", result.Group.EffectiveIP)
		}
	})
}

// TestNextRequestID 覆盖起始值、递增与回绕。
func TestNextRequestID(t *testing.T) {
	base := testGroup(7, "127.0.0.1", ConfigSnapshot{Version: 1})
	session := NewConcreteSessionState(42, base, base.Snapshot, 1)

	if got := session.NextRequestID(); got != InitialServerRequestID {
		t.Fatalf("首个请求 ID 应为 InitialServerRequestID，got %d", got)
	}
	if got := session.NextRequestID(); got != InitialServerRequestID+1 {
		t.Fatalf("请求 ID 应递增，got %d", got)
	}

	session.NextServerRequestID.Store(^uint32(0))
	if got := session.NextRequestID(); got != InitialServerRequestID {
		t.Fatalf("回绕后请求 ID 应重置为 InitialServerRequestID，got %d", got)
	}
	if got := session.NextRequestID(); got != InitialServerRequestID+1 {
		t.Fatalf("回绕后应继续递增，got %d", got)
	}
}

// TestNextTunnelStreamID 覆盖流 ID 起始值、递增与回绕。
func TestNextTunnelStreamID(t *testing.T) {
	base := testGroup(7, "127.0.0.1", ConfigSnapshot{Version: 1})
	session := NewConcreteSessionState(42, base, base.Snapshot, 1)

	if got := session.NextTunnelStreamID(); got != 1 {
		t.Fatalf("首个流 ID 应为 1，got %d", got)
	}
	if got := session.NextTunnelStreamID(); got != 2 {
		t.Fatalf("流 ID 应递增，got %d", got)
	}

	session.NextStreamID.Store(^uint32(0))
	if got := session.NextTunnelStreamID(); got != 1 {
		t.Fatalf("回绕后流 ID 应重置为 1，got %d", got)
	}
}
