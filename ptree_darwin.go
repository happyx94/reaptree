// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import "golang.org/x/sys/unix"

// listProcs reads pid -> parent pid with sysctl kern.proc.all.
func listProcs() (map[int]int, error) {
	kps, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	procs := make(map[int]int, len(kps))
	for i := range kps {
		procs[int(kps[i].Proc.P_pid)] = int(kps[i].Eproc.Ppid)
	}
	return procs, nil
}

// parentOf returns pid's parent pid.
func parentOf(pid int) (int, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	if int(kp.Proc.P_pid) != pid {
		return 0, unix.ESRCH
	}
	return int(kp.Eproc.Ppid), nil
}
