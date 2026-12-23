package api

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/api/groupconfig"
	authn "github.com/zightch/frp/frps/internal/auth"
)

func TestAuthInitializationLoginAndSessionEndpoints(t *testing.T) {
	store := newTestStore(t)
	authPath := filepath.Join(t.TempDir(), "auth.json")
	manager, err := authn.NewManager(authn.Options{
		Path:          authPath,
		WatchInterval: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("new auth manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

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

	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected index status: %d", recorder.Code)
	}
	if body := recorder.Body.String(); !bytes.Contains([]byte(body), []byte("frps 管理面改造中")) {
		t.Fatalf("unexpected index body: %s", body)
	}

	state := performJSONRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/auth/state",
		nil,
		http.StatusOK,
	)
	if state["initialized"] != false {
		t.Fatalf("unexpected initialization state: %#v", state)
	}
	if state["authenticated"] != false {
		t.Fatalf("unexpected authentication state before init: %#v", state)
	}

	performJSONRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/proxy-groups",
		nil,
		http.StatusConflict,
	)

	initResponse := performJSONRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/auth/init",
		map[string]any{
			"key_hash": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		},
		http.StatusCreated,
	)
	if initResponse["initialized"] != true {
		t.Fatalf("unexpected init response: %#v", initResponse)
	}

	rawAuth, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatalf("read auth file: %v", err)
	}
	if string(rawAuth) != `{"key_hash":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}` {
		t.Fatalf("unexpected auth.json content: %s", rawAuth)
	}

	stateAfterInit := performJSONRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/auth/state",
		nil,
		http.StatusOK,
	)
	if stateAfterInit["initialized"] != true {
		t.Fatalf("unexpected state after init: %#v", stateAfterInit)
	}
	if stateAfterInit["authenticated"] != false {
		t.Fatalf("unexpected authentication state after init: %#v", stateAfterInit)
	}

	performJSONRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/auth/init",
		map[string]any{
			"key_hash": "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210",
		},
		http.StatusConflict,
	)

	challenge := performJSONRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/auth/challenge",
		nil,
		http.StatusOK,
	)
	if len(challenge["challenge_id"].(string)) == 0 || len(challenge["salt"].(string)) == 0 {
		t.Fatalf("challenge payload must include identifiers: %#v", challenge)
	}
	if len(challenge["expires_at"].(string)) == 0 {
		t.Fatalf("challenge payload must include expires_at: %#v", challenge)
	}

	login := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/auth/login",
		map[string]any{
			"challenge_id": challenge["challenge_id"],
			"proof":        buildManagementProof("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", challenge["salt"].(string)),
		},
		http.StatusOK,
	)
	if login.JSON["authenticated"] != true {
		t.Fatalf("unexpected login response: %#v", login.JSON)
	}
	sessionCookie := findCookie(login.Cookies, managementSessionCookieName)
	if sessionCookie == nil {
		t.Fatal("login must set a management session cookie")
	}

	stateWithSession := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/auth/state",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if stateWithSession.JSON["authenticated"] != true {
		t.Fatalf("unexpected state with session: %#v", stateWithSession.JSON)
	}

	sessionState := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/auth/session",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if sessionState.JSON["authenticated"] != true {
		t.Fatalf("unexpected session payload: %#v", sessionState.JSON)
	}

	protected := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/proxy-groups",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	items, ok := protected.JSON["items"].([]any)
	if !ok || len(items) != 0 {
		t.Fatalf("unexpected protected payload: %#v", protected.JSON)
	}

	performJSONRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/proxy-groups",
		nil,
		http.StatusUnauthorized,
	)

	logout := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/auth/logout",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if logout.JSON["logged_out"] != true {
		t.Fatalf("unexpected logout payload: %#v", logout.JSON)
	}
	clearedCookie := findCookie(logout.Cookies, managementSessionCookieName)
	if clearedCookie == nil || clearedCookie.MaxAge != -1 {
		t.Fatalf("logout must clear the session cookie: %#v", logout.Cookies)
	}

	performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/auth/session",
		nil,
		http.StatusUnauthorized,
		sessionCookie,
	)
}

