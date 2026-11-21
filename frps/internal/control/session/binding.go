package session

// TunnelIDForBinding 根据绑定键与会话已应用配置解析对应的隧道 ID。
// 未命中启用隧道或端口范围时返回 0。
func TunnelIDForBinding(state SessionState, key BindingKey) uint32 {
	if state.Applied == nil {
		return 0
	}

	for _, tunnel := range state.Applied.Snapshot.Tunnels {
		if !tunnel.Enabled || tunnel.Protocol != key.Protocol {
			continue
		}
		if key.Port >= tunnel.RemoteStart && key.Port <= tunnel.RemoteEnd {
			return tunnel.TunnelID
		}
	}
	return 0
}
