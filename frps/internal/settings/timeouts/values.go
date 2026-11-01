package timeouts

import (
	"fmt"
	"time"
)

const (
	KeyControlRead         = "control_read_ms"
	KeyControlWrite        = "control_write_ms"
	KeyControlChallengeTTL = "control_challenge_ttl_ms"
	KeyHeartbeatInterval   = "heartbeat_interval_ms"
	KeyTCPWorkAcquireWait  = "tcp_work_acquire_wait_ms"
	KeyUDPIdle             = "udp_idle_ms"
	KeyUDPIdleSweep        = "udp_idle_sweep_ms"
	KeyRuntimeScanPoll     = "runtime_scan_poll_ms"
	KeyNetworkSnapshotPoll = "network_snapshot_poll_ms"
	KeyCertValidatePoll    = "cert_validate_interval_ms"
	KeyManagementReload    = "management_reload_ms"
	KeyShutdown            = "shutdown_ms"
	KeyHTTPReadHeader      = "http_read_header_ms"
	KeyAuthFailDelayMin    = "auth_fail_delay_min_ms"
	KeyAuthFailDelayMax    = "auth_fail_delay_max_ms"
)

var orderedKeys = []string{
	KeyControlRead,
	KeyControlWrite,
	KeyControlChallengeTTL,
	KeyHeartbeatInterval,
	KeyTCPWorkAcquireWait,
	KeyUDPIdle,
	KeyUDPIdleSweep,
	KeyRuntimeScanPoll,
	KeyNetworkSnapshotPoll,
	KeyCertValidatePoll,
	KeyManagementReload,
	KeyShutdown,
	KeyHTTPReadHeader,
	KeyAuthFailDelayMin,
	KeyAuthFailDelayMax,
}

// Values is the runtime view of the tunable timeouts.
type Values struct {
	ControlRead         time.Duration
	ControlWrite        time.Duration
	ControlChallengeTTL time.Duration
	HeartbeatInterval   time.Duration
	TCPWorkAcquireWait  time.Duration
	UDPIdle             time.Duration
	UDPIdleSweep        time.Duration
	RuntimeScanPoll     time.Duration
	NetworkSnapshotPoll time.Duration
	CertValidatePoll    time.Duration
	ManagementReload    time.Duration
	Shutdown            time.Duration
	HTTPReadHeader      time.Duration
	AuthFailDelayMin    time.Duration
	AuthFailDelayMax    time.Duration
}

type Bound struct {
	Min time.Duration
	Max time.Duration
}

func Defaults() Values {
	return Values{
		ControlRead:         5 * time.Second,
		ControlWrite:        5 * time.Second,
		ControlChallengeTTL: 30 * time.Second,
		HeartbeatInterval:   15 * time.Second,
		TCPWorkAcquireWait:  200 * time.Millisecond,
		UDPIdle:             30 * time.Second,
		UDPIdleSweep:        time.Second,
		RuntimeScanPoll:     5 * time.Second,
		NetworkSnapshotPoll: 5 * time.Second,
		CertValidatePoll:    10 * time.Minute,
		ManagementReload:    5 * time.Second,
		Shutdown:            10 * time.Second,
		HTTPReadHeader:      5 * time.Second,
		AuthFailDelayMin:    2 * time.Second,
		AuthFailDelayMax:    5 * time.Second,
	}
}

func Keys() []string {
	return append([]string(nil), orderedKeys...)
}

