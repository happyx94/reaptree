// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Protocol selects the sockets [PIDsOnPort] and [KillPort] look at.
type Protocol string

const (
	// TCP matches listening TCP sockets, IPv4 and IPv6.
	TCP Protocol = "tcp"
	// UDP matches bound UDP sockets, IPv4 and IPv6.
	UDP Protocol = "udp"
)

// PortOwnerError means the port is in use but its owner is not visible to
// this user, usually because it belongs to another user. Only Linux returns
// it. errors.Is(err, fs.ErrPermission) reports true for it.
type PortOwnerError struct {
	Port     int
	Protocol Protocol
}

func (e *PortOwnerError) Error() string {
	return fmt.Sprintf("reaptree: %s port %d is in use, but its owner is not visible to this user", e.Protocol, e.Port)
}

// Unwrap returns fs.ErrPermission.
func (e *PortOwnerError) Unwrap() error { return fs.ErrPermission }

func checkPort(port int, proto Protocol) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("reaptree: port must be from 1 to 65535, got %d", port)
	}
	if proto != TCP && proto != UDP {
		return fmt.Errorf("reaptree: protocol must be TCP or UDP, got %q", string(proto))
	}
	return nil
}

// PIDsOnPort returns the pids that listen on a local TCP port, or with UDP
// are bound to a local UDP port, lowest first. It returns nil if the port
// is free. IPv4 and IPv6 sockets both count.
//
// Linux reads /proc/net and /proc/<pid>/fd and needs no tools. macOS and
// other Unix run lsof with fixed arguments. Windows calls
// GetExtendedTcpTable or GetExtendedUdpTable. No shell is involved.
//
// On Linux a port that is in use by a process this user cannot see returns
// a *[PortOwnerError]. If the port is shared and only some owners are
// visible, those pids are returned together with the error. With lsof a
// hidden owner is not seen unless you run as root. Windows lists every
// owner.
func PIDsOnPort(port int, proto Protocol) ([]int, error) {
	if err := checkPort(port, proto); err != nil {
		return nil, err
	}
	return portOwners(port, proto)
}

// KillPort kills whatever holds a local port (see [PIDsOnPort]) together
// with everything it started, using [KillPID] for each owner. It returns
// the owners whose trees were killed, lowest first. A free port returns nil
// and no error.
//
// Only the owner and its descendants are killed, not its parent: if
// "npm run dev" started the server on the port, the server goes and npm
// sees it exit. Owners that are the calling process or one of its
// ancestors are skipped, since killing their tree would kill the caller.
// So is pid 1, which holds ports for systemd and launchd socket activation.
//
// When several processes share the port, like a prefork server's master and
// workers, the workers die with the master's tree and are still listed as
// killed. If PIDsOnPort reports a *[PortOwnerError] next to visible owners,
// KillPort kills the visible ones and returns that error too.
//
// Errors from several owners are joined. On Windows the System process
// (pid 4) can hold ports such as 80 or 445 for http.sys services; it is
// listed by PIDsOnPort and killing it fails.
func KillPort(port int, proto Protocol) ([]int, error) {
	owners, err := PIDsOnPort(port, proto)
	var hidden *PortOwnerError
	if err != nil && (!errors.As(err, &hidden) || len(owners) == 0) {
		return nil, err
	}
	self := os.Getpid()
	var killed []int
	var errs []error
	if hidden != nil {
		errs = append(errs, hidden)
	}
	for _, pid := range owners {
		if pid == self || pid == 1 {
			// pid 1 is everyone's ancestor (systemd or launchd socket activation)
			continue
		}
		switch err := KillPID(pid); {
		case err == nil:
			killed = append(killed, pid)
		case errors.Is(err, errInTree):
			// one of our ancestors
		default:
			errs = append(errs, fmt.Errorf("pid %d: %w", pid, err))
		}
	}
	return killed, errors.Join(errs...)
}

