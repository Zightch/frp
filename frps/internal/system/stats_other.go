//go:build !linux && !windows

package system

import "fmt"

type platformStatsCollector struct{}

func newPlatformStatsCollector() StatsCollector {
	return &platformStatsCollector{}
}

func (c *platformStatsCollector) Collect() (Stats, error) {
	return Stats{}, fmt.Errorf("host stats are not supported on this platform")
}
