package entrycerts

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/certassets"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/tlscerts"
)

// ErrBindingExists is returned when the asset is already bound to the usage.
var ErrBindingExists = errors.New("certificate is already bound to this usage")

// ErrBindingNotFound is returned when the usage has no binding for the asset.
var ErrBindingNotFound = errors.New("certificate binding not found")

type ServiceOptions struct {
	Prepare certassets.PrepareOptions
	Now     func() time.Time
}

type Service struct {
	store   *storage.SQL
	prepare certassets.PrepareOptions
	now     func() time.Time
}

func NewService(store *storage.SQL, options ServiceOptions) *Service {
	nowFn := options.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &Service{
		store:   store,
		prepare: options.Prepare,
		now:     nowFn,
	}
}

func (s *Service) ListSets(ctx context.Context) ([]DescribedUsageSet, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("entry certificate service store is nil")
	}

	sets := make([]DescribedUsageSet, 0, len(GlobalUsageTypes()))
	for _, usageType := range GlobalUsageTypes() {
		set, _, err := s.describeSet(ctx, usageType)
		if err != nil {
			return nil, err
		}
		sets = append(sets, set)
	}
	return sets, nil
}

func (s *Service) ResolveSet(ctx context.Context, usageType UsageType) (ResolvedCertificateSet, error) {
	if s == nil || s.store == nil {
		return ResolvedCertificateSet{}, fmt.Errorf("entry certificate service store is nil")
	}

	_, resolved, err := s.describeSet(ctx, usageType)
	if err != nil {
		return ResolvedCertificateSet{}, err
	}
	return resolved, nil
}

func (s *Service) describeSet(ctx context.Context, usageType UsageType) (DescribedUsageSet, ResolvedCertificateSet, error) {
	usages, err := ListGlobalUsagesByType(ctx, s.store, usageType)
	if err != nil {
		return DescribedUsageSet{}, ResolvedCertificateSet{}, err
	}

	_, describedByID, err := s.loadDescribedState(ctx)
	if err != nil {
		return DescribedUsageSet{}, ResolvedCertificateSet{}, err
	}

	bindings := make([]DescribedBinding, 0, len(usages))
	assetIDs := make([]int64, 0, len(usages))
	for _, usage := range usages {
		binding := describeBinding(usage, describedByID)
		bindings = append(bindings, binding)
		if binding.Enabled && binding.Asset != nil && binding.Asset.Status != certassets.AssetStatusBroken {
			assetIDs = append(assetIDs, usage.AssetID)
		}
	}
	reverseBindings(bindings)

	entries := make([]tlscerts.Entry, 0, len(bindings))
	if len(assetIDs) > 0 {
		prepared, described, err := s.loadPreparedStateForAssetIDs(ctx, assetIDs)
		if err != nil {
			return DescribedUsageSet{}, ResolvedCertificateSet{}, err
		}
		for _, binding := range bindings {
			if !binding.Enabled || binding.Status == "broken" {
				continue
			}
			resolved, err := s.resolveCertificateAssetFromState(binding.AssetID, prepared, described)
			if err != nil {
				continue
			}
			asset, ok := described[binding.AssetID]
			entries = append(entries, tlscerts.Entry{
				AssetID:     binding.AssetID,
				BindingID:   binding.BindingID,
				Certificate: resolved.TLSCertificate,
				Healthy:     ok && asset.Status == certassets.AssetStatusNormal,
			})
		}
	}

	defaultEntry, hasDefault := tlscerts.Select(entries, "")
	effective := tlscerts.EffectiveNames(entries)
	for i := range bindings {
		bindings[i].EffectiveNames = effective[bindings[i].BindingID]
		if bindings[i].EffectiveNames == nil {
			bindings[i].EffectiveNames = []string{}
		}
		if hasDefault && bindings[i].BindingID == defaultEntry.BindingID {
			bindings[i].IsDefault = true
		}
	}

	return DescribedUsageSet{
			UsageType: usageType,
			Status:    aggregateUsageStatus(bindings),
			Bindings:  bindings,
		}, ResolvedCertificateSet{
			UsageType: usageType,
			Entries:   entries,
		}, nil
}

