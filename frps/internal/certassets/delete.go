package certassets

import (
	"database/sql"
	"fmt"
	"sort"
)

func buildDeleteImpact(existing []Asset, id int64, options PrepareOptions) (DeleteImpact, error) {
	byID, children := indexDescriptions(existing, options)
	target, ok := byID[id]
	if !ok {
		return DeleteImpact{}, sql.ErrNoRows
	}

	impact := DeleteImpact{Target: target}
	removed := map[int64]bool{id: true}
	depth := 1
	for level := []int64{id}; len(level) > 0; depth++ {
		var next []int64
		for _, parent := range level {
			for _, child := range children[parent] {
				if removed[child] {
					return DeleteImpact{}, fmt.Errorf("issuer_asset_id cycle detected at asset %d", child)
				}
				removed[child] = true
				impact.Affected = append(impact.Affected, DeleteImpactItem{Item: byID[child], Depth: depth})
				next = append(next, child)
			}
		}
		level = next
	}

	if len(removed) < len(existing) && !options.IgnoreSemanticValidity {
		dependencies, err := dependentAssets(existing, removed, options)
		if err != nil {
			return DeleteImpact{}, fmt.Errorf("resolve delete impact: %w", err)
		}
		for offset, ids := range dependencies {
			for _, affected := range ids {
				impact.Affected = append(impact.Affected, DeleteImpactItem{Item: byID[affected], Depth: depth - 1 + offset})
			}
		}
	}

	sort.Slice(impact.Affected, func(i, j int) bool {
		left, right := impact.Affected[i], impact.Affected[j]
		if left.Depth != right.Depth {
			return left.Depth < right.Depth
		}
		return left.Item.ID < right.Item.ID
	})
	return impact, nil
}

// 删除不会改变 PEM 内容。只解析一次，逐轮比较同一时刻、同一系统 CA 池下的链校验结果。
func dependentAssets(existing []Asset, removed map[int64]bool, options PrepareOptions) ([][]int64, error) {
	pool, err := options.systemPool()
	if err != nil {
		return nil, err
	}
	now := options.now()
	// 已经损坏的资产不参与链校验，也不能遮蔽其他资产的校验结果。
	prepared, _ := parseAssets(existing, now, options)
	remaining := indexPrepared(prepared)
	valid := func(item PreparedAsset) bool {
		return validateIssuerRelation(item, remaining) == nil &&
			validateAssetChain(item, remaining, pool, now, options.IgnoreTimeValidity) == nil
	}
	candidates := make(map[int64]PreparedAsset)
	for id, item := range remaining {
		if !removed[id] && valid(item) {
			candidates[id] = item
		}
	}
	for id := range removed {
		delete(remaining, id)
	}

	var levels [][]int64
	for {
		var affected []int64
		for id, item := range candidates {
			if !valid(item) {
				affected = append(affected, id)
			}
		}
		if len(affected) == 0 {
			return levels, nil
		}
		levels = append(levels, affected)
		for _, id := range affected {
			delete(remaining, id)
			delete(candidates, id)
		}
	}
}
