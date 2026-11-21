package listener

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"

	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	"github.com/zightch/frp/frps/internal/system/portowner"
)

func BuildTunnelListenerStartReason(protocolValue uint8, effectiveIP string, remotePort uint16, cause error) string {
	protocolName := strings.ToUpper(controldomainruntime.ProtocolName(protocolValue))
	addr := net.JoinHostPort(effectiveIP, strconv.Itoa(int(remotePort)))
	if IsListenPortConflictError(cause) {
		return fmt.Sprintf("%s 监听 %s 端口冲突%s，无法启动", protocolName, addr, buildPortOwnerDetail(protocolName, remotePort))
	}
	return fmt.Sprintf("%s 监听 %s 启动失败: %v", protocolName, addr, cause)
}

func buildPortOwnerDetail(protocolName string, remotePort uint16) string {
	owner, ok := portowner.LookupPortOwner(protocolName, remotePort)
	if !ok {
		return ""
	}
	detail := fmt.Sprintf("，占用进程 %s pid=%d", owner.Name, owner.PID)
	if owner.Name == "" {
		detail = fmt.Sprintf("，占用进程 pid=%d", owner.PID)
	}
	if owner.PID == os.Getpid() {
		detail += "（本进程）"
	}
	return detail
}

func IsListenPortConflictError(err error) bool {
	for current := err; current != nil; current = errors.Unwrap(current) {
		if errors.Is(current, syscall.EADDRINUSE) {
			return true
		}
		message := strings.ToLower(current.Error())
		if strings.Contains(message, "address already in use") ||
			strings.Contains(message, "only one usage of each socket address") ||
			strings.Contains(message, "10048") {
			return true
		}
	}
	return false
}
