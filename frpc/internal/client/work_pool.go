package client

import (
	"context"
	"net"
	"sync/atomic"

	"github.com/zightch/frp/frps/pkg/protocol"
)

const maxConcurrentTCPWorkOpens = 64

// workPoolLoop 维持会话期望的 idle work 连接数量。
//
// 补池有三条约束，用来避免“补池失败 -> 立刻补池 -> 再失败”的无节流自旋：
//   - 补池失败后进入退避冷却，冷却期内不再拨号（见 workPoolHealth）；
//   - 冷却期内累积的唤醒信号会被丢弃，一次失败只允许触发一次重试；
//   - 失败属于会话内不可自愈的类型时，直接结束会话让控制连接重建。
func (c *Client) workPoolLoop(ctx context.Context, state *sessionState) error {
	if state == nil || state.tcpWorkPoolTargetValue() == 0 {
		return nil
	}

	wakeCh := make(chan struct{}, 1)
	health := newWorkPoolHealth()
	var opening atomic.Int32

	for {
		if err := health.fatalError(); err != nil {
			c.logWorkPoolSessionRebuild(err)
			return err
		}
		if wait := health.cooldown(); wait > 0 {
			if !sleepContext(ctx, wait) {
				return nil
			}
			c.drainWake(wakeCh)
			continue
		}

		c.fillTCPWorkPool(ctx, state, wakeCh, health, &opening)

		select {
		case <-ctx.Done():
			return nil
		case <-wakeCh:
		}
	}
}

func (c *Client) fillTCPWorkPool(ctx context.Context, state *sessionState, wakeCh chan struct{}, health *workPoolHealth, opening *atomic.Int32) {
	if state == nil || opening == nil || health == nil {
		return
	}
	if health.fatalError() != nil || health.cooldown() > 0 {
		return
	}

	target := int(state.tcpWorkPoolTargetValue())
	if target == 0 {
		return
	}

	inFlight := int(opening.Load())
	idle := state.tcpWorkConnCount()
	missing := target - idle - inFlight
	if missing <= 0 {
		return
	}

	budget := maxConcurrentTCPWorkOpens - inFlight
	if budget <= 0 {
		return
	}
	if missing > budget {
		missing = budget
	}

	for i := 0; i < missing; i++ {
		opening.Add(1)
		go c.openAndServeTCPWorkConn(ctx, state, wakeCh, health, opening)
	}
}

func (c *Client) openAndServeTCPWorkConn(ctx context.Context, state *sessionState, wakeCh chan struct{}, health *workPoolHealth, opening *atomic.Int32) {
	defer func() {
		if opening != nil {
			opening.Add(-1)
		}
		c.notifyWake(wakeCh)
	}()

	conn, err := c.openTCPWorkConn(ctx, state)
	if err != nil {
		if ctx.Err() == nil {
			c.noteWorkPoolFailure(health, err)
		}
		return
	}
	if err := state.registerTCPWorkConn(conn); err != nil {
		_ = conn.Close()
		if ctx.Err() == nil {
			c.noteWorkPoolFailure(health, err)
		}
		return
	}
	go c.serveTCPWorkConn(ctx, state, conn, wakeCh, health)
}

func (c *Client) serveTCPWorkConn(ctx context.Context, state *sessionState, conn net.Conn, wakeCh chan struct{}, health *workPoolHealth) {
	defer func() {
		_ = conn.Close()
		_ = state.removeTCPWorkConn(conn)
	}()

	for {
		frame, err := c.readMessageWithState(conn, state, 0)
		if err != nil {
			if ctx.Err() == nil {
				c.noteWorkPoolFailure(health, err)
			}
			c.notifyTCPWorkPoolWake(ctx, state.removeTCPWorkConn(conn), wakeCh)
			return
		}
		if frame.Type == protocol.TypeError {
			c.noteWorkPoolFailure(health, c.remoteError(frame))
			c.notifyTCPWorkPoolWake(ctx, state.removeTCPWorkConn(conn), wakeCh)
			return
		}
		if !state.markTCPWorkConnBusy(conn) {
			return
		}

		// 这条连接真正开始承载隧道流量，补池退避清零。
		health.recordSuccess()
		c.notifyTCPWorkPoolWake(ctx, true, wakeCh)

		if err := c.handleWorkStreamOpen(conn, state, frame); err != nil {
			if ctx.Err() == nil {
				c.noteWorkPoolFailure(health, err)
			}
			c.notifyTCPWorkPoolWake(ctx, state.removeTCPWorkConn(conn), wakeCh)
			return
		}
		if !state.markTCPWorkConnIdle(conn) {
			return
		}
	}
}

func (c *Client) noteWorkPoolFailure(health *workPoolHealth, err error) {
	failures, delay, stepped := health.recordFailure(err)
	if !stepped {
		return
	}
	c.logWorkPoolBackoff(failures, delay, err)
}

func (c *Client) notifyTCPWorkPoolWake(ctx context.Context, removed bool, wakeCh chan struct{}) {
	if !removed || ctx.Err() != nil {
		return
	}

	c.notifyWake(wakeCh)
}

func (c *Client) notifyWake(wakeCh chan struct{}) {
	select {
	case wakeCh <- struct{}{}:
	default:
	}
}

// drainWake 丢弃冷却期内累积的唤醒信号，保证退避结束后只补一轮。
func (c *Client) drainWake(wakeCh chan struct{}) {
	for {
		select {
		case <-wakeCh:
		default:
			return
		}
	}
}
