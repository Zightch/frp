package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/zightch/frp/frps/internal/api/settings"
	"github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/internal/settings/udplimits"
	"github.com/zightch/frp/frps/internal/storage"
)

func TestUDPSettingsPersistAndApplyAfterCommit(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	limits, err := udplimits.New(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	server, cookie := newManagementTestServer(t, store, Options{UDPLimits: limits})
	h := server.Handler()
	const path = settings.UDPLimitsPath
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		performRequest(t, h, method, path, nil, 401)
	}
	initial := performRequest(t, h, http.MethodGet, path, nil, 200, cookie).JSON
	if initial["max_udp_sessions"] != float64(udplimits.DefaultGlobal) || initial["default_tunnel"] != float64(udplimits.DefaultTunnel) {
		t.Fatal(initial)
	}
	for _, bad := range []any{nil, 0, -1, 0.5, "1", int64(1) << 32} {
		performRequest(t, h, http.MethodPut, path, map[string]any{"max_udp_sessions": bad}, 400, cookie)
	}
	for _, n := range []uint32{3, 1} {
		result := performRequest(t, h, http.MethodPut, path, map[string]any{"max_udp_sessions": n}, 200, cookie)
		if limits.Current() != n || result.JSON["max_udp_sessions"] != float64(n) {
			t.Fatal(result.JSON)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if limits.Update(cancelled, 10) == nil || limits.Current() != 1 {
		t.Fatal("failed save changed running limit")
	}
	reloaded, err := udplimits.New(ctx, store)
	if err != nil || reloaded.Current() != 1 {
		t.Fatalf("reload: %v %v", reloaded, err)
	}
}

func TestUDPTunnelLimitsCRUDAndSnapshot(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	server, cookie := newManagementTestServer(t, store, Options{Network: loopbackNetwork()})
	request := func(method, path string, body any, status int) map[string]any {
		return performRequest(t, server.Handler(), method, path, body, status, cookie).JSON
	}
	group := request("POST", "/api/v1/proxy-groups", map[string]any{"name": "test", "effective_ip": "127.0.0.1"}, 201)["item"].(map[string]any)
	gid := group["id"].(float64)
	const path = "/api/v1/tunnels"
	payload := map[string]any{"group_id": gid, "name": "demo", "protocol": "udp", "remote_type": "range", "remote_start": 22000, "remote_end": 22001, "local_host": "127.0.0.1", "local_start": 5300, "local_end": 5301, "enabled": true}
	for _, bad := range []any{0, -1, 1.2, "oops", int64(1) << 32} {
		payload["max_udp_sessions"] = bad
		request("POST", path, payload, 400)
	}
	delete(payload, "max_udp_sessions")
	tunnel := request("POST", path, payload, 201)["item"].(map[string]any)
	if tunnel["max_udp_sessions"] != float64(udplimits.DefaultTunnel) {
		t.Fatal(tunnel)
	}
	resource := path + "/" + jsonNumberString(tunnel["id"].(float64))
	payload["max_udp_sessions"] = 7
	request("PATCH", resource, payload, 200)
	delete(payload, "max_udp_sessions")
	payload["name"] = "renamed"
	updated := request("PATCH", resource, payload, 200)["item"].(map[string]any)
	if updated["max_udp_sessions"] != float64(7) {
		t.Fatal(updated)
	}
	runtime, err := repo.NewSQLRepository(store).LoadGroupRuntimeByID(ctx, int64(gid))
	if err != nil || len(runtime.Snapshot.Tunnels) != 1 || runtime.Snapshot.Tunnels[0].MaxUDPSessions != 7 {
		t.Fatalf("runtime %v, %v", runtime.Snapshot, err)
	}
	assertEmpty := func() {
		t.Helper()
		row, err := store.QueryOneContext(ctx, "SELECT COUNT(*) AS n FROM udp_session_limits WHERE id > 0")
		if err != nil {
			t.Fatal(err)
		}
		if count, err := storage.RowInt64(row, "n"); err != nil || count != 0 {
			t.Fatalf("stale limit: %v", row)
		}
	}
	payload["protocol"] = "tcp"
	payload["max_udp_sessions"] = 7
	request("PATCH", resource, payload, 400)
	delete(payload, "max_udp_sessions")
	tcp := request("PATCH", resource, payload, 200)["item"].(map[string]any)
	if _, ok := tcp["max_udp_sessions"]; ok {
		t.Fatal(tcp)
	}
	assertEmpty()
	payload["protocol"] = "udp"
	payload["max_udp_sessions"] = 9
	request("PATCH", resource, payload, 200)
	request("DELETE", resource, nil, 200)
	assertEmpty()
	created := request("POST", path, payload, 201)["item"].(map[string]any)
	if created["max_udp_sessions"] != float64(9) {
		t.Fatal(created)
	}
	request("DELETE", "/api/v1/proxy-groups/"+jsonNumberString(gid), nil, 200)
	assertEmpty()
}
