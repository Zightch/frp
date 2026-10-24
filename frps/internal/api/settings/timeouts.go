package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/api/httpx"
	"github.com/zightch/frp/frps/internal/auth"
	"github.com/zightch/frp/frps/internal/settings/timeouts"
)

const TimeoutsPath = "/api/v1/settings/timeouts"

type TimeoutsOptions struct {
	Service *timeouts.Service
}

type TimeoutsService struct {
	service *timeouts.Service
}

type timeoutBoundView struct {
	Min int64 `json:"min"`
	Max int64 `json:"max"`
}

type timeoutStateView struct {
	Values    timeouts.View               `json:"values"`
	Defaults  timeouts.View               `json:"defaults"`
	Bounds    map[string]timeoutBoundView `json:"bounds"`
	Fixed     map[string]int64            `json:"fixed"`
	UpdatedAt string                      `json:"updated_at,omitempty"`
	Persisted bool                        `json:"persisted"`
}

type timeoutHistoryItem struct {
	Version   int64         `json:"version"`
	CreatedAt string        `json:"created_at"`
	Before    timeouts.View `json:"before"`
}

type timeoutValuesPayload struct {
	ControlReadMS         *int64 `json:"control_read_ms"`
	ControlWriteMS        *int64 `json:"control_write_ms"`
	ControlChallengeTTLMS *int64 `json:"control_challenge_ttl_ms"`
	HeartbeatIntervalMS   *int64 `json:"heartbeat_interval_ms"`
	TCPWorkAcquireWaitMS  *int64 `json:"tcp_work_acquire_wait_ms"`
	UDPIdleMS             *int64 `json:"udp_idle_ms"`
	UDPIdleSweepMS        *int64 `json:"udp_idle_sweep_ms"`
	RuntimeScanPollMS     *int64 `json:"runtime_scan_poll_ms"`
	NetworkSnapshotPollMS *int64 `json:"network_snapshot_poll_ms"`
	ManagementReloadMS    *int64 `json:"management_reload_ms"`
	ShutdownMS            *int64 `json:"shutdown_ms"`
	HTTPReadHeaderMS      *int64 `json:"http_read_header_ms"`
	AuthFailDelayMinMS    *int64 `json:"auth_fail_delay_min_ms"`
	AuthFailDelayMaxMS    *int64 `json:"auth_fail_delay_max_ms"`
}

type timeoutUpdateRequest struct {
	Values timeoutValuesPayload `json:"values"`
}

type TimeoutsHandler struct {
	service        *TimeoutsService
	requireSession SessionGuard
}

func NewTimeoutsService(options TimeoutsOptions) *TimeoutsService {
	if options.Service == nil {
		return nil
	}
	return &TimeoutsService{service: options.Service}
}

func NewTimeoutsHandler(service *TimeoutsService, requireSession SessionGuard) *TimeoutsHandler {
	return &TimeoutsHandler{
		service:        service,
		requireSession: requireSession,
	}
}

func (h *TimeoutsHandler) RegisterRoutes(mux *http.ServeMux) {
	if h == nil || mux == nil {
		return
	}

	mux.HandleFunc(TimeoutsPath, h.handleCollection)
	mux.HandleFunc(TimeoutsPath+"/reset", h.handleReset)
	mux.HandleFunc(TimeoutsPath+"/history", h.handleHistory)
	mux.HandleFunc(TimeoutsPath+"/history/", h.handleHistoryResource)
}

func (h *TimeoutsHandler) handleCollection(writer http.ResponseWriter, request *http.Request) {
	if !h.requireManagementSession(writer, request) {
		return
	}

	service := h.requireService(writer)
	if service == nil {
		return
	}

	switch request.Method {
	case http.MethodGet:
		state, err := service.State(request.Context())
		if err != nil {
			httpx.WriteError(writer, err)
			return
		}
		httpx.WriteJSON(writer, http.StatusOK, state)
	case http.MethodPut:
		var payload timeoutUpdateRequest
		if err := decodeStrictJSONBody(request, &payload); err != nil {
			httpx.WriteError(writer, err)
			return
		}
		values, err := payload.Values.toValues()
		if err != nil {
			httpx.WriteError(writer, err)
			return
		}
		if err := values.Validate(); err != nil {
			httpx.WriteError(writer, &httpx.Error{Status: http.StatusBadRequest, Message: err.Error()})
			return
		}
		state, err := service.Update(request.Context(), values)
		if err != nil {
			httpx.WriteError(writer, err)
			return
		}
		httpx.WriteJSON(writer, http.StatusOK, state)
	default:
		httpx.WriteMethodNotAllowed(writer)
	}
}

