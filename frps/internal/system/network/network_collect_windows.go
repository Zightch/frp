//go:build windows

package network

func newPlatformCollector() collector {
	return netInterfaceCollector{platform: "windows"}
}
