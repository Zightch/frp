package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	apicertassets "github.com/zightch/frp/frps/internal/api/certassets"
	apid "github.com/zightch/frp/frps/internal/api/diagnostics"
	"github.com/zightch/frp/frps/internal/api/groupconfig"
	"github.com/zightch/frp/frps/internal/api/httpx"
	apiratepolicy "github.com/zightch/frp/frps/internal/api/ratepolicy"
	apisettings "github.com/zightch/frp/frps/internal/api/settings"
	authn "github.com/zightch/frp/frps/internal/auth"
	"github.com/zightch/frp/frps/internal/config"
	"github.com/zightch/frp/frps/internal/diagnostics"
	"github.com/zightch/frp/frps/internal/settings/timeouts"
	"github.com/zightch/frp/frps/internal/settings/udplimits"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/system/network"
	"github.com/zightch/frp/frps/internal/testhooks"
	"github.com/zightch/frp/frps/internal/tlscerts"
)

type Options struct {
	UDPLimits         *udplimits.Service
	Addr              string
	Timeouts          *timeouts.Provider
	Store             *storage.SQL
	Network           network.SnapshotReader
	RuntimeRefresher  httpx.GroupRuntimeRefresher
	RuntimeStatus     httpx.TunnelRuntimeStatusReader
	Auth              *authn.Manager
	WebUIDistDir      string
	WebUIPathPrefix   string
	ControlTLSRuntime ControlTLSRuntime
	TimeoutSettings   *timeouts.Service
	Diagnostics       *diagnostics.Service
}

type ControlTLSRuntime interface {
	ConfigureControlTLS(entries []tlscerts.Entry) error
	ClearControlTLS() error
}

type Server struct {
	logger     *slog.Logger
	startedAt  time.Time
	version    string
	auth       *authn.Manager
	webui      http.Handler
	webuiPath  string
	handler    http.Handler
	addr       string
	timeouts   *timeouts.Provider
	controlTLS ControlTLSRuntime

	entryCertificates *apisettings.Service

	mu      sync.RWMutex
	visible bool

	activeServer   *http.Server
	activeListener net.Listener
	reloadCh       chan struct{}
	shutdownCh     chan struct{}
	closeOnce      sync.Once

	webuiTLSMu        sync.RWMutex
	webuiHTTPSEnabled bool
	webuiTLSEntries   []tlscerts.Entry
}

