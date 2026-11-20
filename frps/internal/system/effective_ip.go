package system

import (
	"fmt"
	"net"
	"strings"
)

const (
	// Any represents a dual-stack wildcard listener. It is expanded to AnyIPv4
	// and AnyIPv6 before opening network sockets.
	Any     = "any"
	AnyIPv4 = "0.0.0.0"
	AnyIPv6 = "::"
)

func NormalizeListenIP(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("ip literal is required")
	}
	if strings.EqualFold(value, Any) {
		return Any, nil
	}

	normalized, ok := normalizeListenIP(net.ParseIP(value))
	if !ok {
		return "", fmt.Errorf("must be a valid ip literal")
	}

	return normalized, nil
}

// normalizeListenIP 把 net.IP 规范化成 IPv4/IPv6 字面量。
func normalizeListenIP(raw net.IP) (string, bool) {
	if raw == nil {
		return "", false
	}
	if ipv4 := raw.To4(); ipv4 != nil {
		return ipv4.String(), true
	}
	if ipv6 := raw.To16(); ipv6 != nil {
		return ipv6.String(), true
	}
	return "", false
}

func IsSpecialListenIP(addr string) bool {
	switch value := strings.TrimSpace(addr); {
	case strings.EqualFold(value, Any):
		return true
	case value == AnyIPv4, value == AnyIPv6:
		return true
	default:
		return false
	}
}

// ExpandListenIPs returns the concrete listener addresses represented by an
// effective IP. All ordinary addresses are returned unchanged; Any expands to
// one IPv4 and one IPv6 wildcard address.
func ExpandListenIPs(addr string) []string {
	if strings.EqualFold(strings.TrimSpace(addr), Any) {
		return []string{AnyIPv4, AnyIPv6}
	}
	return []string{addr}
}
