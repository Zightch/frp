package settings

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/zightch/frp/frps/internal/api/httpx"
	"github.com/zightch/frp/frps/internal/settings/entrycerts"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/tlscerts"
)

const EntryCertificatesPath = "/api/v1/settings/entry-certificates"

const schemaTimestampLayout = "2006-01-02 15:04:05.000000"

type SessionGuard func(http.ResponseWriter, *http.Request) bool

type Runtime interface {
	EnableWebUIHTTPS(entries []tlscerts.Entry) error
	DisableWebUIHTTPS() error
	ConfigureControlTLS(entries []tlscerts.Entry) error
	ClearControlTLS() error
}

type Options struct {
	Store   *storage.SQL
	Runtime Runtime
}

type Service struct {
	entryCerts *entrycerts.Service
	runtime    Runtime

	// mu serializes runtime application so a periodic revalidation cannot
	// overwrite a newer set written by an API mutation.
	mu sync.Mutex
	// applied records the certificate set currently serving each usage.
	applied map[entrycerts.UsageType][]tlscerts.Entry
}

type entryCertificateUsageView struct {
	UsageType string                        `json:"usage_type"`
	Status    string                        `json:"status"`
	Bindings  []entryCertificateBindingView `json:"bindings"`
}

type entryCertificateBindingView struct {
	AssetID             int64    `json:"asset_id"`
	AssetName           string   `json:"asset_name"`
	Status              string   `json:"status"`
	StatusReason        string   `json:"status_reason,omitempty"`
	IsDefault           bool     `json:"is_default"`
	EffectiveNames      []string `json:"effective_names"`
	DNSNames            []string `json:"dns_names"`
	IPAddresses         []string `json:"ip_addresses"`
	NotAfter            string   `json:"not_after,omitempty"`
	ResolvedChainLength int      `json:"resolved_chain_length"`
	CreatedAt           string   `json:"created_at,omitempty"`
}

type bindRequest struct {
	AssetID int64 `json:"asset_id"`
}

type parsedPath struct {
	UsageType entrycerts.UsageType
	AssetID   *int64
}

type Handler struct {
	service        *Service
	requireSession SessionGuard
}

func NewService(options Options) *Service {
	if options.Store == nil {
		return nil
	}

	return &Service{
		entryCerts: entrycerts.NewService(options.Store, entrycerts.ServiceOptions{}),
		runtime:    options.Runtime,
		applied:    make(map[entrycerts.UsageType][]tlscerts.Entry),
	}
}

func NewHandler(service *Service, requireSession SessionGuard) *Handler {
	return &Handler{
		service:        service,
		requireSession: requireSession,
	}
}

func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	if h == nil || mux == nil {
		return
	}

	mux.HandleFunc(EntryCertificatesPath, h.handleCollection)
	mux.HandleFunc(EntryCertificatesPath+"/", h.handleResource)
}

func (h *Handler) handleCollection(writer http.ResponseWriter, request *http.Request) {
	if !h.requireManagementSession(writer, request) {
		return
	}

	service := h.requireService(writer)
	if service == nil {
		return
	}

	if request.Method != http.MethodGet {
		httpx.WriteMethodNotAllowed(writer)
		return
	}

	items, err := service.ListEntryCertificates(request.Context())
	if err != nil {
		httpx.WriteError(writer, err)
		return
	}
	httpx.WriteJSON(writer, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) handleResource(writer http.ResponseWriter, request *http.Request) {
	if !h.requireManagementSession(writer, request) {
		return
	}

	service := h.requireService(writer)
	if service == nil {
		return
	}

	pathInfo, err := parseUsagePath(request.URL.Path)
	if err != nil {
		httpx.WriteError(writer, err)
		return
	}

	switch request.Method {
	case http.MethodPost:
		if pathInfo.AssetID != nil {
			httpx.WriteError(writer, &httpx.Error{Status: http.StatusMethodNotAllowed, Message: "method not allowed"})
			return
		}

		var payload bindRequest
		if err := httpx.DecodeJSONBody(request, &payload); err != nil {
			httpx.WriteError(writer, err)
			return
		}

		item, err := service.AddEntryCertificate(request.Context(), pathInfo.UsageType, payload.AssetID)
		if err != nil {
			httpx.WriteError(writer, err)
			return
		}
		httpx.WriteJSON(writer, http.StatusOK, map[string]any{"item": item})
	case http.MethodDelete:
		var item entryCertificateUsageView
		if pathInfo.AssetID == nil {
			item, err = service.ClearEntryCertificates(request.Context(), pathInfo.UsageType)
		} else {
			item, err = service.RemoveEntryCertificate(request.Context(), pathInfo.UsageType, *pathInfo.AssetID)
		}
		if err != nil {
			httpx.WriteError(writer, err)
			return
		}
		httpx.WriteJSON(writer, http.StatusOK, map[string]any{"item": item})
	default:
		httpx.WriteMethodNotAllowed(writer)
	}
}

func (h *Handler) requireManagementSession(writer http.ResponseWriter, request *http.Request) bool {
	if h == nil || h.requireSession == nil {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusServiceUnavailable, Message: "management session guard is unavailable"})
		return false
	}
	return h.requireSession(writer, request)
}

