// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import (
	"os"
	"testing"
)

func TestDescendantsCreationTime(t *testing.T) {
	root := proc{pid: 10, ppid: 1, created: 100}
	procs := []proc{
		{pid: 1, ppid: 0, created: 1},
		root,
		{pid: 11, ppid: 10, created: 110},
		{pid: 12, ppid: 11, created: 120},
		// pid 10 was reused: this process is older than root, so its
		// parent link is stale.
		{pid: 13, ppid: 10, created: 50},
		// unknown creation time
		{pid: 14, ppid: 10, created: 0},
	}
	got := descendants(procs, root)
	if len(got) != 2 || got[0].pid != 11 || got[1].pid != 12 {
		t.Errorf("descendants = %+v, want 11 then 12", got)
	}
}

func TestSnapshotSelf(t *testing.T) {
	procs, err := snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range procs {
		if int(p.pid) == os.Getpid() {
			if p.created == 0 {
				t.Error("no creation time for own process")
			}
			return
		}
	}
	t.Error("own process missing from snapshot")
}
