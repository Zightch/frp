package client

import (
	"testing"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestIsTerminalRemoteErrorFollowsRetryableFlag(t *testing.T) {
	if !isTerminalRemoteError(&remoteError{Code: protocol.ErrorCodeAuthClientLimitReached, Retryable: false}) {
		t.Fatal("expected non-retryable remote error to be terminal")
	}
	if isTerminalRemoteError(&remoteError{Code: protocol.ErrorCodeAuthClientLimitReached, Retryable: true}) {
		t.Fatal("did not expect retryable remote error to be terminal")
	}
}
