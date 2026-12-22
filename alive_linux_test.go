// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree_test

import (
	"bytes"
	"os"
	"strconv"
)

// alive reports whether pid is running. Zombies count as gone.
func alive(pid int) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	i := bytes.LastIndexByte(data, ')')
	if i < 0 || i+2 >= len(data) {
		return false
	}
	state := data[i+2]
	return state != 'Z' && state != 'X'
}
