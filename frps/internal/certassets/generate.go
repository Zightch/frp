package certassets

import (
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"strings"
	"time"
)

type GenerateInput struct {
	Name          string
	Remark        string
	AssetType     AssetType
	IssuerAssetID *int64
	CommonName    string
	ValidityDays  int
	DNSNames      []string
	IPAddresses   []string
	KeyAlgorithm  GenerateKeyAlgorithm
	KeyBits       int
}

func buildGeneratedAsset(existing []Asset, input GenerateInput, now time.Time) (Asset, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return Asset{}, validationError("name is required", ValidationIssue{
			Field:   "name",
			Code:    "required",
			Message: "name is required",
		})
	}

	commonName := strings.TrimSpace(input.CommonName)
	if commonName == "" {
		return Asset{}, validationError("common_name is required", ValidationIssue{
			Field:   "common_name",
			Code:    "required",
			Message: "common_name is required",
		})
	}

	assetType := normalizeAssetType(input.AssetType)
	if assetType == "" {
		return Asset{}, validationError("asset_type must be certificate or ca", ValidationIssue{
			Field:   "asset_type",
			Code:    "invalid_asset_type",
			Message: "asset_type must be certificate or ca",
		})
	}

	if input.ValidityDays <= 0 || input.ValidityDays > 3650 {
		return Asset{}, validationError("validity_days must be between 1 and 3650", ValidationIssue{
			Field:   "validity_days",
			Code:    "invalid_validity_days",
			Message: "validity_days must be between 1 and 3650",
		})
	}

	keySpec, err := normalizeGenerateKeySpec(input.KeyAlgorithm, input.KeyBits)
	if err != nil {
		return Asset{}, err
	}

	issuerAssetID := normalizeIssuerAssetID(input.IssuerAssetID)
	var issuer PreparedAsset
	var hasIssuer bool
	if issuerAssetID != nil {
		source := findAssetByID(existing, *issuerAssetID)
		var item PreparedAsset
		if source != nil {
			item, err = parseAsset(*source, now, PrepareOptions{IgnoreTimeValidity: true, IgnoreSemanticValidity: true})
		}
		if source == nil || err != nil {
			return Asset{}, validationError("issuer_asset_id does not exist", ValidationIssue{
				Field:   "issuer_asset_id",
				Code:    "issuer_not_found",
				Message: "issuer_asset_id does not exist",
			})
		}
		if item.Asset.AssetType != AssetTypeCA {
			return Asset{}, validationError("issuer_asset_id must reference a ca asset", ValidationIssue{
				Field:   "issuer_asset_id",
				Code:    "issuer_not_ca",
				Message: "issuer_asset_id must reference a ca asset",
			})
		}
		if item.Asset.Source != SourceGenerated {
			return Asset{}, validationError("issuer_asset_id must reference a generated ca asset", ValidationIssue{
				Field:   "issuer_asset_id",
				Code:    "issuer_not_generated",
				Message: "issuer_asset_id must reference a generated ca asset",
			})
		}
		if !item.Asset.HasKey() {
			return Asset{}, validationError("issuer ca asset requires key to sign new certificates", ValidationIssue{
				Field:   "issuer_asset_id",
				Code:    "issuer_missing_key",
				Message: "issuer ca asset requires key to sign new certificates",
			})
		}
		issuer = item
		hasIssuer = true
	}

	if assetType == AssetTypeCertificate && !hasIssuer {
		return Asset{}, validationError("certificate generation requires issuer_asset_id", ValidationIssue{
			Field:   "issuer_asset_id",
			Code:    "issuer_required",
			Message: "certificate generation requires issuer_asset_id",
		})
	}

	dnsNames := make([]string, 0, len(input.DNSNames))
	for _, raw := range input.DNSNames {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		dnsNames = append(dnsNames, value)
	}

	ipAddresses := make([]net.IP, 0, len(input.IPAddresses))
	for _, raw := range input.IPAddresses {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		ip := net.ParseIP(value)
		if ip == nil {
			return Asset{}, validationError("ip_addresses contains invalid IP", ValidationIssue{
				Field:   "ip_addresses",
				Code:    "invalid_ip",
				Message: "ip_addresses contains invalid IP",
			})
		}
		ipAddresses = append(ipAddresses, ip)
	}

	crt, key, err := generatePEMMaterial(generateMaterialInput{
		AssetType:    assetType,
		CommonName:   commonName,
		ValidityDays: input.ValidityDays,
		DNSNames:     dnsNames,
		IPAddresses:  ipAddresses,
		KeySpec:      keySpec,
		Issuer:       issuer,
		HasIssuer:    hasIssuer,
		Now:          now.UTC(),
	})
	if err != nil {
		return Asset{}, err
	}

	crtHash, err := ComputeCRTHash(crt)
	if err != nil {
		return Asset{}, err
	}

	return Asset{

		Name:          name,
		Remark:        strings.TrimSpace(input.Remark),
		Source:        SourceGenerated,
		AssetType:     assetType,
		FormatType:    FormatTypePEM,
		CRT:           crt,
		CRTHash:       crtHash,
		Key:           key,
		IssuerAssetID: issuerAssetID,
	}, nil
}

