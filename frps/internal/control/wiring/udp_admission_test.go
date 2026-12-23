package wiring

import (
	"net"
	"sync"
	"testing"
	"time"

	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	controlruntimestate "github.com/zightch/frp/frps/internal/control/runtime/state"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestUDPSessionAdmissionEvictsLeastRecentlyActive(t *testing.T) {
	admission := newUDPSessionAdmission(func() uint32 { return 2 })
	oldState := newAdmissionTestSession(1)
	newState := newAdmissionTestSession(2)
	old := admissionTestUDPSession(11, 9, time.Unix(10, 0))
	newer := admissionTestUDPSession(12, 9, time.Unix(20, 0))
	installAdmissionTestSession(t, admission, oldState, old)
	installAdmissionTestSession(t, admission, oldState, newer)

	candidate := admissionTestUDPSession(13, 10, time.Unix(30, 0))
	installAdmissionRuntime(newState, 1)
	bound, created := admission.admit(newState, candidate, 1)
	if !created || bound != candidate {
		t.Fatalf("new session should be admitted, got session=%p created=%v", bound, created)
	}
	if oldState.PublicUDPSession(old.SessionID) != nil {
		t.Fatal("least recently active session should be evicted")
	}
	if oldState.PublicUDPSession(newer.SessionID) == nil || newState.PublicUDPSession(candidate.SessionID) == nil {
		t.Fatal("non-victim and new session should remain active")
	}
}

func TestUDPSessionAdmissionRejectsWhenAllVictimsAreTransferring(t *testing.T) {
	admission := newUDPSessionAdmission(func() uint32 { return 1 })
	oldState := newAdmissionTestSession(1)
	newState := newAdmissionTestSession(2)
	old := admissionTestUDPSession(11, 9, time.Unix(10, 0))
	installAdmissionTestSession(t, admission, oldState, old)
	release, ok := old.TryBeginTransfer()
	if !ok {
		t.Fatal("expected transfer pin")
	}
	defer release()

	candidate := admissionTestUDPSession(13, 10, time.Unix(30, 0))
	installAdmissionRuntime(newState, 1)
	bound, created := admission.admit(newState, candidate, 1)
	if created || bound != nil {
		t.Fatalf("new session should be rejected without an evictable victim, got session=%p created=%v", bound, created)
	}
	if oldState.PublicUDPSession(old.SessionID) == nil {
		t.Fatal("active transfer session must stay registered")
	}
}

func TestUDPSessionAdmissionEvictsOldestSessionFromFullTunnel(t *testing.T) {
	admission := newUDPSessionAdmission(func() uint32 { return 10 })
	state := newAdmissionTestSession(1)
	first := admissionTestUDPSession(11, 9, time.Unix(10, 0))
	installAdmissionTestSession(t, admission, state, first)

	second := admissionTestUDPSession(12, 9, time.Unix(20, 0))
	second.Tunnel.MaxUDPSessions = 1
	bound, created := admission.admit(state, second, 1)
	if !created || bound != second {
		t.Fatalf("new session should replace the oldest session for this tunnel, got session=%p created=%v", bound, created)
	}
	if state.PublicUDPSession(first.SessionID) != nil || state.PublicUDPSession(second.SessionID) == nil {
		t.Fatal("per-tunnel capacity should retain only the newer session")
	}
}

func newAdmissionTestSession(id uint64) *sessionState {
	base := controlrepo.GroupRuntime{}
	state := newSessionState(id, base, controlrepo.ConfigSnapshot{}, 0)
	installAdmissionRuntime(state, 1)
	return state
}

func installAdmissionRuntime(state *sessionState, version uint64) {
	state.RuntimeMu.Lock()
	state.Runtime.Generation = version
	state.Runtime.Listeners.Started = true
	state.RuntimeMu.Unlock()
}

func admissionTestUDPSession(id, tunnelID uint32, active time.Time) *controlruntimestate.UDPSession {
	udp := controlruntimestate.UDPSession{
		SessionID:   id,
		Tunnel:      protocol.TunnelEntry{TunnelID: tunnelID},
		TunnelID:    tunnelID,
		ClientAddr:  protocol.SockAddr{IP: net.ParseIP("198.51.100.10"), Port: uint16(id)},
		IdleTimeout: time.Minute,
	}
	udp.Touch(active)
	return &udp
}

func installAdmissionTestSession(t *testing.T, a *udpSessionAdmission, state *sessionState, udp *publicUDPSession) {
	t.Helper()
	state.udpAdmission = a
	if bound, created := state.BindPublicUDPSession(udp, 1); !created || bound != udp {
		t.Fatal("bind UDP session")
	}
}

func TestUDPAdmissionTracksReuseEvictionAndCleanup(t *testing.T) {
	limit := uint32(3)
	a := newUDPSessionAdmission(func() uint32 { return limit })
	state := newAdmissionTestSession(1)
	var closed []uint32
	state.notifyUDPEviction = func(id uint32) {
		if !a.mu.TryLock() {
			t.Fatal("control write under admission lock")
		}
		a.mu.Unlock()
		closed = append(closed, id)
	}
	now := time.Now()
	var first *publicUDPSession
	for id := uint32(1); id <= 3; id++ {
		s := admissionTestUDPSession(id, 10, now)
		if id == 1 {
			first = s
		}
		installAdmissionTestSession(t, a, state, s)
	}
	first.Touch(now)
	limit = 1
	state.TakeIdlePublicUDPSessions(now)
	if len(closed) != 2 || closed[0] != 2 || closed[1] != 3 || state.PublicUDPSession(1) != first {
		t.Fatalf("unexpected eviction order %v", closed)
	}
	if _, _, ok := state.UDPSessionRateLimit(2); ok {
		t.Fatal("evicted session retains limiter")
	}
	if !state.ClosePublicUDPSession(1) {
		t.Fatal("close failed")
	}
	installAdmissionTestSession(t, a, state, admissionTestUDPSession(4, 10, now))
	if len(state.TakeIdlePublicUDPSessions(now.Add(2*time.Minute))) != 1 {
		t.Fatal("missing idle session")
	}
	installAdmissionTestSession(t, a, state, admissionTestUDPSession(5, 11, now))
	state.FreezeTunnelRuntime()
	if len(a.sessions) != 0 || a.global.Len() != 0 || len(a.tunnels) != 0 || len(state.rateLimit.entries) != 0 {
		t.Fatal("stale UDP accounting")
	}
}

func TestUDPAdmissionConcurrentChurn(t *testing.T) {
	a := newUDPSessionAdmission(func() uint32 { return 24 })
	var wg sync.WaitGroup
	for i := uint32(1); i <= 4; i++ {
		state := newAdmissionTestSession(uint64(i))
		state.udpAdmission = a
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := uint32(1); id <= 500; id++ {
				s := admissionTestUDPSession(id, i, time.Now())
				s.Tunnel.MaxUDPSessions = 8
				if bound, created := state.BindPublicUDPSession(s, 1); created {
					if release, ok := bound.TryBeginTransfer(); ok {
						bound.Touch(time.Now())
						release()
					}
					if id%3 == 0 {
						state.ClosePublicUDPSession(id)
					}
				}
				a.mu.Lock()
				if len(a.sessions) > 24 || len(state.Runtime.UDP.Sessions) > 8 || len(state.Runtime.UDP.Sessions) != len(state.rateLimit.entries) {
					t.Error("invalid UDP session or limiter count")
				}
				a.mu.Unlock()
			}
			state.FreezeTunnelRuntime()
		}()
	}
	wg.Wait()
	if len(a.sessions) != 0 || len(a.tunnels) != 0 {
		t.Fatal("leaked UDP sessions")
	}
}
