package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/settings/entrycerts"
	"github.com/zightch/frp/frps/internal/storage"
)

func TestResolveSetMarksExpiredCertificateUnhealthy(t *testing.T) {
	store := newTestStore(t)
	manager := newTestAuthManager(t, true)
	runtime := &recordingControlTLSRuntime{}

	server, err := NewServer(
		Options{
			Addr:              "127.0.0.1:7080",
			Store:             store,
			Auth:              manager,
			ControlTLSRuntime: runtime,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test",
	)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	sessionCookie := authenticatedManagementCookie(t, manager)

	validID := createBindableEntryCertificateAsset(t, server, sessionCookie, "valid.example.com")
	expiredID := insertExpiredEntryCertificateAsset(t, store, "expired.example.com")

	bindEntryCertificate(t, server, sessionCookie, "frpc_tls", validID, http.StatusOK)
	bindEntryCertificate(t, server, sessionCookie, "frpc_tls", expiredID, http.StatusOK)

	service := entrycerts.NewService(store, entrycerts.ServiceOptions{})
	set, err := service.ResolveSet(context.Background(), entrycerts.UsageTypeFrpcTLS)
	if err != nil {
		t.Fatalf("resolve certificate set: %v", err)
	}
	if len(set.Entries) != 2 {
		t.Fatalf("expired certificates must stay loadable, got %d entries", len(set.Entries))
	}

	health := make(map[int64]bool, len(set.Entries))
	for _, entry := range set.Entries {
		health[entry.AssetID] = entry.Healthy
	}
	if !health[validID] {
		t.Fatal("valid certificate must be healthy")
	}
	if health[expiredID] {
		t.Fatal("expired certificate must not be healthy")
	}
}

func insertExpiredEntryCertificateAsset(t *testing.T, store *storage.SQL, name string) int64 {
	t.Helper()

	now := time.Now().UTC()
	crtPEM, keyPEM, der := newEntryTestCertificatePEM(t, name, now.Add(-48*time.Hour), now.Add(-12*time.Hour))
	sum := sha256.Sum256(der)

	result, err := store.Exec(
		`INSERT INTO certificate_assets (name, remark, source, asset_type, format_type, crt, crt_hash, `+"`key`"+`, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		name,
		"",
		"upload",
		"certificate",
		"pem",
		crtPEM,
		hex.EncodeToString(sum[:]),
		keyPEM,
		now.Format(storage.TimestampLayout),
		now.Format(storage.TimestampLayout),
	)
	if err != nil {
		t.Fatalf("insert expired certificate asset: %v", err)
	}
	return result.LastInsertID
}

func newEntryTestCertificatePEM(t *testing.T, commonName string, notBefore, notAfter time.Time) (string, string, []byte) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(7),
		Subject:      pkix.Name{CommonName: commonName},
		DNSNames:     []string{commonName},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}

	crtPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	return crtPEM, keyPEM, der
}
