// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build !unix && !windows

package reaptree

func portOwners(int, Protocol) ([]int, error) { return nil, errUnsupported }
