package runtime

import (
	"time"
)

type activeRuntimeTunnelIDProvider interface {
	ActiveRuntimeTunnelIDs() map[uint32]struct{}
}

// ActiveRuntimeTunnelIDsFromSession extracts active runtime tunnel IDs from a session.
func ActiveRuntimeTunnelIDsFromSession(session SessionStateProjectionTarget) map[uint32]struct{} {
	if session == nil {
		return nil
	}
	if ace, ok := session.(activeRuntimeTunnelIDProvider); ok {
		return ace.ActiveRuntimeTunnelIDs()
	}
	return nil
}

// AwaitAuditedSessionRecovery waits for the session to recover the specified tunnels.
// It polls the session's active tunnel IDs until the deadline is reached.
func AwaitAuditedSessionRecovery(op RuntimeExecutorProvider, sessionID uint64, targetTunnelIDs map[uint32]struct{}) {
	if op == nil || len(targetTunnelIDs) == 0 {
		return
	}

	runtime := op.RuntimeExecutor(sessionID)
	if runtime == nil || runtime.Session == nil {
		return
	}

	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		active := ActiveRuntimeTunnelIDsFromSession(runtime.Session)
		recovered := true
		for tunnelID := range targetTunnelIDs {
			if _, ok := active[tunnelID]; !ok {
				recovered = false
				break
			}
		}
		if recovered {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}
