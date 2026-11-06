// Package bindtest 提供 bind.ListenerFactory 的可编排替身，让控制面场景测试
// 可以确定性地模拟“端口被外部占用”“bind 失败”“调用顺序”，而不打开真实 socket。
//
// 该包只允许测试代码导入；生产包 bind 不再包含任何测试替身。
package bindtest

import (
	"context"
	"net"
	"sync"
	"syscall"

	"github.com/zightch/frp/frps/internal/control/bind"
	"github.com/zightch/frp/frps/pkg/observe"
)

type ScriptedListenerFactory struct {
	mu             sync.Mutex
	callSeq        int
	failures       []ScriptedListenerFailure
	calls          []ListenerCall
	externalOwners map[bind.ListenKey]struct{}
	handles        map[bind.ListenKey]int
}

type ListenerCall struct {
	Sequence int
	Op       string
	Bind     bind.ListenerBind
}

type ScriptedListenerFailure struct {
	Op         string
	Kind       bind.BindKind
	Key        bind.ListenKey
	Occurrence int
	Err        error
	used       int
}

var _ bind.ListenerFactory = (*ScriptedListenerFactory)(nil)

func NewScriptedListenerFactory() *ScriptedListenerFactory {
	return &ScriptedListenerFactory{
		externalOwners: make(map[bind.ListenKey]struct{}),
		handles:        make(map[bind.ListenKey]int),
	}
}

func (f *ScriptedListenerFactory) ListenTCP(_ context.Context, binding bind.ListenerBind) (net.Listener, error) {
	if err := f.beforeBind("listen_tcp", binding); err != nil {
		return nil, err
	}
	return newFakeTCPListener(f, binding), nil
}

func (f *ScriptedListenerFactory) ResolveUDP(_ context.Context, binding bind.ListenerBind) (*net.UDPAddr, error) {
	if err := f.beforeResolve("resolve_udp", binding); err != nil {
		return nil, err
	}
	return &net.UDPAddr{IP: net.ParseIP(binding.Key.IP), Port: int(binding.Key.Port)}, nil
}

