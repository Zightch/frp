package api

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/api/groupconfig"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/system/network"
)

func TestProxyGroupEffectiveIPCRUDValidation(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{
		Network: loopbackNetwork(),
	})

	created := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/proxy-groups",
		map[string]any{
			"name":         "group-a",
			"effective_ip": "127.0.0.1",
		},
		http.StatusCreated,
		sessionCookie,
	)
	item, ok := created.JSON["item"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected create payload: %#v", created.JSON)
	}
	groupID, ok := item["id"].(float64)
	if !ok || int64(groupID) <= 0 {
		t.Fatalf("unexpected create group id: %#v", item)
	}
	if item["effective_ip"] != "127.0.0.1" {
		t.Fatalf("unexpected create effective_ip: %#v", item)
	}
	if item["status"] != groupconfig.ProxyGroupStatusEnabled {
		t.Fatalf("unexpected create status: %#v", item)
	}

	performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/proxy-groups",
		map[string]any{
			"name":         "group-b",
			"effective_ip": "10.0.0.9",
		},
		http.StatusBadRequest,
		sessionCookie,
	)

	updated := performRequest(
		t,
		server.Handler(),
		http.MethodPatch,
		"/api/v1/proxy-groups/"+jsonNumberString(groupID),
		map[string]any{
			"name":         "group-a-renamed",
			"effective_ip": "any",
			"enabled":      false,
		},
		http.StatusOK,
		sessionCookie,
	)
	updatedItem, ok := updated.JSON["item"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected update payload: %#v", updated.JSON)
	}
	if updatedItem["effective_ip"] != "any" {
		t.Fatalf("unexpected update effective_ip: %#v", updatedItem)
	}
	if updatedItem["enabled"] != false {
		t.Fatalf("unexpected update enabled flag: %#v", updatedItem)
	}
	if updatedItem["status"] != groupconfig.ProxyGroupStatusDisabled {
		t.Fatalf("unexpected update status: %#v", updatedItem)
	}

	listed := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/proxy-groups",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	items, ok := listed.JSON["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("unexpected list payload: %#v", listed.JSON)
	}
	listItem, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected list item payload: %#v", items[0])
	}
	if listItem["effective_ip"] != "any" {
		t.Fatalf("unexpected list effective_ip: %#v", listItem)
	}
	if listItem["status"] != groupconfig.ProxyGroupStatusDisabled {
		t.Fatalf("unexpected list status: %#v", listItem)
	}

	reset := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/proxy-groups/"+jsonNumberString(groupID)+"/key",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	resetItem, ok := reset.JSON["item"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected credential rotation payload: %#v", reset.JSON)
	}
	resetKey, ok := reset.JSON["key"].(string)
	if !ok {
		t.Fatalf("expected key in rotation payload: %#v", reset.JSON)
	}
	if !strings.HasPrefix(resetKey, resetItem["client_id"].(string)) {
		t.Fatalf("expected rotated key to start with client_id: %#v", reset.JSON)
	}
	if resetItem["effective_ip"] != "any" {
		t.Fatalf("unexpected credential rotation effective_ip: %#v", resetItem)
	}
	if resetItem["status"] != groupconfig.ProxyGroupStatusDisabled {
		t.Fatalf("unexpected credential rotation status: %#v", resetItem)
	}
}

func TestProxyGroupPatchAllowsPartialUpdateAndRejectsEmptyPatch(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{
		Network: loopbackNetwork(),
	})

	created := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/proxy-groups",
		map[string]any{
			"name":         "group-a",
			"effective_ip": "127.0.0.1",
			"enabled":      true,
		},
		http.StatusCreated,
		sessionCookie,
	)
	createdItem, ok := created.JSON["item"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected create payload: %#v", created.JSON)
	}
	groupID, ok := createdItem["id"].(float64)
	if !ok || int64(groupID) <= 0 {
		t.Fatalf("unexpected create group id: %#v", createdItem)
	}

	performRequest(
		t,
		server.Handler(),
		http.MethodPatch,
		"/api/v1/proxy-groups/"+jsonNumberString(groupID),
		map[string]any{},
		http.StatusBadRequest,
		sessionCookie,
	)

	updated := performRequest(
		t,
		server.Handler(),
		http.MethodPatch,
		"/api/v1/proxy-groups/"+jsonNumberString(groupID),
		map[string]any{
			"name": "group-a-renamed",
		},
		http.StatusOK,
		sessionCookie,
	)
	updatedItem, ok := updated.JSON["item"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected update payload: %#v", updated.JSON)
	}
	if updatedItem["name"] != "group-a-renamed" {
		t.Fatalf("unexpected update name: %#v", updatedItem)
	}
	if updatedItem["effective_ip"] != "127.0.0.1" {
		t.Fatalf("unexpected preserved effective_ip: %#v", updatedItem)
	}
	if updatedItem["enabled"] != true {
		t.Fatalf("unexpected preserved enabled: %#v", updatedItem)
	}
	if updatedItem["status"] != groupconfig.ProxyGroupStatusEnabled {
		t.Fatalf("unexpected preserved status: %#v", updatedItem)
	}
}

