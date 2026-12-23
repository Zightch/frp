package wiring

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func freeTCPPort(t *testing.T) int {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for free port: %v", err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func freeTCPPortExcept(t *testing.T, excluded ...int) int {
	t.Helper()

	blocked := make(map[int]struct{}, len(excluded))
	for _, port := range excluded {
		blocked[port] = struct{}{}
	}

	for attempt := 0; attempt < 100; attempt++ {
		port := freeTCPPort(t)
		if _, exists := blocked[port]; exists {
			continue
		}
		return port
	}

	t.Fatal("failed to allocate distinct tcp port")
	return 0
}

func freeTCPPortRange(t *testing.T, size int) int {
	t.Helper()

	if size <= 0 {
		t.Fatal("tcp port range size must be positive")
	}

	tryRange := func(start int) bool {
		listeners := make([]net.Listener, 0, size)
		for offset := 0; offset < size; offset++ {
			addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(start+offset))
			listener, err := net.Listen("tcp", addr)
			if err != nil {
				for _, started := range listeners {
					_ = started.Close()
				}
				return false
			}
			listeners = append(listeners, listener)
		}
		for _, listener := range listeners {
			_ = listener.Close()
		}
		return true
	}

	seed := freeTCPPort(t)
	maxStart := 65535 - size + 1
	for start := seed; start <= maxStart; start++ {
		if tryRange(start) {
			return start
		}
	}
	for start := 1024; start < seed; start++ {
		if tryRange(start) {
			return start
		}
	}

	t.Fatalf("failed to allocate contiguous tcp port range of size %d", size)
	return 0
}

func freeUDPPort(t *testing.T) int {
	t.Helper()

	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0}
	listener, err := net.ListenUDP("udp", addr)
	if err != nil {
		t.Fatalf("listen for free udp port: %v", err)
	}
	defer listener.Close()
	return listener.LocalAddr().(*net.UDPAddr).Port
}

func freeUDPPortExcept(t *testing.T, excluded ...int) int {
	t.Helper()

	blocked := make(map[int]struct{}, len(excluded))
	for _, port := range excluded {
		blocked[port] = struct{}{}
	}

	for attempt := 0; attempt < 100; attempt++ {
		port := freeUDPPort(t)
		if _, exists := blocked[port]; exists {
			continue
		}
		return port
	}

	t.Fatal("failed to allocate distinct udp port")
	return 0
}

func freeUDPPortRange(t *testing.T, size int) int {
	t.Helper()

	if size <= 0 {
		t.Fatal("udp port range size must be positive")
	}

	tryRange := func(start int) bool {
		listeners := make([]*net.UDPConn, 0, size)
		for offset := 0; offset < size; offset++ {
			listener, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: start + offset})
			if err != nil {
				for _, started := range listeners {
					_ = started.Close()
				}
				return false
			}
			listeners = append(listeners, listener)
		}
		for _, listener := range listeners {
			_ = listener.Close()
		}
		return true
	}

	seed := freeUDPPort(t)
	maxStart := 65535 - size + 1
	for start := seed; start <= maxStart; start++ {
		if tryRange(start) {
			return start
		}
	}
	for start := 1024; start < seed; start++ {
		if tryRange(start) {
			return start
		}
	}

	t.Fatalf("failed to allocate contiguous udp port range of size %d", size)
	return 0
}

func waitForTCPDial(t *testing.T, port int) net.Conn {
	t.Helper()

	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	deadline := time.Now().Add(2 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			return conn
		}
		if time.Now().After(deadline) {
			t.Fatalf("dial %s: %v", address, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func assertTCPDialFails(t *testing.T, port int) {
	t.Helper()

	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatalf("expected dial %s to fail", address)
	}
}

func dialUDPConn(t *testing.T, port int) *net.UDPConn {
	t.Helper()

	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: port})
	if err != nil {
		t.Fatalf("dial udp 127.0.0.1:%d: %v", port, err)
	}
	return conn
}

func writeUDPAndReadOpenFrame(t *testing.T, controlConn net.Conn, publicConn *net.UDPConn, payload []byte) protocol.Frame {
	t.Helper()

	return waitForUDPOpen(t, controlConn, func() (int, error) { return publicConn.Write(payload) })
}

func writeUDPToAndReadOpenFrame(t *testing.T, controlConn net.Conn, publicConn *net.UDPConn, remoteAddr *net.UDPAddr, payload []byte) protocol.Frame {
	t.Helper()

	return waitForUDPOpen(t, controlConn, func() (int, error) { return publicConn.WriteToUDP(payload, remoteAddr) })
}

func waitForUDPOpen(t *testing.T, controlConn net.Conn, send func() (int, error)) protocol.Frame {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := send(); err != nil {
			if !isRetryableUDPWriteError(err) {
				t.Fatalf("write udp datagram: %v", err)
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for udp write to succeed: %v", err)
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}

		frame, err := readMessageWithin(controlConn, 100*time.Millisecond)
		if err == nil {
			return frame
		}
		if !isTimeoutError(err) {
			t.Fatalf("read udp.open: %v", err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for udp.open: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForReadSideClose(t *testing.T, conn net.Conn) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	buffer := make([]byte, 1)
	for {
		if err := conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
			t.Fatalf("set read deadline: %v", err)
		}
		if _, err := conn.Read(buffer); err != nil {
			if isTimeoutError(err) {
				if time.Now().After(deadline) {
					t.Fatal("timed out waiting for connection close")
				}
				continue
			}
			return
		}
		t.Fatal("expected connection to close")
	}
}

func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func isRetryableUDPWriteError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "connection refused") || strings.Contains(message, "connection reset")
}
