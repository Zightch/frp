package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/certassets"
)

func TestCertificateAssetsLifecycle(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})

	root := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/generate",
		map[string]any{
			"name":          "root-ca",
			"asset_type":    "ca",
			"common_name":   "Root CA",
			"validity_days": 365,
		},
		http.StatusCreated,
		sessionCookie,
	)
	rootItem := root.JSON["item"].(map[string]any)
	rootID := int64(rootItem["id"].(float64))
	if rootItem["can_issue"] != true {
		t.Fatalf("expected generated root ca to be issuable: %#v", rootItem)
	}

	leaf := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/generate",
		map[string]any{
			"name":            "leaf-cert",
			"asset_type":      "certificate",
			"issuer_asset_id": rootID,
			"common_name":     "leaf.example.com",
			"validity_days":   30,
			"dns_names":       []string{"leaf.example.com"},
			"ip_addresses":    []string{"127.0.0.1"},
		},
		http.StatusCreated,
		sessionCookie,
	)
	leafItem := leaf.JSON["item"].(map[string]any)
	if int64(leafItem["issuer_asset_id"].(float64)) != rootID {
		t.Fatalf("unexpected issuer_asset_id: %#v", leafItem)
	}

	list := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/certificate-assets",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	items := list.JSON["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("unexpected asset count: %#v", list.JSON)
	}

	downloadOptions := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/certificate-assets/"+strconv.FormatInt(rootID, 10)+"/download-options",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	modes := downloadOptions.JSON["modes"].([]any)
	if len(modes) != 3 {
		t.Fatalf("unexpected generated ca download modes: %#v", downloadOptions.JSON)
	}
	treeItems := downloadOptions.JSON["tree_items"].([]any)
	if len(treeItems) != 2 {
		t.Fatalf("unexpected generated ca tree items: %#v", downloadOptions.JSON)
	}

	impact := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/certificate-assets/"+strconv.FormatInt(rootID, 10)+"/delete-impact",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if impact.JSON["requires_confirmation"] != true {
		t.Fatalf("expected delete impact confirmation: %#v", impact.JSON)
	}
	affectedItems := impact.JSON["affected_items"].([]any)
	if len(affectedItems) != 1 {
		t.Fatalf("unexpected affected items: %#v", impact.JSON)
	}

	deleteBlocked := performRequest(
		t,
		server.Handler(),
		http.MethodDelete,
		"/api/v1/certificate-assets/"+strconv.FormatInt(rootID, 10),
		nil,
		http.StatusConflict,
		sessionCookie,
	)
	if deleteBlocked.JSON["error_code"] != "certificate_asset_delete_requires_confirmation" {
		t.Fatalf("unexpected delete blocked payload: %#v", deleteBlocked.JSON)
	}

	deleted := performRequest(
		t,
		server.Handler(),
		http.MethodDelete,
		"/api/v1/certificate-assets/"+strconv.FormatInt(rootID, 10)+"?cascade=true",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if deleted.JSON["deleted"] != true {
		t.Fatalf("unexpected delete response: %#v", deleted.JSON)
	}

	listAfterDelete := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/certificate-assets",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if len(listAfterDelete.JSON["items"].([]any)) != 0 {
		t.Fatalf("expected empty asset list after delete: %#v", listAfterDelete.JSON)
	}
}

