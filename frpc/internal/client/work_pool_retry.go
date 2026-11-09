package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"strings"
	"sync"
	"time"
)

const (
	workPoolRetryBase = 250 * time.Millisecond
	workPoolRetryMax  = 30 * time.Second
)

// workPoolHealth 记录 work 连接补池的连续失败情况，并为补池提供统一的退避闸门。
//
// 关键不变量：同一轮冷却期（allowAt 之前）内失败计数最多增长一次。
// 一次补池会并发拨出多条连接，它们的失败几乎同时返回；如果不做这个约束，
// 32 条并发失败会把退避直接推到上限，正常抖动也会被当成持续故障。
type workPoolHealth struct {
	mu sync.Mutex

	failures int
	fatal    error
	allowAt  time.Time

	now func() time.Time
}

func newWorkPoolHealth() *workPoolHealth {
	return &workPoolHealth{now: time.Now}
}

// cooldown 返回还需要等待的退避时间；0 表示当前允许补池。
func (h *workPoolHealth) cooldown() time.Duration {
	if h == nil {
		return 0
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.allowAt.IsZero() {
		return 0
	}

	remaining := h.allowAt.Sub(h.now())
	if remaining <= 0 {
		return 0
	}
	return remaining
}

// fatalError 返回本会话内不可自愈的补池错误；非 nil 时调用方应结束会话。
func (h *workPoolHealth) fatalError() error {
	if h == nil {
		return nil
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	return h.fatal
}

// recordFailure 记录一次补池失败，返回当前连续失败次数与本次退避时长。
// stepped 为 false 表示这次失败落在上一轮冷却期内，没有推进退避。
func (h *workPoolHealth) recordFailure(err error) (failures int, delay time.Duration, stepped bool) {
	if h == nil || err == nil {
		return 0, 0, false
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.fatal == nil && isSessionFatalWorkPoolError(err) {
		h.fatal = err
	}

	now := h.now()
	if !h.allowAt.IsZero() && now.Before(h.allowAt) {
		return h.failures, workPoolRetryDelay(h.failures), false
	}

	h.failures++
	h.allowAt = now.Add(workPoolRetryDelay(h.failures))
	return h.failures, workPoolRetryDelay(h.failures), true
}

// recordSuccess 在一条工作连接真正承载了隧道流量后清零退避。
// 只握手成功不算：握手成功但立刻被对端关闭同样属于补池故障。
func (h *workPoolHealth) recordSuccess() {
	if h == nil {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.fatal != nil {
		return
	}
	h.failures = 0
	h.allowAt = time.Time{}
}

// workPoolRetryDelay 给出第 failures 次连续失败后的退避时长：250ms 起翻倍，上限 30s。
func workPoolRetryDelay(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}

	delay := workPoolRetryBase
	for step := 1; step < failures; step++ {
		if delay >= workPoolRetryMax {
			return workPoolRetryMax
		}
		delay *= 2
	}
	if delay > workPoolRetryMax {
		return workPoolRetryMax
	}
	return delay
}

// isSessionFatalWorkPoolError 判断补池失败是否属于“本会话内重试也不会成功”的类型。
// 这类错误必须升级到会话层，让控制连接重建并重新握手，否则池子会在
// “会话健康 + 全部补池失败”的状态里无限空转。
func isSessionFatalWorkPoolError(err error) bool {
	if err == nil {
		return false
	}
	if isTerminalRemoteError(err) {
		return true
	}
	return isTLSHandshakeError(err)
}

// isTLSHandshakeError 判断错误是否来自 TLS 握手阶段的确定性失败：
// 证书校验、SNI 不匹配、对端告警、以及“对端根本不讲 TLS”。
// 这类错误在配置不变的前提下重试多少次都不会成功，属于会话级故障。
func isTLSHandshakeError(err error) bool {
	if err == nil {
		return false
	}

	var (
		verifyErr        *tls.CertificateVerificationError
		unknownAuthority x509.UnknownAuthorityError
		hostnameErr      x509.HostnameError
		invalidCert      x509.CertificateInvalidError
		recordHeaderErr  tls.RecordHeaderError
		alertErr         tls.AlertError
	)
	if errors.As(err, &verifyErr) ||
		errors.As(err, &unknownAuthority) ||
		errors.As(err, &hostnameErr) ||
		errors.As(err, &invalidCert) ||
		errors.As(err, &recordHeaderErr) {
		return true
	}
	if errors.As(err, &alertErr) {
		return true
	}

	message := strings.ToLower(err.Error())
	for _, marker := range []string{
		"tls:",
		"x509:",
		"bad certificate",
		"failed to verify certificate",
		"certificate signed by unknown authority",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func sleepContext(ctx context.Context, wait time.Duration) bool {
	if wait <= 0 {
		return true
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
