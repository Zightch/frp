package wiring

import (
	"time"

	"github.com/zightch/frp/frps/internal/settings/timeouts"
)

const testUDPIdleTimeout = 30 * time.Second

func testTimeouts(apply func(*timeouts.Values)) *timeouts.Provider {
	values := timeouts.Defaults()
	if apply != nil {
		apply(&values)
	}
	return timeouts.NewProvider(values)
}

// shortTimeouts applies the short control-plane values used by scenario tests.
func shortTimeouts(interval time.Duration) func(*timeouts.Values) {
	return func(values *timeouts.Values) {
		values.ControlRead = interval
		values.ControlWrite = interval
		values.ControlChallengeTTL = interval
		values.HeartbeatInterval = interval
		values.AuthFailDelayMin = time.Millisecond
		values.AuthFailDelayMax = time.Millisecond
	}
}

// standardTimeouts applies the values used by most control scenario tests.
func standardTimeouts() func(*timeouts.Values) {
	return func(values *timeouts.Values) {
		values.ControlRead = time.Second
		values.ControlWrite = time.Second
		values.ControlChallengeTTL = 5 * time.Second
		values.HeartbeatInterval = 2 * time.Second
		values.AuthFailDelayMin = time.Millisecond
		values.AuthFailDelayMax = time.Millisecond
	}
}

func withRuntimeScanPoll(interval time.Duration) func(*timeouts.Values) {
	return func(values *timeouts.Values) {
		values.RuntimeScanPoll = interval
	}
}

func withControlTimeouts(readTimeout, writeTimeout time.Duration) func(*timeouts.Values) {
	return func(values *timeouts.Values) {
		values.ControlRead = readTimeout
		values.ControlWrite = writeTimeout
		values.AuthFailDelayMin = time.Millisecond
		values.AuthFailDelayMax = time.Millisecond
	}
}