func TestCertificateAssetsExpiredAssetStillListsAndDeletes(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	expired := issueAPITestCertificate(t, apiTestCertificateSpec{
		CommonName: "staticplant.top",
		NotBefore:  now.Add(-48 * time.Hour),
		NotAfter:   now.Add(-12 * time.Hour),
	})
	crtHash, err := certassets.ComputeCRTHash(expired.CertPEM)
	if err != nil {
		t.Fatalf("compute crt hash: %v", err)
	}
	expiredID, err := certassets.InsertAsset(context.Background(), store, certassets.Asset{
		Name:       "staticplant.top",
		Source:     certassets.SourceUpload,
		AssetType:  certassets.AssetTypeCertificate,
		FormatType: certassets.FormatTypePEM,
		CRT:        expired.CertPEM,
		CRTHash:    crtHash,
		Key:        expired.KeyPEM,
		CreatedAt:  now,
		UpdatedAt:  now,
	})
	if err != nil {
		t.Fatalf("insert expired asset: %v", err)
	}

	list := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/certificate-assets",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	items := list.JSON["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("unexpected asset count: %#v", list.JSON)
	}
	item := items[0].(map[string]any)
	if int64(item["id"].(float64)) != expiredID {
		t.Fatalf("unexpected listed asset: %#v", item)
	}
	if item["not_after"] == "" {
		t.Fatalf("expected expired asset to keep not_after metadata: %#v", item)
	}
	if item["status"] != "warning" {
		t.Fatalf("expected expired asset to be warning, got %#v", item)
	}
	if item["status_reason"] == "" {
		t.Fatalf("expected expired asset to carry warning reason: %#v", item)
	}

	impact := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/certificate-assets/"+strconv.FormatInt(expiredID, 10)+"/delete-impact",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if impact.JSON["target"].(map[string]any)["id"].(float64) != float64(expiredID) {
		t.Fatalf("unexpected delete impact target: %#v", impact.JSON)
	}

	deleted := performRequest(
		t,
		server.Handler(),
		http.MethodDelete,
		"/api/v1/certificate-assets/"+strconv.FormatInt(expiredID, 10),
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if deleted.JSON["deleted"] != true {
		t.Fatalf("unexpected delete response: %#v", deleted.JSON)
	}

	listAfterDelete := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/certificate-assets",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if len(listAfterDelete.JSON["items"].([]any)) != 0 {
		t.Fatalf("expected empty asset list after delete: %#v", listAfterDelete.JSON)
	}
}

func TestCertificateAssetsGenerateSupportsCustomKeySpec(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})

	root := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/generate",
		map[string]any{
			"name":          "rsa-root-ca",
			"asset_type":    "ca",
			"common_name":   "RSA Root CA",
			"validity_days": 365,
			"key_algorithm": "rsa",
			"key_bits":      3072,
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
			"name":            "ecdsa-leaf-cert",
			"asset_type":      "certificate",
			"issuer_asset_id": rootID,
			"common_name":     "leaf.example.com",
			"validity_days":   30,
			"key_algorithm":   "ecdsa",
			"key_bits":        384,
		},
		http.StatusCreated,
		sessionCookie,
	)
	leafID := int64(leaf.JSON["item"].(map[string]any)["id"].(float64))

	ed25519Leaf := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/generate",
		map[string]any{
			"name":            "ed25519-leaf-cert",
			"asset_type":      "certificate",
			"issuer_asset_id": rootID,
			"common_name":     "ed25519.example.com",
			"validity_days":   30,
			"key_algorithm":   "ed25519",
			"key_bits":        256,
		},
		http.StatusCreated,
		sessionCookie,
	)
	ed25519LeafID := int64(ed25519Leaf.JSON["item"].(map[string]any)["id"].(float64))

	rootAsset, err := certassets.LoadAssetByID(context.Background(), store, rootID)
	if err != nil {
		t.Fatalf("load generated root asset: %v", err)
	}
	rootCert := parseSingleCertificatePEM(t, rootAsset.CRT)
	if rootCert.PublicKeyAlgorithm != x509.RSA {
		t.Fatalf("expected generated root certificate to use RSA, got %v", rootCert.PublicKeyAlgorithm)
	}
	rootKey, ok := parsePKCS8PrivateKeyPEM(t, rootAsset.Key).(*rsa.PrivateKey)
	if !ok {
		t.Fatalf("expected generated root key to be RSA")
	}
	if bits := rootKey.N.BitLen(); bits != 3072 {
		t.Fatalf("expected generated root key bits 3072, got %d", bits)
	}

	leafAsset, err := certassets.LoadAssetByID(context.Background(), store, leafID)
	if err != nil {
		t.Fatalf("load generated leaf asset: %v", err)
	}
	leafCert := parseSingleCertificatePEM(t, leafAsset.CRT)
	if leafCert.PublicKeyAlgorithm != x509.ECDSA {
		t.Fatalf("expected generated leaf certificate to use ECDSA, got %v", leafCert.PublicKeyAlgorithm)
	}
	leafKey, ok := parsePKCS8PrivateKeyPEM(t, leafAsset.Key).(*ecdsa.PrivateKey)
	if !ok {
		t.Fatalf("expected generated leaf key to be ECDSA")
	}
	if bits := leafKey.Curve.Params().BitSize; bits != 384 {
		t.Fatalf("expected generated leaf key bits 384, got %d", bits)
	}

	ed25519Asset, err := certassets.LoadAssetByID(context.Background(), store, ed25519LeafID)
	if err != nil {
		t.Fatalf("load generated ed25519 leaf asset: %v", err)
	}
	ed25519Cert := parseSingleCertificatePEM(t, ed25519Asset.CRT)
	if ed25519Cert.PublicKeyAlgorithm != x509.Ed25519 {
		t.Fatalf("expected generated ed25519 certificate to use Ed25519, got %v", ed25519Cert.PublicKeyAlgorithm)
	}
	ed25519Key, ok := parsePKCS8PrivateKeyPEM(t, ed25519Asset.Key).(ed25519.PrivateKey)
	if !ok {
		t.Fatalf("expected generated ed25519 key to be Ed25519")
	}
	if seedSize := ed25519Key.Seed(); len(seedSize) != ed25519.SeedSize {
		t.Fatalf("expected generated ed25519 seed size %d, got %d", ed25519.SeedSize, len(seedSize))
	}
}

