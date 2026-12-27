// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// openPidfd opens a pidfd for pid. It returns -1 and no error when pidfds
// are not available (old kernel, seccomp filter, out of descriptors), and
// an error only when pid does not exist.
func openPidfd(pid int) (int, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	if err == unix.ESRCH {
		return -1, err
	}
	if err != nil {
		return -1, nil
	}
	return fd, nil
}

func pidfdSignal(fd int, sig syscall.Signal) error {
	return unix.PidfdSendSignal(fd, unix.Signal(sig), nil, 0)
}