// AddBinding binds one more certificate to a global entry certificate usage.
func (s *Service) AddBinding(ctx context.Context, usageType UsageType, assetID int64) (Usage, error) {
	if s == nil || s.store == nil {
		return Usage{}, fmt.Errorf("entry certificate service store is nil")
	}
	if !IsGlobalUsageType(usageType) {
		return Usage{}, fmt.Errorf("usage %q does not accept entry certificate bindings", usageType)
	}
	if _, err := s.Resolve(ctx, usageType, assetID); err != nil {
		return Usage{}, err
	}

	usages, err := ListGlobalUsagesByType(ctx, s.store, usageType)
	if err != nil {
		return Usage{}, err
	}
	for _, usage := range usages {
		if usage.AssetID == assetID {
			return Usage{}, ErrBindingExists
		}
	}

	return InsertGlobalUsage(ctx, s.store, usageType, assetID, s.now())
}

// RemoveBinding removes one certificate binding. It reports whether a row was deleted.
func (s *Service) RemoveBinding(ctx context.Context, usageType UsageType, assetID int64) (bool, error) {
	if s == nil || s.store == nil {
		return false, fmt.Errorf("entry certificate service store is nil")
	}
	return DeleteGlobalUsageByAsset(ctx, s.store, usageType, assetID)
}

// RemoveAllBindings removes every certificate bound to a global usage.
func (s *Service) RemoveAllBindings(ctx context.Context, usageType UsageType) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("entry certificate service store is nil")
	}
	return DeleteUsageByType(ctx, s.store, usageType)
}

// HasUsable reports whether the usage currently has at least one loadable certificate.
func (s *Service) HasUsable(ctx context.Context, usageType UsageType) (bool, error) {
	set, err := s.ResolveSet(ctx, usageType)
	if err != nil {
		return false, err
	}
	return len(set.Entries) > 0, nil
}

func (s *Service) Resolve(ctx context.Context, usageType UsageType, assetID int64) (ResolvedBinding, error) {
	if s == nil || s.store == nil {
		return ResolvedBinding{}, fmt.Errorf("entry certificate service store is nil")
	}
	prepared, describedByID, err := s.loadPreparedStateForAssetIDs(ctx, []int64{assetID})
	if err != nil {
		return ResolvedBinding{}, err
	}
	binding, err := s.resolveBindingFromState(usageType, assetID, prepared, describedByID)
	if err != nil {
		return ResolvedBinding{}, err
	}
	binding.UsageType = usageType
	return binding, nil
}

func (s *Service) ResolveCertificateAsset(ctx context.Context, assetID int64) (ResolvedBinding, error) {
	if s == nil || s.store == nil {
		return ResolvedBinding{}, fmt.Errorf("entry certificate service store is nil")
	}
	prepared, describedByID, err := s.loadPreparedStateForAssetIDs(ctx, []int64{assetID})
	if err != nil {
		return ResolvedBinding{}, err
	}
	return s.resolveCertificateAssetFromState(assetID, prepared, describedByID)
}

func (s *Service) ResolveCAPoolAssets(ctx context.Context, assetIDs []int64) (ResolvedCAPool, error) {
	if s == nil || s.store == nil {
		return ResolvedCAPool{}, fmt.Errorf("entry certificate service store is nil")
	}
	prepared, describedByID, err := s.loadPreparedStateForAssetIDs(ctx, assetIDs)
	if err != nil {
		return ResolvedCAPool{}, err
	}
	return s.resolveCAPoolAssetsFromState(assetIDs, prepared, describedByID)
}

func (s *Service) ListTargetUsages(ctx context.Context, targetType TargetType, targetID int64) ([]Usage, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("entry certificate service store is nil")
	}
	return ListUsagesByTarget(ctx, s.store, targetType, targetID)
}

func (s *Service) ReplaceTargetUsages(ctx context.Context, targetType TargetType, targetID int64, usageType UsageType, assetIDs []int64) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("entry certificate service store is nil")
	}
	return ReplaceTargetUsages(ctx, s.store, targetType, targetID, usageType, assetIDs, true, s.now())
}

