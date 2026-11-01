// Package tlscerts selects the server certificate for an incoming TLS
// handshake. Callers pass entries ordered newest binding first; ties inside the
// same match class are resolved by that order.
package tlscerts

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"net"
	"strings"
)

// Entry is one server certificate candidate bound to an entry certificate usage.
type Entry struct {
	AssetID     int64
	BindingID   int64
	Certificate tls.Certificate
	// Healthy is false when the asset carries a validity or chain warning. Such
	// entries are still served, but only after every healthy candidate.
	Healthy bool
}

// Leaf returns the parsed leaf certificate.
func (e Entry) Leaf() *x509.Certificate {
	if e.Certificate.Leaf != nil {
		return e.Certificate.Leaf
	}
	if len(e.Certificate.Certificate) == 0 {
		return nil
	}
	leaf, err := x509.ParseCertificate(e.Certificate.Certificate[0])
	if err != nil {
		return nil
	}
	return leaf
}

// Names returns the DNS names and IP addresses covered by the certificate.
func (e Entry) Names() []string {
	leaf := e.Leaf()
	if leaf == nil {
		return nil
	}
	names := make([]string, 0, len(leaf.DNSNames)+len(leaf.IPAddresses))
	names = append(names, leaf.DNSNames...)
	for _, ip := range leaf.IPAddresses {
		names = append(names, ip.String())
	}
	return names
}

// Select picks the certificate for serverName.
//
// Order of preference:
//  1. healthy candidates before candidates with a validity or chain warning
//  2. exact DNS or IP match before wildcard match
//  3. newest binding first
//
// An empty or unmatched server name falls back to the newest healthy
// certificate, then to the newest certificate.
func Select(entries []Entry, serverName string) (*Entry, bool) {
	if len(entries) == 0 {
		return nil, false
	}

	name := normalizeName(serverName)
	if name != "" {
		for _, healthyOnly := range []bool{true, false} {
			if entry := matchExact(entries, name, healthyOnly); entry != nil {
				return entry, true
			}
			if entry := matchHost(entries, name, healthyOnly); entry != nil {
				return entry, true
			}
		}
	}

	return defaultEntry(entries)
}

// EffectiveNames maps binding id to the names that binding actually serves once
// overlapping certificates are taken into account.
func EffectiveNames(entries []Entry) map[int64][]string {
	result := make(map[int64][]string, len(entries))
	seen := make(map[string]struct{})

	for i := range entries {
		for _, name := range entries[i].Names() {
			key := normalizeName(name)
			if key == "" {
				continue
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}

			selected, ok := Select(entries, name)
			if !ok {
				continue
			}
			result[selected.BindingID] = append(result[selected.BindingID], name)
		}
	}
	return result
}

// SameSet reports whether two certificate sets would serve identically, so a
// periodic revalidation can skip replacing an unchanged runtime set.
func SameSet(left, right []Entry) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i].AssetID != right[i].AssetID ||
			left[i].BindingID != right[i].BindingID ||
			left[i].Healthy != right[i].Healthy ||
			!sameCertificate(left[i].Certificate, right[i].Certificate) {
			return false
		}
	}
	return true
}

func sameCertificate(left, right tls.Certificate) bool {
	if len(left.Certificate) != len(right.Certificate) {
		return false
	}
	for i := range left.Certificate {
		if !bytes.Equal(left.Certificate[i], right.Certificate[i]) {
			return false
		}
	}
	return true
}

func defaultEntry(entries []Entry) (*Entry, bool) {
	for i := range entries {
		if entries[i].Healthy {
			return &entries[i], true
		}
	}
	return &entries[0], true
}

func matchExact(entries []Entry, name string, healthyOnly bool) *Entry {
	ip := net.ParseIP(name)
	for i := range entries {
		entry := &entries[i]
		if healthyOnly && !entry.Healthy {
			continue
		}
		leaf := entry.Leaf()
		if leaf == nil {
			continue
		}
		if ip != nil {
			if containsIP(leaf.IPAddresses, ip) {
				return entry
			}
			continue
		}
		for _, dnsName := range leaf.DNSNames {
			if strings.EqualFold(strings.TrimSuffix(dnsName, "."), name) {
				return entry
			}
		}
	}
	return nil
}

func matchHost(entries []Entry, name string, healthyOnly bool) *Entry {
	for i := range entries {
		entry := &entries[i]
		if healthyOnly && !entry.Healthy {
			continue
		}
		leaf := entry.Leaf()
		if leaf == nil {
			continue
		}
		if err := leaf.VerifyHostname(name); err == nil {
			return entry
		}
	}
	return nil
}

func normalizeName(value string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(value), "."))
}

func containsIP(values []net.IP, target net.IP) bool {
	for _, value := range values {
		if value.Equal(target) {
			return true
		}
	}
	return false
}