func TestAuthLoginRequiresExplicitTakeoverWhenAdministratorOccupied(t *testing.T) {
	store := newTestStore(t)
	authPath := filepath.Join(t.TempDir(), "auth.json")
	manager, err := authn.NewManager(authn.Options{
		Path:          authPath,
		WatchInterval: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("new auth manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})
	if err := manager.Initialize("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatalf("initialize auth manager: %v", err)
	}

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

	firstLogin := performManagementLogin(t, server.Handler(), "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	firstCookie := findCookie(firstLogin.Cookies, managementSessionCookieName)
	if firstCookie == nil {
		t.Fatal("first login must set a management session cookie")
	}

	occupied := performOccupiedManagementLogin(t, server.Handler(), "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if occupied.JSON["error_code"] != "management_admin_occupied" {
		t.Fatalf("unexpected occupied login payload: %#v", occupied.JSON)
	}

	details := occupied.JSON["details"].(map[string]any)
	takeover := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/auth/takeover",
		map[string]any{
			"pending_login_ticket": details["pending_login_ticket"],
			"observed_generation":  details["observed_generation"],
		},
		http.StatusOK,
	)
	secondCookie := findCookie(takeover.Cookies, managementSessionCookieName)
	if secondCookie == nil {
		t.Fatal("takeover must set a management session cookie")
	}

	performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/auth/session",
		nil,
		http.StatusUnauthorized,
		firstCookie,
	)
	performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/auth/session",
		nil,
		http.StatusOK,
		secondCookie,
	)
}

func TestAuthTakeoverPageBecomesStaleAfterAdministratorLogsOut(t *testing.T) {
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

	firstLogin := performManagementLogin(t, server.Handler(), "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	firstCookie := findCookie(firstLogin.Cookies, managementSessionCookieName)
	if firstCookie == nil {
		t.Fatal("first login must set a management session cookie")
	}

	occupied := performOccupiedManagementLogin(t, server.Handler(), "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	details := occupied.JSON["details"].(map[string]any)

	performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/auth/logout",
		nil,
		http.StatusOK,
		firstCookie,
	)

	stale := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/auth/takeover",
		map[string]any{
			"pending_login_ticket": details["pending_login_ticket"],
			"observed_generation":  details["observed_generation"],
		},
		http.StatusConflict,
	)
	if stale.JSON["error_code"] != "management_takeover_stale" {
		t.Fatalf("unexpected stale takeover payload: %#v", stale.JSON)
	}
	if stale.JSON["error"] != "页面已失效，请重新登录" {
		t.Fatalf("unexpected stale takeover message: %#v", stale.JSON)
	}

	relogin := performManagementLogin(t, server.Handler(), "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if relogin.JSON["authenticated"] != true {
		t.Fatalf("unexpected relogin payload: %#v", relogin.JSON)
	}
}

func TestAuthOnlyOneWaitingPageCanTakeOverObservedAdministrator(t *testing.T) {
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

	firstLogin := performManagementLogin(t, server.Handler(), "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	firstCookie := findCookie(firstLogin.Cookies, managementSessionCookieName)
	if firstCookie == nil {
		t.Fatal("first login must set a management session cookie")
	}

	waitingA := performOccupiedManagementLogin(t, server.Handler(), "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	waitingB := performOccupiedManagementLogin(t, server.Handler(), "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	detailsA := waitingA.JSON["details"].(map[string]any)
	detailsB := waitingB.JSON["details"].(map[string]any)

	takeoverA := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/auth/takeover",
		map[string]any{
			"pending_login_ticket": detailsA["pending_login_ticket"],
			"observed_generation":  detailsA["observed_generation"],
		},
		http.StatusOK,
	)
	secondCookie := findCookie(takeoverA.Cookies, managementSessionCookieName)
	if secondCookie == nil {
		t.Fatal("takeover must set a management session cookie")
	}

	stale := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/auth/takeover",
		map[string]any{
			"pending_login_ticket": detailsB["pending_login_ticket"],
			"observed_generation":  detailsB["observed_generation"],
		},
		http.StatusConflict,
	)
	if stale.JSON["error_code"] != "management_takeover_stale" {
		t.Fatalf("unexpected stale waiting page payload: %#v", stale.JSON)
	}

	performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/auth/session",
		nil,
		http.StatusUnauthorized,
		firstCookie,
	)
	performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/auth/session",
		nil,
		http.StatusOK,
		secondCookie,
	)
}