func (s *Service) ResolveTargetCertificate(ctx context.Context, targetType TargetType, targetID int64, usageType UsageType) (ResolvedBinding, bool, error) {
	if s == nil || s.store == nil {
		return ResolvedBinding{}, false, fmt.Errorf("entry certificate service store is nil")
	}
	usages, err := ListUsagesByTargetAndType(ctx, s.store, targetType, targetID, usageType)
	if err != nil {
		return ResolvedBinding{}, false, err
	}
	enabled := enabledUsages(usages)
	switch len(enabled) {
	case 0:
		return ResolvedBinding{}, false, nil
	case 1:
	default:
		return ResolvedBinding{}, false, fmt.Errorf("usage %q allows only one bound asset", usageType)
	}

	binding, err := s.Resolve(ctx, usageType, enabled[0].AssetID)
	if err != nil {
		return ResolvedBinding{}, false, err
	}
	return binding, true, nil
}

func (s *Service) ResolveTargetCAPool(ctx context.Context, targetType TargetType, targetID int64, usageType UsageType) (ResolvedCAPool, error) {
	if s == nil || s.store == nil {
		return ResolvedCAPool{}, fmt.Errorf("entry certificate service store is nil")
	}
	usages, err := ListUsagesByTargetAndType(ctx, s.store, targetType, targetID, usageType)
	if err != nil {
		return ResolvedCAPool{}, err
	}
	enabled := enabledUsages(usages)
	assetIDs := make([]int64, 0, len(enabled))
	for _, usage := range enabled {
		assetIDs = append(assetIDs, usage.AssetID)
	}
	pool, err := s.ResolveCAPoolAssets(ctx, assetIDs)
	if err != nil {
		return ResolvedCAPool{}, err
	}
	pool.UsageType = usageType
	return pool, nil
}

func describeBinding(usage Usage, describedByID map[int64]certassets.DescribedAsset) DescribedBinding {
	binding := DescribedBinding{
		BindingID: usage.ID,
		AssetID:   usage.AssetID,
		Enabled:   usage.Enabled,
		CreatedAt: usage.CreatedAt,
		UpdatedAt: usage.UpdatedAt,
	}

	asset, ok := describedByID[usage.AssetID]
	if ok {
		assetCopy := asset
		binding.AssetName = asset.Name
		binding.Asset = &assetCopy
		binding.ResolvedChainLength = asset.ChainLength
	}

	switch {
	case !usage.Enabled:
		binding.Status = "disabled"
	case !ok:
		binding.Status = "broken"
		binding.StatusReason = "bound asset not found"
	case asset.Status == certassets.AssetStatusBroken:
		binding.Status = "broken"
		binding.StatusReason = asset.StatusReason
	case asset.Status == certassets.AssetStatusWarning:
		binding.Status = "warning"
		binding.StatusReason = asset.StatusReason
	default:
		binding.Status = "enabled"
	}
	return binding
}

func aggregateUsageStatus(bindings []DescribedBinding) string {
	if len(bindings) == 0 {
		return "unbound"
	}

	usable := 0
	warned := 0
	for _, binding := range bindings {
		switch binding.Status {
		case "enabled":
			usable++
		case "warning":
			usable++
			warned++
		}
	}

	switch {
	case usable == 0:
		return "broken"
	case warned > 0:
		return "warning"
	default:
		return "enabled"
	}
}

func reverseBindings(bindings []DescribedBinding) {
	for left, right := 0, len(bindings)-1; left < right; left, right = left+1, right-1 {
		bindings[left], bindings[right] = bindings[right], bindings[left]
	}
}

func IsGlobalUsageType(value UsageType) bool {
	switch value {
	case UsageTypeWebUIHTTPS, UsageTypeFrpcTLS:
		return true
	default:
		return false
	}
}

func (s *Service) loadDescribedState(ctx context.Context) ([]certassets.Asset, map[int64]certassets.DescribedAsset, error) {
	assets, err := certassets.ListAssetsWithConn(ctx, s.store)
	if err != nil {
		return nil, nil, err
	}

	described := certassets.DescribeAssetsBestEffort(assets)
	describedByID := make(map[int64]certassets.DescribedAsset, len(described))
	for _, item := range described {
		describedByID[item.ID] = item
	}
	return assets, describedByID, nil
}

