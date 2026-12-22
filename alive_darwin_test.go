// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree_test

import "golang.org/x/sys/unix"

const sZomb = 5 // SZOMB in <sys/proc.h>

// alive reports whether pid is running. Zombies count as gone.
func alive(pid int) bool {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp.Proc.P_pid != int32(pid) {
		return false
	}
	return kp.Proc.P_stat != sZomb
}
