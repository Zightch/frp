package portowner

import (
	"net"
	"os"
	"runtime"
	"testing"
)

func TestLookupPortOwnerFindsCurrentProcessForTCP(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	port := uint16(listener.Addr().(*net.TCPAddr).Port)
	owner, ok := LookupPortOwner("tcp", port)
	if !ok {
		t.Skipf("port owner lookup is unavailable on %s", runtime.GOOS)
	}
	if owner.PID != os.Getpid() {
		t.Fatalf("expected pid %d to own port %d, got %+v", os.Getpid(), port, owner)
	}
	if owner.Name == "" {
		t.Fatalf("expected process name for pid %d", owner.PID)
	}
}

// 通配地址监听在 /proc/net/tcp 里是 00000000:PORT，和 127.0.0.1 的条目走同一张表，
// 但历史上 Linux 实现只匹配到 /proc/<pid>/fd 目录，导致通配监听查不到占用者。
func TestLookupPortOwnerFindsCurrentProcessForWildcardTCP(t *testing.T) {
	listener, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatalf("listen wildcard: %v", err)
	}
	defer listener.Close()

	port := uint16(listener.Addr().(*net.TCPAddr).Port)
	owner, ok := LookupPortOwner("tcp", port)
	if !ok {
		if runtime.GOOS == "linux" {
			t.Fatalf("port owner lookup must work for wildcard listeners on linux")
		}
		t.Skipf("port owner lookup is unavailable on %s", runtime.GOOS)
	}
	if owner.PID != os.Getpid() {
		t.Fatalf("expected pid %d to own wildcard port %d, got %+v", os.Getpid(), port, owner)
	}
}

func TestLookupPortOwnerFindsCurrentProcessForUDP(t *testing.T) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	defer conn.Close()

	port := uint16(conn.LocalAddr().(*net.UDPAddr).Port)
	owner, ok := LookupPortOwner("udp", port)
	if !ok {
		t.Skipf("port owner lookup is unavailable on %s", runtime.GOOS)
	}
	if owner.PID != os.Getpid() {
		t.Fatalf("expected pid %d to own udp port %d, got %+v", os.Getpid(), port, owner)
	}
}
