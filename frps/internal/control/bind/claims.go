package bind

import (
	"github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/internal/system"
)

func ExpandBindings(effectiveIP string, tunnels []session.DesiredTunnelRuntime) []session.BindingKey {
	keys := make([]session.BindingKey, 0, len(tunnels))
	listenIPs := system.ExpandListenIPs(effectiveIP)
	for _, tunnel := range tunnels {
		if !tunnel.Enabled {
			continue
		}
		for port := tunnel.RemoteStart; port <= tunnel.RemoteEnd; port++ {
			for _, listenIP := range listenIPs {
				keys = append(keys, session.BindingKey{
					Protocol:    tunnel.Protocol,
					EffectiveIP: listenIP,
					Port:        port,
				})
			}
			if port == tunnel.RemoteEnd {
				break
			}
		}
	}
	return keys
}
