// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix && !linux && !darwin

package reaptree_test

import "syscall"

func alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
