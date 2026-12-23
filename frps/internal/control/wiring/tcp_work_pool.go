package wiring

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/zightch/frp/frps/pkg/transport"
)

var errTCPWorkPoolClosed = errors.New("tcp work pool closed")

// tcpWorkConnHandle 是一条已握手的 work 连接及其多流状态。
type tcpWorkConnHandle struct {
	id   string
	conn net.Conn
	mux  *workConnMux

	done      chan struct{}
	closeOnce sync.Once

	mu            sync.Mutex
	activeStreams int
}

func newTCPWorkConnHandle(conn net.Conn, mux *workConnMux) (*tcpWorkConnHandle, error) {
	if conn == nil {
		return nil, fmt.Errorf("tcp work connection is nil")
	}
	id := transport.ConnectionID(conn)
	if id == "" {
		return nil, fmt.Errorf("tcp work connection id is empty")
	}
	handle := &tcpWorkConnHandle{
		id:   id,
		conn: conn,
		mux:  mux,
		done: make(chan struct{}),
	}
	if mux != nil {
		mux.OnClose = handle.closeConn
	}
	return handle, nil
}

func (h *tcpWorkConnHandle) ID() string { return h.id }

func (h *tcpWorkConnHandle) Conn() net.Conn { return h.conn }

func (h *tcpWorkConnHandle) Mux() *workConnMux { return h.mux }

func (h *tcpWorkConnHandle) Done() <-chan struct{} {
	if h == nil || h.done == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return h.done
}

func (h *tcpWorkConnHandle) closeConn() {
	if h == nil {
		return
	}
	h.closeOnce.Do(func() {
		if h.conn != nil {
			_ = h.conn.Close()
		}
		if h.done != nil {
			close(h.done)
		}
	})
}

// reserveSlot 为一条新流占位。单连接并发流不设上限。
func (h *tcpWorkConnHandle) reserveSlot() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.activeStreams++
}

func (h *tcpWorkConnHandle) releaseSlot() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.activeStreams > 0 {
		h.activeStreams--
	}
	return h.activeStreams
}

func (h *tcpWorkConnHandle) ActiveStreams() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.activeStreams
}

// tcpWorkConnPool 维护会话内所有可承载流的 work 连接。
// 没有 idle / busy 两个集合，单条连接的并发流也不设上限：
// 选连接时只看活跃流数，取最少的那条，起轮转作用。
type tcpWorkConnPool struct {
	mu    sync.Mutex
	conns map[string]*tcpWorkConnHandle
	order []string
	// closed 为 true 后不再接受新连接，也不再分配流槽位。
	closed bool
	waitCh chan struct{}
}

func newTCPWorkConnPool() *tcpWorkConnPool {
	return &tcpWorkConnPool{
		conns:  make(map[string]*tcpWorkConnHandle),
		waitCh: make(chan struct{}),
	}
}

func (p *tcpWorkConnPool) Register(handle *tcpWorkConnHandle) error {
	if handle == nil {
		return fmt.Errorf("tcp work connection handle is nil")
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return errTCPWorkPoolClosed
	}
	if _, exists := p.conns[handle.id]; exists {
		return fmt.Errorf("tcp work connection %s already registered", handle.id)
	}
	if handle.mux != nil {
		handle.mux.OnClose = func() {
			p.detach(handle)
			handle.closeConn()
		}
	}
	p.conns[handle.id] = handle
	p.order = append(p.order, handle.id)
	p.notifyWaitersLocked()
	return nil
}

func (p *tcpWorkConnPool) Acquire() (*tcpWorkConnHandle, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, false
	}
	return p.acquireLocked()
}

// AcquireWait 等待池里出现可用连接。
func (p *tcpWorkConnPool) AcquireWait(timeout time.Duration) (*tcpWorkConnHandle, bool) {
	if timeout <= 0 {
		return p.Acquire()
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, false
		}
		if handle, ok := p.acquireLocked(); ok {
			p.mu.Unlock()
			return handle, true
		}
		waitCh := p.waitCh
		p.mu.Unlock()

		select {
		case <-waitCh:
		case <-timer.C:
			return nil, false
		}
	}
}

