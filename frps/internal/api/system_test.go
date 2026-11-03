package api

import (
	"io"
	"log/slog"
	"net/http"
	"os"
	"testing"
)

func TestSystemInfoRequiresManagementSession(t *testing.T) {
	store := newTestStore(t)
	manager := newTestAuthManager(t, true)

	server, err := NewServer(
		Options{
			Addr:  "127.0.0.1:7080",
			Store: store,
			Auth:  manager,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	performRequest(t, server.Handler(), http.MethodGet, "/api/v1/system/info", nil, http.StatusUnauthorized)
}

func TestSystemInfoReportsProcessID(t *testing.T) {
	store := newTestStore(t)
	manager := newTestAuthManager(t, true)

	server, err := NewServer(
		Options{
			Addr:  "127.0.0.1:7080",
			Store: store,
			Auth:  manager,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	result := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/system/info",
		nil,
		http.StatusOK,
		authenticatedManagementCookie(t, manager),
	)
	pid, ok := result.JSON["pid"].(float64)
	if !ok || int(pid) != os.Getpid() {
		t.Fatalf("unexpected pid in system info: %#v", result.JSON)
	}
}
