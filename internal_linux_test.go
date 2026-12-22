// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import "testing"

func TestParseStatPPID(t *testing.T) {
	for _, tc := range []struct {
		in   string
		ppid int
		ok   bool
	}{
		{"1234 (sleep) S 99 1234 1234 0 -1", 99, true},
		{"1234 (a b) c)) R 7 1 1", 7, true},
		{"1234 (x", 0, false},
		{"1234 (x) S", 0, false},
		{"1234 (x) S y", 0, false},
	} {
		ppid, ok := parseStatPPID([]byte(tc.in))
		if ppid != tc.ppid || ok != tc.ok {
			t.Errorf("parseStatPPID(%q) = %d, %v; want %d, %v", tc.in, ppid, ok, tc.ppid, tc.ok)
		}
	}
}
