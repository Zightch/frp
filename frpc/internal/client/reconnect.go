package client

import (
	"errors"
	"math/rand"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

const (
	reconnectBaseDelay           = time.Second
	reconnectMaxDelay            = 60 * time.Second
	reconnectConflictDelay       = 30 * time.Second
	reconnectConflictJitter      = 30 * time.Second
	reconnectDeterministicDelay  = 5 * time.Minute
	reconnectDeterministicJitter = 30 * time.Second
)

type reconnectErrorClass string

const (
	reconnectClassTransient     reconnectErrorClass = "transient"
	reconnectClassConflict      reconnectErrorClass = "conflict"
	reconnectClassDeterministic reconnectErrorClass = "deterministic"
)

type reconnectBackoff struct {
	transientFailures int
}

func (b *reconnectBackoff) reset() {
	if b == nil {
		return
	}
	b.transientFailures = 0
}

func (b *reconnectBackoff) next(err error) (time.Duration, reconnectErrorClass) {
	class := classifyReconnectError(err)
	switch class {
	case reconnectClassConflict:
		return jitterDelay(reconnectConflictDelay, reconnectConflictJitter), class
	case reconnectClassDeterministic:
		return jitterDelay(reconnectDeterministicDelay, reconnectDeterministicJitter), class
	default:
		if b == nil {
			return equalJitter(reconnectBaseDelay), class
		}
		b.transientFailures++
		delay := reconnectBaseDelay
		for i := 1; i < b.transientFailures && delay < reconnectMaxDelay; i++ {
			delay *= 2
		}
		if delay > reconnectMaxDelay {
			delay = reconnectMaxDelay
		}
		return equalJitter(delay), class
	}
}

func classifyReconnectError(err error) reconnectErrorClass {
	switch {
	case isLoginConflictError(err):
		return reconnectClassConflict
	case isDeterministicLoginError(err):
		return reconnectClassDeterministic
	default:
		return reconnectClassTransient
	}
}

func isDeterministicLoginError(err error) bool {
	if err == nil {
		return false
	}
	if isTLSHandshakeError(err) {
		return true
	}

	var protocolErr *protocol.ProtocolError
	if errors.As(err, &protocolErr) && protocolErr.Code == protocol.ErrorCodeProtocolInvalidVersion {
		return true
	}

	var remote *remoteError
	if errors.As(err, &remote) && !remote.Retryable {
		return true
	}
	return false
}

// equalJitter returns a delay in [delay/2, delay].
func equalJitter(delay time.Duration) time.Duration {
	if delay <= 0 {
		return 0
	}
	half := delay / 2
	if half <= 0 {
		return delay
	}
	return half + time.Duration(rand.Int63n(int64(half)+1))
}

func jitterDelay(base, extra time.Duration) time.Duration {
	if extra <= 0 {
		return base
	}
	return base + time.Duration(rand.Int63n(int64(extra)+1))
}
