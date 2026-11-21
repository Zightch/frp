package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/testhooks"
	"github.com/zightch/frp/frps/pkg/protocol"
)

// ShouldRecoverScannedActiveSessionConfig determines whether the active session config should be recovered.
// Recovery is needed when the current snapshot has no tunnels but the next snapshot has tunnels,
// and the snapshots are different.
func ShouldRecoverScannedActiveSessionConfig(currentSnapshot, nextSnapshot ConfigSnapshot, sameRuntime bool) bool {
	if sameRuntime {
		return false
	}
	if len(currentSnapshot.Tunnels) != 0 {
		return false
	}
	return len(nextSnapshot.Tunnels) > 0
}

// CollectKnownTunnelIDs collects all tunnel IDs from the given group runtimes.
func CollectKnownTunnelIDs(groups []GroupRuntime) map[int64]struct{} {
	known := make(map[int64]struct{})
	for _, group := range groups {
		for _, tunnel := range group.Snapshot.Tunnels {
			known[int64(tunnel.TunnelID)] = struct{}{}
		}
	}
	return known
}

// GroupEffectiveIPStartErrorKind represents the kind of effective IP start error.
type GroupEffectiveIPStartErrorKind uint8

const (
	// GroupEffectiveIPStartErrorInvalid indicates the effective IP is invalid.
	GroupEffectiveIPStartErrorInvalid GroupEffectiveIPStartErrorKind = iota + 1
	// GroupEffectiveIPStartErrorNotLocal indicates the effective IP is not a local IP.
	GroupEffectiveIPStartErrorNotLocal
)

// GroupEffectiveIPStartError represents an error when starting a group with an effective IP.
type GroupEffectiveIPStartError struct {
	EffectiveIP string
	Kind        GroupEffectiveIPStartErrorKind
	Cause       error
}

// Error implements the error interface.
func (e *GroupEffectiveIPStartError) Error() string {
	if e == nil {
		return ""
	}
	switch e.Kind {
	case GroupEffectiveIPStartErrorInvalid:
		return fmt.Sprintf("group effective_ip %q is invalid: %v", e.EffectiveIP, e.Cause)
	case GroupEffectiveIPStartErrorNotLocal:
		return fmt.Sprintf("group effective_ip %q is not a current local IP", e.EffectiveIP)
	default:
		if e.Cause == nil {
			return fmt.Sprintf("group effective_ip %q failed", e.EffectiveIP)
		}
		return fmt.Sprintf("group effective_ip %q failed: %v", e.EffectiveIP, e.Cause)
	}
}

