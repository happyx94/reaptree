// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import "golang.org/x/sys/unix"

// listProcs reads pid -> parent pid and pid -> start time with sysctl
// kern.proc.all.
func listProcs() (map[int]int, map[int]uint64, error) {
	kps, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, nil, err
	}
	procs := make(map[int]int, len(kps))
	starts := make(map[int]uint64, len(kps))
	for i := range kps {
		pid := int(kps[i].Proc.P_pid)
		procs[pid] = int(kps[i].Eproc.Ppid)
		starts[pid] = startOf(&kps[i])
	}
	return procs, starts, nil
}

// startOf returns the process start time in microseconds. The kernel stores
// it once at fork, so it can only be compared for equality: it is wall clock
// time and is not adjusted when the clock is set.
func startOf(kp *unix.KinfoProc) uint64 {
	t := kp.Proc.P_starttime
	return uint64(t.Sec)*1e6 + uint64(t.Usec)
}

// currentStart returns the start time of the process that has pid now.
func currentStart(pid int) (uint64, bool) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(kp.Proc.P_pid) != pid {
		return 0, false
	}
	return startOf(kp), true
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
