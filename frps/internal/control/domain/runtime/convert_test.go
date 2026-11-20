package runtime

import (
	"testing"

	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestConfigTunnelsFromDesiredRoundTripsTunnelFields(t *testing.T) {
	host, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}

	input := []protocol.TunnelEntry{{
		TunnelName:  "api",
		TunnelID:    3,
		Protocol:    protocol.ProtocolTCP,
		TunnelFlags: protocol.TunnelFlagEnabled,
		RemoteStart: 17443,
		RemoteEnd:   17443,
		LocalHost:   host,
		LocalStart:  18443,
		LocalEnd:    18443,
		RatePolicy: protocol.TunnelRatePolicy{
			PolicyID:    7,
			Mode:        protocol.RatePolicyModeShared,
			DownlinkBPS: 1_000_000,
			UplinkBPS:   2_000_000,
		},
	}}

	desired := DesiredTunnelsFromConfig(input)
	if len(desired) != 1 {
		t.Fatalf("unexpected desired tunnel count: %d", len(desired))
	}
	roundtrip := ConfigTunnelsFromDesired(desired)
	if len(roundtrip) != 1 {
		t.Fatalf("unexpected roundtrip tunnel count: %d", len(roundtrip))
	}
	if !SameTunnelEntry(input[0], roundtrip[0]) {
		t.Fatalf("expected tunnel roundtrip to match: want=%#v got=%#v", input[0], roundtrip[0])
	}
}

func TestConfigTunnelsFromDesiredMarksRangeTunnels(t *testing.T) {
	host, err := protocol.ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}
	input := ConfigTunnelsFromDesired([]controlsession.DesiredTunnelRuntime{{
		TunnelID:    9,
		TunnelName:  "range",
		Protocol:    "tcp",
		Enabled:     true,
		RemoteStart: 16000,
		RemoteEnd:   16010,
		LocalHost:   host,
		LocalStart:  8080,
		LocalEnd:    8090,
	}})

	if len(input) != 1 {
		t.Fatalf("unexpected tunnel count: %d", len(input))
	}
	if input[0].TunnelFlags&protocol.TunnelFlagRange == 0 {
		t.Fatalf("expected range flag to be set: %#v", input[0])
	}
}
