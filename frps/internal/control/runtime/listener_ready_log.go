package runtime

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	controllistener "github.com/zightch/frp/frps/internal/control/runtime/listener"
)

func logTCPTunnelListenersReady(logger Logger, runtimes []controllistener.TCPTunnelListener) {
	if logger == nil || len(runtimes) == 0 {
		return
	}
	if !shouldSummarizeTunnelListenerReady(runtimes[0].Tunnel.RemoteStart, runtimes[0].Tunnel.RemoteEnd) {
		for _, runtime := range runtimes {
			logger.Info(
				"tcp tunnel listener ready",
				"tunnel_id", runtime.Tunnel.TunnelID,
				"remote_port", runtime.RemotePort,
				"addr", runtime.Listener.Addr().String(),
			)
		}
		return
	}

	hosts := make([]string, 0, 2)
	seen := make(map[string]struct{}, 2)
	for _, runtime := range runtimes {
		host := hostFromListenAddr(runtime.Listener.Addr().String())
		if _, ok := seen[host]; ok {
			continue
		}
		seen[host] = struct{}{}
		hosts = append(hosts, host)
	}
	start := runtimes[0].Tunnel.RemoteStart
	end := runtimes[0].Tunnel.RemoteEnd
	logger.Info(
		"tcp tunnel listener ready",
		"tunnel_id", runtimes[0].Tunnel.TunnelID,
		"remote_port_start", start,
		"remote_port_end", end,
		"listener_count", len(runtimes),
		"addr", formatListenerAddrSummary(hosts, start, end),
	)
}

func logUDPTunnelListenersReady(logger Logger, runtimes []controllistener.UDPTunnelListener) {
	if logger == nil || len(runtimes) == 0 {
		return
	}
	if !shouldSummarizeTunnelListenerReady(runtimes[0].Tunnel.RemoteStart, runtimes[0].Tunnel.RemoteEnd) {
		for _, runtime := range runtimes {
			logger.Info(
				"udp tunnel listener ready",
				"tunnel_id", runtime.Tunnel.TunnelID,
				"remote_port", runtime.RemotePort,
				"addr", runtime.Listener.LocalAddr().String(),
			)
		}
		return
	}

	hosts := make([]string, 0, 2)
	seen := make(map[string]struct{}, 2)
	for _, runtime := range runtimes {
		host := hostFromListenAddr(runtime.Listener.LocalAddr().String())
		if _, ok := seen[host]; ok {
			continue
		}
		seen[host] = struct{}{}
		hosts = append(hosts, host)
	}
	start := runtimes[0].Tunnel.RemoteStart
	end := runtimes[0].Tunnel.RemoteEnd
	logger.Info(
		"udp tunnel listener ready",
		"tunnel_id", runtimes[0].Tunnel.TunnelID,
		"remote_port_start", start,
		"remote_port_end", end,
		"listener_count", len(runtimes),
		"addr", formatListenerAddrSummary(hosts, start, end),
	)
}

func shouldSummarizeTunnelListenerReady(remoteStart, remoteEnd uint16) bool {
	return remoteEnd > remoteStart
}

func hostFromListenAddr(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

func formatListenerAddrSummary(hosts []string, remoteStart, remoteEnd uint16) string {
	if len(hosts) == 0 {
		return ""
	}
	parts := make([]string, 0, len(hosts))
	portRange := strconv.FormatUint(uint64(remoteStart), 10) + "-" + strconv.FormatUint(uint64(remoteEnd), 10)
	for _, host := range hosts {
		parts = append(parts, joinHostPortRange(host, portRange))
	}
	return strings.Join(parts, ",")
}

func joinHostPortRange(host, portRange string) string {
	if host == "" {
		return portRange
	}
	if strings.Contains(host, ":") {
		return fmt.Sprintf("[%s]:%s", host, portRange)
	}
	return host + ":" + portRange
}