func Bounds() map[string]Bound {
	return map[string]Bound{
		KeyControlRead:         {Min: time.Second, Max: time.Minute},
		KeyControlWrite:        {Min: time.Second, Max: time.Minute},
		KeyControlChallengeTTL: {Min: 5 * time.Second, Max: 5 * time.Minute},
		KeyHeartbeatInterval:   {Min: 5 * time.Second, Max: 5 * time.Minute},
		KeyTCPWorkAcquireWait:  {Min: 50 * time.Millisecond, Max: 10 * time.Second},
		KeyUDPIdle:             {Min: 5 * time.Second, Max: time.Hour},
		KeyUDPIdleSweep:        {Min: 100 * time.Millisecond, Max: 30 * time.Second},
		KeyRuntimeScanPoll:     {Min: time.Second, Max: 5 * time.Minute},
		KeyNetworkSnapshotPoll: {Min: time.Second, Max: 5 * time.Minute},
		KeyCertValidatePoll:    {Min: 30 * time.Second, Max: 24 * time.Hour},
		KeyManagementReload:    {Min: time.Second, Max: time.Minute},
		KeyShutdown:            {Min: time.Second, Max: 5 * time.Minute},
		KeyHTTPReadHeader:      {Min: time.Second, Max: time.Minute},
		KeyAuthFailDelayMin:    {Min: time.Second, Max: 5 * time.Second},
		KeyAuthFailDelayMax:    {Min: 2 * time.Second, Max: 10 * time.Second},
	}
}

func (v Values) Validate() error {
	bounds := Bounds()
	for _, item := range v.boundValues() {
		bound, ok := bounds[item.key]
		if !ok {
			return fmt.Errorf("unknown timeout key %s", item.key)
		}
		if item.value < bound.Min || item.value > bound.Max {
			return fmt.Errorf(
				"%s out of range: got %s want [%s, %s]",
				item.key,
				item.value,
				bound.Min,
				bound.Max,
			)
		}
	}

	if v.TCPWorkAcquireWait > v.ControlWrite {
		return fmt.Errorf(
			"%s must not exceed %s: got %s > %s",
			KeyTCPWorkAcquireWait,
			KeyControlWrite,
			v.TCPWorkAcquireWait,
			v.ControlWrite,
		)
	}
	if v.UDPIdleSweep > v.UDPIdle {
		return fmt.Errorf(
			"%s must not exceed %s: got %s > %s",
			KeyUDPIdleSweep,
			KeyUDPIdle,
			v.UDPIdleSweep,
			v.UDPIdle,
		)
	}
	if v.AuthFailDelayMax < v.AuthFailDelayMin {
		return fmt.Errorf(
			"%s must be greater than or equal to %s: got %s < %s",
			KeyAuthFailDelayMax,
			KeyAuthFailDelayMin,
			v.AuthFailDelayMax,
			v.AuthFailDelayMin,
		)
	}
	return nil
}

func (v Values) Equal(other Values) bool {
	return v == other
}

type boundValue struct {
	key   string
	value time.Duration
}

func (v Values) boundValues() []boundValue {
	return []boundValue{
		{key: KeyControlRead, value: v.ControlRead},
		{key: KeyControlWrite, value: v.ControlWrite},
		{key: KeyControlChallengeTTL, value: v.ControlChallengeTTL},
		{key: KeyHeartbeatInterval, value: v.HeartbeatInterval},
		{key: KeyTCPWorkAcquireWait, value: v.TCPWorkAcquireWait},
		{key: KeyUDPIdle, value: v.UDPIdle},
		{key: KeyUDPIdleSweep, value: v.UDPIdleSweep},
		{key: KeyRuntimeScanPoll, value: v.RuntimeScanPoll},
		{key: KeyNetworkSnapshotPoll, value: v.NetworkSnapshotPoll},
		{key: KeyCertValidatePoll, value: v.CertValidatePoll},
		{key: KeyManagementReload, value: v.ManagementReload},
		{key: KeyShutdown, value: v.Shutdown},
		{key: KeyHTTPReadHeader, value: v.HTTPReadHeader},
		{key: KeyAuthFailDelayMin, value: v.AuthFailDelayMin},
		{key: KeyAuthFailDelayMax, value: v.AuthFailDelayMax},
	}
}

