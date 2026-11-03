package runtime

import (
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestTunnelRetryTrackerBacksOffAndResetsOnVersionChange(t *testing.T) {
	tracker := NewTunnelRetryTracker()
	tunnels := []protocol.TunnelEntry{{TunnelID: 7}}
	start := time.Unix(100, 0)
	base := time.Second

	if selected := tracker.Select(tunnels, 1, start, base); len(selected) != 1 {
		t.Fatalf("expected the first attempt to be due, got %#v", selected)
	}
	if selected := tracker.Select(tunnels, 1, start.Add(500*time.Millisecond), base); len(selected) != 0 {
		t.Fatalf("expected the second attempt to wait for backoff, got %#v", selected)
	}
	if selected := tracker.Select(tunnels, 1, start.Add(time.Second), base); len(selected) != 1 {
		t.Fatalf("expected the second attempt after one base interval, got %#v", selected)
	}
	if selected := tracker.Select(tunnels, 1, start.Add(2500*time.Millisecond), base); len(selected) != 0 {
		t.Fatalf("expected the third attempt to wait two base intervals, got %#v", selected)
	}
	if selected := tracker.Select(tunnels, 1, start.Add(3*time.Second), base); len(selected) != 1 {
		t.Fatalf("expected the third attempt after two base intervals, got %#v", selected)
	}

	if selected := tracker.Select(tunnels, 2, start.Add(3*time.Second), base); len(selected) != 1 {
		t.Fatalf("expected a config version change to reset backoff, got %#v", selected)
	}
}

func TestTunnelRetryTrackerCapsDelay(t *testing.T) {
	tracker := NewTunnelRetryTracker()
	tunnels := []protocol.TunnelEntry{{TunnelID: 7}}
	now := time.Unix(100, 0)

	for attempt := 0; attempt < 10; attempt++ {
		if selected := tracker.Select(tunnels, 1, now, time.Minute); len(selected) != 1 {
			t.Fatalf("attempt %d was unexpectedly delayed", attempt)
		}
		now = now.Add(maxTunnelRetryDelay)
	}
}

func TestTunnelRetryTrackerForgetsRetainedTunnels(t *testing.T) {
	tracker := NewTunnelRetryTracker()
	tunnels := []protocol.TunnelEntry{{TunnelID: 7}, {TunnelID: 8}}
	now := time.Unix(100, 0)

	tracker.Select(tunnels, 1, now, time.Hour)
	tracker.Retain([]protocol.TunnelEntry{{TunnelID: 8}})

	if selected := tracker.Select([]protocol.TunnelEntry{{TunnelID: 7}}, 1, now, time.Hour); len(selected) != 1 {
		t.Fatalf("expected a retained-out tunnel to be due immediately, got %#v", selected)
	}
	if selected := tracker.Select([]protocol.TunnelEntry{{TunnelID: 8}}, 1, now, time.Hour); len(selected) != 0 {
		t.Fatalf("expected a retained tunnel to stay delayed, got %#v", selected)
	}

	tracker.Forget([]protocol.TunnelEntry{{TunnelID: 8}})
	if selected := tracker.Select([]protocol.TunnelEntry{{TunnelID: 8}}, 1, now, time.Hour); len(selected) != 1 {
		t.Fatalf("expected Forget to make the tunnel due immediately, got %#v", selected)
	}
}