func TestManagementMutationsRefreshAffectedGroups(t *testing.T) {
	store := newTestStore(t)
	refresher := &recordingGroupRefresher{}

	server, sessionCookie := newManagementTestServer(t, store, Options{
		Network:          loopbackNetwork(),
		RuntimeRefresher: refresher,
	})

	groupA := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/proxy-groups",
		map[string]any{
			"name":         "group-a",
			"effective_ip": "127.0.0.1",
		},
		http.StatusCreated,
		sessionCookie,
	)
	groupAID := int64(groupA.JSON["item"].(map[string]any)["id"].(float64))

	groupB := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/proxy-groups",
		map[string]any{
			"name":         "group-b",
			"effective_ip": "127.0.0.1",
		},
		http.StatusCreated,
		sessionCookie,
	)
	groupBID := int64(groupB.JSON["item"].(map[string]any)["id"].(float64))

	updated := performRequest(
		t,
		server.Handler(),
		http.MethodPatch,
		"/api/v1/proxy-groups/"+jsonNumberString(float64(groupAID)),
		map[string]any{
			"name":         "group-a-updated",
			"effective_ip": "127.0.0.1",
			"enabled":      true,
		},
		http.StatusOK,
		sessionCookie,
	)
	if updated.JSON["item"].(map[string]any)["name"] != "group-a-updated" {
		t.Fatalf("unexpected proxy group update payload: %#v", updated.JSON)
	}
	if got := refresher.calls(); len(got) != 1 || got[0] != groupAID {
		t.Fatalf("unexpected refresh calls after proxy group update: %#v", got)
	}
	refresher.reset()

	createdTunnel := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/tunnels",
		map[string]any{
			"group_id":     groupAID,
			"name":         "tunnel-a",
			"protocol":     "tcp",
			"remote_type":  "single",
			"remote_start": 20000,
			"remote_end":   20000,
			"local_host":   "127.0.0.1",
			"local_start":  8080,
			"local_end":    8080,
			"enabled":      true,
		},
		http.StatusCreated,
		sessionCookie,
	)
	tunnelID := createdTunnel.JSON["item"].(map[string]any)["id"].(float64)
	if got := refresher.calls(); len(got) != 1 || got[0] != groupAID {
		t.Fatalf("unexpected refresh calls after tunnel create: %#v", got)
	}
	refresher.reset()

	performRequest(
		t,
		server.Handler(),
		http.MethodPatch,
		"/api/v1/tunnels/"+jsonNumberString(tunnelID),
		map[string]any{
			"group_id":     groupBID,
			"name":         "tunnel-a",
			"protocol":     "tcp",
			"remote_type":  "single",
			"remote_start": 20000,
			"remote_end":   20000,
			"local_host":   "127.0.0.1",
			"local_start":  8080,
			"local_end":    8080,
			"enabled":      true,
		},
		http.StatusOK,
		sessionCookie,
	)
	if got := refresher.calls(); len(got) != 2 || got[0] != groupAID || got[1] != groupBID {
		t.Fatalf("unexpected refresh calls after tunnel move: %#v", got)
	}
	refresher.reset()

	performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/proxy-groups/"+jsonNumberString(float64(groupBID))+"/key",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if got := refresher.calls(); len(got) != 1 || got[0] != groupBID {
		t.Fatalf("unexpected refresh calls after credential rotation: %#v", got)
	}
	refresher.reset()

	performRequest(
		t,
		server.Handler(),
		http.MethodDelete,
		"/api/v1/tunnels/"+jsonNumberString(tunnelID),
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if got := refresher.calls(); len(got) != 1 || got[0] != groupBID {
		t.Fatalf("unexpected refresh calls after tunnel delete: %#v", got)
	}
	refresher.reset()

	performRequest(
		t,
		server.Handler(),
		http.MethodDelete,
		"/api/v1/proxy-groups/"+jsonNumberString(float64(groupBID)),
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if got := refresher.calls(); len(got) != 1 || got[0] != groupBID {
		t.Fatalf("unexpected refresh calls after proxy group delete: %#v", got)
	}
}

func TestTunnelStatusesIncludeEnabledDisabledAndAbnormal(t *testing.T) {
	store := newTestStore(t)
	manager := newTestAuthManager(t, true)
	runtime := &recordingTunnelRuntimeStatusReader{
		issues: map[int64]string{
			5: "tcp listener 127.0.0.1:21000 start failed: bind blocked",
		},
	}

	server, err := NewServer(
		Options{
			Addr:  "127.0.0.1:7080",
			Store: store,
			Network: staticSnapshotReader{
				snapshot: network.Snapshot{
					AvailableIPs: []network.IPAddress{
						{Addr: "127.0.0.1", Family: network.FamilyIPv4},
					},
				},
			},
			RuntimeStatus: runtime,
			Auth:          manager,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	insertProxyGroup(t, store, 1, "group-a", "token-a", "hash-a", "127.0.0.1", true)
	insertTunnel(t, store, 2, 1, "disabled-a", "tcp", 20001, 20001, false)
	insertTunnel(t, store, 4, 1, "enabled-a", "tcp", 22000, 22000, true)
	insertTunnel(t, store, 5, 1, "abnormal-a", "tcp", 21000, 21000, true)

	sessionCookie := authenticatedManagementCookie(t, manager)
	result := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/tunnels",
		nil,
		http.StatusOK,
		sessionCookie,
	)

	items, ok := result.JSON["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("unexpected tunnel list payload: %#v", result.JSON)
	}

	statuses := make(map[string]map[string]any, len(items))
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("unexpected tunnel item: %#v", raw)
		}
		statuses[item["name"].(string)] = item
	}

	if statuses["disabled-a"]["status"] != groupconfig.TunnelStatusDisabled {
		t.Fatalf("unexpected disabled-a status: %#v", statuses["disabled-a"])
	}
	if statuses["enabled-a"]["status"] != groupconfig.TunnelStatusEnabled {
		t.Fatalf("unexpected enabled-a status: %#v", statuses["enabled-a"])
	}
	if statuses["abnormal-a"]["status"] != groupconfig.TunnelStatusAbnormal {
		t.Fatalf("unexpected abnormal-a status: %#v", statuses["abnormal-a"])
	}
	if statuses["abnormal-a"]["status_reason"] != runtime.issues[5] {
		t.Fatalf("unexpected abnormal-a reason: %#v", statuses["abnormal-a"])
	}
}

