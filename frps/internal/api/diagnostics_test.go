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
	state  observe.RuntimeConnectionObservedState
	closed map[string]bool
}

func (r *stubDiagnosticsRuntime) ConnectionRuntimeState() observe.RuntimeConnectionObservedState {
	state := r.state
	if state.CapturedAtMs == 0 {
		state.CapturedAtMs = uint64(time.Now().UTC().UnixMilli())
	}
	return state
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
	insertTunnel(t, store, 7, 1, "tcp-single", "tcp", 20000, 20000, true)
	insertTunnel(t, store, 8, 1, "udp-range", "udp", 30000, 30009, true)

	runtime := &stubDiagnosticsRuntime{
		state: observe.RuntimeConnectionObservedState{
			Connections: []observe.ConnectionObservedState{
				{
					GroupID:        1,
					ConnectionID:   21,
					Kind:           "tcp_stream",
					TunnelID:       7,
					RemotePort:     20000,
					ClientAddr:     "203.0.113.5:45678",
					BytesToBackend: 1024,
					BytesToClient:  2048,
				},
				{
					GroupID:      1,
					ConnectionID: 22,
					Kind:         "udp_session",
					TunnelID:     8,
					RemotePort:   30004,
					ClientAddr:   "203.0.113.6:45679",
				},
			},
		},
	}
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
	connections, _ := connectionsResponse.JSON["connections"].([]any)
	if len(connections) != 2 {
		t.Fatalf("unexpected connections: %#v", connectionsResponse.JSON)
	}
	connectionByKey := make(map[string]map[string]any, len(connections))
	for _, raw := range connections {
		connection, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("unexpected connection item: %#v", raw)
		}
		key, _ := connection["key"].(string)
		connectionByKey[key] = connection
	}
	targets := map[string]string{
		"1-tcp_stream-21":  "127.0.0.1:8080",
		"1-udp_session-22": "127.0.0.1:8084",
	}
	for key, wantTarget := range targets {
		connection, ok := connectionByKey[key]
		if !ok {
			t.Fatalf("missing connection %q: %#v", key, connectionsResponse.JSON)
		}
		if connection["target_addr"] != wantTarget {
			t.Fatalf("connection %q target_addr = %#v，期望 %q", key, connection["target_addr"], wantTarget)
		}
		if _, ok := connection["to_backend_bps"].(float64); !ok {
			t.Fatalf("connection %q 缺少 to_backend_bps: %#v", key, connection)
		}
		if _, ok := connection["to_client_bps"].(float64); !ok {
			t.Fatalf("connection %q 缺少 to_client_bps: %#v", key, connection)
		}
	}
	if connectionByKey["1-tcp_stream-21"]["bytes_to_backend"] != float64(1024) {
		t.Fatalf("unexpected bytes_to_backend: %#v", connectionByKey["1-tcp_stream-21"])
	}
	if connectionByKey["1-tcp_stream-21"]["bytes_to_client"] != float64(2048) {
		t.Fatalf("unexpected bytes_to_client: %#v", connectionByKey["1-tcp_stream-21"])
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
