package certassets

import (
	"context"
	"database/sql"
	"fmt"
)

type DownloadMode string

const (
	DownloadModeOriginal DownloadMode = "original"
	DownloadModeSingle   DownloadMode = "single"
	DownloadModeChain    DownloadMode = "chain"
	DownloadModeTree     DownloadMode = "tree"
)

type DownloadModeOption struct {
	Mode    DownloadMode `json:"mode"`
	Default bool         `json:"default"`
}

type DownloadChainItem struct {
	Item  DescribedAsset `json:"item"`
	Depth int            `json:"depth"`
}

type DownloadTreeItem struct {
	Item          DescribedAsset `json:"item"`
	ParentAssetID *int64         `json:"parent_asset_id,omitempty"`
	Depth         int            `json:"depth"`
}

type DownloadOptions struct {
	Target     DescribedAsset       `json:"target"`
	Modes      []DownloadModeOption `json:"modes"`
	ChainItems []DownloadChainItem  `json:"chain_items,omitempty"`
	TreeItems  []DownloadTreeItem   `json:"tree_items,omitempty"`
}

func (s *Service) DownloadOptions(ctx context.Context, id int64) (DownloadOptions, error) {
	if s == nil || s.store == nil {
		return DownloadOptions{}, fmt.Errorf("certificate asset service store is nil")
	}

	assets, err := ListAssetsWithConn(ctx, s.store)
	if err != nil {
		return DownloadOptions{}, err
	}
	describedByID, children := indexDescriptions(assets, s.managementPrepareOptionsAt(s.now()))
	target, ok := describedByID[id]
	if !ok {
		return DownloadOptions{}, sql.ErrNoRows
	}
	options := DownloadOptions{Target: target}

	if target.Source == SourceUpload {
		options.Modes = []DownloadModeOption{
			{Mode: DownloadModeOriginal, Default: true},
		}
		return options, nil
	}

	options.Modes = append(options.Modes,
		DownloadModeOption{Mode: DownloadModeSingle, Default: true},
		DownloadModeOption{Mode: DownloadModeChain, Default: false},
	)

	current := target
	depth := 0
	for {
		if depth >= len(describedByID) {
			return DownloadOptions{}, fmt.Errorf("issuer_asset_id cycle detected at asset %d", current.ID)
		}
		options.ChainItems = append(options.ChainItems, DownloadChainItem{
			Item:  current,
			Depth: depth,
		})
		if !current.HasIssuer() {
			break
		}
		next, exists := describedByID[*current.IssuerAssetID]
		if !exists {
			break
		}
		current = next
		depth++
	}

	if target.AssetType != AssetTypeCA {
		return options, nil
	}

	options.Modes = append(options.Modes, DownloadModeOption{Mode: DownloadModeTree, Default: false})

	var walk func(parentID int64, depth int)
	walk = func(parentID int64, depth int) {
		item := describedByID[parentID]
		options.TreeItems = append(options.TreeItems, DownloadTreeItem{
			Item:          item,
			ParentAssetID: item.IssuerAssetID,
			Depth:         depth,
		})
		for _, child := range children[parentID] {
			walk(child, depth+1)
		}
	}
	walk(id, 0)

	return options, nil
}
