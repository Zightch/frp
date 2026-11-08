//go:build windows

package system

import (
	"fmt"
	"net"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	statsKernel32               = windows.NewLazySystemDLL("kernel32.dll")
	statsProcGetSystemTimes     = statsKernel32.NewProc("GetSystemTimes")
	statsProcGlobalMemoryStatus = statsKernel32.NewProc("GlobalMemoryStatusEx")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type platformStatsCollector struct {
	cpu cpuTracker
}

func newPlatformStatsCollector() StatsCollector {
	return &platformStatsCollector{}
}

func (c *platformStatsCollector) Collect() (Stats, error) {
	capturedAt := time.Now().UTC()

	cpuTimes, err := readCPUTimes()
	if err != nil {
		return Stats{}, err
	}
	memoryUsed, memoryTotal, err := readMemory()
	if err != nil {
		return Stats{}, err
	}
	interfaces, err := readInterfaceStats()
	if err != nil {
		return Stats{}, err
	}

	return Stats{
		CapturedAt:       capturedAt,
		CPUPercent:       c.cpu.percent(cpuTimes),
		MemoryUsedBytes:  memoryUsed,
		MemoryTotalBytes: memoryTotal,
		Interfaces:       interfaces,
	}, nil
}

func readCPUTimes() (cpuTimes, error) {
	var idle, kernel, user windows.Filetime
	result, _, callErr := statsProcGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if result == 0 {
		return cpuTimes{}, fmt.Errorf("read system times: %w", callErr)
	}

	return cpuTimes{
		idle:  filetimeValue(idle),
		total: filetimeValue(kernel) + filetimeValue(user),
	}, nil
}

func filetimeValue(value windows.Filetime) uint64 {
	return uint64(value.HighDateTime)<<32 | uint64(value.LowDateTime)
}

func readMemory() (usedBytes, totalBytes int64, err error) {
	status := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	result, _, callErr := statsProcGlobalMemoryStatus.Call(uintptr(unsafe.Pointer(&status)))
	if result == 0 {
		return 0, 0, fmt.Errorf("read memory status: %w", callErr)
	}

	totalBytes = int64(status.TotalPhys)
	usedBytes = totalBytes - int64(status.AvailPhys)
	if usedBytes < 0 {
		usedBytes = 0
	}
	return usedBytes, totalBytes, nil
}

func readInterfaceStats() ([]InterfaceStats, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}

	stats := make([]InterfaceStats, 0, len(interfaces))
	for _, iface := range interfaces {
		row := windows.MibIfRow2{InterfaceIndex: uint32(iface.Index)}
		if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &row); err != nil {
			continue
		}
		name := windows.UTF16ToString(row.Alias[:])
		if name == "" {
			name = iface.Name
		}
		stats = append(stats, InterfaceStats{
			Name:    name,
			RxBytes: int64(row.InOctets),
			TxBytes: int64(row.OutOctets),
		})
	}
	return stats, nil
}
