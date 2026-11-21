package runtime

import (
	"errors"
	"strings"

	controllistener "github.com/zightch/frp/frps/internal/control/runtime/listener"
)

// RuntimeIssueKind 是运行时问题的结构化分类，字符串取值与对外观测的 runtime_kind 对齐。
type RuntimeIssueKind string

const (
	// RuntimeIssueKindNone 表示没有运行时问题。
	RuntimeIssueKindNone RuntimeIssueKind = ""
	// RuntimeIssueKindEffectiveIPInvalid 表示生效 IP 无效。
	RuntimeIssueKindEffectiveIPInvalid RuntimeIssueKind = "effective_ip_invalid"
	// RuntimeIssueKindEffectiveIPNotLocal 表示生效 IP 不是本机地址。
	RuntimeIssueKindEffectiveIPNotLocal RuntimeIssueKind = "effective_ip_not_local"
	// RuntimeIssueKindBindConflict 表示监听端口冲突。
	RuntimeIssueKindBindConflict RuntimeIssueKind = "runtime_bind_conflict"
	// RuntimeIssueKindBindError 表示其它监听启动失败。
	RuntimeIssueKindBindError RuntimeIssueKind = "runtime_bind_error"
)

// RuntimeIssue 是运行时问题的展示文案与结构化分类。
// Reason 只用于对外展示，Kind 用于稳定分类判定。
type RuntimeIssue struct {
	Reason string
	Kind   RuntimeIssueKind
}

// IssueKindForError 根据错误本身判定运行时问题分类。
// 仅在记录问题时调用一次，后续展示与观测都直接使用记录下来的 Kind。
func IssueKindForError(err error) RuntimeIssueKind {
	if err == nil {
		return RuntimeIssueKindNone
	}

	var effectiveIPErr *GroupEffectiveIPStartError
	if errors.As(err, &effectiveIPErr) {
		switch effectiveIPErr.Kind {
		case GroupEffectiveIPStartErrorInvalid:
			return RuntimeIssueKindEffectiveIPInvalid
		case GroupEffectiveIPStartErrorNotLocal:
			return RuntimeIssueKindEffectiveIPNotLocal
		}
	}

	// 兼容未包装为 GroupEffectiveIPStartError 的上游错误；这里依据错误自身文本，
	// 与 BuildGroupEffectiveIPRuntimeReason 的兜底保持一致，不读取展示文案。
	message := strings.ToLower(strings.TrimSpace(err.Error()))
	switch {
	case strings.Contains(message, "not a current local ip"):
		return RuntimeIssueKindEffectiveIPNotLocal
	case strings.Contains(message, "is invalid"):
		return RuntimeIssueKindEffectiveIPInvalid
	}

	if controllistener.IsListenPortConflictError(err) {
		return RuntimeIssueKindBindConflict
	}
	return RuntimeIssueKindBindError
}
