package bindtest

import (
	"context"
	"net"
	"sync"

	"github.com/zightch/frp/frps/internal/control/bind"
)

func (f *ScriptedListenerFactory) ListenUDP(_ context.Context, binding bind.ListenerBind, addr *net.UDPAddr) (bind.UDPListener, error) {
	if err := f.beforeBind("listen_udp", binding); err != nil {
		return nil, err
	}
	return newFakeUDPListener(f, binding, addr), nil
}

type fakeUDPListener struct {
	factory *ScriptedListenerFactory
	bind    bind.ListenerBind
	addr    *net.UDPAddr
	closed  chan struct{}
	once    sync.Once
}

func newFakeUDPListener(factory *ScriptedListenerFactory, binding bind.ListenerBind, addr *net.UDPAddr) *fakeUDPListener {
	return &fakeUDPListener{
		factory: factory,
		bind:    binding,
		addr: &net.UDPAddr{
			IP:   append(net.IP(nil), addr.IP...),
			Port: addr.Port,
			Zone: addr.Zone,
		},
		closed: make(chan struct{}),
	}
}

func (l *fakeUDPListener) Close() error {
	l.once.Do(func() {
		close(l.closed)
		if l.factory != nil {
			l.factory.release(l.bind)
		}
	})
	return nil
}

func (l *fakeUDPListener) LocalAddr() net.Addr {
	return l.addr
}

func (l *fakeUDPListener) ReadFromUDP(_ []byte) (int, *net.UDPAddr, error) {
	<-l.closed
	return 0, nil, net.ErrClosed
}

func (l *fakeUDPListener) WriteToUDP(payload []byte, _ *net.UDPAddr) (int, error) {
	select {
	case <-l.closed:
		return 0, net.ErrClosed
	default:
		return len(payload), nil
	}
}

var _ bind.UDPListener = (*fakeUDPListener)(nil)