func TestAuthStateResetsAfterAuthFileDeletion(t *testing.T) {
	store := newTestStore(t)
	authPath := filepath.Join(t.TempDir(), "auth.json")
	manager, err := authn.NewManager(authn.Options{
		Path:          authPath,
		WatchInterval: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("new auth manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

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

	keyHash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := manager.Initialize(keyHash); err != nil {
		t.Fatalf("initialize auth manager: %v", err)
	}

	challenge, err := manager.IssueChallenge()
	if err != nil {
		t.Fatalf("issue challenge: %v", err)
	}

	_, token, err := manager.Login(challenge.ID, buildManagementProof(keyHash, challenge.Salt))
	if err != nil {
		t.Fatalf("login: %v", err)
	}

	sessionCookie := &http.Cookie{
		Name:  managementSessionCookieName,
		Value: token,
		Path:  "/",
	}

	if err := os.Remove(authPath); err != nil {
		t.Fatalf("remove auth file: %v", err)
	}

	resetObserved := false
	deadline := time.Now().Add(250 * time.Millisecond)
	for time.Now().Before(deadline) {
		state := performRequest(
			t,
			server.Handler(),
			http.MethodGet,
			"/api/v1/auth/state",
			nil,
			http.StatusOK,
			sessionCookie,
		)
		if state.JSON["initialized"] == false {
			if state.JSON["authenticated"] != false {
				t.Fatalf("unexpected auth state after deletion: %#v", state.JSON)
			}
			clearedCookie := findCookie(state.Cookies, managementSessionCookieName)
			if clearedCookie == nil || clearedCookie.MaxAge != -1 {
				t.Fatalf("state endpoint must clear stale management cookie after auth reset: %#v", state.Cookies)
			}
			resetObserved = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !resetObserved {
		t.Fatal("auth state did not reset after auth.json deletion")
	}

	protected := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/proxy-groups",
		nil,
		http.StatusConflict,
		sessionCookie,
	)
	clearedCookie := findCookie(protected.Cookies, managementSessionCookieName)
	if clearedCookie == nil || clearedCookie.MaxAge != -1 {
		t.Fatalf("protected endpoint must clear stale management cookie after auth reset: %#v", protected.Cookies)
	}

	reinit := performJSONRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/auth/init",
		map[string]any{
			"key_hash": "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210",
		},
		http.StatusCreated,
	)
	if reinit["initialized"] != true {
		t.Fatalf("unexpected re-init response: %#v", reinit)
	}
}

func TestManagementKeySmokeFlow(t *testing.T) {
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

	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	client := &http.Client{Jar: jar}

	state := performClientRequest(
		t,
		client,
		http.MethodGet,
		httpServer.URL+"/api/v1/auth/state",
		nil,
		http.StatusOK,
	)
	if state.JSON["initialized"] != false || state.JSON["authenticated"] != false {
		t.Fatalf("unexpected pre-init state: %#v", state.JSON)
	}

	performClientRequest(
		t,
		client,
		http.MethodGet,
		httpServer.URL+"/api/v1/proxy-groups",
		nil,
		http.StatusConflict,
	)

	managementSecret := "smoke-test-management-secret"
	keyHash := sha256Hex(managementSecret)

	initResult := performClientRequest(
		t,
		client,
		http.MethodPost,
		httpServer.URL+"/api/v1/auth/init",
		map[string]any{"key_hash": keyHash},
		http.StatusCreated,
	)
	if initResult.JSON["initialized"] != true {
		t.Fatalf("unexpected init response: %#v", initResult.JSON)
	}

	challenge := performClientRequest(
		t,
		client,
		http.MethodPost,
		httpServer.URL+"/api/v1/auth/challenge",
		nil,
		http.StatusOK,
	)
	challengeID, _ := challenge.JSON["challenge_id"].(string)
	salt, _ := challenge.JSON["salt"].(string)
	if challengeID == "" || salt == "" {
		t.Fatalf("challenge payload must include challenge_id and salt: %#v", challenge.JSON)
	}

	login := performClientRequest(
		t,
		client,
		http.MethodPost,
		httpServer.URL+"/api/v1/auth/login",
		map[string]any{
			"challenge_id": challengeID,
			"proof":        buildManagementProof(keyHash, salt),
		},
		http.StatusOK,
	)
	if login.JSON["authenticated"] != true {
		t.Fatalf("unexpected login response: %#v", login.JSON)
	}
	if findCookie(login.Cookies, managementSessionCookieName) == nil {
		t.Fatal("login must set a management session cookie")
	}

	session := performClientRequest(
		t,
		client,
		http.MethodGet,
		httpServer.URL+"/api/v1/auth/session",
		nil,
		http.StatusOK,
	)
	if session.JSON["authenticated"] != true {
		t.Fatalf("unexpected session response: %#v", session.JSON)
	}

	createdGroup := performClientRequest(
		t,
		client,
		http.MethodPost,
		httpServer.URL+"/api/v1/proxy-groups",
		map[string]any{
			"name":         "smoke-group",
			"effective_ip": "0.0.0.0",
			"enabled":      true,
		},
		http.StatusCreated,
	)
	item, ok := createdGroup.JSON["item"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected proxy group payload: %#v", createdGroup.JSON)
	}
	groupID, ok := item["id"].(float64)
	if !ok || int64(groupID) <= 0 {
		t.Fatalf("unexpected proxy group id: %#v", item)
	}
	key, ok := createdGroup.JSON["key"].(string)
	if !ok {
		t.Fatalf("expected proxy group key in response: %#v", createdGroup.JSON)
	}
	clientID, ok := item["client_id"].(string)
	if !ok {
		t.Fatalf("expected proxy group client_id in response item: %#v", createdGroup.JSON)
	}
	if !strings.HasPrefix(key, clientID) {
		t.Fatalf("expected key to start with client_id: %#v", createdGroup.JSON)
	}
	if len(key) != len(clientID)+64 {
		t.Fatalf("expected key to include a 64-char client_secret suffix: %#v", createdGroup.JSON)
	}
	if item["effective_ip"] != "0.0.0.0" {
		t.Fatalf("unexpected effective_ip in create response: %#v", item)
	}
	if item["status"] != groupconfig.ProxyGroupStatusEnabled {
		t.Fatalf("unexpected create status: %#v", item)
	}

	protected := performClientRequest(
		t,
		client,
		http.MethodGet,
		httpServer.URL+"/api/v1/proxy-groups",
		nil,
		http.StatusOK,
	)
	items, ok := protected.JSON["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("unexpected proxy groups payload after create: %#v", protected.JSON)
	}

	logout := performClientRequest(
		t,
		client,
		http.MethodPost,
		httpServer.URL+"/api/v1/auth/logout",
		nil,
		http.StatusOK,
	)
	if logout.JSON["logged_out"] != true {
		t.Fatalf("unexpected logout response: %#v", logout.JSON)
	}

	performClientRequest(
		t,
		client,
		http.MethodGet,
		httpServer.URL+"/api/v1/auth/session",
		nil,
		http.StatusUnauthorized,
	)
}
