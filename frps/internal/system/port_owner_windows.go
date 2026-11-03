//go:build windows

package system

import (
	"encoding/binary"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	portOwnerAFInet  = 2
	portOwnerAFInet6 = 23

	portOwnerTCPTableClass = 5
	portOwnerUDPTableClass = 1

	portOwnerTCPListen          = 2
	portOwnerErrorInsufficient  = 122
	portOwnerTCP4RowSize        = 24
	portOwnerTCP6RowSize        = 56
	portOwnerUDP4RowSize        = 12
	portOwnerUDP6RowSize        = 28
)

var (
	portOwnerIPHelper            = windows.NewLazySystemDLL("iphlpapi.dll")
	portOwnerGetExtendedTCPTable = portOwnerIPHelper.NewProc("GetExtendedTcpTable")
	portOwnerGetExtendedUDPTable = portOwnerIPHelper.NewProc("GetExtendedUdpTable")
)

// LookupPortOwner finds the process that owns the listening socket for the
// given protocol and port. It returns false when the owner cannot be resolved.
func LookupPortOwner(protocol string, port uint16) (PortOwner, bool) {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "tcp":
		for _, family := range []uint32{portOwnerAFInet, portOwnerAFInet6} {
			pid, ok := findTCPOwner(queryExtendedTable(portOwnerGetExtendedTCPTable, family, portOwnerTCPTableClass), family, port)
			if ok {
				return describePortOwner(pid), true
			}
		}
	case "udp":
		for _, family := range []uint32{portOwnerAFInet, portOwnerAFInet6} {
			pid, ok := findUDPOwner(queryExtendedTable(portOwnerGetExtendedUDPTable, family, portOwnerUDPTableClass), family, port)
			if ok {
				return describePortOwner(pid), true
			}
		}
	}
	return PortOwner{}, false
}

func queryExtendedTable(proc *windows.LazyProc, family uint32, class uint32) []byte {
	var size uint32
	result, _, _ := proc.Call(0, uintptr(unsafe.Pointer(&size)), 0, uintptr(family), uintptr(class), 0)
	if result != portOwnerErrorInsufficient || size == 0 {
		return nil
	}

	table := make([]byte, size)
	result, _, _ = proc.Call(
		uintptr(unsafe.Pointer(&table[0])),
		uintptr(unsafe.Pointer(&size)),
		0,
		uintptr(family),
		uintptr(class),
		0,
	)
	if result != 0 {
		return nil
	}
	return table[:size]
}

func findTCPOwner(table []byte, family uint32, port uint16) (uint32, bool) {
	rowSize := portOwnerTCP4RowSize
	if family == portOwnerAFInet6 {
		rowSize = portOwnerTCP6RowSize
	}
	for _, row := range extendedTableRows(table, rowSize) {
		if family == portOwnerAFInet {
			if binary.LittleEndian.Uint32(row[0:]) != portOwnerTCPListen {
				continue
			}
			if networkPort(binary.LittleEndian.Uint32(row[8:])) != port {
				continue
			}
			if pid := binary.LittleEndian.Uint32(row[20:]); pid != 0 {
				return pid, true
			}
			continue
		}
		if binary.LittleEndian.Uint32(row[48:]) != portOwnerTCPListen {
			continue
		}
		if networkPort(binary.LittleEndian.Uint32(row[20:])) != port {
			continue
		}
		if pid := binary.LittleEndian.Uint32(row[52:]); pid != 0 {
			return pid, true
		}
	}
	return 0, false
}

func findUDPOwner(table []byte, family uint32, port uint16) (uint32, bool) {
	rowSize := portOwnerUDP4RowSize
	if family == portOwnerAFInet6 {
		rowSize = portOwnerUDP6RowSize
	}
	for _, row := range extendedTableRows(table, rowSize) {
		if family == portOwnerAFInet {
			if networkPort(binary.LittleEndian.Uint32(row[4:])) != port {
				continue
			}
			if pid := binary.LittleEndian.Uint32(row[8:]); pid != 0 {
				return pid, true
			}
			continue
		}
		if networkPort(binary.LittleEndian.Uint32(row[20:])) != port {
			continue
		}
		if pid := binary.LittleEndian.Uint32(row[24:]); pid != 0 {
			return pid, true
		}
	}
	return 0, false
}

func extendedTableRows(table []byte, rowSize int) [][]byte {
	if len(table) < 4 {
		return nil
	}
	count := int(binary.LittleEndian.Uint32(table[0:]))
	rows := make([][]byte, 0, count)
	for index := 0; index < count; index++ {
		start := 4 + index*rowSize
		if start+rowSize > len(table) {
			break
		}
		rows = append(rows, table[start:start+rowSize])
	}
	return rows
}

func networkPort(value uint32) uint16 {
	low := uint16(value)
	return low<<8 | low>>8
}

func describePortOwner(pid uint32) PortOwner {
	return PortOwner{PID: int(pid), Name: portOwnerProcessName(pid)}
}

func portOwnerProcessName(pid uint32) string {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(handle)

	size := uint32(windows.MAX_PATH)
	buffer := make([]uint16, size)
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err != nil {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(buffer[:size]))
}