type generateMaterialInput struct {
	AssetType    AssetType
	CommonName   string
	ValidityDays int
	DNSNames     []string
	IPAddresses  []net.IP
	KeySpec      GenerateKeySpec
	Issuer       PreparedAsset
	HasIssuer    bool
	Now          time.Time
}

func generatePEMMaterial(input generateMaterialInput) (string, string, error) {
	key, err := generatePrivateKey(input.KeySpec)
	if err != nil {
		return "", "", fmt.Errorf("generate private key: %w", err)
	}

	notBefore := input.Now.Add(-5 * time.Minute)
	if input.HasIssuer && input.Issuer.Leaf != nil && notBefore.Before(input.Issuer.Leaf.NotBefore) {
		notBefore = input.Issuer.Leaf.NotBefore
	}
	notAfter := input.Now.Add(time.Duration(input.ValidityDays) * 24 * time.Hour)
	if input.HasIssuer && input.Issuer.Leaf != nil && notAfter.After(input.Issuer.Leaf.NotAfter) {
		return "", "", validationError("requested validity exceeds issuer certificate lifetime", ValidationIssue{
			Field:   "validity_days",
			Code:    "validity_exceeds_issuer",
			Message: "requested validity exceeds issuer certificate lifetime",
		})
	}

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return "", "", fmt.Errorf("generate certificate serial: %w", err)
	}

	template := &x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			CommonName: input.CommonName,
		},
		BasicConstraintsValid: true,
		NotBefore:             notBefore,
		NotAfter:              notAfter,
	}

	if input.AssetType == AssetTypeCA {
		template.IsCA = true
		template.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign | x509.KeyUsageCRLSign
	} else {
		template.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
		template.ExtKeyUsage = []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
			x509.ExtKeyUsageClientAuth,
		}
		template.DNSNames = append([]string(nil), input.DNSNames...)
		template.IPAddresses = append([]net.IP(nil), input.IPAddresses...)
	}

	parent := template
	signer := any(key)
	if input.HasIssuer {
		parent = input.Issuer.Leaf
		signer, err = parsePrivateKeyPEM(input.Issuer.Asset.Key)
		if err != nil {
			return "", "", validationError("issuer key is invalid", ValidationIssue{
				Field:   "issuer_asset_id",
				Code:    "issuer_key_invalid",
				Message: "issuer key is invalid",
			})
		}
	}

	der, err := x509.CreateCertificate(rand.Reader, template, parent, key.Public(), signer)
	if err != nil {
		return "", "", fmt.Errorf("create certificate: %w", err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", fmt.Errorf("marshal private key: %w", err)
	}

	crt := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	return normalizePEMText(crt), normalizePEMText(keyPEM), nil
}

func normalizeAssetType(value AssetType) AssetType {
	switch AssetType(strings.ToLower(strings.TrimSpace(string(value)))) {
	case AssetTypeCertificate:
		return AssetTypeCertificate
	case AssetTypeCA:
		return AssetTypeCA
	default:
		return ""
	}
}

func normalizeIssuerAssetID(value *int64) *int64 {
	if value == nil || *value <= 0 {
		return nil
	}
	normalized := *value
	return &normalized
}
