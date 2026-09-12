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

	normalized, ok := normalizeIP(net.ParseIP(value))
	if !ok {
		return "", fmt.Errorf("must be a valid ip literal")
	}

	return normalized.Addr, nil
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