// View is the JSON and API representation of Values in integer milliseconds.
type View struct {
	ControlReadMS         int64 `json:"control_read_ms"`
	ControlWriteMS        int64 `json:"control_write_ms"`
	ControlChallengeTTLMS int64 `json:"control_challenge_ttl_ms"`
	HeartbeatIntervalMS   int64 `json:"heartbeat_interval_ms"`
	TCPWorkAcquireWaitMS  int64 `json:"tcp_work_acquire_wait_ms"`
	UDPIdleMS             int64 `json:"udp_idle_ms"`
	UDPIdleSweepMS        int64 `json:"udp_idle_sweep_ms"`
	RuntimeScanPollMS     int64 `json:"runtime_scan_poll_ms"`
	NetworkSnapshotPollMS int64 `json:"network_snapshot_poll_ms"`
	CertValidatePollMS    int64 `json:"cert_validate_interval_ms"`
	ManagementReloadMS    int64 `json:"management_reload_ms"`
	ShutdownMS            int64 `json:"shutdown_ms"`
	HTTPReadHeaderMS      int64 `json:"http_read_header_ms"`
	AuthFailDelayMinMS    int64 `json:"auth_fail_delay_min_ms"`
	AuthFailDelayMaxMS    int64 `json:"auth_fail_delay_max_ms"`
}

func (v Values) ToView() View {
	return View{
		ControlReadMS:         durationMS(v.ControlRead),
		ControlWriteMS:        durationMS(v.ControlWrite),
		ControlChallengeTTLMS: durationMS(v.ControlChallengeTTL),
		HeartbeatIntervalMS:   durationMS(v.HeartbeatInterval),
		TCPWorkAcquireWaitMS:  durationMS(v.TCPWorkAcquireWait),
		UDPIdleMS:             durationMS(v.UDPIdle),
		UDPIdleSweepMS:        durationMS(v.UDPIdleSweep),
		RuntimeScanPollMS:     durationMS(v.RuntimeScanPoll),
		NetworkSnapshotPollMS: durationMS(v.NetworkSnapshotPoll),
		CertValidatePollMS:    durationMS(v.CertValidatePoll),
		ManagementReloadMS:    durationMS(v.ManagementReload),
		ShutdownMS:            durationMS(v.Shutdown),
		HTTPReadHeaderMS:      durationMS(v.HTTPReadHeader),
		AuthFailDelayMinMS:    durationMS(v.AuthFailDelayMin),
		AuthFailDelayMaxMS:    durationMS(v.AuthFailDelayMax),
	}
}

func (s View) Values() Values {
	return Values{
		ControlRead:         time.Duration(s.ControlReadMS) * time.Millisecond,
		ControlWrite:        time.Duration(s.ControlWriteMS) * time.Millisecond,
		ControlChallengeTTL: time.Duration(s.ControlChallengeTTLMS) * time.Millisecond,
		HeartbeatInterval:   time.Duration(s.HeartbeatIntervalMS) * time.Millisecond,
		TCPWorkAcquireWait:  time.Duration(s.TCPWorkAcquireWaitMS) * time.Millisecond,
		UDPIdle:             time.Duration(s.UDPIdleMS) * time.Millisecond,
		UDPIdleSweep:        time.Duration(s.UDPIdleSweepMS) * time.Millisecond,
		RuntimeScanPoll:     time.Duration(s.RuntimeScanPollMS) * time.Millisecond,
		NetworkSnapshotPoll: time.Duration(s.NetworkSnapshotPollMS) * time.Millisecond,
		CertValidatePoll:    time.Duration(s.CertValidatePollMS) * time.Millisecond,
		ManagementReload:    time.Duration(s.ManagementReloadMS) * time.Millisecond,
		Shutdown:            time.Duration(s.ShutdownMS) * time.Millisecond,
		HTTPReadHeader:      time.Duration(s.HTTPReadHeaderMS) * time.Millisecond,
		AuthFailDelayMin:    time.Duration(s.AuthFailDelayMinMS) * time.Millisecond,
		AuthFailDelayMax:    time.Duration(s.AuthFailDelayMaxMS) * time.Millisecond,
	}
}

func durationMS(value time.Duration) int64 {
	return value.Milliseconds()
}
