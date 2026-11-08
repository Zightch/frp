//go:build linux

package system

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	procStatPath   = "/proc/stat"
	procMeminfo    = "/proc/meminfo"
	procNetDevPath = "/proc/net/dev"
)

type platformStatsCollector struct {
	cpu cpuTracker
}

func newPlatformStatsCollector() StatsCollector {
	return &platformStatsCollector{}
}

func (c *platformStatsCollector) Collect() (Stats, error) {
	capturedAt := time.Now().UTC()

	statData, err := os.ReadFile(procStatPath)
	if err != nil {
		return Stats{}, fmt.Errorf("read %s: %w", procStatPath, err)
	}
	cpuTimes, err := parseProcStatCPU(statData)
	if err != nil {
		return Stats{}, err
	}

	memData, err := os.ReadFile(procMeminfo)
	if err != nil {
		return Stats{}, fmt.Errorf("read %s: %w", procMeminfo, err)
	}
	memoryUsed, memoryTotal, err := parseProcMeminfo(memData)
	if err != nil {
		return Stats{}, err
	}

	netData, err := os.ReadFile(procNetDevPath)
	if err != nil {
		return Stats{}, fmt.Errorf("read %s: %w", procNetDevPath, err)
	}
	interfaces, err := parseProcNetDev(netData)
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

func parseProcStatCPU(data []byte) (cpuTimes, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)[1:]
		if len(fields) < 4 {
			return cpuTimes{}, fmt.Errorf("cpu line has %d fields", len(fields))
		}

		var values []uint64
		for _, field := range fields {
			value, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				return cpuTimes{}, fmt.Errorf("parse cpu field %q: %w", field, err)
			}
			values = append(values, value)
		}

		var total uint64
		for _, value := range values {
			total += value
		}
		idle := values[3]
		if len(values) > 4 {
			idle += values[4]
		}
		return cpuTimes{idle: idle, total: total}, nil
	}
	return cpuTimes{}, fmt.Errorf("cpu line not found")
}

func parseProcMeminfo(data []byte) (usedBytes, totalBytes int64, err error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	var totalKB, availableKB int64
	var hasTotal, hasAvailable bool
	for scanner.Scan() {
		key, value, found := strings.Cut(scanner.Text(), ":")
		if !found {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) == 0 {
			continue
		}
		amount, parseErr := strconv.ParseInt(fields[0], 10, 64)
		if parseErr != nil {
			continue
		}
		switch strings.TrimSpace(key) {
		case "MemTotal":
			totalKB, hasTotal = amount, true
		case "MemAvailable":
			availableKB, hasAvailable = amount, true
		}
	}
	if !hasTotal {
		return 0, 0, fmt.Errorf("MemTotal not found")
	}
	if !hasAvailable {
		availableKB = 0
	}
	totalBytes = totalKB * 1024
	usedBytes = totalBytes - availableKB*1024
	if usedBytes < 0 {
		usedBytes = 0
	}
	return usedBytes, totalBytes, nil
}

func parseProcNetDev(data []byte) ([]InterfaceStats, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	interfaces := make([]InterfaceStats, 0, 4)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := scanner.Text()
		if lineNumber <= 2 {
			continue
		}
		name, counters, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		fields := strings.Fields(counters)
		if len(fields) < 9 {
			return nil, fmt.Errorf("interface %q has %d counters", strings.TrimSpace(name), len(fields))
		}
		rxBytes, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse interface %q rx bytes: %w", strings.TrimSpace(name), err)
		}
		txBytes, err := strconv.ParseInt(fields[8], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse interface %q tx bytes: %w", strings.TrimSpace(name), err)
		}
		interfaces = append(interfaces, InterfaceStats{
			Name:    strings.TrimSpace(name),
			RxBytes: rxBytes,
			TxBytes: txBytes,
		})
	}
	return interfaces, nil
}
