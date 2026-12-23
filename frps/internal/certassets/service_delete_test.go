package certassets

import (
	"crypto/x509"
	"errors"
	"testing"
	"time"
)

func TestBuildDeleteImpactIncludesUploadedAssetsThatLoseDatabaseBackedChain(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 4, 25, 12, 0, 0, 0, time.UTC)
	root := issueTestCertificate(t, certificateSpec{
		CommonName: "delete-root",
		IsCA:       true,
		NotBefore:  now.Add(-time.Hour),
		NotAfter:   now.Add(24 * time.Hour),
	})
	intermediate := issueTestCertificate(t, certificateSpec{
		CommonName: "delete-intermediate",
		IsCA:       true,
		NotBefore:  now.Add(-time.Hour),
		NotAfter:   now.Add(24 * time.Hour),
		Issuer:     &root,
	})
	leaf := issueTestCertificate(t, certificateSpec{
		CommonName: "delete-leaf",
		NotBefore:  now.Add(-time.Hour),
		NotAfter:   now.Add(24 * time.Hour),
		Issuer:     &intermediate,
	})

	rootHash, err := ComputeCRTHash(root.CertPEM)
	if err != nil {
		t.Fatalf("compute root crt hash: %v", err)
	}
	intermediateHash, err := ComputeCRTHash(intermediate.CertPEM)
	if err != nil {
		t.Fatalf("compute intermediate crt hash: %v", err)
	}
	leafHash, err := ComputeCRTHash(leaf.CertPEM)
	if err != nil {
		t.Fatalf("compute leaf crt hash: %v", err)
	}

	assets := []Asset{
		{
			ID:         1,
			Name:       "delete-root",
			Source:     SourceUpload,
			AssetType:  AssetTypeCA,
			FormatType: FormatTypePEM,
			CRT:        root.CertPEM,
			CRTHash:    rootHash,
			Key:        root.KeyPEM,
		},
		{
			ID:         2,
			Name:       "delete-intermediate",
			Source:     SourceUpload,
			AssetType:  AssetTypeCA,
			FormatType: FormatTypePEM,
			CRT:        intermediate.CertPEM,
			CRTHash:    intermediateHash,
			Key:        intermediate.KeyPEM,
		},
		{
			ID:         3,
			Name:       "delete-leaf",
			Source:     SourceUpload,
			AssetType:  AssetTypeCertificate,
			FormatType: FormatTypePEM,
			CRT:        leaf.CertPEM,
			CRTHash:    leafHash,
			Key:        leaf.KeyPEM,
		},
	}

	options := PrepareOptions{
		Now: now,
		LoadSystemCertPool: func() (*x509.CertPool, error) {
			return x509.NewCertPool(), nil
		},
	}

	impact, err := buildDeleteImpact(assets, 1, options)
	if err != nil {
		t.Fatalf("build delete impact: %v", err)
	}

	if impact.Target.ID != 1 {
		t.Fatalf("unexpected target id: got %d want 1", impact.Target.ID)
	}
	if len(impact.Affected) != 2 {
		t.Fatalf("unexpected affected count: %#v", impact)
	}

	affectedByID := make(map[int64]DeleteImpactItem, len(impact.Affected))
	for _, item := range impact.Affected {
		affectedByID[item.Item.ID] = item
	}
	if _, exists := affectedByID[2]; !exists {
		t.Fatalf("expected intermediate to be affected: %#v", impact)
	}
	if _, exists := affectedByID[3]; !exists {
		t.Fatalf("expected leaf to be affected: %#v", impact)
	}

	assets = append(assets, Asset{ID: 4, Name: "broken", CRT: "invalid"})
	impact, err = buildDeleteImpact(assets, 1, options)
	if err != nil {
		t.Fatal(err)
	}
	if len(impact.Affected) != 2 || impact.Affected[0].Item.ID != 2 || impact.Affected[1].Item.ID != 3 {
		t.Fatalf("unrelated invalid asset masked affected assets: %#v", impact.Affected)
	}
}