func (h *TimeoutsHandler) handleReset(writer http.ResponseWriter, request *http.Request) {
	if !h.requireManagementSession(writer, request) {
		return
	}

	service := h.requireService(writer)
	if service == nil {
		return
	}

	if request.Method != http.MethodPost {
		httpx.WriteMethodNotAllowed(writer)
		return
	}

	state, err := service.Reset(request.Context())
	if err != nil {
		httpx.WriteError(writer, err)
		return
	}
	httpx.WriteJSON(writer, http.StatusOK, state)
}

func (h *TimeoutsHandler) handleHistory(writer http.ResponseWriter, request *http.Request) {
	if !h.requireManagementSession(writer, request) {
		return
	}

	service := h.requireService(writer)
	if service == nil {
		return
	}

	if request.Method != http.MethodGet {
		httpx.WriteMethodNotAllowed(writer)
		return
	}

	items, err := service.History(request.Context())
	if err != nil {
		httpx.WriteError(writer, err)
		return
	}
	httpx.WriteJSON(writer, http.StatusOK, map[string]any{"items": items})
}

func (h *TimeoutsHandler) handleHistoryResource(writer http.ResponseWriter, request *http.Request) {
	if !h.requireManagementSession(writer, request) {
		return
	}

	service := h.requireService(writer)
	if service == nil {
		return
	}

	version, action, err := httpx.ParseResourcePath(request.URL.Path, TimeoutsPath+"/history/")
	if err != nil {
		httpx.WriteError(writer, err)
		return
	}

	switch {
	case action == "" && request.Method == http.MethodGet:
		item, err := service.HistoryItem(request.Context(), version)
		if err != nil {
			httpx.WriteError(writer, err)
			return
		}
		httpx.WriteJSON(writer, http.StatusOK, map[string]any{"item": item})
	case action == "restore" && request.Method == http.MethodPost:
		state, err := service.Restore(request.Context(), version)
		if err != nil {
			httpx.WriteError(writer, err)
			return
		}
		httpx.WriteJSON(writer, http.StatusOK, state)
	default:
		httpx.WriteMethodNotAllowed(writer)
	}
}

func (h *TimeoutsHandler) requireManagementSession(writer http.ResponseWriter, request *http.Request) bool {
	if h == nil || h.requireSession == nil {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusServiceUnavailable, Message: "management session guard is unavailable"})
		return false
	}
	return h.requireSession(writer, request)
}

func (h *TimeoutsHandler) requireService(writer http.ResponseWriter) *TimeoutsService {
	if h == nil || h.service == nil || h.service.service == nil {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusServiceUnavailable, Message: "timeout settings service is unavailable"})
		return nil
	}
	return h.service
}

func (s *TimeoutsService) State(ctx context.Context) (timeoutStateView, error) {
	state, err := s.service.Current(ctx)
	if err != nil {
		return timeoutStateView{}, mapTimeoutError(err)
	}
	return mapTimeoutState(state), nil
}

func (s *TimeoutsService) Update(ctx context.Context, values timeouts.Values) (timeoutStateView, error) {
	state, err := s.service.Update(ctx, values)
	if err != nil {
		return timeoutStateView{}, mapTimeoutError(err)
	}
	return mapTimeoutState(state), nil
}

func (s *TimeoutsService) Reset(ctx context.Context) (timeoutStateView, error) {
	state, err := s.service.Reset(ctx)
	if err != nil {
		return timeoutStateView{}, mapTimeoutError(err)
	}
	return mapTimeoutState(state), nil
}

func (s *TimeoutsService) History(ctx context.Context) ([]timeoutHistoryItem, error) {
	items, err := s.service.History(ctx)
	if err != nil {
		return nil, mapTimeoutError(err)
	}
	return mapTimeoutHistory(items), nil
}

func (s *TimeoutsService) HistoryItem(ctx context.Context, version int64) (timeoutHistoryItem, error) {
	item, err := s.service.HistoryByVersion(ctx, version)
	if err != nil {
		return timeoutHistoryItem{}, mapTimeoutError(err)
	}
	return mapTimeoutHistoryItem(item), nil
}

func (s *TimeoutsService) Restore(ctx context.Context, version int64) (timeoutStateView, error) {
	state, err := s.service.Restore(ctx, version)
	if err != nil {
		return timeoutStateView{}, mapTimeoutError(err)
	}
	return mapTimeoutState(state), nil
}

