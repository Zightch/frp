package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	apisettings "github.com/zightch/frp/frps/internal/api/settings"
	"github.com/zightch/frp/frps/internal/settings/entrycerts"
	"github.com/zightch/frp/frps/internal/tlscerts"
)

func TestEntryCertificatesSettingsPathUsesCanonicalFrpcTLSUsageType(t *testing.T) {
	server, sessionCookie, _ := newEntryCertificatesTestServer(t)
	leafID := createBindableEntryCertificateAsset(t, server, sessionCookie, "entry.example.com")

	bound := bindEntryCertificate(t, server, sessionCookie, "frpc_tls", leafID, http.StatusOK)
	if bound["usage_type"] != "frpc_tls" {
		t.Fatalf("unexpected bind response: %#v", bound)
	}

	items := listEntryCertificateUsages(t, server, sessionCookie)
	webUIItem := findEntryCertificateUsage(t, items, "webui_https")
	frpcItem := findEntryCertificateUsage(t, items, "frpc_tls")

	if webUIItem["status"] != "unbound" {
		t.Fatalf("unexpected webui https item: %#v", webUIItem)
	}
	assertEntryCertificateUsageHasBinding(t, frpcItem, leafID)
}

func TestEntryCertificatesBindMultipleCertificates(t *testing.T) {
	server, sessionCookie, runtime := newEntryCertificatesTestServer(t)
	firstID := createBindableEntryCertificateAsset(t, server, sessionCookie, "first.example.com")
	secondID := createBindableEntryCertificateAsset(t, server, sessionCookie, "second.example.com")

	bindEntryCertificate(t, server, sessionCookie, "frpc_tls", firstID, http.StatusOK)
	bindEntryCertificate(t, server, sessionCookie, "frpc_tls", secondID, http.StatusOK)
	bindEntryCertificate(t, server, sessionCookie, "frpc_tls", secondID, http.StatusConflict)

	frpcItem := findEntryCertificateUsage(t, listEntryCertificateUsages(t, server, sessionCookie), "frpc_tls")
	if frpcItem["status"] != "enabled" {
		t.Fatalf("unexpected usage status: %#v", frpcItem)
	}

	bindings := frpcItem["bindings"].([]any)
	if len(bindings) != 2 {
		t.Fatalf("unexpected binding count: %#v", bindings)
	}

	newest := bindings[0].(map[string]any)
	if newest["asset_id"] != float64(secondID) {
		t.Fatalf("expected newest binding first: %#v", bindings)
	}
	if newest["is_default"] != true {
		t.Fatalf("expected newest binding to be the default: %#v", newest)
	}
	if names := newest["effective_names"].([]any); len(names) != 1 || names[0] != "second.example.com" {
		t.Fatalf("unexpected effective names: %#v", newest)
	}

	if runtime.configureCount == 0 {
		t.Fatal("expected control tls to be configured")
	}

	removed := performRequest(
		t,
		server.Handler(),
		http.MethodDelete,
		apisettings.EntryCertificatesPath+"/frpc_tls/"+itoa(firstID),
		nil,
		http.StatusOK,
		sessionCookie,
	)
	remaining := removed.JSON["item"].(map[string]any)["bindings"].([]any)
	if len(remaining) != 1 {
		t.Fatalf("expected one binding left: %#v", remaining)
	}

	performRequest(
		t,
		server.Handler(),
		http.MethodDelete,
		apisettings.EntryCertificatesPath+"/frpc_tls/"+itoa(firstID),
		nil,
		http.StatusNotFound,
		sessionCookie,
	)

	cleared := performRequest(
		t,
		server.Handler(),
		http.MethodDelete,
		apisettings.EntryCertificatesPath+"/frpc_tls",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	clearedItem := cleared.JSON["item"].(map[string]any)
	if clearedItem["status"] != "unbound" {
		t.Fatalf("unexpected cleared status: %#v", clearedItem)
	}
	if len(clearedItem["bindings"].([]any)) != 0 {
		t.Fatalf("expected empty bindings: %#v", clearedItem)
	}
	if runtime.clearCount == 0 {
		t.Fatal("expected control tls to be cleared")
	}
}

func TestEntryCertificatesRevalidateAppliesOnlyChanges(t *testing.T) {
	store := newTestStore(t)
	manager := newTestAuthManager(t, true)
	runtime := &recordingControlTLSRuntime{}

	server, err := NewServer(
		Options{
			Addr:              "127.0.0.1:7080",
			Store:             store,
			Auth:              manager,
			ControlTLSRuntime: runtime,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	sessionCookie := authenticatedManagementCookie(t, manager)

	firstID := createBindableEntryCertificateAsset(t, server, sessionCookie, "first.example.com")
	bindEntryCertificate(t, server, sessionCookie, "frpc_tls", firstID, http.StatusOK)
	if runtime.configureCount != 1 {
		t.Fatalf("expected one control tls apply, got %d", runtime.configureCount)
	}

	if err := server.RevalidateEntryCertificates(context.Background()); err != nil {
		t.Fatalf("revalidate unchanged set: %v", err)
	}
	if runtime.configureCount != 1 {
		t.Fatalf("unchanged set must not be reapplied, got %d applies", runtime.configureCount)
	}

	secondID := createBindableEntryCertificateAsset(t, server, sessionCookie, "second.example.com")
	service := entrycerts.NewService(store, entrycerts.ServiceOptions{})
	if _, err := service.AddBinding(context.Background(), entrycerts.UsageTypeFrpcTLS, secondID); err != nil {
		t.Fatalf("bind second certificate outside the api path: %v", err)
	}

	if err := server.RevalidateEntryCertificates(context.Background()); err != nil {
		t.Fatalf("revalidate changed set: %v", err)
	}
	if runtime.configureCount != 2 {
		t.Fatalf("changed set must be applied once, got %d applies", runtime.configureCount)
	}
}

func TestEntryCertificatesLegacyPathReturnsNotFound(t *testing.T) {
	server, sessionCookie, _ := newEntryCertificatesTestServer(t)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/certificate-usages", nil)
	request.AddCookie(sessionCookie)

	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("unexpected legacy path status: got %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func newEntryCertificatesTestServer(t *testing.T) (*Server, *http.Cookie, *recordingControlTLSRuntime) {
	t.Helper()

	store := newTestStore(t)
	manager := newTestAuthManager(t, true)
	runtime := &recordingControlTLSRuntime{}

	server, err := NewServer(
		Options{
			Addr:              "127.0.0.1:7080",
			Store:             store,
			Auth:              manager,
			ControlTLSRuntime: runtime,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	return server, authenticatedManagementCookie(t, manager), runtime
}

func createBindableEntryCertificateAsset(t *testing.T, server *Server, sessionCookie *http.Cookie, dnsName string) int64 {
	t.Helper()

	root := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/generate",
		map[string]any{
			"name":          "entry-root-ca-" + dnsName,
			"asset_type":    "ca",
			"common_name":   "Entry Root CA",
			"validity_days": 365,
		},
		http.StatusCreated,
		sessionCookie,
	)
	rootID := int64(root.JSON["item"].(map[string]any)["id"].(float64))

	leaf := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/generate",
		map[string]any{
			"name":            "entry-leaf-cert-" + dnsName,
			"asset_type":      "certificate",
			"issuer_asset_id": rootID,
			"common_name":     dnsName,
			"validity_days":   90,
			"dns_names":       []string{dnsName},
		},
		http.StatusCreated,
		sessionCookie,
	)
	return int64(leaf.JSON["item"].(map[string]any)["id"].(float64))
}

func bindEntryCertificate(t *testing.T, server *Server, sessionCookie *http.Cookie, usageType string, assetID int64, wantStatus int) map[string]any {
	t.Helper()

	response := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		apisettings.EntryCertificatesPath+"/"+usageType,
		map[string]any{"asset_id": assetID},
		wantStatus,
		sessionCookie,
	)
	if wantStatus != http.StatusOK {
		return nil
	}
	return response.JSON["item"].(map[string]any)
}

func listEntryCertificateUsages(t *testing.T, server *Server, sessionCookie *http.Cookie) []any {
	t.Helper()

	listed := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		apisettings.EntryCertificatesPath,
		nil,
		http.StatusOK,
		sessionCookie,
	)
	return listed.JSON["items"].([]any)
}

func findEntryCertificateUsage(t *testing.T, items []any, usageType string) map[string]any {
	t.Helper()

	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if item["usage_type"] == usageType {
			return item
		}
	}
	t.Fatalf("entry certificate %q not found in %#v", usageType, items)
	return nil
}

func assertEntryCertificateUsageHasBinding(t *testing.T, item map[string]any, assetID int64) {
	t.Helper()

	if item["status"] != "enabled" {
		t.Fatalf("unexpected entry certificate status: %#v", item)
	}

	bindings := item["bindings"].([]any)
	if len(bindings) != 1 {
		t.Fatalf("unexpected binding count: %#v", bindings)
	}
	binding := bindings[0].(map[string]any)
	if binding["asset_id"] != float64(assetID) {
		t.Fatalf("unexpected asset binding: %#v", binding)
	}
	if binding["status"] != "enabled" {
		t.Fatalf("unexpected binding status: %#v", binding)
	}
	if binding["is_default"] != true {
		t.Fatalf("unexpected default flag: %#v", binding)
	}
}

func itoa(value int64) string {
	return strconv.FormatInt(value, 10)
}

type recordingControlTLSRuntime struct {
	configureCount int
	clearCount     int
}

func (r *recordingControlTLSRuntime) ConfigureControlTLS(entries []tlscerts.Entry) error {
	if len(entries) == 0 {
		return nil
	}
	r.configureCount++
	return nil
}

func (r *recordingControlTLSRuntime) ClearControlTLS() error {
	r.clearCount++
	return nil
}