// acquireLocked 选择活跃流最少的连接，并把该连接移到队尾做轮转。
func (p *tcpWorkConnPool) acquireLocked() (*tcpWorkConnHandle, bool) {
	bestIndex := -1
	bestActive := 0

	for index, id := range p.order {
		handle := p.conns[id]
		if handle == nil {
			continue
		}
		select {
		case <-handle.Done():
			continue
		default:
		}
		active := handle.ActiveStreams()
		if bestIndex < 0 || active < bestActive {
			bestIndex = index
			bestActive = active
		}
	}
	if bestIndex < 0 {
		return nil, false
	}

	id := p.order[bestIndex]
	handle := p.conns[id]
	if handle == nil {
		return nil, false
	}
	handle.reserveSlot()

	p.order = append(append(p.order[:bestIndex:bestIndex], p.order[bestIndex+1:]...), id)
	return handle, true
}

// Release 释放一条流占用的槽位。连接保持注册状态，可继续承载新流。
func (p *tcpWorkConnPool) Release(handle *tcpWorkConnHandle) bool {
	if handle == nil {
		return false
	}
	handle.releaseSlot()
	p.mu.Lock()
	p.notifyWaitersLocked()
	p.mu.Unlock()
	return true
}

// Remove 从池中摘除一条失效连接。
func (p *tcpWorkConnPool) Remove(handle *tcpWorkConnHandle) bool {
	if handle == nil || !p.detach(handle) {
		return false
	}
	handle.close()
	return true
}

func (p *tcpWorkConnPool) detach(handle *tcpWorkConnHandle) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conns[handle.id] != handle {
		return false
	}
	delete(p.conns, handle.id)
	p.order = removeID(p.order, handle.id)
	return true
}

func (h *tcpWorkConnHandle) close() {
	if h.mux != nil {
		h.mux.Close(errTCPWorkPoolClosed)
	} else {
		h.closeConn()
	}
}

func removeID(order []string, id string) []string {
	for index, value := range order {
		if value == id {
			return append(order[:index:index], order[index+1:]...)
		}
	}
	return order
}

func (p *tcpWorkConnPool) CloseAll() {
	handles := p.takeAll(func(*tcpWorkConnHandle) bool { return true })
	for _, handle := range handles {
		handle.close()
	}
}

// CloseBusy 关闭仍有活跃流的连接，用于热重载冻结。
func (p *tcpWorkConnPool) CloseBusy() {
	handles := p.takeAll(func(handle *tcpWorkConnHandle) bool {
		return handle.ActiveStreams() > 0
	})
	for _, handle := range handles {
		handle.close()
	}
}

func (p *tcpWorkConnPool) takeAll(match func(*tcpWorkConnHandle) bool) []*tcpWorkConnHandle {
	p.mu.Lock()
	handles := make([]*tcpWorkConnHandle, 0, len(p.conns))
	for id, handle := range p.conns {
		if !match(handle) {
			continue
		}
		delete(p.conns, id)
		p.order = removeID(p.order, id)
		handles = append(handles, handle)
	}
	if len(p.conns) == 0 {
		p.order = nil
	}
	p.notifyWaitersLocked()
	p.mu.Unlock()
	return handles
}

// Counts 返回空闲连接数（无活跃流）与忙碌连接数。
func (p *tcpWorkConnPool) Counts() (idle int, busy int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, handle := range p.conns {
		if handle.ActiveStreams() > 0 {
			busy++
			continue
		}
		idle++
	}
	return idle, busy
}

func (p *tcpWorkConnPool) closePool() {
	p.mu.Lock()
	p.closed = true
	p.notifyWaitersLocked()
	p.mu.Unlock()
}

func (p *tcpWorkConnPool) notifyWaitersLocked() {
	if p.waitCh == nil {
		p.waitCh = make(chan struct{})
	}
	close(p.waitCh)
	p.waitCh = make(chan struct{})
}
