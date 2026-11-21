package state

import (
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/observe"
)

func (s *ConcreteSessionState) DoneCh() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.Runtime.Done
}

func (s *ConcreteSessionState) CloseDone() {
	if s == nil || s.Runtime.Done == nil {
		return
	}
	s.ShutdownOnce.Do(func() {
		close(s.Runtime.Done)
	})
}

func (s *ConcreteSessionState) IsDone() bool {
	if s == nil || s.Runtime.Done == nil {
		return false
	}
	select {
	case <-s.Runtime.Done:
		return true
	default:
		return false
	}
}

func (s *ConcreteSessionState) SessionID() uint64 {
	if s == nil {
		return 0
	}
	return s.ID
}

func (s *ConcreteSessionState) ControlState() controlsession.SessionState {
	if s == nil {
		return controlsession.SessionState{}
	}
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return controlsession.Clone(s.Control)
}

func (s *ConcreteSessionState) CurrentGroupID() int64 {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.currentGroupLocked().ID
}

func (s *ConcreteSessionState) CurrentGroup() GroupRuntime {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.currentGroupLocked()
}

func (s *ConcreteSessionState) CurrentGroupAndSnapshot() (GroupRuntime, ConfigSnapshot) {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	group := s.currentGroupLocked()
	return group, group.Snapshot
}

func (s *ConcreteSessionState) CurrentSnapshot() ConfigSnapshot {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.currentGroupLocked().Snapshot
}

func (s *ConcreteSessionState) RecoveryModeValue() observe.RecoveryMode {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.recoveryModeLocked()
}

func (s *ConcreteSessionState) ConfigAckState() (uint32, uint64) {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	if s.Control.Pending == nil {
		return 0, s.currentGroupLocked().Snapshot.Version
	}
	return s.Control.Pending.RequestID, s.Control.Pending.Snapshot.Version
}

func (s *ConcreteSessionState) LastAckedConfigVersion() uint64 {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	if s.Control.Applied == nil {
		return 0
	}
	return s.Control.Applied.Snapshot.Version
}

func (s *ConcreteSessionState) HasPendingConfig() bool {
	s.ControlMu.Lock()
	defer s.ControlMu.Unlock()
	return s.Control.Pending != nil
}
