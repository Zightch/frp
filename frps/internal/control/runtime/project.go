package runtime

import (
	"log/slog"
)

// ScopedRuntimeLogger creates a scoped logger for the runtime session.
func ScopedRuntimeLogger(base Logger, session SessionStateProjectionTarget, group GroupRuntime) *slog.Logger {
	if base == nil || session == nil {
		return nil
	}
	if logger, ok := base.(*slog.Logger); ok {
		return logger.With("session_id", session.SessionID(), "group_id", group.ID, "group_name", group.Name)
	}
	return nil
}

// SessionStateProjectionTarget defines the interface for session state projection.
// This interface is implemented by the control package's sessionState.
type SessionStateProjectionTarget interface {
	SessionID() uint64
}
