//go:build linux

package network

func newPlatformCollector() collector {
	return netInterfaceCollector{platform: "linux"}
}
