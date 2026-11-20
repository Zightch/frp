package network

import (
	"errors"
	"sync"
)

// CollectResult 描述一次脚本化采集的结果，仅供同包测试使用。
type CollectResult struct {
	Snapshot Snapshot
	Err      error
}

// ScriptedCollector 是供同包测试使用的脚本化采集器。
type ScriptedCollector struct {
	mu       sync.Mutex
	platform string
	results  []CollectResult
}

func NewScriptedCollector(platform string, results ...CollectResult) *ScriptedCollector {
	cloned := make([]CollectResult, len(results))
	for index, result := range results {
		cloned[index] = CollectResult{
			Snapshot: cloneSnapshot(result.Snapshot),
			Err:      result.Err,
		}
	}
	return &ScriptedCollector{
		platform: platform,
		results:  cloned,
	}
}

func (c *ScriptedCollector) Platform() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.platform
}

func (c *ScriptedCollector) Collect() (Snapshot, error) {
	if c == nil {
		return Snapshot{}, errors.New("collector is nil")
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.results) == 0 {
		return Snapshot{}, errors.New("unexpected extra collect")
	}

	result := c.results[0]
	c.results = c.results[1:]
	if result.Err != nil {
		return Snapshot{}, result.Err
	}
	return cloneSnapshot(result.Snapshot), nil
}