func TestProxyGroupCreateAllowsSpecialIPv6WithoutSnapshot(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})

	created := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/proxy-groups",
		map[string]any{
			"name":         "group-ipv6-any",
			"effective_ip": "::",
			"enabled":      true,
		},
		http.StatusCreated,
		sessionCookie,
	)
	item, ok := created.JSON["item"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected create payload: %#v", created.JSON)
	}
	if item["effective_ip"] != "::" {
		t.Fatalf("unexpected create effective_ip: %#v", item)
	}
	if item["status"] != groupconfig.ProxyGroupStatusEnabled {
		t.Fatalf("unexpected create status: %#v", item)
	}

	listed := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/proxy-groups",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	items, ok := listed.JSON["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("unexpected list payload: %#v", listed.JSON)
	}
	listItem, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected list item payload: %#v", items[0])
	}
	if listItem["effective_ip"] != "::" {
		t.Fatalf("unexpected list effective_ip: %#v", listItem)
	}
	if listItem["status"] != groupconfig.ProxyGroupStatusEnabled {
		t.Fatalf("unexpected list status: %#v", listItem)
	}
}

func TestProxyGroupStatusBecomesAbnormalWhenEffectiveIPLeavesSnapshot(t *testing.T) {
	store := newTestStore(t)
	reader := &mutableSnapshotReader{
		snapshot: network.Snapshot{
			AvailableIPs: []network.IPAddress{
				{Addr: "127.0.0.1", Family: network.FamilyIPv4},
			},
		},
	}

	server, sessionCookie := newManagementTestServer(t, store, Options{
		Network: reader,
	})

	created := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/proxy-groups",
		map[string]any{
			"name":         "group-a",
			"effective_ip": "127.0.0.1",
			"enabled":      true,
		},
		http.StatusCreated,
		sessionCookie,
	)
	item, ok := created.JSON["item"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected create payload: %#v", created.JSON)
	}
	if item["status"] != groupconfig.ProxyGroupStatusEnabled {
		t.Fatalf("unexpected create status: %#v", item)
	}

	reader.snapshot = network.Snapshot{
		AvailableIPs: []network.IPAddress{
			{Addr: "10.0.0.2", Family: network.FamilyIPv4},
		},
	}

	listed := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/proxy-groups",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	items, ok := listed.JSON["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("unexpected list payload: %#v", listed.JSON)
	}
	listItem, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected list item payload: %#v", items[0])
	}
	if listItem["status"] != groupconfig.ProxyGroupStatusAbnormal {
		t.Fatalf("unexpected abnormal status: %#v", listItem)
	}
	if listItem["status_reason"] != groupconfig.ProxyGroupStatusReasonMissingLocalIP {
		t.Fatalf("unexpected abnormal reason: %#v", listItem)
	}
}

