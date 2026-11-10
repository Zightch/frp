package client

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

type clientConnectionState uint8

const (
	connectionStateStartup clientConnectionState = iota
	connectionStateActive
	connectionStateReconnecting
)

func (c *Client) infof(source, format string, args ...any) {
	c.logf(slog.LevelInfo, source, format, args...)
}

func (c *Client) debugf(source, format string, args ...any) {
	c.logf(slog.LevelDebug, source, format, args...)
}

func (c *Client) logf(level slog.Level, source, format string, args ...any) {
	if c == nil || c.logger == nil {
		return
	}
	c.logger.Log(context.Background(), level, fmt.Sprintf(format, args...), slog.String("source", source))
}

func (c *Client) markSessionActive() {
	c.logMu.Lock()
	defer c.logMu.Unlock()
	c.connectState = connectionStateActive
}

func (c *Client) noteReconnect() {
	if c == nil {
		return
	}

	c.logMu.Lock()
	alreadyReconnecting := c.connectState == connectionStateReconnecting
	c.connectState = connectionStateReconnecting
	c.logMu.Unlock()

	if alreadyReconnecting {
		return
	}
	c.infof("client", "重连 frps 中...")
}

func (c *Client) errorf(source, format string, args ...any) {
	c.logf(slog.LevelError, source, format, args...)
}

func (c *Client) logReconnectAttempt(attempt uint64, class reconnectErrorClass, wait time.Duration, err error) {
	if c == nil {
		return
	}
	nextAt := time.Now().Add(wait).Format("15:04:05")
	if class == reconnectClassDeterministic {
		c.errorf("client", "重连 frps 第%d次 处置=需要人工处理 等待=%s 下次最早=%s error=%v",
			attempt,
			wait,
			nextAt,
			err,
		)
		return
	}
	c.infof("client", "重连 frps 第%d次 类别=%s 等待=%s 下次最早=%s error=%v",
		attempt,
		class,
		wait,
		nextAt,
		err,
	)
}

// logWorkPoolBackoff 在补池退避等级上升时打印一次，用于判断客户端到底多久敲一次门。
func (c *Client) logWorkPoolBackoff(failures int, delay time.Duration, err error) {
	if c == nil {
		return
	}
	c.infof("workpool", "工作连接补池失败 连续%d次 退避%s 下次最早=%s error=%v",
		failures,
		delay,
		time.Now().Add(delay).Format("15:04:05"),
		err,
	)
}

// logWorkPoolSessionRebuild 说明补池失败已经升级为会话级故障。
func (c *Client) logWorkPoolSessionRebuild(err error) {
	if c == nil {
		return
	}
	c.errorf("workpool", "工作连接无法建立 处置=重建控制连接 error=%v", err)
}

func (c *Client) resetBackendFailures() {
	if c == nil {
		return
	}
	c.logMu.Lock()
	defer c.logMu.Unlock()
	clear(c.backendFailures)
}

func (c *Client) logBackendDialFailure(tunnel protocol.TunnelEntry, target string, err error) {
	if c == nil {
		return
	}

	key := backendFailureKey(tunnel, target)
	c.logMu.Lock()
	_, repeated := c.backendFailures[key]
	c.backendFailures[key] = struct{}{}
	c.logMu.Unlock()

	if repeated {
		c.debugf("backend", "隧道[%s] 连接内网失败 %s error=%v", tunnelDisplayName(tunnel), target, err)
		return
	}
	c.infof("backend", "隧道[%s] 连接内网失败 %s error=%v", tunnelDisplayName(tunnel), target, err)
}

func (c *Client) clearBackendDialFailure(tunnel protocol.TunnelEntry, target string) {
	if c == nil {
		return
	}
	c.logMu.Lock()
	defer c.logMu.Unlock()
	delete(c.backendFailures, backendFailureKey(tunnel, target))
}

func (c *Client) logConfigApplied(push protocol.ConfigPush, summary configReloadSummary) {
	enabled := 0
	for _, tunnel := range push.Tunnels {
		if tunnel.TunnelFlags&protocol.TunnelFlagEnabled != 0 {
			enabled++
		}
	}

	c.infof(
		"config",
		"领取配置 隧道数量%d 启用%d +%d ~%d -%d",
		len(push.Tunnels),
		enabled,
		summary.addedTunnels,
		summary.replacedTunnels,
		summary.removedTunnels,
	)

	for _, tunnel := range push.Tunnels {
		if tunnel.TunnelFlags&protocol.TunnelFlagEnabled == 0 {
			continue
		}
		c.infof("proxy", "%s", tunnelReadySummary(tunnel))
	}
}

func tunnelReadySummary(tunnel protocol.TunnelEntry) string {
	return fmt.Sprintf(
		"隧道[%s] 已启动 %s %s -> %s",
		tunnelDisplayName(tunnel),
		protocolName(tunnel.Protocol),
		portSpan(tunnel.RemoteStart, tunnel.RemoteEnd),
		localTargetSummary(tunnel),
	)
}

func backendFailureKey(tunnel protocol.TunnelEntry, target string) string {
	return strconv.FormatUint(uint64(tunnel.TunnelID), 10) + "|" + target
}

func tunnelDisplayName(tunnel protocol.TunnelEntry) string {
	name := strings.TrimSpace(tunnel.TunnelName)
	if name != "" {
		return name
	}
	return strconv.FormatUint(uint64(tunnel.TunnelID), 10)
}

func localTargetSummary(tunnel protocol.TunnelEntry) string {
	return tunnel.LocalHost.String() + ":" + portSpan(tunnel.LocalStart, tunnel.LocalEnd)
}

func portSpan(start, end uint16) string {
	if start == end {
		return strconv.Itoa(int(start))
	}
	return strconv.Itoa(int(start)) + "-" + strconv.Itoa(int(end))
}
