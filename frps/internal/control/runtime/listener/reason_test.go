package listener

import (
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/zightch/frp/frps/internal/system/portowner"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestBuildTunnelListenerStartReasonReportsPortOwner(t *testing.T) {
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen blocker: %v", err)
	}
	defer blocker.Close()

	port := uint16(blocker.Addr().(*net.TCPAddr).Port)
	if _, ok := portowner.LookupPortOwner("tcp", port); !ok {
		t.Skip("port owner lookup is unavailable on this platform")
	}

	reason := BuildTunnelListenerStartReason(protocol.ProtocolTCP, "127.0.0.1", port, syscall.EADDRINUSE)
	if !strings.Contains(reason, "端口冲突") {
		t.Fatalf("expected conflict reason, got %q", reason)
	}
	if !strings.Contains(reason, fmt.Sprintf("pid=%d", os.Getpid())) || !strings.Contains(reason, "本进程") {
		t.Fatalf("expected reason to report the current process, got %q", reason)
	}
}

func TestBuildTunnelListenerStartReasonKeepsNonConflictCause(t *testing.T) {
	reason := BuildTunnelListenerStartReason(protocol.ProtocolUDP, "127.0.0.1", 7001, syscall.EACCES)
	if !strings.Contains(reason, "启动失败: permission denied") {
		t.Fatalf("unexpected reason: %q", reason)
	}
	if strings.Contains(reason, "占用进程") {
		t.Fatalf("non-conflict reason must not report a port owner: %q", reason)
	}
}

func TestIsListenPortConflictErrorUnwrapsCause(t *testing.T) {
	wrapped := &TunnelListenerStartError{
		TunnelID:    7,
		Protocol:    protocol.ProtocolTCP,
		EffectiveIP: "127.0.0.1",
		RemotePort:  10001,
		Cause:       syscall.EADDRINUSE,
	}
	if !IsListenPortConflictError(wrapped) {
		t.Fatal("wrapped address-in-use cause should be detected")
	}

	nonConflict := &TunnelListenerStartError{
		TunnelID:    8,
		Protocol:    protocol.ProtocolTCP,
		EffectiveIP: "127.0.0.1",
		RemotePort:  10002,
		Cause:       syscall.EACCES,
	}
	if IsListenPortConflictError(nonConflict) {
		t.Fatal("non-conflict wrapped cause must not be treated as conflict")
	}
}