func TestProxyGroupPatchAllowsDisableWhenStoredEffectiveIPIsStale(t *testing.T) {
	store := newTestStore(t)
	reader := &mutableSnapshotReader{
		snapshot: network.Snapshot{
			AvailableIPs: []network.IPAddress{
				{Addr: "127.0.0.1", Family: network.FamilyIPv4},
			},
		},
	}

	server, sessionCookie := newManagementTestServer(t, store, Options{
		Network: reader,
	})

	created := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/proxy-groups",
		map[string]any{
			"name":         "group-a",
			"effective_ip": "127.0.0.1",
			"enabled":      true,
		},
		http.StatusCreated,
		sessionCookie,
	)
	createdItem, ok := created.JSON["item"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected create payload: %#v", created.JSON)
	}
	groupID, ok := createdItem["id"].(float64)
	if !ok || int64(groupID) <= 0 {
		t.Fatalf("unexpected create group id: %#v", createdItem)
	}

	reader.snapshot = network.Snapshot{
		AvailableIPs: []network.IPAddress{
			{Addr: "10.0.0.2", Family: network.FamilyIPv4},
		},
	}

	updated := performRequest(
		t,
		server.Handler(),
		http.MethodPatch,
		"/api/v1/proxy-groups/"+jsonNumberString(groupID),
		map[string]any{
			"enabled": false,
		},
		http.StatusOK,
		sessionCookie,
	)
	updatedItem, ok := updated.JSON["item"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected update payload: %#v", updated.JSON)
	}
	if updatedItem["effective_ip"] != "127.0.0.1" {
		t.Fatalf("unexpected preserved stale effective_ip: %#v", updatedItem)
	}
	if updatedItem["enabled"] != false {
		t.Fatalf("unexpected updated enabled: %#v", updatedItem)
	}
	if updatedItem["status"] != groupconfig.ProxyGroupStatusDisabled {
		t.Fatalf("unexpected disabled status: %#v", updatedItem)
	}
}

type staticSnapshotReader struct {
	snapshot network.Snapshot
}

func (r staticSnapshotReader) Current() network.Snapshot {
	return r.snapshot
}

type mutableSnapshotReader struct {
	snapshot network.Snapshot
}

func (r *mutableSnapshotReader) Current() network.Snapshot {
	if r == nil {
		return network.Snapshot{}
	}
	return r.snapshot
}

type recordingGroupRefresher struct {
	groupIDs []int64
}

func (r *recordingGroupRefresher) RefreshGroup(groupID int64) {
	r.groupIDs = append(r.groupIDs, groupID)
}

func (r *recordingGroupRefresher) calls() []int64 {
	return append([]int64(nil), r.groupIDs...)
}

func (r *recordingGroupRefresher) reset() {
	r.groupIDs = nil
}

type recordingTunnelRuntimeStatusReader struct {
	issues map[int64]string
}

func (r *recordingTunnelRuntimeStatusReader) TunnelRuntimeIssues() map[int64]string {
	if r == nil || len(r.issues) == 0 {
		return nil
	}
	issues := make(map[int64]string, len(r.issues))
	for tunnelID, reason := range r.issues {
		issues[tunnelID] = reason
	}
	return issues
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func insertProxyGroup(t *testing.T, store *storage.SQL, id int64, name, tokenID, tokenHash, effectiveIP string, enabled bool) {
	t.Helper()
	now := time.Now().UTC().Format(storage.TimestampLayout)
	if _, err := store.Exec(
		`INSERT INTO proxy_groups (id, name, client_id, client_secret_hash, effective_ip, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id,
		name,
		tokenID,
		tokenHash,
		effectiveIP,
		boolToInt(enabled),
		now,
		now,
	); err != nil {
		t.Fatalf("insert proxy group: %v", err)
	}
}

func insertTunnel(t *testing.T, store *storage.SQL, id int64, groupID int64, name, protocol string, remoteStart, remoteEnd int64, enabled bool) {
	t.Helper()
	now := time.Now().UTC().Format(storage.TimestampLayout)
	remoteType := "single"
	if remoteStart != remoteEnd {
		remoteType = "range"
	}
	if _, err := store.Exec(
		`INSERT INTO tunnels (id, group_id, name, protocol, remote_type, remote_start, remote_end, local_host, local_start, local_end, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, '127.0.0.1', ?, ?, ?, ?, ?)`,
		id,
		groupID,
		name,
		protocol,
		remoteType,
		remoteStart,
		remoteEnd,
		8080,
		8080+(remoteEnd-remoteStart),
		boolToInt(enabled),
		now,
		now,
	); err != nil {
		t.Fatalf("insert tunnel: %v", err)
	}
}
