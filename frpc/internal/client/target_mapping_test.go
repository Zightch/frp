package client

import (
	"testing"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestSessionStateLocalUDPTargetSupportsSingleAndRange(t *testing.T) {
	state := newSessionState(1000)
	state.setSnapshot(protocol.ConfigPush{
		ConfigVersion: 1,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    9,
				Protocol:    protocol.ProtocolUDP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: 21000,
				RemoteEnd:   21000,
				LocalHost:   mustHost(t, "127.0.0.1"),
				LocalStart:  5300,
				LocalEnd:    5300,
			},
			{
				TunnelID:    10,
				Protocol:    protocol.ProtocolUDP,
				TunnelFlags: protocol.TunnelFlagEnabled | protocol.TunnelFlagRange,
				RemoteStart: 22000,
				RemoteEnd:   22001,
				LocalHost:   mustHost(t, "127.0.0.1"),
				LocalStart:  5400,
				LocalEnd:    5401,
			},
		},
	})

	tests := []struct {
		name string
		open protocol.UDPOpen
		want string
	}{
		{
			name: "single",
			open: protocol.UDPOpen{
				TunnelID:   9,
				RemotePort: 21000,
			},
			want: "127.0.0.1:5300",
		},
		{
			name: "range",
			open: protocol.UDPOpen{
				TunnelID:   10,
				RemotePort: 22001,
			},
			want: "127.0.0.1:5401",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, got, err := state.localUDPTarget(tt.open)
			if err != nil {
				t.Fatalf("local udp target: %v", err)
			}
			if got != tt.want {
				t.Fatalf("unexpected local udp target: got %q want %q", got, tt.want)
			}
		})
	}
}

func TestSessionStateLocalTargetSupportsSingleAndRange(t *testing.T) {
	state := newSessionState(1000)
	state.setSnapshot(protocol.ConfigPush{
		ConfigVersion: 1,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    7,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: 20000,
				RemoteEnd:   20000,
				LocalHost:   mustHost(t, "127.0.0.1"),
				LocalStart:  5100,
				LocalEnd:    5100,
			},
			{
				TunnelID:    8,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled | protocol.TunnelFlagRange,
				RemoteStart: 20100,
				RemoteEnd:   20101,
				LocalHost:   mustHost(t, "127.0.0.1"),
				LocalStart:  5200,
				LocalEnd:    5201,
			},
		},
	})

	tests := []struct {
		name string
		open protocol.StreamOpen
		want string
	}{
		{
			name: "single",
			open: protocol.StreamOpen{
				TunnelID:   7,
				RemotePort: 20000,
			},
			want: "127.0.0.1:5100",
		},
		{
			name: "range",
			open: protocol.StreamOpen{
				TunnelID:   8,
				RemotePort: 20101,
			},
			want: "127.0.0.1:5201",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, got, err := state.localTarget(tt.open)
			if err != nil {
				t.Fatalf("local target: %v", err)
			}
			if got != tt.want {
				t.Fatalf("unexpected local target: got %q want %q", got, tt.want)
			}
		})
	}
}
