package certassets

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/storage"
)

type ServiceOptions struct {
	Prepare PrepareOptions
	Now     func() time.Time
}

type Service struct {
	store   *storage.SQL
	prepare PrepareOptions
	now     func() time.Time
}

type UpdateMetadataInput struct {
	Name   string
	Remark string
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

func (s *Service) List(ctx context.Context) ([]DescribedAsset, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("certificate asset service store is nil")
	}

	assets, err := ListAssetsWithConn(ctx, s.store)
	if err != nil {
		return nil, err
	}
	return describeAssets(assets, s.managementPrepareOptionsAt(s.now())), nil
}

func (s *Service) Import(ctx context.Context, input CreateInput) (DescribedAsset, error) {
	return s.create(ctx, func(_ []Asset, _ time.Time) (Asset, error) {
		return buildImportedAsset(input)
	})
}

func (s *Service) Generate(ctx context.Context, input GenerateInput) (DescribedAsset, error) {
	return s.create(ctx, func(existing []Asset, now time.Time) (Asset, error) {
		return buildGeneratedAsset(existing, input, now)
	})
}

func (s *Service) create(ctx context.Context, build func([]Asset, time.Time) (Asset, error)) (DescribedAsset, error) {
	var created DescribedAsset
	err := s.withTx(ctx, func(tx *storage.Tx, existing []Asset, now time.Time) error {
		candidate, err := build(existing, now)
		if err != nil {
			return err
		}
		if err := ensureNameAvailable(existing, 0, candidate.Name); err != nil {
			return err
		}
		if err := ensureNoDuplicateContent(existing, candidate); err != nil {
			return err
		}

		candidate.CreatedAt = now.UTC().Truncate(time.Microsecond)
		candidate.UpdatedAt = candidate.CreatedAt
		candidate.ID, err = InsertAsset(ctx, tx, candidate)
		if err != nil {
			return err
		}
		if candidate.HasIssuer() {
			if _, err := InsertRelation(ctx, tx, Relation{
				ChildAssetID:  candidate.ID,
				ParentAssetID: *candidate.IssuerAssetID,
				RelationType:  RelationTypeIssuedBy,
				CreatedAt:     candidate.CreatedAt,
				UpdatedAt:     candidate.UpdatedAt,
			}); err != nil {
				return err
			}
		}
		created = prepareDescriptions(append(existing, candidate), s.managementPrepareOptionsAt(now)).describe(candidate)
		return nil
	})
	if err != nil {
		return DescribedAsset{}, err
	}
	return created, nil
}

func (s *Service) UpdateMetadata(ctx context.Context, id int64, input UpdateMetadataInput) (DescribedAsset, error) {
	var updated DescribedAsset
	err := s.withTx(ctx, func(tx *storage.Tx, existing []Asset, now time.Time) error {
		asset := findAssetByID(existing, id)
		if asset == nil {
			return sql.ErrNoRows
		}

		name := strings.TrimSpace(input.Name)
		if name == "" {
			return validationError("name is required", ValidationIssue{
				Field:   "name",
				Code:    "required",
				Message: "name is required",
			})
		}

		if err := ensureNameAvailable(existing, id, name); err != nil {
			return err
		}

		asset.Name = name
		asset.Remark = strings.TrimSpace(input.Remark)
		asset.UpdatedAt = now.UTC().Truncate(time.Microsecond)
		if err := UpdateAssetMetadata(ctx, tx, id, asset.Name, asset.Remark, asset.UpdatedAt); err != nil {
			return err
		}
		updated = prepareDescriptions(existing, s.managementPrepareOptionsAt(now)).describe(*asset)
		return nil
	})
	if err != nil {
		return DescribedAsset{}, err
	}
	return updated, nil
}

func (s *Service) DeleteImpact(ctx context.Context, id int64) (DeleteImpact, error) {
	if s == nil || s.store == nil {
		return DeleteImpact{}, fmt.Errorf("certificate asset service store is nil")
	}
	now := s.now()
	assets, err := ListAssetsWithConn(ctx, s.store)
	if err != nil {
		return DeleteImpact{}, err
	}
	return buildDeleteImpact(assets, id, s.managementPrepareOptionsAt(now))
}

func (s *Service) Delete(ctx context.Context, id int64, cascade bool) (DeleteResult, error) {
	var result DeleteResult
	err := s.withTx(ctx, func(tx *storage.Tx, existing []Asset, now time.Time) error {
		impact, err := buildDeleteImpact(existing, id, s.managementPrepareOptionsAt(now))
		if err != nil {
			return err
		}
		if len(impact.Affected) > 0 && !cascade {
			return &DeleteRequiresConfirmationError{Impact: impact}
		}

		result.DeletedIDs = make([]int64, 0, 1+len(impact.Affected))
		result.DeletedIDs = append(result.DeletedIDs, impact.Target.ID)
		for _, item := range impact.Affected {
			result.DeletedIDs = append(result.DeletedIDs, item.Item.ID)
		}

		if err := DeleteAssetsByID(ctx, tx, result.DeletedIDs); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return DeleteResult{}, err
	}
	return result, nil
}

func (s *Service) withTx(ctx context.Context, fn func(tx *storage.Tx, existing []Asset, now time.Time) error) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("certificate asset service store is nil")
	}

	return s.store.WithTxContext(ctx, nil, func(tx *storage.Tx) error {
		existing, err := ListAssetsWithConn(ctx, tx)
		if err != nil {
			return err
		}
		return fn(tx, existing, s.now())
	})
}

func (s *Service) managementPrepareOptionsAt(now time.Time) PrepareOptions {
	options := s.prepare
	options.Now = now.UTC()
	options.IgnoreTimeValidity = true
	return options
}

func ensureNameAvailable(existing []Asset, currentID int64, name string) error {
	for _, asset := range existing {
		if asset.ID == currentID {
			continue
		}
		if asset.Name == name {
			return &NameConflictError{Name: name}
		}
	}
	return nil
}

func ensureNoDuplicateContent(items []Asset, candidate Asset) error {
	duplicates := make([]DuplicateAsset, 0)
	for _, item := range items {
		if item.CRTHash == candidate.CRTHash && SameAssetContent(item, candidate) {
			duplicates = append(duplicates, DuplicateAsset{
				ID:        item.ID,
				Name:      item.Name,
				AssetType: item.AssetType,
			})
		}
	}
	if len(duplicates) == 0 {
		return nil
	}
	return &DuplicateContentError{
		Message:    "certificate asset content already exists",
		Duplicates: duplicates,
	}
}

func normalizePEMText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	return value + "\n"
}

func findAssetByID(items []Asset, id int64) *Asset {
	for i := range items {
		if items[i].ID == id {
			return &items[i]
		}
	}
	return nil
}
