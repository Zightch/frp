package state

import (
	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/observe"
)

// applyRuntimeSnapshotToGroup 把 Control 中的配置快照投影到组身份上。
// EffectiveIP 为空时保留组身份自带的地址。
func applyRuntimeSnapshotToGroup(group *GroupRuntime, snapshot controlsession.DesiredRuntimeSnapshot) {
	group.Snapshot = controldomainruntime.ConfigSnapshotFromDesired(snapshot)
	if snapshot.EffectiveIP != "" {
		group.EffectiveIP = snapshot.EffectiveIP
	}
}

// currentGroupLocked 返回当前生效配置对应的组视图：Applied 优先，其次 Desired。
// Control 没有配置时返回纯身份 + 空快照。调用方必须持有 ControlMu。
func (s *ConcreteSessionState) currentGroupLocked() GroupRuntime {
	group := s.identity.runtime()
	if s.Control.Applied != nil {
		applyRuntimeSnapshotToGroup(&group, s.Control.Applied.Snapshot)
	} else if s.Control.Desired != nil {
		applyRuntimeSnapshotToGroup(&group, *s.Control.Desired)
	}
	return group
}

// pendingGroupLocked 返回待确认配置对应的组视图；没有 pending 时返回零值。
func (s *ConcreteSessionState) pendingGroupLocked() GroupRuntime {
	if s.Control.Pending == nil {
		return GroupRuntime{}
	}
	group := s.identity.runtime()
	applyRuntimeSnapshotToGroup(&group, s.Control.Pending.Snapshot)
	return group
}

// desiredGroupLocked 返回最近一次下发的期望配置视图。
func (s *ConcreteSessionState) desiredGroupLocked() GroupRuntime {
	group := s.identity.runtime()
	if s.Control.Desired != nil {
		applyRuntimeSnapshotToGroup(&group, *s.Control.Desired)
	} else if s.Control.Applied != nil {
		applyRuntimeSnapshotToGroup(&group, s.Control.Applied.Snapshot)
	}
	return group
}

// recoveryModeLocked 按 pending 优先、否则 applied 的规则派生恢复模式。
func (s *ConcreteSessionState) recoveryModeLocked() observe.RecoveryMode {
	if s.Control.Pending != nil {
		return controldomainruntime.PendingRecoveryModeForSnapshot(
			controldomainruntime.ConfigSnapshotFromDesired(s.Control.Pending.Snapshot),
		)
	}
	return controldomainruntime.AppliedRecoveryModeForSnapshot(s.currentGroupLocked().Snapshot)
}

func (s *ConcreteSessionState) syncControlStateLocked(state controlsession.SessionState) {
	if state.Desired == nil && state.Applied == nil && state.Pending == nil {
		// 调用方没有提供任何配置快照。ProjectedSessionState 等路径依赖
		// Control 中保留的配置做兜底，因此这里只继承配置，其余控制面字段
		// 仍按传入状态重置。
		state.Desired = s.Control.Desired
		state.Applied = s.Control.Applied
		state.Pending = s.Control.Pending
	}
	s.Control = controlsession.Clone(state)
}

func (s *ConcreteSessionState) SyncControlState(state controlsession.SessionState) {
	if s == nil {
		return
	}
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	s.syncControlStateLocked(state)
}

func (s *ConcreteSessionState) ApplyControlEvent(event controlsession.Event) controlsession.SessionState {
	state := s.ControlState()
	next := controlsession.Advance(state, event)
	s.SyncControlState(next)
	return controlsession.Clone(next)
}

func (s *ConcreteSessionState) DesiredGroupRuntime() GroupRuntime {
	if s == nil {
		return GroupRuntime{}
	}
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.desiredGroupLocked()
}

func (s *ConcreteSessionState) PrepareDesiredGroupUpdate(group GroupRuntime) controlsession.DesiredRuntimeUpdated {
	if s == nil {
		return controlsession.DesiredRuntimeUpdated{}
	}

	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.prepareDesiredGroupUpdateLocked(group)
}

func (s *ConcreteSessionState) prepareDesiredGroupUpdateLocked(group GroupRuntime) controlsession.DesiredRuntimeUpdated {
	// 只更新分组的身份与元数据；配置快照仍由随后的 DesiredRuntimeUpdated
	// 事件写入 Control，避免在 Control 之外再保存一份快照。
	s.identity.update(group)
	return controlsession.DesiredRuntimeUpdated{
		Snapshot: controldomainruntime.DesiredRuntimeFromGroup(group),
	}
}

func (s *ConcreteSessionState) PreviewAcceptedConfig(requestID uint32, version uint64) (ConfigApplyResult, error) {
	if s == nil {
		return ConfigApplyResult{}, ErrUnexpectedConfigAck
	}

	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	if s.Control.Pending == nil || requestID != s.Control.Pending.RequestID {
		return ConfigApplyResult{}, ErrUnexpectedConfigAck
	}
	if version != s.Control.Pending.Snapshot.Version {
		return ConfigApplyResult{}, ErrConfigVersionMismatch
	}

	group := s.pendingGroupLocked()
	return ConfigApplyResult{
		Group:        group,
		Snapshot:     group.Snapshot,
		RecoveryMode: s.recoveryModeLocked(),
	}, nil
}

func (s *ConcreteSessionState) NextRequestID() uint32 {
	requestID := s.NextServerRequestID.Add(1)
	if requestID == 0 {
		s.NextServerRequestID.Store(InitialServerRequestID - 1)
		requestID = s.NextServerRequestID.Add(1)
	}
	return requestID
}

func (s *ConcreteSessionState) NextTunnelStreamID() uint32 {
	streamID := s.NextStreamID.Add(1)
	if streamID == 0 {
		streamID = s.NextStreamID.Add(1)
	}
	return streamID
}
