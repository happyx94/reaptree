// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import (
	"errors"
	"os"
	"strconv"
	"strings"
)

func portOwners(port int, proto Protocol) ([]int, error) {
	pids, err := procPortOwners(port, proto)
	if err == nil {
		return pids, nil
	}
	var hidden *PortOwnerError
	if !errors.As(err, &hidden) {
		// /proc/net is not readable here
		return lsofPortOwners(port, proto)
	}
	// Another user's socket. lsof rarely sees more without root, but try it.
	if lpids, lerr := lsofPortOwners(port, proto); lerr == nil && len(lpids) > len(pids) {
		return lpids, nil
	}
	return pids, err
}

// procInodes returns the inodes of the matching sockets in /proc/net.
func procInodes(port int, proto Protocol) (map[string]bool, error) {
	inodes := map[string]bool{}
	readAny := false
	for _, name := range []string{string(proto), string(proto) + "6"} {
		data, err := os.ReadFile("/proc/net/" + name)
		if err != nil {
			continue // no IPv6, for example
		}
		readAny = true
		for _, i := range parseProcNet(data, port, proto) {
			inodes[i] = true
		}
	}
	if !readAny {
		return nil, errors.New("reaptree: /proc/net is not readable")
	}
	return inodes, nil
}

// procPortOwners finds the processes that have one of the port's sockets
// open by reading /proc/<pid>/fd.
func procPortOwners(port int, proto Protocol) ([]int, error) {
	inodes, err := procInodes(port, proto)
	if err != nil {
		return nil, err
	}
	if len(inodes) == 0 {
		return nil, nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var owners []int
	matched := map[string]bool{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		if ownsSocket("/proc/"+e.Name()+"/fd", inodes, matched) {
			owners = append(owners, pid)
		}
	}
	owners = sortedUnique(owners)
	if len(matched) == len(inodes) {
		return owners, nil
	}
	// Some sockets have no visible owner. The owner may have exited between
	// the two reads, or belong to another user. Threads started without
	// CLONE_FILES have their own fd table under /proc/<pid>/task, which is
	// not read here.
	again, err := procInodes(port, proto)
	if err != nil {
		return nil, err
	}
	for i := range inodes {
		if !matched[i] && again[i] {
			return owners, &PortOwnerError{Port: port, Protocol: proto}
		}
	}
	return owners, nil
}

// ownsSocket reports whether the fd directory holds one of the inodes, and
// records every inode it found in matched.
func ownsSocket(fdDir string, inodes, matched map[string]bool) bool {
	fds, err := os.ReadDir(fdDir)
	if err != nil {
		return false // gone, or another user's process
	}
	found := false
	for _, fd := range fds {
		target, err := os.Readlink(fdDir + "/" + fd.Name())
		if err != nil {
			continue
		}
		if rest, ok := strings.CutPrefix(target, "socket:["); ok {
			if inode, ok := strings.CutSuffix(rest, "]"); ok && inodes[inode] {
				matched[inode] = true
				found = true
			}
		}
	}
	return found
}