func NewServer(options Options, logger *slog.Logger, version string) (*Server, error) {
	webuiPathPrefix, err := config.NormalizeWebUIPathPrefix(options.WebUIPathPrefix)
	if err != nil {
		return nil, fmt.Errorf("normalize webui path prefix: %w", err)
	}

	webuiHandler, fallbackReason, err := newWebUIHandler(options.WebUIDistDir, webuiPathPrefix)
	if err != nil {
		return nil, fmt.Errorf("init webui handler: %w", err)
	}
	if fallbackReason != "" && logger != nil {
		logger.Warn(
			"webui dist unavailable; serving placeholder page",
			"dist_dir", options.WebUIDistDir,
			"reason", fallbackReason,
		)
	}

	srv := &Server{
		logger:     logger,
		startedAt:  time.Now().UTC(),
		version:    version,
		auth:       options.Auth,
		webui:      webuiHandler,
		webuiPath:  webuiPathPrefix,
		addr:       options.Addr,
		timeouts:   options.Timeouts,
		controlTLS: options.ControlTLSRuntime,
		reloadCh:   make(chan struct{}, 1),
		shutdownCh: make(chan struct{}),
	}

	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/healthz", srv.handleHealth)
	apiMux.HandleFunc("/readyz", srv.handleHealth)
	apiMux.HandleFunc("/api/v1/healthz", srv.handleHealth)
	apiMux.HandleFunc("/api/v1/auth/state", srv.handleAuthState)
	apiMux.HandleFunc("/api/v1/auth/init", srv.handleAuthInit)
	apiMux.HandleFunc("/api/v1/auth/challenge", srv.handleAuthChallenge)
	apiMux.HandleFunc("/api/v1/auth/login", srv.handleAuthLogin)
	apiMux.HandleFunc("/api/v1/auth/takeover", srv.handleAuthTakeover)
	apiMux.HandleFunc("/api/v1/auth/session", srv.handleAuthSession)
	apiMux.HandleFunc("/api/v1/auth/logout", srv.handleAuthLogout)
	apiMux.HandleFunc("/api/v1/system/info", srv.handleSystemInfo)

	ratePolicyService := apiratepolicy.NewService(apiratepolicy.Options{
		Store:            options.Store,
		RuntimeRefresher: options.RuntimeRefresher,
	})

	var bindingCleaner groupconfig.BindingCleaner
	if ratePolicyService != nil {
		bindingCleaner = ratePolicyService
	}
	var bindingChecker groupconfig.BindingChecker
	if ratePolicyService != nil {
		bindingChecker = ratePolicyService
	}
	groupConfigService := groupconfig.NewService(groupconfig.Options{
		Store:            options.Store,
		Network:          options.Network,
		RuntimeRefresher: options.RuntimeRefresher,
		RuntimeStatus:    options.RuntimeStatus,
		BindingCleaner:   bindingCleaner,
		BindingChecker:   bindingChecker,
	})
	groupconfig.NewHandler(groupConfigService, srv.requireManagementSession).RegisterRoutes(apiMux)

	apiratepolicy.NewHandler(ratePolicyService, srv.requireManagementSession).RegisterRoutes(apiMux)

	certificateAssetService := apicertassets.NewService(apicertassets.Options{
		Store: options.Store,
	})
	apicertassets.NewHandler(certificateAssetService, srv.requireManagementSession).RegisterRoutes(apiMux)

	entryCertificateService := apisettings.NewService(apisettings.Options{
		Store:   options.Store,
		Runtime: srv,
	})
	srv.entryCertificates = entryCertificateService
	apisettings.NewHandler(entryCertificateService, srv.requireManagementSession).RegisterRoutes(apiMux)

	apisettings.RegisterUDPLimits(apiMux, options.UDPLimits, srv.requireManagementSession)
	timeoutSettingsService := apisettings.NewTimeoutsService(apisettings.TimeoutsOptions{
		Service: options.TimeoutSettings,
	})
	apisettings.NewTimeoutsHandler(timeoutSettingsService, srv.requireManagementSession).RegisterRoutes(apiMux)

	if options.Diagnostics != nil {
		apid.NewHandler(options.Diagnostics, srv.requireManagementSession).RegisterRoutes(apiMux)
	}

	srv.handler = srv.loggingMiddleware(newAPIWebUIHandler(apiMux, srv.webui, webuiPathPrefix))

	return srv, nil
}

type apiWebUIHandler struct {
	api             http.Handler
	webui           http.Handler
	webuiPathPrefix string
}

func newAPIWebUIHandler(apiHandler http.Handler, webuiHandler http.Handler, webuiPathPrefix string) http.Handler {
	return &apiWebUIHandler{
		api:             apiHandler,
		webui:           webuiHandler,
		webuiPathPrefix: webuiPathPrefix,
	}
}

func (h *apiWebUIHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	requestPath := request.URL.Path
	if requestPath == "" {
		requestPath = "/"
	}

	if h.webuiPathPrefix == "" {
		if isAPIPath(requestPath) {
			h.api.ServeHTTP(writer, request)
			return
		}
		h.webui.ServeHTTP(writer, request)
		return
	}

	if isAPIPath(requestPath) {
		h.api.ServeHTTP(writer, request)
		return
	}

	if requestPath == "/" || requestPath == h.webuiPathPrefix {
		http.Redirect(writer, request, h.webuiPathPrefix+"/", http.StatusTemporaryRedirect)
		return
	}

	if requestPath == h.webuiPathPrefix+"/" || strings.HasPrefix(requestPath, h.webuiPathPrefix+"/") {
		strippedRequest := request.Clone(request.Context())
		strippedPath := strings.TrimPrefix(requestPath, h.webuiPathPrefix)
		if strippedPath == "" {
			strippedPath = "/"
		}
		strippedRequest.URL.Path = strippedPath
		if request.URL.RawPath != "" {
			strippedRequest.URL.RawPath = strings.TrimPrefix(request.URL.RawPath, h.webuiPathPrefix)
		}

		if isAPIPath(strippedPath) {
			h.api.ServeHTTP(writer, strippedRequest)
			return
		}
		h.webui.ServeHTTP(writer, strippedRequest)
		return
	}

	http.NotFound(writer, request)
}

