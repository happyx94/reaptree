// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import (
	"bytes"
	"errors"
	"os"
	"strconv"
)

// listProcs reads pid -> parent pid and pid -> start time from /proc. The
// start time is in clock ticks since boot, so it never changes for a given
// process and a reused pid gets a different one.
func listProcs() (map[int]int, map[int]uint64, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, nil, err
	}
	procs := make(map[int]int, len(entries))
	starts := make(map[int]uint64, len(entries))
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue // exited while we were looking
		}
		if ppid, start, ok := parseStat(data); ok {
			procs[pid] = ppid
			starts[pid] = start
		}
	}
	return procs, starts, nil
}

// parentOf returns pid's parent pid.
func parentOf(pid int) (int, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, err
	}
	ppid, _, ok := parseStat(data)
	if !ok {
		return 0, errors.New("reaptree: cannot parse /proc stat")
	}
	return ppid, nil
}

// currentStart returns the start time of the process that has pid now.
func currentStart(pid int) (uint64, bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	_, start, ok := parseStat(data)
	return start, ok
}

// parseStat extracts the parent pid (field 4) and start time (field 22)
// from /proc/<pid>/stat. The command name is in parentheses and may contain
// spaces or ')', so parsing starts after the last ')'.
func parseStat(data []byte) (ppid int, start uint64, ok bool) {
	i := bytes.LastIndexByte(data, ')')
	if i < 0 {
		return 0, 0, false
	}
	// fields[0] is field 3 (state).
	fields := bytes.Fields(data[i+1:])
	if len(fields) < 20 {
		return 0, 0, false
	}
	ppid, err := strconv.Atoi(string(fields[1]))
	if err != nil {
		return 0, 0, false
	}
	start, err = strconv.ParseUint(string(fields[19]), 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return ppid, start, true
}
