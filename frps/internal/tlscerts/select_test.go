package tlscerts

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"reflect"
	"testing"
	"time"
)

func TestSelectPrefersExactNameOverWildcard(t *testing.T) {
	wildcard := newEntry(t, 1, 200, true, "*.example.com")
	exact := newEntry(t, 2, 100, true, "a.example.com")

	selected, ok := Select([]Entry{wildcard, exact}, "a.example.com")
	if !ok {
		t.Fatal("expected a certificate")
	}
	if selected.BindingID != exact.BindingID {
		t.Fatalf("expected exact match, got binding %d", selected.BindingID)
	}
}

func TestSelectPrefersHealthyCertificate(t *testing.T) {
	unhealthy := newEntry(t, 1, 200, false, "a.example.com")
	wildcardHealthy := newEntry(t, 2, 100, true, "*.example.com")

	selected, ok := Select([]Entry{unhealthy, wildcardHealthy}, "a.example.com")
	if !ok {
		t.Fatal("expected a certificate")
	}
	if selected.BindingID != wildcardHealthy.BindingID {
		t.Fatalf("expected healthy certificate, got binding %d", selected.BindingID)
	}
}

func TestSelectPrefersNewestWithinSameClass(t *testing.T) {
	older := newEntry(t, 1, 100, true, "a.example.com")
	newer := newEntry(t, 2, 200, true, "a.example.com")

	selected, ok := Select([]Entry{newer, older}, "a.example.com")
	if !ok {
		t.Fatal("expected a certificate")
	}
	if selected.BindingID != newer.BindingID {
		t.Fatalf("expected newest binding, got %d", selected.BindingID)
	}
}

func TestSelectFallsBackToNewestHealthyWhenNameIsUnknown(t *testing.T) {
	older := newEntry(t, 1, 100, true, "a.example.com")
	newerUnhealthy := newEntry(t, 2, 200, false, "b.example.com")

	selected, ok := Select([]Entry{newerUnhealthy, older}, "unknown.example.com")
	if !ok {
		t.Fatal("expected a certificate")
	}
	if selected.BindingID != older.BindingID {
		t.Fatalf("expected fallback to newest healthy binding, got %d", selected.BindingID)
	}

	selected, ok = Select([]Entry{newerUnhealthy, older}, "")
	if !ok || selected.BindingID != older.BindingID {
		t.Fatalf("expected empty server name to use the newest healthy binding: %#v", selected)
	}
}

func TestSelectMatchesIPAddress(t *testing.T) {
	ipEntry := newEntry(t, 1, 100, true, "10.0.0.1")
	other := newEntry(t, 2, 200, true, "a.example.com")

	selected, ok := Select([]Entry{other, ipEntry}, "10.0.0.1")
	if !ok {
		t.Fatal("expected a certificate")
	}
	if selected.BindingID != ipEntry.BindingID {
		t.Fatalf("expected IP match, got %d", selected.BindingID)
	}
}

func TestEffectiveNamesAssignsEachNameToTheWinningBinding(t *testing.T) {
	exact := newEntry(t, 1, 100, true, "a.example.com")
	wildcard := newEntry(t, 2, 200, true, "*.example.com", "*.other.com")

	effective := EffectiveNames([]Entry{wildcard, exact})
	want := map[int64][]string{
		exact.BindingID:    {"a.example.com"},
		wildcard.BindingID: {"*.example.com", "*.other.com"},
	}
	if !reflect.DeepEqual(effective, want) {
		t.Fatalf("unexpected effective names: %#v", effective)
	}
}

func newEntry(t *testing.T, assetID, bindingID int64, healthy bool, dnsNames ...string) Entry {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	var ips []net.IP
	var dns []string
	for _, name := range dnsNames {
		if ip := net.ParseIP(name); ip != nil {
			ips = append(ips, ip)
			continue
		}
		dns = append(dns, name)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(bindingID),
		Subject:      pkix.Name{CommonName: dnsNames[0]},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     dns,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}

	return Entry{
		AssetID:   assetID,
		BindingID: bindingID,
		Certificate: tls.Certificate{
			Certificate: [][]byte{der},
			PrivateKey:  key,
			Leaf:        leaf,
		},
		Healthy: healthy,
	}
}

func TestSameSetDetectsHealthAndBindingChanges(t *testing.T) {
	first := newEntry(t, 1, 100, true, "a.example.com")
	second := newEntry(t, 2, 200, true, "b.example.com")

	if !SameSet([]Entry{second, first}, []Entry{second, first}) {
		t.Fatal("identical sets must compare equal")
	}
	if SameSet([]Entry{second, first}, []Entry{second}) {
		t.Fatal("different lengths must not compare equal")
	}

	unhealthy := second
	unhealthy.Healthy = false
	if SameSet([]Entry{second, first}, []Entry{unhealthy, first}) {
		t.Fatal("health change must not compare equal")
	}

	rebound := second
	rebound.BindingID = 201
	if SameSet([]Entry{second, first}, []Entry{rebound, first}) {
		t.Fatal("binding change must not compare equal")
	}
}