func (f *ScriptedListenerFactory) SetExternallyOccupied(key bind.ListenKey, occupied bool) {
	if f == nil {
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if occupied {
		f.externalOwners[key] = struct{}{}
		return
	}
	delete(f.externalOwners, key)
}

func (f *ScriptedListenerFactory) AddFailure(rule ScriptedListenerFailure) {
	if f == nil {
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures = append(f.failures, rule)
}

func (f *ScriptedListenerFactory) Calls() []ListenerCall {
	if f == nil {
		return nil
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if len(f.calls) == 0 {
		return nil
	}
	cloned := make([]ListenerCall, len(f.calls))
	copy(cloned, f.calls)
	return cloned
}

func (f *ScriptedListenerFactory) ObserveState() observe.ListenerWorldObservedState {
	if f == nil {
		return observe.ListenerWorldObservedState{}
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	state := observe.ListenerWorldObservedState{}
	if len(f.externalOwners) > 0 {
		state.Occupied = make([]observe.ListenerOccupancyObservedState, 0, len(f.externalOwners))
		for key := range f.externalOwners {
			state.Occupied = append(state.Occupied, observe.ListenerOccupancyObservedState{
				Protocol: key.Protocol,
				IP:       key.IP,
				Port:     key.Port,
				Owner:    "external",
			})
		}
	}
	if len(f.handles) > 0 {
		state.Handles = make([]observe.ListenerHandleObservedState, 0, len(f.handles))
		for key, count := range f.handles {
			state.Handles = append(state.Handles, observe.ListenerHandleObservedState{
				Protocol: key.Protocol,
				IP:       key.IP,
				Port:     key.Port,
				Count:    count,
			})
		}
	}
	if len(f.calls) > 0 {
		state.Calls = make([]observe.ListenerCallObservedState, len(f.calls))
		for index, call := range f.calls {
			state.Calls[index] = observe.ListenerCallObservedState{
				Sequence:      call.Sequence,
				Op:            call.Op,
				GroupID:       call.Bind.GroupID,
				TunnelID:      call.Bind.TunnelID,
				ConfigVersion: call.Bind.ConfigVersion,
				Kind:          string(call.Bind.Kind),
				Protocol:      call.Bind.Key.Protocol,
				IP:            call.Bind.Key.IP,
				Port:          call.Bind.Key.Port,
			}
		}
	}
	return state
}

func (f *ScriptedListenerFactory) beforeResolve(op string, binding bind.ListenerBind) error {
	if f == nil {
		return nil
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordCallLocked(op, binding)
	return f.matchFailureLocked(op, binding)
}

func (f *ScriptedListenerFactory) beforeBind(op string, binding bind.ListenerBind) error {
	if f == nil {
		return nil
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordCallLocked(op, binding)
	if err := f.matchFailureLocked(op, binding); err != nil {
		return err
	}
	if _, occupied := f.externalOwners[binding.Key]; occupied {
		return listenAddressInUse(binding)
	}
	if f.handles[binding.Key] > 0 {
		return listenAddressInUse(binding)
	}
	f.handles[binding.Key]++
	return nil
}

func (f *ScriptedListenerFactory) release(binding bind.ListenerBind) {
	if f == nil {
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	count := f.handles[binding.Key]
	if count <= 1 {
		delete(f.handles, binding.Key)
		return
	}
	f.handles[binding.Key] = count - 1
}

func (f *ScriptedListenerFactory) recordCallLocked(op string, binding bind.ListenerBind) {
	f.callSeq++
	f.calls = append(f.calls, ListenerCall{
		Sequence: f.callSeq,
		Op:       op,
		Bind:     binding,
	})
}

func (f *ScriptedListenerFactory) matchFailureLocked(op string, binding bind.ListenerBind) error {
	for index := range f.failures {
		rule := &f.failures[index]
		if rule.Op != "" && rule.Op != op {
			continue
		}
		if rule.Kind != "" && rule.Kind != binding.Kind {
			continue
		}
		if rule.Key != (bind.ListenKey{}) && rule.Key != binding.Key {
			continue
		}
		rule.used++
		if rule.Occurrence > 0 && rule.used != rule.Occurrence {
			continue
		}
		return rule.Err
	}
	return nil
}

type fakeTCPListener struct {
	factory *ScriptedListenerFactory
	bind    bind.ListenerBind
	addr    *net.TCPAddr
	closed  chan struct{}
	once    sync.Once
}

func newFakeTCPListener(factory *ScriptedListenerFactory, binding bind.ListenerBind) *fakeTCPListener {
	return &fakeTCPListener{
		factory: factory,
		bind:    binding,
		addr: &net.TCPAddr{
			IP:   net.ParseIP(binding.Key.IP),
			Port: int(binding.Key.Port),
		},
		closed: make(chan struct{}),
	}
}

func (l *fakeTCPListener) Accept() (net.Conn, error) {
	<-l.closed
	return nil, net.ErrClosed
}

func (l *fakeTCPListener) Close() error {
	l.once.Do(func() {
		close(l.closed)
		if l.factory != nil {
			l.factory.release(l.bind)
		}
	})
	return nil
}

func (l *fakeTCPListener) Addr() net.Addr {
	return l.addr
}

func listenAddressInUse(binding bind.ListenerBind) error {
	return &net.OpError{
		Op:   "listen",
		Net:  binding.Key.Protocol,
		Addr: listenAddr(binding),
		Err:  syscall.EADDRINUSE,
	}
}

func listenAddr(binding bind.ListenerBind) net.Addr {
	switch binding.Key.Protocol {
	case "udp":
		return &net.UDPAddr{IP: net.ParseIP(binding.Key.IP), Port: int(binding.Key.Port)}
	default:
		return &net.TCPAddr{IP: net.ParseIP(binding.Key.IP), Port: int(binding.Key.Port)}
	}
}
