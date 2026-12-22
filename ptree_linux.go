// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import (
	"bytes"
	"errors"
	"os"
	"strconv"
)

// listProcs reads pid -> parent pid from /proc.
func listProcs() (map[int]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	procs := make(map[int]int, len(entries))
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue // exited while we were looking
		}
		if ppid, ok := parseStatPPID(data); ok {
			procs[pid] = ppid
		}
	}
	return procs, nil
}

// parentOf returns pid's parent pid.
func parentOf(pid int) (int, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, err
	}
	ppid, ok := parseStatPPID(data)
	if !ok {
		return 0, errors.New("reaptree: cannot parse /proc stat")
	}
	return ppid, nil
}

// parseStatPPID extracts the parent pid from /proc/<pid>/stat. The command
// name is in parentheses and may contain spaces or ')', so parsing starts
// after the last ')'.
func parseStatPPID(data []byte) (int, bool) {
	i := bytes.LastIndexByte(data, ')')
	if i < 0 {
		return 0, false
	}
	fields := bytes.Fields(data[i+1:])
	if len(fields) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(string(fields[1]))
	if err != nil {
		return 0, false
	}
	return ppid, true
}
