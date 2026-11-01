package entrycerts

import (
	"crypto/tls"
	"crypto/x509"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/certassets"
	"github.com/zightch/frp/frps/internal/tlscerts"
)

type TargetType string

const (
	TargetTypeGlobal TargetType = "global"
	TargetTypeTunnel TargetType = "tunnel"
)

type UsageType string

const (
	UsageTypeWebUIHTTPS              UsageType = "webui_https"
	UsageTypeFrpcTLS                 UsageType = "frpc_tls"
	UsageTypeTunnelListenServerCert  UsageType = "tunnel_listen_server_cert"
	UsageTypeTunnelListenClientCA    UsageType = "tunnel_listen_client_ca"
	UsageTypeTunnelBackendClientCert UsageType = "tunnel_backend_client_cert"
	UsageTypeTunnelBackendCA         UsageType = "tunnel_backend_ca"
)

const globalTargetID int64 = 0

type Usage struct {
	ID         int64
	TargetType TargetType
	UsageType  UsageType
	TargetID   int64
	AssetID    int64
	Enabled    bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// DescribedBinding is one certificate bound to a global entry certificate usage.
type DescribedBinding struct {
	BindingID           int64
	AssetID             int64
	AssetName           string
	Asset               *certassets.DescribedAsset
	Enabled             bool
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

type ResolvedCAPool struct {
	UsageType UsageType
	Assets    []certassets.DescribedAsset
	PEM       string
	Pool      *x509.CertPool
}

func GlobalUsageTypes() []UsageType {
	return []UsageType{
		UsageTypeWebUIHTTPS,
		UsageTypeFrpcTLS,
	}
}

func AllUsageTypes() []UsageType {
	return []UsageType{
		UsageTypeWebUIHTTPS,
		UsageTypeFrpcTLS,
		UsageTypeTunnelListenServerCert,
		UsageTypeTunnelListenClientCA,
		UsageTypeTunnelBackendClientCert,
		UsageTypeTunnelBackendCA,
	}
}

func NormalizeTargetType(value string) TargetType {
	switch TargetType(strings.ToLower(strings.TrimSpace(value))) {
	case TargetTypeGlobal:
		return TargetTypeGlobal
	case TargetTypeTunnel:
		return TargetTypeTunnel
	default:
		return ""
	}
}

func NormalizeUsageType(value string) UsageType {
	switch UsageType(strings.ToLower(strings.TrimSpace(value))) {
	case UsageTypeWebUIHTTPS:
		return UsageTypeWebUIHTTPS
	case UsageTypeFrpcTLS:
		return UsageTypeFrpcTLS
	case UsageTypeTunnelListenServerCert:
		return UsageTypeTunnelListenServerCert
	case UsageTypeTunnelListenClientCA:
		return UsageTypeTunnelListenClientCA
	case UsageTypeTunnelBackendClientCert:
		return UsageTypeTunnelBackendClientCert
	case UsageTypeTunnelBackendCA:
		return UsageTypeTunnelBackendCA
	default:
		return ""
	}
}

func IsMultiBindingUsage(value UsageType) bool {
	switch value {
	case UsageTypeWebUIHTTPS, UsageTypeFrpcTLS, UsageTypeTunnelListenClientCA, UsageTypeTunnelBackendCA:
		return true
	default:
		return false
	}
}