// Unwrap implements the errors.Unwrap interface.
func (e *GroupEffectiveIPStartError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// BuildGroupEffectiveIPRuntimeReason builds a runtime reason string from a group effective IP error.
func BuildGroupEffectiveIPRuntimeReason(group GroupRuntime, err error) string {
	var effectiveIPErr *GroupEffectiveIPStartError
	if errors.As(err, &effectiveIPErr) {
		switch effectiveIPErr.Kind {
		case GroupEffectiveIPStartErrorNotLocal:
			return fmt.Sprintf("生效 IP %q 当前不存在于本机，无法启动监听", group.EffectiveIP)
		case GroupEffectiveIPStartErrorInvalid:
			return fmt.Sprintf("生效 IP %q 无效，无法启动监听", group.EffectiveIP)
		}
	}

	message := strings.ToLower(strings.TrimSpace(err.Error()))
	switch {
	case strings.Contains(message, "not a current local ip"):
		return fmt.Sprintf("生效 IP %q 当前不存在于本机，无法启动监听", group.EffectiveIP)
	case strings.Contains(message, "is invalid"):
		return fmt.Sprintf("生效 IP %q 无效，无法启动监听", group.EffectiveIP)
	default:
		return fmt.Sprintf("生效 IP %q 无法启动监听: %v", group.EffectiveIP, err)
	}
}

// BuildInitialStartupRejectedReason builds a rejected reason string for initial startup failure.
// Returns the reason string and a boolean indicating if the error should be treated as a rejected reason.
func BuildInitialStartupRejectedReason(group GroupRuntime, err error) (string, bool) {
	var effectiveIPErr *GroupEffectiveIPStartError
	if !errors.As(err, &effectiveIPErr) {
		return "", false
	}

	switch effectiveIPErr.Kind {
	case GroupEffectiveIPStartErrorNotLocal:
		return fmt.Sprintf("生效 IP %q 当前不存在于本机，请联系管理员解决", group.EffectiveIP), true
	case GroupEffectiveIPStartErrorInvalid:
		return fmt.Sprintf("生效 IP %q 无效，请联系管理员解决", group.EffectiveIP), true
	default:
		return "", false
	}
}

// StartRuntimeIssuePolling starts the runtime issue polling loop.
func StartRuntimeIssuePolling(op RuntimeScannerDeps, parent context.Context) {
	if op == nil || op.IsShuttingDown() {
		return
	}

	pollCtx, cancel := context.WithCancel(parent)
	op.SetRuntimeScanCancel(cancel)

	task := op.Scheduler().EveryDynamic(pollCtx, "control.runtime_scan_poll", op.RuntimeScanPoll, func(ctx context.Context, _ time.Time) {
		if err := ScanNonListeningTunnelRuntimeIssues(op, ctx); err != nil && !errors.Is(err, context.Canceled) {
			op.Logger().Warn("scan non-listening tunnel runtime issues failed", "error", err)
		}
	})
	op.ScanWG().Add(1)
	go func() {
		defer op.ScanWG().Done()
		<-task.Done()
	}()
}

// ScanNonListeningTunnelRuntimeIssues retries listener recovery for enabled
// tunnels that are not listening. Successful starts clear the tunnel issue;
// failed starts record the bind error reported by the operating system.
func ScanNonListeningTunnelRuntimeIssues(op RuntimeScannerDeps, ctx context.Context) error {
	if op == nil {
		return nil
	}
	if !op.BeginRuntimeScanRound() {
		testhooks.Point("runtime.scan.skip_overlap")
		return nil
	}
	defer op.FinishRuntimeScanRound()

	if op.Repo() == nil {
		return errors.New("repository not configured")
	}

	testhooks.Point("runtime.scan.before_round")
	groups, err := op.Repo().ListGroupRuntimes(ctx)
	if err != nil {
		return err
	}

	op.ClearUnknownTunnelRuntimeIssues(CollectKnownTunnelIDs(groups))

	viewIndex := op.RuntimeSnapshotIndex()
	retryCandidates := make([]protocol.TunnelEntry, 0)
	now := time.Now()

	for _, group := range groups {
		targetTunnels := viewIndex.SelectNonListeningEnabledTunnels(group)
		if len(targetTunnels) == 0 {
			continue
		}
		retryCandidates = append(retryCandidates, targetTunnels...)

		testhooks.Point("runtime.scan.before_group_recover",
			testhooks.F("group_id", group.ID),
			testhooks.F("target_tunnel_count", len(targetTunnels)),
		)

		if _, err := op.ResolveGroupEffectiveIP(group); err != nil {
			reason := BuildGroupEffectiveIPRuntimeReason(group, err)
			kind := IssueKindForError(err)
			for _, tunnel := range targetTunnels {
				op.RecordTunnelRuntimeIssueForConfig(tunnel.TunnelID, group.Snapshot.Version, reason, kind)
			}
			op.RetryTracker().Forget(targetTunnels)
			continue
		}

		retryTunnels := targetTunnels
		active, hasSession := op.ActiveSession(group.ID)
		if !hasSession || active == nil || active.Session == nil {
			retryTunnels = nil
		} else if target, ok := viewIndex.Session(group.ID); ok && SameRuntimeSnapshot(target.Snapshot, group.Snapshot) {
			// Backoff only spaces repeated attempts on an unchanged config.
			// A config change must be applied without waiting.
			retryTunnels = op.RetryTracker().Select(targetTunnels, group.Snapshot.Version, now, op.RuntimeScanPoll())
		}

		if err := RecoverScannedActiveSessionTunnels(op, viewIndex, group, retryTunnels); err != nil {
			op.Logger().Warn("recover scanned non-listening tunnels failed", "group_id", group.ID, "error", err)
		}
	}

	op.RetryTracker().Retain(retryCandidates)

	testhooks.Point("runtime.scan.after_round", testhooks.F("group_count", len(groups)))
	return nil
}

// RecoverScannedActiveSessionTunnels asks the active session to rebind the
// given tunnels, or to adopt a config that the session has not applied yet.
func RecoverScannedActiveSessionTunnels(op RuntimeScannedSessionRecoveryDeps, viewIndex RuntimeSnapshotIndex, group GroupRuntime, retryTunnels []protocol.TunnelEntry) error {
	if op == nil || group.ID <= 0 || len(retryTunnels) == 0 {
		return nil
	}
	active, ok := op.ActiveSession(group.ID)
	if !ok || active == nil || active.Session == nil {
		return nil
	}

	target, ok := viewIndex.Session(group.ID)
	if !ok || target.HasPendingConfig() || op.IsShuttingDown() {
		return nil
	}

	if target.EffectiveIP != group.EffectiveIP {
		return nil
	}

	if SameRuntimeSnapshot(target.Snapshot, group.Snapshot) {
		op.Logger().Info(
			"requesting active session listener recovery",
			"config_version", group.Snapshot.Version,
			"tunnel_count", len(retryTunnels),
		)
		return op.RequestAuditedSessionRuntimeRecovery(target.ID.SessionID, retryTunnels)
	}

	if !ShouldRecoverScannedActiveSessionConfig(target.Snapshot, group.Snapshot, false) {
		return nil
	}

	op.Logger().Info(
		"recovering active session config after runtime prerequisites returned",
		"config_version", group.Snapshot.Version,
		"tunnel_count", len(group.Snapshot.Tunnels),
	)
	return op.ApplyActiveSessionConfigRecovery(group.ID, group)
}
