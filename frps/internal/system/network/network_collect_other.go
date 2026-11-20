//go:build !linux && !windows

package network

import "runtime"

func newPlatformCollector() collector {
	return netInterfaceCollector{platform: runtime.GOOS}
}
