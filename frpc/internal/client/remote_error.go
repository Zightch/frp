package client

import (
	"errors"
	"fmt"
)

type remoteError struct {
	Code      uint16
	Retryable bool
	Message   string
}

func (e *remoteError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("frps error %d: %s", e.Code, e.Message)
}

func isTerminalRemoteError(err error) bool {
	var remote *remoteError
	if !errors.As(err, &remote) {
		return false
	}
	return !remote.Retryable
}