func TestCertificateAssetsGenerateRejectsInvalidKeyBits(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})
	response := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/generate",
		map[string]any{
			"name":          "bad-rsa-ca",
			"asset_type":    "ca",
			"common_name":   "Bad RSA CA",
			"validity_days": 365,
			"key_algorithm": "rsa",
			"key_bits":      256,
		},
		http.StatusUnprocessableEntity,
		sessionCookie,
	)
	if response.JSON["error_code"] != "certificate_asset_validation_failed" {
		t.Fatalf("unexpected error code: %#v", response.JSON)
	}

	details := response.JSON["details"].(map[string]any)
	issues := details["issues"].([]any)
	if len(issues) == 0 {
		t.Fatalf("expected validation issues: %#v", response.JSON)
	}
	firstIssue := issues[0].(map[string]any)
	if firstIssue["field"] != "key_bits" {
		t.Fatalf("unexpected validation issue: %#v", firstIssue)
	}
}

func TestCertificateAssetsUpdateMetadata(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})

	created := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/generate",
		map[string]any{
			"name":          "editable-ca",
			"remark":        "before",
			"asset_type":    "ca",
			"common_name":   "Editable CA",
			"validity_days": 365,
		},
		http.StatusCreated,
		sessionCookie,
	)
	assetID := int64(created.JSON["item"].(map[string]any)["id"].(float64))

	updated := performRequest(
		t,
		server.Handler(),
		http.MethodPatch,
		"/api/v1/certificate-assets/"+strconv.FormatInt(assetID, 10),
		map[string]any{
			"name":   "editable-ca-renamed",
			"remark": "after",
		},
		http.StatusOK,
		sessionCookie,
	)
	updatedItem := updated.JSON["item"].(map[string]any)
	if updatedItem["name"] != "editable-ca-renamed" {
		t.Fatalf("unexpected updated name: %#v", updated.JSON)
	}
	if updatedItem["remark"] != "after" {
		t.Fatalf("unexpected updated remark: %#v", updated.JSON)
	}

	list := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/certificate-assets",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	items := list.JSON["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("unexpected asset list after update: %#v", list.JSON)
	}
	item := items[0].(map[string]any)
	if item["name"] != "editable-ca-renamed" || item["remark"] != "after" {
		t.Fatalf("unexpected listed item after update: %#v", item)
	}
}

func TestCertificateAssetsUpdateMetadataRejectsNameConflict(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})

	first := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/generate",
		map[string]any{
			"name":          "first-ca",
			"asset_type":    "ca",
			"common_name":   "First CA",
			"validity_days": 365,
		},
		http.StatusCreated,
		sessionCookie,
	)
	second := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/generate",
		map[string]any{
			"name":          "second-ca",
			"asset_type":    "ca",
			"common_name":   "Second CA",
			"validity_days": 365,
		},
		http.StatusCreated,
		sessionCookie,
	)
	secondID := int64(second.JSON["item"].(map[string]any)["id"].(float64))

	conflict := performRequest(
		t,
		server.Handler(),
		http.MethodPatch,
		"/api/v1/certificate-assets/"+strconv.FormatInt(secondID, 10),
		map[string]any{
			"name":   first.JSON["item"].(map[string]any)["name"],
			"remark": "conflict",
		},
		http.StatusConflict,
		sessionCookie,
	)
	if conflict.JSON["error_code"] != "certificate_asset_name_conflict" {
		t.Fatalf("unexpected update conflict payload: %#v", conflict.JSON)
	}
}
