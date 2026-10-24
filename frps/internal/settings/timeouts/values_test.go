package timeouts

import (
	"testing"
	"time"
)

func TestDefaultValuesAreValid(t *testing.T) {
	if err := Defaults().Validate(); err != nil {
		t.Fatalf("default values should be valid: %v", err)
	}
}

func TestValidateRejectsOutOfRangeValues(t *testing.T) {
	tests := []struct {
		name  string
		build func(Values) Values
	}{
		{
			name: "control read below minimum",
			build: func(values Values) Values {
				values.ControlRead = 500 * time.Millisecond
				return values
			},
		},
		{
			name: "control write above maximum",
			build: func(values Values) Values {
				values.ControlWrite = 2 * time.Minute
				return values
			},
		},
		{
			name: "heartbeat below minimum",
			build: func(values Values) Values {
				values.HeartbeatInterval = time.Second
				return values
			},
		},
		{
			name: "udp idle sweep above maximum",
			build: func(values Values) Values {
				values.UDPIdleSweep = time.Minute
				return values
			},
		},
		{
			name: "auth fail delay max below minimum",
			build: func(values Values) Values {
				values.AuthFailDelayMax = time.Second
				return values
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.build(Defaults()).Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestValidateRejectsCrossFieldViolations(t *testing.T) {
	tests := []struct {
		name  string
		build func(Values) Values
	}{
		{
			name: "acquire wait exceeds control write",
			build: func(values Values) Values {
				values.ControlWrite = time.Second
				values.TCPWorkAcquireWait = 2 * time.Second
				return values
			},
		},
		{
			name: "udp sweep exceeds udp idle",
			build: func(values Values) Values {
				values.UDPIdle = 5 * time.Second
				values.UDPIdleSweep = 10 * time.Second
				return values
			},
		},
		{
			name: "auth fail delay max below min",
			build: func(values Values) Values {
				values.AuthFailDelayMin = 4 * time.Second
				values.AuthFailDelayMax = 3 * time.Second
				return values
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.build(Defaults()).Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	values := Defaults()
	values.ControlRead = 7 * time.Second
	values.TCPWorkAcquireWait = 350 * time.Millisecond
	values.AuthFailDelayMax = 6 * time.Second

	decoded := values.ToView().Values()
	if !decoded.Equal(values) {
		t.Fatalf("snapshot round trip mismatch: got %+v want %+v", decoded, values)
	}
}

func TestProviderFallsBackToDefaults(t *testing.T) {
	var provider *Provider
	if got := provider.Current(); !got.Equal(Defaults()) {
		t.Fatalf("nil provider should return defaults: got %+v", got)
	}
}
