package timeouts

import (
	"fmt"
	"reflect"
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

// timeoutField 描述单个可调超时：对外 key、Values 字段名、默认值与允许区间。
// field 用于定位 Values 与 View 中的同名字段（View 中为 <field>MS）。
type timeoutField struct {
	key   string
	field string
	def   time.Duration
	min   time.Duration
	max   time.Duration
}

// timeoutFields 是超时字段的唯一来源，顺序决定 Keys() 与缺失字段报告的先后。
var timeoutFields = []timeoutField{
	{key: KeyControlRead, field: "ControlRead", def: 5 * time.Second, min: time.Second, max: time.Minute},
	{key: KeyControlWrite, field: "ControlWrite", def: 5 * time.Second, min: time.Second, max: time.Minute},
	{key: KeyControlChallengeTTL, field: "ControlChallengeTTL", def: 30 * time.Second, min: 5 * time.Second, max: 5 * time.Minute},
	{key: KeyHeartbeatInterval, field: "HeartbeatInterval", def: 15 * time.Second, min: 5 * time.Second, max: 5 * time.Minute},
	{key: KeyTCPWorkAcquireWait, field: "TCPWorkAcquireWait", def: 200 * time.Millisecond, min: 50 * time.Millisecond, max: 10 * time.Second},
	{key: KeyUDPIdle, field: "UDPIdle", def: 30 * time.Second, min: 5 * time.Second, max: time.Hour},
	{key: KeyUDPIdleSweep, field: "UDPIdleSweep", def: time.Second, min: 100 * time.Millisecond, max: 30 * time.Second},
	{key: KeyRuntimeScanPoll, field: "RuntimeScanPoll", def: 5 * time.Second, min: time.Second, max: 5 * time.Minute},
	{key: KeyNetworkSnapshotPoll, field: "NetworkSnapshotPoll", def: 5 * time.Second, min: time.Second, max: 5 * time.Minute},
	{key: KeyCertValidatePoll, field: "CertValidatePoll", def: 10 * time.Minute, min: 30 * time.Second, max: 24 * time.Hour},
	{key: KeyManagementReload, field: "ManagementReload", def: 5 * time.Second, min: time.Second, max: time.Minute},
	{key: KeyShutdown, field: "Shutdown", def: 10 * time.Second, min: time.Second, max: 5 * time.Minute},
	{key: KeyHTTPReadHeader, field: "HTTPReadHeader", def: 5 * time.Second, min: time.Second, max: time.Minute},
	{key: KeyAuthFailDelayMin, field: "AuthFailDelayMin", def: 2 * time.Second, min: time.Second, max: 5 * time.Second},
	{key: KeyAuthFailDelayMax, field: "AuthFailDelayMax", def: 5 * time.Second, min: 2 * time.Second, max: 10 * time.Second},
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

// value 返回该字段在 Values 中的值。
func (f timeoutField) value(values Values) time.Duration {
	return time.Duration(reflect.ValueOf(values).FieldByName(f.field).Int())
}

// setValue 写入该字段在 Values 中的值。
func (f timeoutField) setValue(values *Values, value time.Duration) {
	reflect.ValueOf(values).Elem().FieldByName(f.field).SetInt(int64(value))
}

// viewValue 返回该字段在 View 中的毫秒值。
func (f timeoutField) viewValue(view View) int64 {
	return reflect.ValueOf(view).FieldByName(f.field + "MS").Int()
}

// setViewValue 写入该字段在 View 中的毫秒值。
func (f timeoutField) setViewValue(view *View, value int64) {
	reflect.ValueOf(view).Elem().FieldByName(f.field + "MS").SetInt(value)
}

func Defaults() Values {
	var values Values
	for _, field := range timeoutFields {
		field.setValue(&values, field.def)
	}
	return values
}

func Keys() []string {
	keys := make([]string, 0, len(timeoutFields))
	for _, field := range timeoutFields {
		keys = append(keys, field.key)
	}
	return keys
}

func Bounds() map[string]Bound {
	bounds := make(map[string]Bound, len(timeoutFields))
	for _, field := range timeoutFields {
		bounds[field.key] = Bound{Min: field.min, Max: field.max}
	}
	return bounds
}

func (v Values) Validate() error {
	for _, field := range timeoutFields {
		value := field.value(v)
		if value < field.min || value > field.max {
			return fmt.Errorf(
				"%s out of range: got %s want [%s, %s]",
				field.key,
				value,
				field.min,
				field.max,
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
	var view View
	for _, field := range timeoutFields {
		field.setViewValue(&view, durationMS(field.value(v)))
	}
	return view
}

func (s View) Values() Values {
	var values Values
	for _, field := range timeoutFields {
		field.setValue(&values, time.Duration(field.viewValue(s))*time.Millisecond)
	}
	return values
}

// ValuesFromMilliseconds 按 API key 组装 Values；缺失的 key 视为 0。
func ValuesFromMilliseconds(milliseconds map[string]int64) Values {
	var values Values
	for _, field := range timeoutFields {
		field.setValue(&values, time.Duration(milliseconds[field.key])*time.Millisecond)
	}
	return values
}

func durationMS(value time.Duration) int64 {
	return value.Milliseconds()
}
