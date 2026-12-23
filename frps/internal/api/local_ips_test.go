package api

import (
	"net/http"
	"testing"

	"github.com/zightch/frp/frps/internal/system/network"
)

func TestLocalIPsEndpoint(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{
		Network: staticSnapshotReader{
			snapshot: network.Snapshot{
				AvailableIPs: []network.IPAddress{
					{Addr: "127.0.0.1", Family: network.FamilyIPv4},
					{Addr: "::1", Family: network.FamilyIPv6},
					{Addr: "192.168.1.1", Family: network.FamilyIPv4},
				},
			},
		},
	})

	result := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/local-ips",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	ipItems, ok := result.JSON["items"].([]any)
	if !ok {
		t.Fatalf("unexpected local-ips payload: %#v", result.JSON)
	}

	if len(ipItems) != 6 {
		t.Fatalf("expected 6 items (any + 2 special + 3 local), got %d: %#v", len(ipItems), ipItems)
	}

	first, ok := ipItems[0].(map[string]any)
	if !ok || first["addr"] != "any" || first["family"] != "any" {
		t.Fatalf("expected first item to be any dual-stack, got: %#v", first)
	}
	second, ok := ipItems[1].(map[string]any)
	if !ok || second["addr"] != "0.0.0.0" || second["family"] != "ipv4" {
		t.Fatalf("expected second item to be 0.0.0.0 ipv4, got: %#v", second)
	}
	third, ok := ipItems[2].(map[string]any)
	if !ok || third["addr"] != "::" || third["family"] != "ipv6" {
		t.Fatalf("expected third item to be :: ipv6, got: %#v", third)
	}

	performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/local-ips",
		nil,
		http.StatusMethodNotAllowed,
		sessionCookie,
	)
}

func TestLocalIPsEndpointReturnsUnavailableWithoutSnapshot(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})

	performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/local-ips",
		nil,
		http.StatusServiceUnavailable,
		sessionCookie,
	)
}
