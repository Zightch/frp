package session

import (
	"context"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestCloneIsolatesTunnelAddresses(t *testing.T) {
	snapshot := DesiredRuntimeSnapshot{Tunnels: []DesiredTunnelRuntime{{
		LocalHost: protocol.Host{Type: protocol.HostTypeIPv4, IP: net.IP{127, 0, 0, 1}},
	}}}
	state := SessionState{
		Desired: &snapshot,
		Pending: &PendingConfigPush{Snapshot: snapshot},
		Applied: &AppliedRuntimeSnapshot{Snapshot: snapshot},
	}
	cloned := Clone(state)
	for _, view := range []DesiredRuntimeSnapshot{*cloned.Desired, cloned.Pending.Snapshot, cloned.Applied.Snapshot} {
		ip := view.Tunnels[0].LocalHost.IP
		if ip[0] != 127 {
			t.Fatal("snapshots share an address")
		}
		ip[0] = 10
		if snapshot.Tunnels[0].LocalHost.IP[0] != 127 {
			t.Fatal("clone changed the original address")
		}
	}
}

func TestAgentRejectsEventsWhilePublishingClosedState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		agent := NewAgentWithObserver(NewState(7, 42), nil, func(s SessionState) {
			if s.Phase == SessionPhaseClosed {
				<-release
			}
		})
		go agent.Run(t.Context())
		if !agent.Enqueue(ControlConnClosed{}) {
			t.Fatal("close event rejected")
		}
		synctest.Wait()
		result := make(chan bool, 1)
		go func() { result <- agent.Enqueue(HeartbeatPingReceived{}) }()
		synctest.Wait()
		close(release)
		<-agent.Done()
		if <-result || agent.Enqueue(SessionAttached{}) {
			t.Fatal("closed agent accepted an event")
		}
	})
}

func TestAgentIsolatesEventAndObserver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		event := DesiredRuntimeUpdated{Snapshot: DesiredRuntimeSnapshot{Tunnels: []DesiredTunnelRuntime{{
			LocalHost: protocol.Host{Type: protocol.HostTypeIPv4, IP: net.IP{127, 0, 0, 1}},
		}}}}
		agent := NewAgentWithObserver(NewState(7, 42), nil, func(s SessionState) {
			if s.Desired != nil {
				s.Desired.Tunnels[0].TunnelID = 99
			}
		})
		go agent.Run(t.Context())
		if !agent.Enqueue(event) {
			t.Fatal("update rejected")
		}
		event.Snapshot.Tunnels[0].LocalHost.IP[0] = 10
		synctest.Wait()
		got := agent.State().Desired.Tunnels[0]
		if got.TunnelID != 0 || got.LocalHost.IP[0] != 127 {
			t.Errorf("agent state changed through external references: %+v", got)
		}
		agent.Enqueue(ControlConnClosed{})
		<-agent.Done()
	})
}

func TestAgentProcessesReconcileFollowUp(t *testing.T) {
	initial := NewState(7, 42)
	initial.Desired = &DesiredRuntimeSnapshot{
		Version:     123,
		EffectiveIP: "127.0.0.1",
	}

	agent := NewAgent(initial, NoopExecutor{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go agent.Run(ctx)

	if !agent.Enqueue(SessionAttached{ConnID: "conn-1"}) {
		t.Fatalf("expected enqueue to succeed")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		state := agent.State()
		if state.Pending != nil {
			if state.Pending.Snapshot.Version != 123 {
				t.Fatalf("expected pending snapshot version 123, got %d", state.Pending.Snapshot.Version)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected reconcile follow-up to create pending config")
}
