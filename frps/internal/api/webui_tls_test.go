package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/tlscerts"
)

func TestWebUITLSSelectsCertificateBySNI(t *testing.T) {
	server := &Server{}
	first := newWebUITestCertificate(t, "first.example.com")
	second := newWebUITestCertificate(t, "second.example.com")

	if err := server.EnableWebUIHTTPS([]tlscerts.Entry{
		{Certificate: second, Healthy: true},
		{Certificate: first, Healthy: true},
	}); err != nil {
		t.Fatalf("enable webui https: %v", err)
	}

	certificate, err := server.currentWebUITLSCertificate(&tls.ClientHelloInfo{ServerName: "first.example.com"})
	if err != nil {
		t.Fatalf("select certificate: %v", err)
	}
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "first.example.com" {
		t.Fatalf("unexpected certificate selected: %#v", leaf.DNSNames)
	}

	certificate, err = server.currentWebUITLSCertificate(&tls.ClientHelloInfo{ServerName: "unknown.example.com"})
	if err != nil {
		t.Fatalf("select certificate for unknown name: %v", err)
	}
	leaf, err = x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "second.example.com" {
		t.Fatalf("unexpected fallback certificate: %#v", leaf.DNSNames)
	}

	if err := server.DisableWebUIHTTPS(); err != nil {
		t.Fatalf("disable webui https: %v", err)
	}
	if _, err := server.currentWebUITLSCertificate(&tls.ClientHelloInfo{ServerName: "first.example.com"}); err == nil {
		t.Fatal("expected certificate to be unavailable after disabling")
	}
}

func newWebUITestCertificate(t *testing.T, dnsName string) tls.Certificate {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{dnsName},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	}
}
