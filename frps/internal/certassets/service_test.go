package certassets

import (
	"crypto/x509"
	"reflect"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/dbschema"
	"github.com/zightch/frp/frps/internal/testdb"
)

func TestAssetWritesMatchStoredDescriptionAndClock(t *testing.T) {
	ctx := t.Context()
	store, dbType := testdb.NewIsolatedStore(t, "frps", "assets.db")
	if err := dbschema.Ensure(ctx, store, dbType); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2035, 1, 1, 0, 0, 0, 123456789, time.UTC)
	service := NewService(store, ServiceOptions{
		Now:     func() time.Time { return now },
		Prepare: PrepareOptions{LoadSystemCertPool: func() (*x509.CertPool, error) { return x509.NewCertPool(), nil }},
	})
	root, err := service.Generate(ctx, GenerateInput{Name: "root", AssetType: AssetTypeCA, CommonName: "root.example", ValidityDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := service.Generate(ctx, GenerateInput{Name: "leaf", AssetType: AssetTypeCertificate, CommonName: "leaf.example", IssuerAssetID: &root.ID, ValidityDays: 5})
	if err != nil {
		t.Fatal(err)
	}
	if leaf.Status != AssetStatusNormal || leaf.IssuerName != "root" {
		t.Fatalf("leaf status=%q issuer=%q reason=%s", leaf.Status, leaf.IssuerName, leaf.StatusReason)
	}
	now = now.Add(time.Hour)
	updated, err := service.UpdateMetadata(ctx, leaf.ID, UpdateMetadataInput{Name: "leaf-new", Remark: " changed "})
	if err != nil {
		t.Fatal(err)
	}
	items, err := service.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || !reflect.DeepEqual(items[0], root) || !reflect.DeepEqual(items[1], updated) || updated.Name != "leaf-new" || updated.Remark != "changed" {
		t.Fatal("write responses differ from persisted certificate metadata")
	}
	now = now.Add(6 * 24 * time.Hour)
	download, err := service.DownloadOptions(ctx, leaf.ID)
	if err != nil {
		t.Fatal(err)
	}
	if download.Target.Status != AssetStatusWarning {
		t.Fatalf("expired leaf status=%q", download.Target.Status)
	}
}
