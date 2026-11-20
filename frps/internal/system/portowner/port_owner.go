package portowner

// PortOwner identifies the local process that owns a listening socket.
type PortOwner struct {
	PID  int
	Name string
}