func isAPIPath(path string) bool {
	switch {
	case path == "/healthz", path == "/readyz", path == "/api/v1/healthz":
		return true
	case path == "/api/v1/auth/state",
		path == "/api/v1/auth/init",
		path == "/api/v1/auth/challenge",
		path == "/api/v1/auth/login",
		path == "/api/v1/auth/takeover",
		path == "/api/v1/auth/session",
		path == "/api/v1/auth/logout",
		path == "/api/v1/rate-policies",
		path == apisettings.EntryCertificatesPath,
		path == "/api/v1/proxy-groups",
		path == "/api/v1/tunnels",
		path == "/api/v1/local-ips",
		path == "/api/v1/system/info",
		path == apicertassets.Path,
		path == apicertassets.Path+"/upload",
		path == apicertassets.Path+"/paste",
		path == apicertassets.Path+"/generate":
		return true
	case strings.HasPrefix(path, apisettings.EntryCertificatesPath+"/"),
		strings.HasPrefix(path, "/api/v1/rate-policies/"),
		strings.HasPrefix(path, "/api/v1/proxy-groups/"),
		strings.HasPrefix(path, "/api/v1/tunnels/"),
		strings.HasPrefix(path, apicertassets.Path+"/"):
		return true
	case strings.HasPrefix(path, "/api/"):
		return true
	default:
		return false
	}
}

func (s *Server) Handler() http.Handler {
	if s == nil {
		return nil
	}
	return s.handler
}

func (s *Server) ListenAndServe() error {
	if s == nil {
		return nil
	}

	for {
		httpServer, listener, httpsEnabled, err := s.openManagementListener()
		if err != nil {
			return err
		}

		serveErrCh := make(chan error, 1)
		go func() {
			serveErrCh <- httpServer.Serve(listener)
		}()

		select {
		case <-s.reloadCh:
			if err := s.shutdownActiveManagementServer(false); err != nil {
				return err
			}
			err = <-serveErrCh
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			s.logger.Info("management api listener reloaded", "addr", s.addr, "https", httpsEnabled)
		case <-s.shutdownCh:
			if err := s.shutdownActiveManagementServer(true); err != nil && !errors.Is(err, context.Canceled) {
				return err
			}
			err = <-serveErrCh
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		case err = <-serveErrCh:
			if errors.Is(err, http.ErrServerClosed) {
				select {
				case <-s.shutdownCh:
					return nil
				default:
				}
				continue
			}
			return err
		}
	}
}

func (s *Server) Shutdown(ctx context.Context) error {
	if s == nil {
		return nil
	}

	var shutdownErr error
	s.closeOnce.Do(func() {
		close(s.shutdownCh)
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		shutdownErr = s.shutdownActiveManagementServer(true)
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return shutdownErr
	}
}

func (s *Server) Visible() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.visible
}

func (s *Server) ConfigureControlTLS(entries []tlscerts.Entry) error {
	if s == nil || s.controlTLS == nil {
		return fmt.Errorf("control tls runtime is unavailable")
	}
	return s.controlTLS.ConfigureControlTLS(entries)
}

func (s *Server) ClearControlTLS() error {
	if s == nil || s.controlTLS == nil {
		return fmt.Errorf("control tls runtime is unavailable")
	}
	return s.controlTLS.ClearControlTLS()
}

// RevalidateEntryCertificates recomputes the global entry certificate sets and
// hot-swaps the ones that changed.
func (s *Server) RevalidateEntryCertificates(ctx context.Context) error {
	if s == nil || s.entryCertificates == nil {
		return nil
	}
	return s.entryCertificates.RevalidateGlobalUsages(ctx)
}

func (s *Server) EnableWebUIHTTPS(entries []tlscerts.Entry) error {
	if s == nil {
		return fmt.Errorf("management api server is unavailable")
	}
	if len(entries) == 0 {
		return fmt.Errorf("webui https certificate set is empty")
	}

	copied := append([]tlscerts.Entry(nil), entries...)
	s.webuiTLSMu.Lock()
	wasEnabled := s.webuiHTTPSEnabled && len(s.webuiTLSEntries) > 0
	s.webuiHTTPSEnabled = true
	s.webuiTLSEntries = copied
	s.webuiTLSMu.Unlock()

	if !wasEnabled {
		s.requestReload()
	}
	return nil
}

func (s *Server) DisableWebUIHTTPS() error {
	if s == nil {
		return fmt.Errorf("management api server is unavailable")
	}

	s.webuiTLSMu.Lock()
	wasEnabled := s.webuiHTTPSEnabled && len(s.webuiTLSEntries) > 0
	s.webuiHTTPSEnabled = false
	s.webuiTLSEntries = nil
	s.webuiTLSMu.Unlock()

	if wasEnabled {
		s.requestReload()
	}
	return nil
}