func (s *Service) loadPreparedStateForAssetIDs(ctx context.Context, assetIDs []int64) ([]certassets.PreparedAsset, map[int64]certassets.DescribedAsset, error) {
	assets, err := certassets.ListAssetsWithConn(ctx, s.store)
	if err != nil {
		return nil, nil, err
	}

	selected, err := selectAssetsForPreparation(assets, assetIDs)
	if err != nil {
		return nil, nil, err
	}

	options := s.prepare
	options.Now = s.now().UTC()
	prepared, _ := certassets.PrepareAssetsBestEffort(selected, options)

	described := certassets.DescribePreparedAssets(prepared)
	describedByID := make(map[int64]certassets.DescribedAsset, len(described))
	for _, item := range described {
		describedByID[item.ID] = item
	}
	return prepared, describedByID, nil
}

func (s *Service) resolveBindingFromState(usageType UsageType, assetID int64, prepared []certassets.PreparedAsset, describedByID map[int64]certassets.DescribedAsset) (ResolvedBinding, error) {
	if !isKnownUsageType(usageType) {
		return ResolvedBinding{}, fmt.Errorf("unsupported entry certificate type %q", usageType)
	}
	binding, err := s.resolveCertificateAssetFromState(assetID, prepared, describedByID)
	if err != nil {
		return ResolvedBinding{}, err
	}
	binding.UsageType = usageType
	return binding, nil
}

func (s *Service) resolveCertificateAssetFromState(assetID int64, prepared []certassets.PreparedAsset, describedByID map[int64]certassets.DescribedAsset) (ResolvedBinding, error) {
	if assetID <= 0 {
		return ResolvedBinding{}, fmt.Errorf("asset_id must be greater than zero")
	}

	target, ok := certassets.FindPreparedAssetByID(prepared, assetID)
	if !ok {
		return ResolvedBinding{}, sql.ErrNoRows
	}
	if target.Asset.AssetType != certassets.AssetTypeCertificate {
		return ResolvedBinding{}, fmt.Errorf("bound asset must be a certificate")
	}
	if !target.Asset.HasKey() {
		return ResolvedBinding{}, fmt.Errorf("bound asset must include a private key")
	}

	certificatePEM, chainLength, err := buildCertificatePEM(target, prepared)
	if err != nil {
		return ResolvedBinding{}, err
	}
	pair, err := tls.X509KeyPair([]byte(certificatePEM), []byte(target.Asset.Key))
	if err != nil {
		return ResolvedBinding{}, fmt.Errorf("build tls certificate: %w", err)
	}

	asset, ok := describedByID[assetID]
	if !ok {
		return ResolvedBinding{}, fmt.Errorf("described asset %d not found", assetID)
	}
	return ResolvedBinding{
		Asset:               asset,
		CertificatePEM:      certificatePEM,
		KeyPEM:              target.Asset.Key,
		TLSCertificate:      pair,
		ResolvedChainLength: chainLength,
	}, nil
}

func (s *Service) resolveCAPoolAssetsFromState(assetIDs []int64, prepared []certassets.PreparedAsset, describedByID map[int64]certassets.DescribedAsset) (ResolvedCAPool, error) {
	pool := x509.NewCertPool()
	assets := make([]certassets.DescribedAsset, 0, len(assetIDs))
	seen := make(map[int64]struct{}, len(assetIDs))

	preparedByID := make(map[int64]certassets.PreparedAsset, len(prepared))
	for _, item := range prepared {
		preparedByID[item.Asset.ID] = item
	}

	var builder strings.Builder
	for _, assetID := range assetIDs {
		if assetID <= 0 {
			return ResolvedCAPool{}, fmt.Errorf("asset_id must be greater than zero")
		}
		if _, ok := seen[assetID]; ok {
			continue
		}
		seen[assetID] = struct{}{}

		target, ok := preparedByID[assetID]
		if !ok {
			continue
		}
		if target.Asset.AssetType != certassets.AssetTypeCA {
			return ResolvedCAPool{}, fmt.Errorf("bound asset must be a ca")
		}
		described, ok := describedByID[assetID]
		if !ok {
			return ResolvedCAPool{}, fmt.Errorf("described asset %d not found", assetID)
		}
		assets = append(assets, described)

		pemText := normalizePEMText(target.Asset.CRT)
		if pemText == "" {
			continue
		}
		builder.WriteString(pemText)
		if !pool.AppendCertsFromPEM([]byte(pemText)) {
			return ResolvedCAPool{}, fmt.Errorf("append ca certificates from asset %d", assetID)
		}
	}

	return ResolvedCAPool{
		Assets: assets,
		PEM:    builder.String(),
		Pool:   pool,
	}, nil
}

