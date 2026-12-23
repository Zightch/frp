package api

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestWebUIHandlerServesStaticFilesAndSPAFallback(t *testing.T) {
	server, err := NewServer(
		Options{
			Addr:         "127.0.0.1:7080",
			Auth:         newTestAuthManager(t, false),
			WebUIDistDir: newTestWebUIDist(t),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	indexRecorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(indexRecorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if indexRecorder.Code != http.StatusOK {
		t.Fatalf("unexpected index status: %d body=%s", indexRecorder.Code, indexRecorder.Body.String())
	}
	if !bytes.Contains(indexRecorder.Body.Bytes(), []byte(`<div id="app"></div>`)) {
		t.Fatalf("unexpected index body: %s", indexRecorder.Body.String())
	}

	assetRecorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(assetRecorder, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if assetRecorder.Code != http.StatusOK {
		t.Fatalf("unexpected asset status: %d body=%s", assetRecorder.Code, assetRecorder.Body.String())
	}
	if assetRecorder.Body.String() != "console.log('webui-ok');" {
		t.Fatalf("unexpected asset body: %s", assetRecorder.Body.String())
	}

	spaRecorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(spaRecorder, httptest.NewRequest(http.MethodGet, "/login", nil))
	if spaRecorder.Code != http.StatusOK {
		t.Fatalf("unexpected spa status: %d body=%s", spaRecorder.Code, spaRecorder.Body.String())
	}
	if !bytes.Contains(spaRecorder.Body.Bytes(), []byte(`<div id="app"></div>`)) {
		t.Fatalf("unexpected spa body: %s", spaRecorder.Body.String())
	}

	missingAssetRecorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(missingAssetRecorder, httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil))
	if missingAssetRecorder.Code != http.StatusNotFound {
		t.Fatalf("unexpected missing asset status: %d body=%s", missingAssetRecorder.Code, missingAssetRecorder.Body.String())
	}
}

func TestWebUIHandlerSupportsConfiguredPathPrefix(t *testing.T) {
	server, err := NewServer(
		Options{
			Addr:            "127.0.0.1:7080",
			Auth:            newTestAuthManager(t, false),
			WebUIDistDir:    newTestWebUIDist(t),
			WebUIPathPrefix: "/ops/frps",
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	rootRecorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(rootRecorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if rootRecorder.Code != http.StatusTemporaryRedirect {
		t.Fatalf("unexpected root redirect status: %d body=%s", rootRecorder.Code, rootRecorder.Body.String())
	}
	if location := rootRecorder.Header().Get("Location"); location != "/ops/frps/" {
		t.Fatalf("unexpected root redirect location: %q", location)
	}

	indexRecorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(indexRecorder, httptest.NewRequest(http.MethodGet, "/ops/frps/", nil))
	if indexRecorder.Code != http.StatusOK {
		t.Fatalf("unexpected prefixed index status: %d body=%s", indexRecorder.Code, indexRecorder.Body.String())
	}
	if !bytes.Contains(indexRecorder.Body.Bytes(), []byte(`<base href="/ops/frps/">`)) {
		t.Fatalf("expected prefixed base href in body: %s", indexRecorder.Body.String())
	}
	if !bytes.Contains(indexRecorder.Body.Bytes(), []byte(`window.__FRPS_WEBUI_BASE_PATH__="/ops/frps"`)) {
		t.Fatalf("expected prefixed runtime config in body: %s", indexRecorder.Body.String())
	}

	assetRecorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(assetRecorder, httptest.NewRequest(http.MethodGet, "/ops/frps/assets/app.js", nil))
	if assetRecorder.Code != http.StatusOK {
		t.Fatalf("unexpected prefixed asset status: %d body=%s", assetRecorder.Code, assetRecorder.Body.String())
	}
	if assetRecorder.Body.String() != "console.log('webui-ok');" {
		t.Fatalf("unexpected prefixed asset body: %s", assetRecorder.Body.String())
	}

	spaRecorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(spaRecorder, httptest.NewRequest(http.MethodGet, "/ops/frps/login", nil))
	if spaRecorder.Code != http.StatusOK {
		t.Fatalf("unexpected prefixed spa status: %d body=%s", spaRecorder.Code, spaRecorder.Body.String())
	}
	if !bytes.Contains(spaRecorder.Body.Bytes(), []byte(`<div id="app"></div>`)) {
		t.Fatalf("unexpected prefixed spa body: %s", spaRecorder.Body.String())
	}

	rootWebUIRecorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(rootWebUIRecorder, httptest.NewRequest(http.MethodGet, "/login", nil))
	if rootWebUIRecorder.Code != http.StatusNotFound {
		t.Fatalf("unexpected unprefixed webui status: %d body=%s", rootWebUIRecorder.Code, rootWebUIRecorder.Body.String())
	}

	prefixedState := performJSONRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/ops/frps/api/v1/auth/state",
		nil,
		http.StatusOK,
	)
	if prefixedState["initialized"] != false {
		t.Fatalf("unexpected prefixed auth state: %#v", prefixedState)
	}

	rootState := performJSONRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/auth/state",
		nil,
		http.StatusOK,
	)
	if rootState["initialized"] != false {
		t.Fatalf("unexpected root auth state: %#v", rootState)
	}
}

func TestNewServerFallsBackWhenWebUIDistDirMissing(t *testing.T) {
	server, err := NewServer(
		Options{
			Addr:         "127.0.0.1:7080",
			Auth:         newTestAuthManager(t, false),
			WebUIDistDir: filepath.Join(t.TempDir(), "missing-dist"),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected placeholder status: %d body=%s", recorder.Code, recorder.Body.String())
	}
	if !bytes.Contains(recorder.Body.Bytes(), []byte("frps 管理面改造中")) {
		t.Fatalf("unexpected placeholder body: %s", recorder.Body.String())
	}
}

func TestNewServerFallsBackWhenWebUIIndexMissing(t *testing.T) {
	distDir := filepath.Join(t.TempDir(), "dist")
	if err := os.MkdirAll(filepath.Join(distDir, "assets"), 0o755); err != nil {
		t.Fatalf("create dist dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "assets", "app.js"), []byte("console.log('webui-ok');"), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	server, err := NewServer(
		Options{
			Addr:         "127.0.0.1:7080",
			Auth:         newTestAuthManager(t, false),
			WebUIDistDir: distDir,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected placeholder status: %d body=%s", recorder.Code, recorder.Body.String())
	}
	if !bytes.Contains(recorder.Body.Bytes(), []byte("frps 管理面改造中")) {
		t.Fatalf("unexpected placeholder body: %s", recorder.Body.String())
	}
}

func TestNewServerRejectsInvalidWebUIDistPath(t *testing.T) {
	distPath := filepath.Join(t.TempDir(), "webui-dist.txt")
	if err := os.WriteFile(distPath, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("write dist file: %v", err)
	}

	_, err := NewServer(
		Options{
			Addr:         "127.0.0.1:7080",
			Auth:         newTestAuthManager(t, false),
			WebUIDistDir: distPath,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err == nil {
		t.Fatal("expected invalid webui dist path to fail")
	}
}

func TestWebUIHandlerInjectsBaseBeforeAssetReferences(t *testing.T) {
	server, err := NewServer(
		Options{
			Addr:         "127.0.0.1:7080",
			Auth:         newTestAuthManager(t, false),
			WebUIDistDir: newTestWebUIDist(t),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/settings/timeouts", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected deep link status: %d body=%s", recorder.Code, recorder.Body.String())
	}

	body := recorder.Body.Bytes()
	baseIndex := bytes.Index(body, []byte(`<base href="/">`))
	assetIndex := bytes.Index(body, []byte(`./assets/app.js`))
	if baseIndex < 0 {
		t.Fatalf("expected base href in body: %s", body)
	}
	if assetIndex < 0 {
		t.Fatalf("expected asset reference in body: %s", body)
	}
	if baseIndex > assetIndex {
		t.Fatalf("expected base href before asset reference, base=%d asset=%d", baseIndex, assetIndex)
	}
}
