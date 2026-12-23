package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	authn "github.com/zightch/frp/frps/internal/auth"
	"github.com/zightch/frp/frps/internal/dbschema"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/system/network"
	"github.com/zightch/frp/frps/internal/testdb"
)

func TestHealthEndpoint(t *testing.T) {
	server, err := NewServer(
		Options{
			Addr: "127.0.0.1:7080",
			Auth: newTestAuthManager(t, false),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status: %d", recorder.Code)
	}

	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if payload["status"] != "ok" {
		t.Fatalf("unexpected status payload: %#v", payload["status"])
	}
	if payload["service"] != "frps" {
		t.Fatalf("unexpected service payload: %#v", payload["service"])
	}
}

func newTestStore(t *testing.T) *storage.SQL {
	t.Helper()

	store, dbType := testdb.NewIsolatedStore(t, t.Name(), "api.sqlite")
	if err := dbschema.Ensure(context.Background(), store, dbType); err != nil {
		t.Fatalf("bootstrap api test schema: %v", err)
	}

	return store
}

func newTestWebUIDist(t *testing.T) string {
	t.Helper()

	distDir := filepath.Join(t.TempDir(), "dist")
	assetsDir := filepath.Join(distDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatalf("create webui dist dir: %v", err)
	}

	indexHTML := `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"></head><body><div id="app"></div><script type="module" src="./assets/app.js"></script></body></html>`
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte(indexHTML), 0o644); err != nil {
		t.Fatalf("write webui index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app.js"), []byte("console.log('webui-ok');"), 0o644); err != nil {
		t.Fatalf("write webui asset: %v", err)
	}

	return distDir
}

func newTestAuthManager(t *testing.T, initialize bool) *authn.Manager {
	t.Helper()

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
	if initialize {
		if err := manager.Initialize("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"); err != nil {
			t.Fatalf("initialize auth manager: %v", err)
		}
	}
	return manager
}

func authenticatedManagementCookie(t *testing.T, manager *authn.Manager) *http.Cookie {
	t.Helper()

	challenge, err := manager.IssueChallenge()
	if err != nil {
		t.Fatalf("issue challenge: %v", err)
	}

	_, token, err := manager.Login(
		challenge.ID,
		buildManagementProof(
			"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			challenge.Salt,
		),
	)
	if err != nil {
		t.Fatalf("login manager: %v", err)
	}

	return &http.Cookie{
		Name:  managementSessionCookieName,
		Value: token,
		Path:  "/",
	}
}

func performManagementLogin(t *testing.T, handler http.Handler, keyHash string) testResponse {
	t.Helper()

	challenge := performJSONRequest(
		t,
		handler,
		http.MethodPost,
		"/api/v1/auth/challenge",
		nil,
		http.StatusOK,
	)
	return performRequest(
		t,
		handler,
		http.MethodPost,
		"/api/v1/auth/login",
		map[string]any{
			"challenge_id": challenge["challenge_id"],
			"proof":        buildManagementProof(keyHash, challenge["salt"].(string)),
		},
		http.StatusOK,
	)
}

func performOccupiedManagementLogin(t *testing.T, handler http.Handler, keyHash string) testResponse {
	t.Helper()

	challenge := performJSONRequest(
		t,
		handler,
		http.MethodPost,
		"/api/v1/auth/challenge",
		nil,
		http.StatusOK,
	)
	return performRequest(
		t,
		handler,
		http.MethodPost,
		"/api/v1/auth/login",
		map[string]any{
			"challenge_id": challenge["challenge_id"],
			"proof":        buildManagementProof(keyHash, challenge["salt"].(string)),
		},
		http.StatusConflict,
	)
}

func jsonNumberString(value float64) string {
	return strconv.FormatInt(int64(value), 10)
}

type testResponse struct {
	JSON    map[string]any
	Cookies []*http.Cookie
}

func performRequest(
	t *testing.T,
	handler http.Handler,
	method string,
	target string,
	body any,
	wantStatus int,
	cookies ...*http.Cookie,
) testResponse {
	t.Helper()

	reader := requestBody(t, body)
	request := httptest.NewRequest(method, target, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != wantStatus {
		t.Fatalf("unexpected status for %s %s: got %d want %d body=%s", method, target, recorder.Code, wantStatus, recorder.Body.String())
	}

	return decodeTestResponse(t, recorder.Body.Bytes(), recorder.Result().Cookies())
}

func performJSONRequest(
	t *testing.T,
	handler http.Handler,
	method string,
	target string,
	body any,
	wantStatus int,
) map[string]any {
	t.Helper()
	return performRequest(t, handler, method, target, body, wantStatus).JSON
}

func performClientRequest(
	t *testing.T,
	client *http.Client,
	method string,
	target string,
	body any,
	wantStatus int,
) testResponse {
	t.Helper()

	reader := requestBody(t, body)
	request, err := http.NewRequest(method, target, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer response.Body.Close()

	rawBody, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}

	if response.StatusCode != wantStatus {
		t.Fatalf("unexpected status for %s %s: got %d want %d body=%s", method, target, response.StatusCode, wantStatus, string(rawBody))
	}

	return decodeTestResponse(t, rawBody, response.Cookies())
}

func requestBody(t *testing.T, body any) io.Reader {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}

	return reader
}

func decodeTestResponse(t *testing.T, rawBody []byte, cookies []*http.Cookie) testResponse {
	t.Helper()
	result := testResponse{JSON: map[string]any{}, Cookies: cookies}
	if len(rawBody) == 0 {
		return result
	}

	if err := json.Unmarshal(rawBody, &result.JSON); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return result
}

func buildManagementProof(keyHash, salt string) string {
	sum := sha256.Sum256([]byte(keyHash + salt))
	return hex.EncodeToString(sum[:])
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func loopbackNetwork() staticSnapshotReader {
	return staticSnapshotReader{snapshot: network.Snapshot{
		AvailableIPs: []network.IPAddress{{Addr: "127.0.0.1", Family: network.FamilyIPv4}},
	}}
}

func newManagementTestServer(t *testing.T, store *storage.SQL, opts Options) (*Server, *http.Cookie) {
	t.Helper()
	opts.Addr = "127.0.0.1:7080"
	opts.Store = store
	opts.Auth = newTestAuthManager(t, true)
	server, err := NewServer(opts, slog.New(slog.NewTextHandler(io.Discard, nil)), "test")
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	return server, authenticatedManagementCookie(t, opts.Auth)
}