func mapTimeoutState(state timeouts.State) timeoutStateView {
	bounds := make(map[string]timeoutBoundView, len(state.Bounds))
	for key, bound := range state.Bounds {
		bounds[key] = timeoutBoundView{
			Min: bound.Min.Milliseconds(),
			Max: bound.Max.Milliseconds(),
		}
	}

	view := timeoutStateView{
		Values:    state.Values.ToView(),
		Defaults:  state.Defaults.ToView(),
		Bounds:    bounds,
		Fixed:     fixedTimeouts(),
		Persisted: state.Persisted,
	}
	if !state.UpdatedAt.IsZero() {
		view.UpdatedAt = state.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
	return view
}

func fixedTimeouts() map[string]int64 {
	return map[string]int64{
		"management_session_ttl_ms":   auth.FixedSessionTTL.Milliseconds(),
		"management_challenge_ttl_ms": auth.FixedChallengeTTL.Milliseconds(),
		"management_pending_ttl_ms":   auth.FixedPendingTTL.Milliseconds(),
		"auth_watch_poll_ms":          auth.FixedWatchInterval.Milliseconds(),
	}
}

func mapTimeoutHistory(items []timeouts.HistoryEntry) []timeoutHistoryItem {
	result := make([]timeoutHistoryItem, 0, len(items))
	for _, item := range items {
		result = append(result, mapTimeoutHistoryItem(item))
	}
	return result
}

func mapTimeoutHistoryItem(item timeouts.HistoryEntry) timeoutHistoryItem {
	return timeoutHistoryItem{
		Version:   item.Version,
		CreatedAt: item.CreatedAt.UTC().Format(time.RFC3339Nano),
		Before:    item.Before.ToView(),
	}
}

func mapTimeoutError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, timeouts.ErrHistoryNotFound) {
		return &httpx.Error{Status: http.StatusNotFound, Message: "timeout history version not found"}
	}
	return err
}

func (p timeoutValuesPayload) toValues() (timeouts.Values, error) {
	missing := p.missing()
	if len(missing) > 0 {
		return timeouts.Values{}, &httpx.Error{
			Status:  http.StatusBadRequest,
			Message: fmt.Sprintf("missing fields: %s", strings.Join(missing, ", ")),
		}
	}

	values := timeouts.View{
		ControlReadMS:         *p.ControlReadMS,
		ControlWriteMS:        *p.ControlWriteMS,
		ControlChallengeTTLMS: *p.ControlChallengeTTLMS,
		HeartbeatIntervalMS:   *p.HeartbeatIntervalMS,
		TCPWorkAcquireWaitMS:  *p.TCPWorkAcquireWaitMS,
		UDPIdleMS:             *p.UDPIdleMS,
		UDPIdleSweepMS:        *p.UDPIdleSweepMS,
		RuntimeScanPollMS:     *p.RuntimeScanPollMS,
		NetworkSnapshotPollMS: *p.NetworkSnapshotPollMS,
		ManagementReloadMS:    *p.ManagementReloadMS,
		ShutdownMS:            *p.ShutdownMS,
		HTTPReadHeaderMS:      *p.HTTPReadHeaderMS,
		AuthFailDelayMinMS:    *p.AuthFailDelayMinMS,
		AuthFailDelayMaxMS:    *p.AuthFailDelayMaxMS,
	}
	return values.Values(), nil
}

func (p timeoutValuesPayload) missing() []string {
	fields := []struct {
		key   string
		value *int64
	}{
		{timeouts.KeyControlRead, p.ControlReadMS},
		{timeouts.KeyControlWrite, p.ControlWriteMS},
		{timeouts.KeyControlChallengeTTL, p.ControlChallengeTTLMS},
		{timeouts.KeyHeartbeatInterval, p.HeartbeatIntervalMS},
		{timeouts.KeyTCPWorkAcquireWait, p.TCPWorkAcquireWaitMS},
		{timeouts.KeyUDPIdle, p.UDPIdleMS},
		{timeouts.KeyUDPIdleSweep, p.UDPIdleSweepMS},
		{timeouts.KeyRuntimeScanPoll, p.RuntimeScanPollMS},
		{timeouts.KeyNetworkSnapshotPoll, p.NetworkSnapshotPollMS},
		{timeouts.KeyManagementReload, p.ManagementReloadMS},
		{timeouts.KeyShutdown, p.ShutdownMS},
		{timeouts.KeyHTTPReadHeader, p.HTTPReadHeaderMS},
		{timeouts.KeyAuthFailDelayMin, p.AuthFailDelayMinMS},
		{timeouts.KeyAuthFailDelayMax, p.AuthFailDelayMaxMS},
	}

	missing := make([]string, 0, len(fields))
	for _, field := range fields {
		if field.value == nil {
			missing = append(missing, field.key)
		}
	}
	return missing
}

func decodeStrictJSONBody(request *http.Request, target any) error {
	if request.Body == nil {
		return &httpx.Error{Status: http.StatusBadRequest, Message: "request body is required"}
	}
	defer request.Body.Close()

	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return &httpx.Error{Status: http.StatusBadRequest, Message: "request body is required"}
		}
		return &httpx.Error{Status: http.StatusBadRequest, Message: "invalid json body: " + err.Error()}
	}

	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return &httpx.Error{Status: http.StatusBadRequest, Message: "request body must contain a single JSON object"}
	}
	return nil
}
