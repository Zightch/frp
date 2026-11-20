//go:build linux

package portowner

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var portOwnerSocketTables = map[string][]string{
	"tcp": {"/proc/net/tcp", "/proc/net/tcp6"},
	"udp": {"/proc/net/udp", "/proc/net/udp6"},
}

// LookupPortOwner finds the process that owns the listening socket for the
// given protocol and port. It returns false when the owner cannot be resolved.
func LookupPortOwner(protocol string, port uint16) (PortOwner, bool) {
	paths, ok := portOwnerSocketTables[strings.ToLower(strings.TrimSpace(protocol))]
	if !ok {
		return PortOwner{}, false
	}
	inode, ok := findSocketInode(paths, port)
	if !ok {
		return PortOwner{}, false
	}
	pid, name, ok := findSocketProcess(inode)
	if !ok {
		return PortOwner{}, false
	}
	return PortOwner{PID: pid, Name: name}, true
}

func findSocketInode(paths []string, port uint16) (string, bool) {
	for _, path := range paths {
		file, err := os.Open(path)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(file)
		first := true
		for scanner.Scan() {
			if first {
				first = false
				continue
			}
			fields := strings.Fields(scanner.Text())
			if len(fields) < 10 {
				continue
			}
			_, portHex, ok := strings.Cut(fields[1], ":")
			if !ok {
				continue
			}
			value, err := strconv.ParseUint(portHex, 16, 16)
			if err != nil || uint16(value) != port {
				continue
			}
			if strings.Contains(path, "tcp") && fields[3] != "0A" {
				continue
			}
			if fields[9] == "0" {
				continue
			}
			_ = file.Close()
			return fields[9], true
		}
		_ = file.Close()
	}
	return "", false
}

func findSocketProcess(inode string) (int, string, bool) {
	target := "socket:[" + inode + "]"
	descriptors, err := filepath.Glob("/proc/[0-9]*/fd/*")
	if err != nil {
		return 0, "", false
	}
	for _, descriptor := range descriptors {
		link, err := os.Readlink(descriptor)
		if err != nil || link != target {
			continue
		}
		pidText := descriptor[len("/proc/"):]
		pidEnd := strings.IndexByte(pidText, '/')
		if pidEnd <= 0 {
			continue
		}
		pid, err := strconv.Atoi(pidText[:pidEnd])
		if err != nil || pid <= 0 {
			continue
		}
		name := ""
		if data, err := os.ReadFile("/proc/" + pidText[:pidEnd] + "/comm"); err == nil {
			name = strings.TrimSpace(string(data))
		}
		return pid, name, true
	}
	return 0, "", false
}
