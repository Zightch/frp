package api

import (
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/api/settings"
	authn "github.com/zightch/frp/frps/internal/auth"
	"github.com/zightch/frp/frps/internal/settings/timeouts"
)

const timeoutsTestKeyHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestTimeoutSettingsEndpointsRequireSession(t *testing.T) {
	handler, _, _ := newTimeoutSettingsTestServer(t)

	performRequest(t, handler, http.MethodGet, settings.TimeoutsPath, nil, http.StatusUnauthorized)
	performRequest(t, handler, http.MethodPut, settings.TimeoutsPath, map[string]any{}, http.StatusUnauthorized)
	performRequest(t, handler, http.MethodPost, settings.TimeoutsPath+"/reset", nil, http.StatusUnauthorized)
	performRequest(t, handler, http.MethodGet, settings.TimeoutsPath+"/history", nil, http.StatusUnauthorized)
}

func TestTimeoutSettingsUpdateHistoryAndReset(t *testing.T) {
	handler, service, cookie := newTimeoutSettingsTestServer(t)

	initial := performRequest(t, handler, http.MethodGet, settings.TimeoutsPath, nil, http.StatusOK, cookie)
	initialValues := initial.JSON["values"].(map[string]any)
	if got := initialValues[timeouts.KeyControlRead]; got != float64(5000) {
		t.Fatalf("unexpected default control_read: %#v", got)
	}
	fixed := initial.JSON["fixed"].(map[string]any)
	if got := fixed["management_session_ttl_ms"]; got != float64(24*time.Hour/time.Millisecond) {
		t.Fatalf("unexpected management session ttl: %#v", got)
	}
	bounds := initial.JSON["bounds"].(map[string]any)
	if _, ok := bounds[timeouts.KeyTCPWorkAcquireWait]; !ok {
		t.Fatal("bounds must include tcp_work_acquire_wait")
	}

	missing := cloneValues(initialValues)
	delete(missing, timeouts.KeyShutdown)
	performRequest(t, handler, http.MethodPut, settings.TimeoutsPath, map[string]any{"values": missing}, http.StatusBadRequest, cookie)

	unknown := cloneValues(initialValues)
	unknown["extra_ms"] = 1
	performRequest(t, handler, http.MethodPut, settings.TimeoutsPath, map[string]any{"values": unknown}, http.StatusOK, cookie)
	if got := service.Provider().Current().ControlRead; got != 5*time.Second {
		t.Fatalf("unknown field must be ignored without touching values: %v", got)
	}

	wrongType := cloneValues(initialValues)
	wrongType[timeouts.KeyControlRead] = "5000"
	performRequest(t, handler, http.MethodPut, settings.TimeoutsPath, map[string]any{"values": wrongType}, http.StatusBadRequest, cookie)

	outOfRange := cloneValues(initialValues)
	outOfRange[timeouts.KeyControlRead] = 100
	performRequest(t, handler, http.MethodPut, settings.TimeoutsPath, map[string]any{"values": outOfRange}, http.StatusBadRequest, cookie)
	if got := service.Provider().Current().ControlRead; got != 5*time.Second {
		t.Fatalf("invalid update must not touch provider: %v", got)
	}

	updated := cloneValues(initialValues)
	updated[timeouts.KeyControlRead] = 6000
	updated[timeouts.KeyTCPWorkAcquireWait] = 500
	updatedState := performRequest(t, handler, http.MethodPut, settings.TimeoutsPath, map[string]any{"values": updated}, http.StatusOK, cookie)
	updatedValues := updatedState.JSON["values"].(map[string]any)
	if got := updatedValues[timeouts.KeyControlRead]; got != float64(6000) {
		t.Fatalf("unexpected updated control_read: %#v", got)
	}
	if got := service.Provider().Current().ControlRead; got != 6*time.Second {
		t.Fatalf("provider did not follow update: %v", got)
	}

	history := performRequest(t, handler, http.MethodGet, settings.TimeoutsPath+"/history", nil, http.StatusOK, cookie)
	items := history.JSON["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected one history entry, got %#v", items)
	}
	entry := items[0].(map[string]any)
	before := entry["before"].(map[string]any)
	if got := before[timeouts.KeyControlRead]; got != float64(5000) {
		t.Fatalf("history must keep the previous values: %#v", got)
	}
	version := int64(entry["version"].(float64))

	item := performRequest(t, handler, http.MethodGet, settings.TimeoutsPath+"/history/"+formatInt64(version), nil, http.StatusOK, cookie)
	if item.JSON["item"].(map[string]any)["version"] != float64(version) {
		t.Fatalf("unexpected history item: %#v", item.JSON)
	}
	performRequest(t, handler, http.MethodGet, settings.TimeoutsPath+"/history/999", nil, http.StatusNotFound, cookie)

	restored := performRequest(t, handler, http.MethodPost, settings.TimeoutsPath+"/history/"+formatInt64(version)+"/restore", nil, http.StatusOK, cookie)
	if got := restored.JSON["values"].(map[string]any)[timeouts.KeyControlRead]; got != float64(5000) {
		t.Fatalf("restore did not apply history values: %#v", got)
	}

	reset := performRequest(t, handler, http.MethodPost, settings.TimeoutsPath+"/reset", nil, http.StatusOK, cookie)
	if got := reset.JSON["values"].(map[string]any)[timeouts.KeyControlRead]; got != float64(5000) {
		t.Fatalf("reset did not apply defaults: %#v", got)
	}
}

func newTimeoutSettingsTestServer(t *testing.T) (http.Handler, *timeouts.Service, *http.Cookie) {
	t.Helper()

	store := newTestStore(t)
	manager, err := authn.NewManager(authn.Options{
		Path:          filepath.Join(t.TempDir(), "auth.json"),
		WatchInterval: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("new auth manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	service, err := timeouts.NewService(store, timeouts.ServiceOptions{})
	if err != nil {
		t.Fatalf("new timeout settings service: %v", err)
	}

	server, err := NewServer(
		Options{
			Addr:            "127.0.0.1:7080",
			Store:           store,
			Auth:            manager,
			TimeoutSettings: service,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	performRequest(t, server.Handler(), http.MethodPost, "/api/v1/auth/init", map[string]any{
		"key_hash": timeoutsTestKeyHash,
	}, http.StatusCreated)

	challenge := performJSONRequest(t, server.Handler(), http.MethodPost, "/api/v1/auth/challenge", nil, http.StatusOK)
	login := performRequest(t, server.Handler(), http.MethodPost, "/api/v1/auth/login", map[string]any{
		"challenge_id": challenge["challenge_id"],
		"proof":        buildManagementProof(timeoutsTestKeyHash, challenge["salt"].(string)),
	}, http.StatusOK)
	cookie := findCookie(login.Cookies, managementSessionCookieName)
	if cookie == nil {
		t.Fatal("login must set a management session cookie")
	}
	return server.Handler(), service, cookie
}

func cloneValues(values map[string]any) map[string]any {
	cloned := make(map[string]any, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

func formatInt64(value int64) string {
	return strconv.FormatInt(value, 10)
}