func (s *Server) openManagementListener() (*http.Server, net.Listener, bool, error) {
	testhooks.Point("startup.management_api.before_open", testhooks.F("addr", s.addr))
	listener, err := net.Listen("tcp", s.addr)
	if err != nil {
		return nil, nil, false, err
	}

	httpServer := &http.Server{
		Addr:              s.addr,
		Handler:           s.handler,
		ReadHeaderTimeout: s.timeouts.Current().HTTPReadHeader,
	}

	httpsEnabled := s.webuiHTTPSState()
	if httpsEnabled {
		listener = tls.NewListener(listener, &tls.Config{
			MinVersion:     tls.VersionTLS12,
			GetCertificate: s.currentWebUITLSCertificate,
		})
	}

	s.mu.Lock()
	s.activeServer = httpServer
	s.activeListener = listener
	s.visible = true
	s.mu.Unlock()

	s.logger.Info("management api listening", "addr", s.addr, "https", httpsEnabled)
	testhooks.Point("startup.management_api.after_open", testhooks.F("addr", s.addr))
	return httpServer, listener, httpsEnabled, nil
}

func (s *Server) shutdownActiveManagementServer(reloading bool) error {
	s.mu.Lock()
	httpServer := s.activeServer
	s.visible = false
	s.mu.Unlock()
	if httpServer == nil {
		return nil
	}

	values := s.timeouts.Current()
	timeout := values.ManagementReload
	if !reloading {
		timeout = values.Shutdown
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := httpServer.Shutdown(ctx)

	s.mu.Lock()
	if s.activeServer == httpServer {
		s.activeServer = nil
		s.activeListener = nil
	}
	s.mu.Unlock()
	return err
}

func (s *Server) requestReload() {
	if s == nil {
		return
	}
	select {
	case s.reloadCh <- struct{}{}:
	default:
	}
}

func (s *Server) webuiHTTPSState() bool {
	if s == nil {
		return false
	}
	s.webuiTLSMu.RLock()
	defer s.webuiTLSMu.RUnlock()
	return s.webuiHTTPSEnabled && len(s.webuiTLSEntries) > 0
}

func (s *Server) currentWebUITLSCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if s == nil {
		return nil, fmt.Errorf("management api server is unavailable")
	}

	serverName := ""
	if hello != nil {
		serverName = hello.ServerName
	}

	s.webuiTLSMu.RLock()
	defer s.webuiTLSMu.RUnlock()
	if !s.webuiHTTPSEnabled || len(s.webuiTLSEntries) == 0 {
		return nil, fmt.Errorf("webui https certificate is unavailable")
	}

	entry, ok := tlscerts.Select(s.webuiTLSEntries, serverName)
	if !ok {
		return nil, fmt.Errorf("webui https certificate is unavailable")
	}
	return &entry.Certificate, nil
}

func (s *Server) handleHealth(writer http.ResponseWriter, request *http.Request) {
	response := map[string]any{
		"status":         "ok",
		"service":        "frps",
		"version":        s.version,
		"started_at":     s.startedAt.Format(time.RFC3339),
		"uptime_seconds": int(time.Since(s.startedAt).Seconds()),
	}

	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(writer).Encode(response)
}

func (s *Server) loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: writer, status: http.StatusOK}
		next.ServeHTTP(recorder, request)

		log := s.logger.Info
		if isDiagnosticsPoll(request) {
			log = s.logger.Debug
		}
		log(
			"management api request completed",
			"method", request.Method,
			"path", request.URL.Path,
			"remote_addr", request.RemoteAddr,
			"status", recorder.status,
			"duration", time.Since(start),
		)
	})
}

// isDiagnosticsPoll reports whether the request is one of the one second
// diagnostics reads, which would otherwise fill the info log.
func isDiagnosticsPoll(request *http.Request) bool {
	if request == nil || request.Method != http.MethodGet {
		return false
	}
	return request.URL.Path == "/api/v1/diagnostics/system" ||
		request.URL.Path == "/api/v1/diagnostics/groups" ||
		request.URL.Path == "/api/v1/diagnostics/captures" ||
		strings.HasPrefix(request.URL.Path, "/api/v1/diagnostics/groups/")
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(statusCode int) {
	r.status = statusCode
	r.ResponseWriter.WriteHeader(statusCode)
}
