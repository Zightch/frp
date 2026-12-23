package api

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

func parseSingleCertificatePEM(t *testing.T, value string) *x509.Certificate {
	t.Helper()

	block, rest := pem.Decode([]byte(value))
	if block == nil {
		t.Fatalf("expected certificate pem block")
	}
	if block.Type != "CERTIFICATE" {
		t.Fatalf("unexpected pem block type %q", block.Type)
	}
	if len(bytes.TrimSpace(rest)) > 0 {
		t.Fatalf("expected a single certificate pem block")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parse certificate pem: %v", err)
	}
	return cert
}

func parsePKCS8PrivateKeyPEM(t *testing.T, value string) any {
	t.Helper()

	block, rest := pem.Decode([]byte(value))
	if block == nil {
		t.Fatalf("expected private key pem block")
	}
	if block.Type != "PRIVATE KEY" {
		t.Fatalf("unexpected private key pem block type %q", block.Type)
	}
	if len(bytes.TrimSpace(rest)) > 0 {
		t.Fatalf("expected a single private key pem block")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("parse private key pem: %v", err)
	}
	return key
}

type apiTestCertificateSpec struct {
	CommonName string
	IsCA       bool
	NotBefore  time.Time
	NotAfter   time.Time
	Issuer     *apiIssuedCertificate
}

type apiIssuedCertificate struct {
	CertPEM string
	KeyPEM  string
	Cert    *x509.Certificate
	Key     *ecdsa.PrivateKey
}

func issueAPITestCertificate(t *testing.T, spec apiTestCertificateSpec) apiIssuedCertificate {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject: pkix.Name{
			CommonName: spec.CommonName,
		},
		BasicConstraintsValid: true,
		IsCA:                  spec.IsCA,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		NotBefore:             spec.NotBefore,
		NotAfter:              spec.NotAfter,
	}
	if spec.IsCA {
		template.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign | x509.KeyUsageCRLSign
	}

	parent := template
	signerKey := key
	if spec.Issuer != nil {
		parent = spec.Issuer.Cert
		signerKey = spec.Issuer.Key
	}

	der, err := x509.CreateCertificate(rand.Reader, template, parent, key.Public(), signerKey)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal private key: %v", err)
	}

	return apiIssuedCertificate{
		CertPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		KeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
		Cert:    parsed,
		Key:     key,
	}
}