func (h *Handler) requireService(writer http.ResponseWriter) *Service {
	if h == nil || h.service == nil {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusServiceUnavailable, Message: "entry certificate service is unavailable"})
		return nil
	}
	return h.service
}

func (s *Service) ListEntryCertificates(ctx context.Context) ([]entryCertificateUsageView, error) {
	if s == nil || s.entryCerts == nil {
		return nil, &httpx.Error{Status: http.StatusServiceUnavailable, Message: "entry certificate service is unavailable"}
	}

	sets, err := s.entryCerts.ListSets(ctx)
	if err != nil {
		return nil, mapEntryCertificateError(err)
	}

	items := make([]entryCertificateUsageView, 0, len(sets))
	for _, set := range sets {
		items = append(items, mapUsageSetView(set))
	}
	return items, nil
}

func (s *Service) AddEntryCertificate(ctx context.Context, usageType entrycerts.UsageType, assetID int64) (entryCertificateUsageView, error) {
	if s == nil || s.entryCerts == nil || s.runtime == nil {
		return entryCertificateUsageView{}, &httpx.Error{Status: http.StatusServiceUnavailable, Message: "entry certificate service is unavailable"}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.entryCerts.AddBinding(ctx, usageType, assetID); err != nil {
		return entryCertificateUsageView{}, mapEntryCertificateError(err)
	}

	view, err := s.applyUsageSet(ctx, usageType)
	if err != nil {
		_, _ = s.entryCerts.RemoveBinding(ctx, usageType, assetID)
		return entryCertificateUsageView{}, err
	}
	return view, nil
}

func (s *Service) RemoveEntryCertificate(ctx context.Context, usageType entrycerts.UsageType, assetID int64) (entryCertificateUsageView, error) {
	if s == nil || s.entryCerts == nil || s.runtime == nil {
		return entryCertificateUsageView{}, &httpx.Error{Status: http.StatusServiceUnavailable, Message: "entry certificate service is unavailable"}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	removed, err := s.entryCerts.RemoveBinding(ctx, usageType, assetID)
	if err != nil {
		return entryCertificateUsageView{}, mapEntryCertificateError(err)
	}
	if !removed {
		return entryCertificateUsageView{}, mapEntryCertificateError(entrycerts.ErrBindingNotFound)
	}

	return s.applyUsageSet(ctx, usageType)
}

func (s *Service) ClearEntryCertificates(ctx context.Context, usageType entrycerts.UsageType) (entryCertificateUsageView, error) {
	if s == nil || s.entryCerts == nil || s.runtime == nil {
		return entryCertificateUsageView{}, &httpx.Error{Status: http.StatusServiceUnavailable, Message: "entry certificate service is unavailable"}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.entryCerts.RemoveAllBindings(ctx, usageType); err != nil {
		return entryCertificateUsageView{}, mapEntryCertificateError(err)
	}
	if err := s.clearBinding(usageType); err != nil {
		return entryCertificateUsageView{}, mapEntryCertificateError(err)
	}
	s.applied[usageType] = nil
	return s.describeUsageSet(ctx, usageType)
}

// RevalidateGlobalUsages recomputes every global usage and hot-swaps the runtime
// certificate sets that changed. It runs on the certificate validation interval.
func (s *Service) RevalidateGlobalUsages(ctx context.Context) error {
	if s == nil || s.entryCerts == nil || s.runtime == nil {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	errs := make([]error, 0, 2)
	for _, usageType := range entrycerts.GlobalUsageTypes() {
		if _, err := s.applyUsageSet(ctx, usageType); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) applyUsageSet(ctx context.Context, usageType entrycerts.UsageType) (entryCertificateUsageView, error) {
	set, err := s.entryCerts.ResolveSet(ctx, usageType)
	if err != nil {
		return entryCertificateUsageView{}, mapEntryCertificateError(err)
	}

	if tlscerts.SameSet(s.applied[usageType], set.Entries) {
		return s.describeUsageSet(ctx, usageType)
	}

	if len(set.Entries) == 0 {
		if err := s.clearBinding(usageType); err != nil {
			return entryCertificateUsageView{}, mapEntryCertificateError(err)
		}
		s.applied[usageType] = nil
	} else if err := s.applyBinding(usageType, set.Entries); err != nil {
		return entryCertificateUsageView{}, mapEntryCertificateError(err)
	} else {
		s.applied[usageType] = append([]tlscerts.Entry(nil), set.Entries...)
	}

	return s.describeUsageSet(ctx, usageType)
}

func (s *Service) describeUsageSet(ctx context.Context, usageType entrycerts.UsageType) (entryCertificateUsageView, error) {
	sets, err := s.entryCerts.ListSets(ctx)
	if err != nil {
		return entryCertificateUsageView{}, mapEntryCertificateError(err)
	}
	for _, set := range sets {
		if set.UsageType == usageType {
			return mapUsageSetView(set), nil
		}
	}
	return entryCertificateUsageView{}, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"}
}

func (s *Service) applyBinding(usageType entrycerts.UsageType, entries []tlscerts.Entry) error {
	switch usageType {
	case entrycerts.UsageTypeWebUIHTTPS:
		return s.runtime.EnableWebUIHTTPS(entries)
	case entrycerts.UsageTypeFrpcTLS:
		return s.runtime.ConfigureControlTLS(entries)
	default:
		return errors.New("unsupported entry certificate type")
	}
}

func (s *Service) clearBinding(usageType entrycerts.UsageType) error {
	switch usageType {
	case entrycerts.UsageTypeWebUIHTTPS:
		return s.runtime.DisableWebUIHTTPS()
	case entrycerts.UsageTypeFrpcTLS:
		return s.runtime.ClearControlTLS()
	default:
		return errors.New("unsupported entry certificate type")
	}
}

func parseUsagePath(path string) (parsedPath, error) {
	value, err := trimResourcePath(path)
	if err != nil {
		return parsedPath{}, err
	}

	segments := strings.Split(value, "/")
	if len(segments) > 2 {
		return parsedPath{}, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"}
	}

	usageType := entrycerts.NormalizeUsageType(segments[0])
	if !entrycerts.IsGlobalUsageType(usageType) {
		return parsedPath{}, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"}
	}

	parsed := parsedPath{UsageType: usageType}
	if len(segments) == 2 {
		assetID, err := strconv.ParseInt(strings.TrimSpace(segments[1]), 10, 64)
		if err != nil || assetID <= 0 {
			return parsedPath{}, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"}
		}
		parsed.AssetID = &assetID
	}
	return parsed, nil
}

func trimResourcePath(path string) (string, error) {
	prefix := EntryCertificatesPath + "/"
	if strings.HasPrefix(path, prefix) {
		return strings.Trim(strings.TrimPrefix(path, prefix), "/"), nil
	}
	return "", &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"}
}

func mapUsageSetView(set entrycerts.DescribedUsageSet) entryCertificateUsageView {
	bindings := make([]entryCertificateBindingView, 0, len(set.Bindings))
	for _, binding := range set.Bindings {
		bindings = append(bindings, mapBindingView(binding))
	}
	return entryCertificateUsageView{
		UsageType: string(set.UsageType),
		Status:    set.Status,
		Bindings:  bindings,
	}
}

func mapBindingView(binding entrycerts.DescribedBinding) entryCertificateBindingView {
	view := entryCertificateBindingView{
		AssetID:             binding.AssetID,
		AssetName:           binding.AssetName,
		Status:              binding.Status,
		StatusReason:        binding.StatusReason,
		IsDefault:           binding.IsDefault,
		EffectiveNames:      binding.EffectiveNames,
		ResolvedChainLength: binding.ResolvedChainLength,
	}
	if view.EffectiveNames == nil {
		view.EffectiveNames = []string{}
	}
	if !binding.CreatedAt.IsZero() {
		view.CreatedAt = binding.CreatedAt.UTC().Format(schemaTimestampLayout)
	}
	if binding.Asset != nil {
		view.DNSNames = append([]string(nil), binding.Asset.DNSNames...)
		view.IPAddresses = append([]string(nil), binding.Asset.IPAddresses...)
		view.NotAfter = binding.Asset.NotAfter
	}
	if view.DNSNames == nil {
		view.DNSNames = []string{}
	}
	if view.IPAddresses == nil {
		view.IPAddresses = []string{}
	}
	return view
}

func mapEntryCertificateError(err error) error {
	if err == nil {
		return nil
	}

	if errors.Is(err, entrycerts.ErrBindingExists) {
		return &httpx.Error{
			Status:  http.StatusConflict,
			Message: err.Error(),
			Code:    "certificate_usage_exists",
		}
	}

	if errors.Is(err, entrycerts.ErrBindingNotFound) {
		return &httpx.Error{
			Status:  http.StatusNotFound,
			Message: err.Error(),
			Code:    "certificate_usage_not_found",
		}
	}

	if errors.Is(err, sql.ErrNoRows) {
		return &httpx.Error{
			Status:  http.StatusNotFound,
			Message: "certificate asset not found",
			Code:    "certificate_asset_not_found",
		}
	}

	if strings.Contains(err.Error(), "bound asset must be a certificate") ||
		strings.Contains(err.Error(), "bound asset must include a private key") ||
		strings.Contains(err.Error(), "asset_id must be greater than zero") {
		return &httpx.Error{
			Status:  http.StatusUnprocessableEntity,
			Message: err.Error(),
			Code:    "certificate_usage_validation_failed",
		}
	}

	return err
}
