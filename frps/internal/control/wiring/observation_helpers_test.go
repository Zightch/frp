//go:build testhooks

package wiring

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/testhooks"
	sharedtestsupport "github.com/zightch/frp/frps/pkg/testsupport"
)

func waitForTestHook(t *testing.T, controller *testhooks.Controller, point string, hitIndex int) {
	t.Helper()

	_ = waitForTestHookHit(t, controller, point, hitIndex)
}

func waitForTestHookHit(t *testing.T, controller *testhooks.Controller, point string, hitIndex int) testhooks.Hit {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hit, err := controller.WaitUntilHit(ctx, point, hitIndex)
	if err != nil {
		t.Fatalf("wait for hook %s[%d]: %v", point, hitIndex, err)
	}
	return hit
}

func requireObservedSession(t *testing.T, state sharedtestsupport.ServerObservedState, groupID int64) sharedtestsupport.SessionObservedState {
	t.Helper()

	for _, session := range state.Sessions {
		if session.GroupID == groupID {
			return session
		}
	}
	t.Fatalf("observed session for group %d not found: %#v", groupID, state.Sessions)
	return sharedtestsupport.SessionObservedState{}
}

func countObservedListeners(state sharedtestsupport.ServerObservedState, groupID int64, tunnelID uint32) int {
	count := 0
	for _, listener := range state.Listeners {
		if listener.GroupID == groupID && listener.TunnelID == tunnelID {
			count++
		}
	}
	return count
}

func observedListenerBindIP(state sharedtestsupport.ServerObservedState, groupID int64, tunnelID uint32) string {
	for _, listener := range state.Listeners {
		if listener.GroupID == groupID && listener.TunnelID == tunnelID {
			return listener.BindIP
		}
	}
	return ""
}

func waitForTCPDialAddress(t *testing.T, address string) net.Conn {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			return conn
		}
		if time.Now().After(deadline) {
			t.Fatalf("dial %s: %v", address, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
