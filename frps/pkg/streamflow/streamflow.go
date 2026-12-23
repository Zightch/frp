// Package streamflow 提供 TCP 多流复用所需的每流缓冲与暂停闸门。
//
// 设计约定：
//   - 缓冲本身不设上限。它必须容纳 pause 生效前已经在路上的数据，而这个量由
//     work 连接的 socket 缓冲和 BDP 决定，协议里写不死。
//   - 有界性由停走机制推出：缓冲到达高水位时回调 pause，发送端停读源连接，
//     在途数据排空后不再有新数据进入，缓冲停止增长。
//   - 追加永不阻塞，读取阻塞到有数据或被关闭。
package streamflow

import (
	"bytes"
	"errors"
	"sync"
	"time"
)

// ErrClosed 表示缓冲或闸门已经关闭。
var ErrClosed = errors.New("streamflow closed")

// entry 是一段待消费的数据及其缓冲归还动作。
type entry struct {
	data    []byte
	release func()
}

// Buffer 是单流单方向的接收缓冲。
type Buffer struct {
	mu   sync.Mutex
	cond *sync.Cond

	entries []entry
	size    int

	high int
	low  int

	paused       bool
	pauseTimer   *time.Timer
	pauseTimeout time.Duration
	onTimeout    func()

	onPause  func()
	onResume func()

	closed bool
	err    error
}

// NewBuffer 创建接收缓冲。high 为高水位，low 为低水位，两者都为 0 时不做水位回调。
func NewBuffer(high, low int, onPause, onResume func()) *Buffer {
	if low < 0 {
		low = 0
	}
	if high < low {
		high = low
	}
	buffer := &Buffer{high: high, low: low, onPause: onPause, onResume: onResume}
	buffer.cond = sync.NewCond(&buffer.mu)
	return buffer
}

// Append 追加一段数据，缓冲归调用方所有，永不阻塞。
func (b *Buffer) Append(payload []byte) {
	b.AppendOwned(payload, nil)
}

// AppendOwned 追加一段数据并把缓冲所有权转移给缓冲。
// release 在数据被消费或缓冲关闭后调用一次，可为 nil。
func (b *Buffer) AppendOwned(payload []byte, release func()) {
	if b == nil || len(payload) == 0 {
		if release != nil {
			release()
		}
		return
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		if release != nil {
			release()
		}
		return
	}
	b.entries = append(b.entries, entry{data: payload, release: release})
	b.size += len(payload)
	triggerPause := !b.paused && b.high > 0 && b.size >= b.high
	if triggerPause {
		b.paused = true
		if b.onTimeout != nil {
			var timer *time.Timer
			timer = time.AfterFunc(b.pauseTimeout, func() {
				b.mu.Lock()
				current := b.pauseTimer == timer
				b.mu.Unlock()
				if current {
					b.onTimeout()
				}
			})
			b.pauseTimer = timer
		}
	}
	b.cond.Signal()
	b.mu.Unlock()

	if triggerPause {
		b.call(b.onPause)
	}
}

// Read 取出下一段数据。缓冲为空时阻塞，直到有新数据或被关闭。
func (b *Buffer) Read() ([]byte, error) {
	data, release, err := b.ReadOwned()
	if release != nil {
		data = bytes.Clone(data)
		release()
	}
	return data, err
}

// ReadOwned 取出下一段数据及其缓冲归还动作。
// 调用方消费完数据后必须调用 release（可能为 nil）。
func (b *Buffer) ReadOwned() ([]byte, func(), error) {
	if b == nil {
		return nil, nil, ErrClosed
	}

	b.mu.Lock()
	for len(b.entries) == 0 && !b.closed {
		b.cond.Wait()
	}
	if len(b.entries) == 0 {
		err := b.err
		b.mu.Unlock()
		if err == nil {
			err = ErrClosed
		}
		return nil, nil, err
	}

	pending := b.entries[0]
	b.entries[0] = entry{}
	b.entries = b.entries[1:]
	b.size -= len(pending.data)
	chunk := pending.data
	release := pending.release

	triggerResume := !b.closed && b.paused && b.size <= b.low
	if triggerResume {
		b.stopPauseLocked()
	}
	b.mu.Unlock()

	if triggerResume {
		b.call(b.onResume)
	}
	return chunk, release, nil
}

// Size 返回当前缓冲字节数。
func (b *Buffer) Size() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.size
}

// Paused 返回是否处于暂停状态。
func (b *Buffer) Paused() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.paused
}

// CloseWithError 关闭缓冲并唤醒等待者。
func (b *Buffer) CloseWithError(err error) {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	b.stopPauseLocked()
	if err != nil {
		b.err = err
	}
	// 已入队的数据仍会被消费完，由消费方负责归还缓冲。
	b.cond.Broadcast()
	b.mu.Unlock()
}

func (b *Buffer) stopPauseLocked() {
	b.paused = false
	if b.pauseTimer != nil {
		b.pauseTimer.Stop()
		b.pauseTimer = nil
	}
}

// Abort 放弃未读数据。已经由 ReadOwned 取出的数据仍由读取者归还。
func (b *Buffer) Abort(err error) {
	b.mu.Lock()
	b.closed = true
	b.err = err
	b.stopPauseLocked()
	pending := b.entries
	b.entries = nil
	b.size = 0
	b.cond.Broadcast()
	b.mu.Unlock()
	for _, item := range pending {
		if item.release != nil {
			item.release()
		}
	}
}

func (b *Buffer) call(fn func()) {
	if fn != nil {
		fn()
	}
}

// Gate 是单流单方向的暂停闸门，用于让发送端停止读取源连接。
type Gate struct {
	mu     sync.Mutex
	cond   *sync.Cond
	paused bool
	closed bool
}

// NewGate 创建闸门。
func NewGate() *Gate {
	gate := &Gate{}
	gate.cond = sync.NewCond(&gate.mu)
	return gate
}

// Wait 在暂停状态下阻塞，关闭后返回 ErrClosed。
func (g *Gate) Wait() error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for g.paused && !g.closed {
		g.cond.Wait()
	}
	if g.closed {
		return ErrClosed
	}
	return nil
}

// Pause 暂停。重复调用幂等。
func (g *Gate) Pause() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.paused = true
	g.mu.Unlock()
}

// Resume 恢复。重复调用幂等。
func (g *Gate) Resume() {
	if g == nil {
		return
	}
	g.mu.Lock()
	if g.paused {
		g.paused = false
		g.cond.Broadcast()
	}
	g.mu.Unlock()
}

// Paused 返回闸门是否处于暂停状态。
func (g *Gate) Paused() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.paused
}

// Close 永久关闭闸门并唤醒等待者。
func (g *Gate) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	if !g.closed {
		g.closed = true
		g.paused = false
		g.cond.Broadcast()
	}
	g.mu.Unlock()
}
