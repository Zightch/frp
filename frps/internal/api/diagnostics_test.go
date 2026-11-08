package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/diagnostics"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/tap"
)

type stubDiagnosticsRuntime struct {
	closed map[string]bool
}

func (r *stubDiagnosticsRuntime) ConnectionRuntimeState() observe.RuntimeConnectionObservedState {
	return observe.RuntimeConnectionObservedState{
		CapturedAtMs: uint64(time.Now().UTC().UnixMilli()),
	}
}

func (r *stubDiagnosticsRuntime) CloseConnection(groupID int64, kind string, connectionID uint32) error {
	if r.closed == nil {
		r.closed = make(map[string]bool)
	}
	r.closed[kind] = true
	return nil
}

func (r *stubDiagnosticsRuntime) AttachCapture(int64, string, uint32, tap.Sink) error {
	return nil
}

func (r *stubDiagnosticsRuntime) DetachCapture(int64, string, uint32, tap.Sink) error {
	return nil
}

func TestDiagnosticsEndpointsRequireSessionAndReturnReadModels(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.ExecContext(context.Background(),
		`INSERT INTO proxy_groups (id, name, client_id, client_secret_hash, effective_ip, enabled, created_at, updated_at)
		 VALUES (1, 'group-a', 'cid', 'hash', '127.0.0.1', 1, '2026-01-01 00:00:00.000000', '2026-01-01 00:00:00.000000')`,
	); err != nil {
		t.Fatalf("insert proxy group: %v", err)
	}

	runtime := &stubDiagnosticsRuntime{}
	service := diagnostics.NewService(diagnostics.Options{
		Runtime:    runtime,
		Store:      store,
		CaptureDir: t.TempDir(),
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := service.Start(ctx); err != nil {
		t.Fatalf("start diagnostics: %v", err)
	}
	defer func() {
		_ = service.Shutdown(context.Background())
	}()

	manager := newTestAuthManager(t, true)
	server, err := NewServer(
		Options{
			Addr:        "127.0.0.1:7080",
			Store:       store,
			Auth:        manager,
			Diagnostics: service,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	performRequest(t, server.Handler(), http.MethodGet, "/api/v1/diagnostics/system", nil, http.StatusUnauthorized)

	cookie := authenticatedManagementCookie(t, manager)

	systemResponse := performRequest(t, server.Handler(), http.MethodGet, "/api/v1/diagnostics/system", nil, http.StatusOK, cookie)
	if _, ok := systemResponse.JSON["cpu_percent"]; !ok {
		t.Fatalf("expected cpu_percent in system response: %#v", systemResponse.JSON)
	}
	if _, ok := systemResponse.JSON["interfaces"]; !ok {
		t.Fatalf("expected interfaces in system response: %#v", systemResponse.JSON)
	}

	groupsResponse := performRequest(t, server.Handler(), http.MethodGet, "/api/v1/diagnostics/groups", nil, http.StatusOK, cookie)
	items, _ := groupsResponse.JSON["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("unexpected group items: %#v", groupsResponse.JSON)
	}
	group := items[0].(map[string]any)
	if group["name"] != "group-a" || group["online"] != false {
		t.Fatalf("unexpected group view: %#v", group)
	}

	connectionsResponse := performRequest(t, server.Handler(), http.MethodGet, "/api/v1/diagnostics/groups/1/connections", nil, http.StatusOK, cookie)
	if connectionsResponse.JSON["group_id"] != float64(1) {
		t.Fatalf("unexpected connections response: %#v", connectionsResponse.JSON)
	}
	if _, ok := connectionsResponse.JSON["tunnels"]; !ok {
		t.Fatalf("expected tunnels in connections response: %#v", connectionsResponse.JSON)
	}

	capturesResponse := performRequest(t, server.Handler(), http.MethodGet, "/api/v1/diagnostics/captures", nil, http.StatusOK, cookie)
	captures, _ := capturesResponse.JSON["items"].([]any)
	if len(captures) != 0 {
		t.Fatalf("expected no captures: %#v", capturesResponse.JSON)
	}

	performRequest(t, server.Handler(), http.MethodPost, "/api/v1/diagnostics/connections/1-tcp_stream-5/close", nil, http.StatusOK, cookie)
	if !runtime.closed["tcp_stream"] {
		t.Fatal("expected close to reach the runtime")
	}

	performRequest(t, server.Handler(), http.MethodPost, "/api/v1/diagnostics/connections/1-tcp_stream-5/captures", nil, http.StatusConflict, cookie)

	performRequest(t, server.Handler(), http.MethodPost, "/api/v1/diagnostics/connections/bad-key/captures", nil, http.StatusBadRequest, cookie)
}
