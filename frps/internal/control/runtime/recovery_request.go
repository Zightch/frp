package runtime

import (
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/protocol"
)

// RequestAuditedSessionRuntimeRecovery requests recovery for a session's tunnels.
// It dispatches events to close bindings that are missing listeners, or requests a reconcile event.
func RequestAuditedSessionRuntimeRecovery(op RuntimeAuditedSessionRecoveryDeps, sessionID uint64, targetTunnels []protocol.TunnelEntry) error {
	if op == nil || sessionID == 0 || len(targetTunnels) == 0 {
		return nil
	}

	state, ok := op.SessionState(sessionID)
	if !ok {
		return nil
	}

	targetTunnelIDs := make(map[uint32]struct{}, len(targetTunnels))
	for _, tunnel := range targetTunnels {
		targetTunnelIDs[tunnel.TunnelID] = struct{}{}
	}

	dispatched := false
	if state.RuntimePhase == controlsession.RuntimePhaseActive {
		closedTunnelIDs := make(map[uint32]struct{})
		for key := range state.Bindings {
			tunnelID := controlsession.TunnelIDForBinding(state, key)
			if _, ok := targetTunnelIDs[tunnelID]; !ok {
				continue
			}
			if _, seen := closedTunnelIDs[tunnelID]; seen {
				continue
			}
			closedTunnelIDs[tunnelID] = struct{}{}
			event := controlsession.BindingClosed{
				Key:    key,
				Reason: "runtime audit detected missing listener",
			}
			dispatched = op.DispatchBySessionID(sessionID, event) || dispatched
		}
	}
	if dispatched {
		AwaitAuditedSessionRecovery(op, sessionID, targetTunnelIDs)
		return nil
	}
	reconcileEvent := controlsession.ReconcileRequested{
		Reason: "runtime_audit_recover",
	}
	if op.DispatchBySessionID(sessionID, reconcileEvent) {
		AwaitAuditedSessionRecovery(op, sessionID, targetTunnelIDs)
	}
	return nil
}
