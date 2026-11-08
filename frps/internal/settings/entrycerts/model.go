package entrycerts

import (
	"crypto/tls"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/certassets"
	"github.com/zightch/frp/frps/internal/tlscerts"
)

type UsageType string

const (
	UsageTypeWebUIHTTPS UsageType = "webui_https"
	UsageTypeFrpcTLS    UsageType = "frpc_tls"
)

type Usage struct {
	ID        int64
	UsageType UsageType
	AssetID   int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// DescribedBinding is one certificate bound to a global entry certificate usage.
type DescribedBinding struct {
	BindingID           int64
	AssetID             int64
	AssetName           string
	Asset               *certassets.DescribedAsset
	Status              string
	StatusReason        string
	ResolvedChainLength int
	IsDefault           bool
	EffectiveNames      []string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// DescribedUsageSet is one global entry certificate usage with all its bindings.
type DescribedUsageSet struct {
	UsageType UsageType
	Status    string
	Bindings  []DescribedBinding
}

// ResolvedCertificateSet is the usable certificate list of one global usage,
// ordered newest binding first.
type ResolvedCertificateSet struct {
	UsageType UsageType
	Entries   []tlscerts.Entry
}

type ResolvedBinding struct {
	UsageType           UsageType
	Asset               certassets.DescribedAsset
	CertificatePEM      string
	KeyPEM              string
	TLSCertificate      tls.Certificate
	ResolvedChainLength int
}

func AllUsageTypes() []UsageType {
	return []UsageType{
		UsageTypeWebUIHTTPS,
		UsageTypeFrpcTLS,
	}
}

func NormalizeUsageType(value string) UsageType {
	switch UsageType(strings.ToLower(strings.TrimSpace(value))) {
	case UsageTypeWebUIHTTPS:
		return UsageTypeWebUIHTTPS
	case UsageTypeFrpcTLS:
		return UsageTypeFrpcTLS
	default:
		return ""
	}
}