func TestBuildDeleteImpactIgnoresBaselineExpiredAsset(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	expired := issueTestCertificate(t, certificateSpec{
		CommonName: "expired-cert",
		NotBefore:  now.Add(-72 * time.Hour),
		NotAfter:   now.Add(-24 * time.Hour),
	})
	healthy := issueTestCertificate(t, certificateSpec{
		CommonName: "healthy-cert",
		NotBefore:  now.Add(-time.Hour),
		NotAfter:   now.Add(24 * time.Hour),
	})

	expiredHash, err := ComputeCRTHash(expired.CertPEM)
	if err != nil {
		t.Fatalf("compute expired crt hash: %v", err)
	}
	healthyHash, err := ComputeCRTHash(healthy.CertPEM)
	if err != nil {
		t.Fatalf("compute healthy crt hash: %v", err)
	}

	assets := []Asset{
		{
			ID:         1,
			Name:       "expired-cert",
			Source:     SourceUpload,
			AssetType:  AssetTypeCertificate,
			FormatType: FormatTypePEM,
			CRT:        expired.CertPEM,
			CRTHash:    expiredHash,
			Key:        expired.KeyPEM,
		},
		{
			ID:         2,
			Name:       "healthy-cert",
			Source:     SourceUpload,
			AssetType:  AssetTypeCertificate,
			FormatType: FormatTypePEM,
			CRT:        healthy.CertPEM,
			CRTHash:    healthyHash,
			Key:        healthy.KeyPEM,
		},
	}

	options := PrepareOptions{
		Now:                now,
		IgnoreTimeValidity: true,
		LoadSystemCertPool: func() (*x509.CertPool, error) { return x509.NewCertPool(), nil },
	}

	impact, err := buildDeleteImpact(assets, 2, options)
	if err != nil {
		t.Fatalf("build delete impact: %v", err)
	}
	if impact.Target.ID != 2 {
		t.Fatalf("unexpected target id: got %d want 2", impact.Target.ID)
	}
	if len(impact.Affected) != 0 {
		t.Fatalf("unexpected affected items: %#v", impact.Affected)
	}
}

func TestDeleteImpactIssuerLevelsAndCycle(t *testing.T) {
	root, middle, leaf := int64(1), int64(2), int64(3)
	assets := []Asset{
		{ID: leaf, IssuerAssetID: &middle},
		{ID: middle, IssuerAssetID: &root},
		{ID: root},
	}
	impact, err := buildDeleteImpact(assets, root, PrepareOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(impact.Affected) != 2 || impact.Affected[0].Item.ID != middle || impact.Affected[0].Depth != 1 || impact.Affected[1].Item.ID != leaf || impact.Affected[1].Depth != 2 {
		t.Fatalf("unexpected issuer levels: %#v", impact.Affected)
	}
	assets[2].IssuerAssetID = &leaf
	if _, err := buildDeleteImpact(assets, root, PrepareOptions{}); err == nil {
		t.Fatal("accepted cyclic issuer chain")
	}
}

func TestDeleteImpactReportsSystemPoolError(t *testing.T) {
	failure := errors.New("unavailable")
	_, err := buildDeleteImpact([]Asset{{ID: 1}, {ID: 2}}, 1, PrepareOptions{
		LoadSystemCertPool: func() (*x509.CertPool, error) { return nil, failure },
	})
	if !errors.Is(err, failure) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateAssetChainMissingIssuer(t *testing.T) {
	missing := int64(42)
	item := PreparedAsset{Asset: Asset{ID: 1, IssuerAssetID: &missing}, Certificates: []*x509.Certificate{{}}}
	if err := validateAssetChain(item, nil, nil, time.Now(), false); err == nil {
		t.Fatal("missing issuer was accepted")
	}
}
