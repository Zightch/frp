package certassets

import (
	"strings"
)

type ValidationIssue struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ValidationError struct {
	Message string
	Issues  []ValidationIssue
}

func (e *ValidationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if len(e.Issues) == 0 {
		return "certificate asset validation failed"
	}
	return e.Issues[0].Message
}

type NameConflictError struct {
	Name string
}

func (e *NameConflictError) Error() string {
	if e == nil {
		return ""
	}
	return "certificate asset name already exists"
}

type DuplicateAsset struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	AssetType AssetType `json:"asset_type"`
}

type DuplicateContentError struct {
	Message    string
	Duplicates []DuplicateAsset
}

func (e *DuplicateContentError) Error() string {
	if e == nil {
		return ""
	}
	if strings.TrimSpace(e.Message) != "" {
		return e.Message
	}
	return "certificate asset content already exists"
}

type DeleteImpactItem struct {
	Item  DescribedAsset `json:"item"`
	Depth int            `json:"depth"`
}

type DeleteImpact struct {
	Target   DescribedAsset     `json:"target"`
	Affected []DeleteImpactItem `json:"affected"`
}

type DeleteRequiresConfirmationError struct {
	Impact DeleteImpact
}

func (e *DeleteRequiresConfirmationError) Error() string {
	if e == nil {
		return ""
	}
	return "deleting this certificate asset will affect dependent assets"
}

type DeleteResult struct {
	DeletedIDs []int64
}

func validationError(message string, issues ...ValidationIssue) error {
	return &ValidationError{
		Message: message,
		Issues:  append([]ValidationIssue(nil), issues...),
	}
}
