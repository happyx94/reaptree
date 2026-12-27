// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix && !linux

package reaptree

import "syscall"

func openPidfd(int) (int, error) { return -1, nil }

func pidfdSignal(int, syscall.Signal) error { return syscall.ENOSYS }
