// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix && !linux

package reaptree

func portOwners(port int, proto Protocol) ([]int, error) {
	return lsofPortOwners(port, proto)
}
