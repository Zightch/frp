package session

import (
	"context"
	"slices"
	"sync"
)

type Executor interface {
	Execute(ctx context.Context, state SessionState, action Action) []Event
}

type Agent struct {
	executor Executor
	observe  func(SessionState)

	events chan Event
	done   chan struct{}

	mu    sync.RWMutex
	state SessionState
}

func NewAgent(initial SessionState, executor Executor) *Agent {
	return NewAgentWithObserver(initial, executor, nil)
}

func NewAgentWithObserver(initial SessionState, executor Executor, observe func(SessionState)) *Agent {
	return &Agent{
		executor: executor,
		observe:  observe,
		events:   make(chan Event),
		done:     make(chan struct{}),
		state:    Clone(initial),
	}
}

func (a *Agent) Run(ctx context.Context) {
	defer close(a.done)

	for {
		select {
		case <-ctx.Done():
			if a.apply(ctx, ShutdownRequested{}) != SessionPhaseClosed {
				a.apply(ctx, ControlConnClosed{Reason: "shutdown"})
			}
			return
		case event := <-a.events:
			if a.apply(ctx, event) == SessionPhaseClosed {
				return
			}
		}
	}
}

// Enqueue 在 Run 接收事件后返回 true。事件的后续动作可能仍在执行。
func (a *Agent) Enqueue(event Event) bool {
	if a == nil {
		return false
	}
	switch e := event.(type) {
	case DesiredRuntimeUpdated:
		e.Snapshot = e.Snapshot.clone()
		event = e
	case BindingsPrepared:
		e.Keys = slices.Clone(e.Keys)
		event = e
	}
	select {
	case a.events <- event:
		return true
	case <-a.done:
		return false
	}
}

func (a *Agent) Done() <-chan struct{} {
	if a == nil {
		return nil
	}
	return a.done
}

func (a *Agent) State() SessionState {
	if a == nil {
		return SessionState{}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return Clone(a.state)
}

func (a *Agent) setState(state SessionState) {
	a.mu.Lock()
	next := Clone(state)
	a.state = next
	a.mu.Unlock()
	if a.observe != nil {
		a.observe(Clone(next))
	}
}

func (a *Agent) apply(ctx context.Context, event Event) SessionPhase {
	// Run 是唯一写入者，Reduce 复制状态后再更新。
	state := a.state
	queue := []Event{event}

	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]

		next, actions := Reduce(state, current)
		state = next
		a.setState(state)
		if state.Phase == SessionPhaseClosed {
			break
		}

		for _, action := range actions {
			queue = append(queue, a.executeAction(ctx, state, action)...)
		}
	}
	return state.Phase
}

func (a *Agent) executeAction(ctx context.Context, state SessionState, action Action) []Event {
	switch typed := action.(type) {
	case ActionRequestReconcile:
		return []Event{ReconcileRequested{Reason: typed.Reason}}
	case ActionLogTransition:
		return nil
	default:
		if a.executor == nil {
			return nil
		}
		return a.executor.Execute(ctx, state, action)
	}
}

type NoopExecutor struct{}

func (NoopExecutor) Execute(context.Context, SessionState, Action) []Event {
	return nil
}
