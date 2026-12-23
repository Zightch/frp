package wiring

import (
	"container/list"
	"sync"
	"time"

	"github.com/zightch/frp/frps/internal/settings/udplimits"
)

// One pair of LRU indexes covers every authenticated group in the process.
// Tunnel IDs are database IDs, shared across all ports of a range.
type udpSessionAdmission struct {
	mu          sync.Mutex
	globalLimit func() uint32
	global      list.List
	tunnels     map[uint32]*list.List
	sessions    map[*publicUDPSession]*udpEntry
}

type udpEntry struct {
	owner          *sessionState
	session        *publicUDPSession
	global, tunnel *list.Element
}

func newUDPSessionAdmission(limit func() uint32) *udpSessionAdmission {
	return &udpSessionAdmission{
		globalLimit: limit,
		tunnels:     make(map[uint32]*list.List),
		sessions:    make(map[*publicUDPSession]*udpEntry),
	}
}

func (a *udpSessionAdmission) touch(s *publicUDPSession) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if entry := a.sessions[s]; entry != nil {
		a.global.MoveToBack(entry.global)
		a.tunnels[s.TunnelID].MoveToBack(entry.tunnel)
	}
}

func (a *udpSessionAdmission) remove(s *publicUDPSession) {
	entry := a.sessions[s]
	if entry == nil {
		return
	}
	delete(a.sessions, s)
	a.global.Remove(entry.global)
	tunnel := a.tunnels[s.TunnelID]
	tunnel.Remove(entry.tunnel)
	if tunnel.Len() == 0 {
		delete(a.tunnels, s.TunnelID)
	}
}

// Writes may block on a different group's control connection. Always release
// the admission lock first, and use the evicted session's own writer.
func (a *udpSessionAdmission) unlockAndNotify(victims []*udpEntry) {
	a.mu.Unlock()
	for _, v := range victims {
		if notify := v.owner.notifyUDPEviction; notify != nil {
			notify(v.session.SessionID)
		}
	}
}

// trim skips in-flight transfers. A reduced global limit is also enforced by
// the idle sweep, even if there are no new peers.
func (a *udpSessionAdmission) trim(queue *list.List, target uint32, victims *[]*udpEntry) bool {
	if queue == nil {
		return true
	}
	for el := queue.Front(); uint32(queue.Len()) > target; {
		if el == nil {
			return false
		}
		v := el.Value.(*udpEntry)
		el = el.Next()
		if !v.session.TryMarkEvicted() {
			continue
		}
		a.remove(v.session)
		if v.owner.ConcreteSessionState.ClosePublicUDPSession(v.session.SessionID) {
			v.owner.cancelRateLimit(v.session.SessionID)
			*victims = append(*victims, v)
		}
	}
	return true
}

func (a *udpSessionAdmission) admit(state *sessionState, candidate *publicUDPSession, version uint64) (*publicUDPSession, bool) {
	var victims []*udpEntry
	a.mu.Lock()
	defer func() { a.unlockAndNotify(victims) }()
	candidate.OnActivity = a.touch
	bound, created := state.bindUDP(candidate, version)
	if !created {
		return bound, false
	}

	limit := bound.Tunnel.MaxUDPSessions
	if limit == 0 {
		limit = udplimits.DefaultTunnel
	}
	id := bound.TunnelID
	if !a.trim(a.tunnels[id], limit-1, &victims) || !a.trim(&a.global, a.globalLimit()-1, &victims) {
		state.ConcreteSessionState.ClosePublicUDPSession(bound.SessionID)
		state.cancelRateLimit(bound.SessionID)
		return nil, false
	}
	if a.tunnels[id] == nil {
		a.tunnels[id] = list.New()
	}
	entry := &udpEntry{owner: state, session: bound}
	entry.global = a.global.PushBack(entry)
	entry.tunnel = a.tunnels[id].PushBack(entry)
	a.sessions[bound] = entry
	return bound, true
}

func (a *udpSessionAdmission) close(state *sessionState, id uint32) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := state.PublicUDPSession(id)
	if s == nil || !state.ConcreteSessionState.ClosePublicUDPSession(id) {
		return false
	}
	a.remove(s)
	state.cancelRateLimit(id)
	return true
}

func (a *udpSessionAdmission) takeIdle(state *sessionState, now time.Time) []*publicUDPSession {
	var victims []*udpEntry
	a.mu.Lock()
	sessions := state.ConcreteSessionState.TakeIdlePublicUDPSessions(now)
	for _, s := range sessions {
		a.remove(s)
	}
	a.trim(&a.global, a.globalLimit(), &victims)
	a.unlockAndNotify(victims)
	return sessions
}

func (a *udpSessionAdmission) forget(sessions []*publicUDPSession) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range sessions {
		a.remove(s)
	}
}