func selectAssetsForPreparation(assets []certassets.Asset, rootAssetIDs []int64) ([]certassets.Asset, error) {
	if len(rootAssetIDs) == 0 {
		return nil, nil
	}

	assetsByID := make(map[int64]certassets.Asset, len(assets))
	for _, asset := range assets {
		assetsByID[asset.ID] = asset
	}

	selected := make([]certassets.Asset, 0, len(rootAssetIDs))
	selectedSet := make(map[int64]struct{}, len(rootAssetIDs))

	for _, rootID := range rootAssetIDs {
		if rootID <= 0 {
			return nil, fmt.Errorf("asset_id must be greater than zero")
		}

		currentID := rootID
		chainSeen := make(map[int64]struct{})
		for currentID > 0 {
			if _, ok := chainSeen[currentID]; ok {
				break
			}
			chainSeen[currentID] = struct{}{}

			asset, ok := assetsByID[currentID]
			if !ok {
				if currentID == rootID {
					return nil, sql.ErrNoRows
				}
				break
			}
			if _, ok := selectedSet[currentID]; !ok {
				selected = append(selected, asset)
				selectedSet[currentID] = struct{}{}
			}
			if !asset.HasIssuer() {
				break
			}
			currentID = *asset.IssuerAssetID
		}
	}

	return selected, nil
}

func buildCertificatePEM(target certassets.PreparedAsset, prepared []certassets.PreparedAsset) (string, int, error) {
	if target.Asset.Source == certassets.SourceUpload {
		return normalizePEMText(target.Asset.CRT), len(target.Certificates), nil
	}

	preparedByID := make(map[int64]certassets.PreparedAsset, len(prepared))
	for _, item := range prepared {
		preparedByID[item.Asset.ID] = item
	}

	var builder strings.Builder
	builder.WriteString(target.Asset.CRT)
	chainLength := len(target.Certificates)
	visited := map[int64]struct{}{
		target.Asset.ID: {},
	}
	current := target
	for current.Asset.HasIssuer() {
		issuerID := *current.Asset.IssuerAssetID
		if _, ok := visited[issuerID]; ok {
			break
		}
		visited[issuerID] = struct{}{}

		issuer, ok := preparedByID[issuerID]
		if !ok {
			break
		}
		if isSelfSigned(issuer.Leaf) {
			break
		}

		builder.WriteString(issuer.Asset.CRT)
		chainLength += len(issuer.Certificates)
		current = issuer
	}

	return normalizePEMText(builder.String()), chainLength, nil
}

func normalizePEMText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	return value + "\n"
}

func isSelfSigned(cert *x509.Certificate) bool {
	if cert == nil {
		return false
	}
	if !bytes.Equal(cert.RawIssuer, cert.RawSubject) {
		return false
	}
	return cert.CheckSignatureFrom(cert) == nil
}

func isKnownUsageType(value UsageType) bool {
	switch value {
	case UsageTypeWebUIHTTPS,
		UsageTypeFrpcTLS,
		UsageTypeTunnelListenServerCert,
		UsageTypeTunnelListenClientCA,
		UsageTypeTunnelBackendClientCert,
		UsageTypeTunnelBackendCA:
		return true
	default:
		return false
	}
}

func enabledUsages(usages []Usage) []Usage {
	items := make([]Usage, 0, len(usages))
	for _, usage := range usages {
		if !usage.Enabled {
			continue
		}
		items = append(items, usage)
	}
	return items
}
