// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modiphlpapi             = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = modiphlpapi.NewProc("GetExtendedTcpTable")
	procGetExtendedUdpTable = modiphlpapi.NewProc("GetExtendedUdpTable")
)

const (
	tcpTableOwnerPIDListener = 3 // TCP_TABLE_OWNER_PID_LISTENER
	udpTableOwnerPID         = 1 // UDP_TABLE_OWNER_PID
)

func portOwners(port int, proto Protocol) ([]int, error) {
	var pids []int
	for _, af := range []uint32{windows.AF_INET, windows.AF_INET6} {
		var (
			buf    []byte
			err    error
			layout ipTableLayout
		)
		if proto == TCP {
			buf, err = extendedTable(procGetExtendedTcpTable, af, tcpTableOwnerPIDListener)
			layout = tcp4Layout
			if af == windows.AF_INET6 {
				layout = tcp6Layout
			}
		} else {
			buf, err = extendedTable(procGetExtendedUdpTable, af, udpTableOwnerPID)
			layout = udp4Layout
			if af == windows.AF_INET6 {
				layout = udp6Layout
			}
		}
		if err != nil {
			// a machine without IPv6 has no IPv6 table
			if af == windows.AF_INET6 && (errors.Is(err, windows.ERROR_NOT_SUPPORTED) || errors.Is(err, windows.ERROR_INVALID_PARAMETER)) {
				continue
			}
			return nil, err
		}
		pids = append(pids, parseIPTable(buf, layout, port)...)
	}
	return sortedUnique(pids), nil
}

// extendedTable calls GetExtendedTcpTable or GetExtendedUdpTable, growing
// the buffer until the table fits.
func extendedTable(proc *windows.LazyProc, af, class uint32) ([]byte, error) {
	if err := proc.Find(); err != nil {
		return nil, fmt.Errorf("reaptree: %w", err)
	}
	var size uint32
	var buf []byte
	for range 8 {
		var p unsafe.Pointer
		if len(buf) > 0 {
			p = unsafe.Pointer(&buf[0])
		}
		r, _, _ := proc.Call(uintptr(p), uintptr(unsafe.Pointer(&size)), 0, uintptr(af), uintptr(class), 0)
		switch e := syscall.Errno(r); e {
		case 0:
			return buf, nil
		case windows.ERROR_INSUFFICIENT_BUFFER, windows.ERROR_MORE_DATA:
			// the table can grow between calls, so leave some room
			buf = make([]byte, size+size/4+64)
			size = uint32(len(buf))
		default:
			return nil, fmt.Errorf("reaptree: %s: %w", proc.Name, e)
		}
	}
	return nil, errors.New("reaptree: the port table kept growing")
}
