package tap

import "sync/atomic"

// Direction identifies which side of a proxy connection produced the payload.
type Direction uint8

const (
	// ToBackend is payload moving from the public client to the tunnel target.
	ToBackend Direction = iota
	// ToClient is payload moving from the tunnel target back to the public client.
	ToClient
)

// Sink receives payload copies for one connection. Write must not block the
// proxied connection for longer than the sink's own buffer allows.
type Sink interface {
	Write(direction Direction, payload []byte)
}

// Set is an immutable group of sinks attached to one connection. Relay code
// loads the current set once per read and must not mutate it.
type Set struct {
	sinks []Sink
}

// NewSet builds a set from the given sinks. Nil sinks are dropped.
func NewSet(sinks ...Sink) *Set {
	filtered := make([]Sink, 0, len(sinks))
	for _, sink := range sinks {
		if sink != nil {
			filtered = append(filtered, sink)
		}
	}
	return &Set{sinks: filtered}
}

// Empty reports whether the set holds no sink.
func (s *Set) Empty() bool {
	return s == nil || len(s.sinks) == 0
}

// Write delivers one payload copy to every attached sink.
func (s *Set) Write(direction Direction, payload []byte) {
	if s == nil || len(s.sinks) == 0 || len(payload) == 0 {
		return
	}
	for _, sink := range s.sinks {
		sink.Write(direction, payload)
	}
}

// Holder stores the set attached to one connection. Relays load it per read;
// attaching and detaching replaces the whole pointer so readers stay lock-free.
type Holder struct {
	value atomic.Pointer[Set]
}

// Attach adds one sink and returns the new set.
func (h *Holder) Attach(sink Sink) *Set {
	if h == nil || sink == nil {
		return h.Current()
	}
	for {
		current := h.value.Load()
		next := NewSet(append(existing(current), sink)...)
		if h.value.CompareAndSwap(current, next) {
			return next
		}
	}
}

// Detach removes a sink by identity and returns the new set.
func (h *Holder) Detach(sink Sink) *Set {
	if h == nil || sink == nil {
		return h.Current()
	}
	for {
		current := h.value.Load()
		kept := make([]Sink, 0, len(existing(current)))
		removed := false
		for _, item := range existing(current) {
			if item == sink {
				removed = true
				continue
			}
			kept = append(kept, item)
		}
		if !removed {
			return current
		}
		next := NewSet(kept...)
		if h.value.CompareAndSwap(current, next) {
			return next
		}
	}
}

// DetachAll drops every sink.
func (h *Holder) DetachAll() {
	if h == nil {
		return
	}
	h.value.Store(nil)
}

// Current returns the set currently attached.
func (h *Holder) Current() *Set {
	if h == nil {
		return nil
	}
	return h.value.Load()
}

func existing(set *Set) []Sink {
	if set == nil {
		return nil
	}
	return set.sinks
}