func sortedUnique(pids []int) []int {
	if len(pids) == 0 {
		return nil
	}
	slices.Sort(pids)
	return slices.Compact(pids)
}

// parseProcNet returns the socket inodes in a Linux
// /proc/net/{tcp,tcp6,udp,udp6} table whose local port is port. For TCP
// only listening sockets count.
func parseProcNet(data []byte, port int, proto Protocol) []string {
	var out []string
	lines := strings.Split(string(data), "\n")
	for _, line := range lines[1:] {
		cols := strings.Fields(line)
		if len(cols) < 10 {
			continue
		}
		local := cols[1]
		i := strings.LastIndexByte(local, ':')
		if i < 0 {
			continue
		}
		p, err := strconv.ParseUint(local[i+1:], 16, 16)
		if err != nil || int(p) != port {
			continue
		}
		if proto == TCP && !strings.EqualFold(cols[3], "0A") { // TCP_LISTEN
			continue
		}
		inode := cols[9]
		if n, err := strconv.ParseUint(inode, 10, 64); err != nil || n == 0 {
			continue
		}
		out = append(out, inode)
	}
	return out
}

// parseLsof reads lsof -F pn output and keeps the pids that have a socket
// whose local address ends in :port. -iUDP:53 also matches sockets whose
// remote port is 53, so the remote side is ignored.
func parseLsof(out []byte, port int) []int {
	var pids []int
	pid := 0
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		switch {
		case strings.HasPrefix(line, "p"):
			pid = 0
			if n, err := strconv.Atoi(line[1:]); err == nil && n > 0 {
				pid = n
			}
		case strings.HasPrefix(line, "n") && pid > 0:
			local, _, _ := strings.Cut(line[1:], "->")
			i := strings.LastIndexByte(local, ':')
			if i < 0 {
				continue
			}
			if n, err := strconv.Atoi(local[i+1:]); err == nil && n == port {
				pids = append(pids, pid)
			}
		}
	}
	return sortedUnique(pids)
}

// Row layouts of the Windows MIB_*TABLE_OWNER_PID tables: a uint32 row
// count, then fixed-size rows. The local port sits in network byte order in
// the low 16 bits of its DWORD.
type ipTableLayout struct {
	rowSize, portOff, pidOff, stateOff int // stateOff -1: no state (UDP)
}

var (
	tcp4Layout = ipTableLayout{rowSize: 24, portOff: 8, pidOff: 20, stateOff: 0}   // MIB_TCPROW_OWNER_PID
	tcp6Layout = ipTableLayout{rowSize: 56, portOff: 20, pidOff: 52, stateOff: 48} // MIB_TCP6ROW_OWNER_PID
	udp4Layout = ipTableLayout{rowSize: 12, portOff: 4, pidOff: 8, stateOff: -1}   // MIB_UDPROW_OWNER_PID
	udp6Layout = ipTableLayout{rowSize: 28, portOff: 20, pidOff: 24, stateOff: -1} // MIB_UDP6ROW_OWNER_PID
)

const mibTCPStateListen = 2 // MIB_TCP_STATE_LISTEN

// parseIPTable returns the owning pids of rows whose local port is port.
// TCP rows must be listening.
func parseIPTable(buf []byte, l ipTableLayout, port int) []int {
	if len(buf) < 4 {
		return nil
	}
	n := binary.LittleEndian.Uint32(buf)
	var pids []int
	for i := uint32(0); i < n; i++ {
		start := 4 + int(i)*l.rowSize
		if start+l.rowSize > len(buf) {
			break
		}
		r := buf[start : start+l.rowSize]
		if int(r[l.portOff])<<8|int(r[l.portOff+1]) != port {
			continue
		}
		if l.stateOff >= 0 && binary.LittleEndian.Uint32(r[l.stateOff:]) != mibTCPStateListen {
			continue
		}
		if pid := binary.LittleEndian.Uint32(r[l.pidOff:]); pid != 0 {
			pids = append(pids, int(pid))
		}
	}
	return pids
}
