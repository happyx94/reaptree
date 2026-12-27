// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package reaptree

import (
	"reflect"
	"testing"
)

func TestDescendants(t *testing.T) {
	procs := map[int]int{1: 0, 10: 1, 11: 10, 12: 10, 13: 11, 20: 1, 21: 20}
	got := descendants(procs, 10)
	// Parents come before children.
	pos := map[int]int{}
	for i, p := range got {
		pos[p] = i
	}
	if len(got) != 3 || pos[11] > pos[13] {
		t.Fatalf("descendants(10) = %v", got)
	}
	want := map[int]bool{11: true, 12: true, 13: true}
	gotSet := map[int]bool{}
	for _, p := range got {
		gotSet[p] = true
	}
	if !reflect.DeepEqual(gotSet, want) {
		t.Errorf("descendants(10) = %v, want 11, 12, 13", got)
	}
	if got := descendants(procs, 13); len(got) != 0 {
		t.Errorf("descendants of a leaf = %v", got)
	}
}

func TestListProcsSelf(t *testing.T) {
	procs, _, err := listProcs()
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) < 2 {
		t.Fatalf("listProcs returned %d processes", len(procs))
	}
}
