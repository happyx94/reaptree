// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix && !linux && !darwin

package reaptree

import (
	"bufio"
	"bytes"
	"os/exec"
	"strconv"
	"strings"
)

// listProcs reads pid -> parent pid from ps. Start times are not read here,
// so the reuse check falls back to the parent check alone.
func listProcs() (map[int]int, map[int]uint64, error) {
	out, err := exec.Command("ps", "-A", "-o", "pid=", "-o", "ppid=").Output()
	if err != nil {
		return nil, nil, err
	}
	return parsePS(out), nil, nil
}

// currentStart is not available without another ps call. It is never
// called, because listProcs records no start times.
func currentStart(int) (uint64, bool) { return 0, false }

// parentOf returns pid's parent pid.
func parentOf(pid int) (int, error) {
	out, err := exec.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

func parsePS(out []byte) map[int]int {
	procs := make(map[int]int)
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 == nil && err2 == nil {
			procs[pid] = ppid
		}
	}
	return procs
}
