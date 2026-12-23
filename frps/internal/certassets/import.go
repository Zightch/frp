package certassets

import (
	"crypto/x509"
	"strings"
)

type CreateInput struct {
	Name   string
	Remark string
	Source Source
	CRT    string
	Key    string
}

func buildImportedAsset(input CreateInput) (Asset, error) {
	name := strings.TrimSpace(input.Name)
	remark := strings.TrimSpace(input.Remark)
	if name == "" {
		return Asset{}, validationError("name is required", ValidationIssue{
			Field:   "name",
			Code:    "required",
			Message: "name is required",
		})
	}

	crt := normalizePEMText(input.CRT)
	if crt == "" {
		return Asset{}, validationError("crt is required", ValidationIssue{
			Field:   "crt",
			Code:    "required",
			Message: "crt is required",
		})
	}

	certs, err := parseCertificatesPEM(crt)
	if err != nil {
		return Asset{}, validationError("crt must be valid PEM certificate content", ValidationIssue{
			Field:   "crt",
			Code:    "invalid_crt_pem",
			Message: "crt must be valid PEM certificate content",
		})
	}
	if len(certs) == 0 || certs[0] == nil {
		return Asset{}, validationError("crt must contain at least one certificate", ValidationIssue{
			Field:   "crt",
			Code:    "empty_certificate_chain",
			Message: "crt must contain at least one certificate",
		})
	}

	assetType := inferImportedAssetType(certs[0])

	source := input.Source
	if source == "" {
		source = SourceUpload
	}
	if source != SourceUpload {
		return Asset{}, validationError("source must be upload", ValidationIssue{
			Field:   "source",
			Code:    "invalid_source",
			Message: "source must be upload",
		})
	}

	candidate := Asset{

		Name:       name,
		Remark:     remark,
		Source:     source,
		AssetType:  assetType,
		FormatType: FormatTypePEM,
		CRT:        crt,
		CRTHash:    computeCertificateHash(certs),
		Key:        normalizePEMText(input.Key),
	}
	return candidate, nil
}

func inferImportedAssetType(leaf *x509.Certificate) AssetType {
	if leaf != nil && leaf.IsCA {
		return AssetTypeCA
	}
	return AssetTypeCertificate
}
