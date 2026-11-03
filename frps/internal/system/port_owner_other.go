//go:build !windows && !linux

package system

// LookupPortOwner is unsupported on this platform.
func LookupPortOwner(string, uint16) (PortOwner, bool) {
	return PortOwner{}, false
}
