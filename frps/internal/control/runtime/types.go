package runtime

import (
	"time"

	controlruntimestate "github.com/zightch/frp/frps/internal/control/runtime/state"
)

type (
	ConcreteSessionState = controlruntimestate.ConcreteSessionState
	ObservedConfigState  = controlruntimestate.ObservedConfigState
	Stream               = controlruntimestate.Stream
	UDPSession           = controlruntimestate.UDPSession
)

// NewConcreteSessionState creates a new concrete session state.
func NewConcreteSessionState(id uint64, group GroupRuntime, snapshot ConfigSnapshot, readTimeout time.Duration) *ConcreteSessionState {
	return controlruntimestate.NewConcreteSessionState(id, group, snapshot, readTimeout)
}
