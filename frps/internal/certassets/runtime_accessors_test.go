package certassets

// AssetCount 和 SystemCACount 只为测试提供可观察计数，生产代码不需要这两个访问器。

func (r *Runtime) AssetCount() int {
	if r == nil {
		return 0
	}
	return len(r.assets)
}

func (r *Runtime) SystemCACount() int {
	if r == nil {
		return 0
	}
	return r.systemCACount
}
