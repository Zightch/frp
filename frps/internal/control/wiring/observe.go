package wiring

import (
	"context"

	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	controlobserve "github.com/zightch/frp/frps/internal/control/runtime/observe"
	"github.com/zightch/frp/frps/pkg/observe"
)

func (s *Server) ObserveState() observe.ServerObservedState {
	if s == nil {
		return observe.ServerObservedState{}
	}

	s.mu.Lock()
	controlListenerOpen := s.controlListenerOpen
	s.mu.Unlock()

	supervisorSnapshot := supervisorSnapshot{}
	if s.supervisor != nil {
		supervisorSnapshot = s.supervisor.Snapshot(nil)
	}

	return controlobserve.Build(controlobserve.Input{
		Lifecycle: controlobserve.LifecycleSnapshot{
			ControlListenerOpen: controlListenerOpen,
		},
		GroupSlots:    supervisorSnapshot.groupSlots,
		Sessions:      supervisorSnapshot.sessions,
		Groups:        s.observeGroups(),
		RuntimeIssues: s.tunnelRuntimeIssueSnapshot(),
	})
}

func (s *Server) observeGroups() []controlrepo.GroupRuntime {
	if s == nil || s.repo == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), s.timeouts().ControlRead)
	defer cancel()

	groups, err := s.repo.ListGroupRuntimes(ctx)
	if err != nil {
		return nil
	}
	return groups
}
