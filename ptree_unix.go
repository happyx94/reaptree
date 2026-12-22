// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package reaptree

// descendants returns every descendant of root, parents before children.
// procs maps pid to parent pid.
func descendants(procs map[int]int, root int) []int {
	children := make(map[int][]int)
	for pid, ppid := range procs {
		if pid != ppid {
			children[ppid] = append(children[ppid], pid)
		}
	}
	var out []int
	queue := []int{root}
	seen := map[int]bool{root: true}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		for _, c := range children[p] {
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
				queue = append(queue, c)
			}
		}
	}
	return out
}

// isAncestor reports whether a is b or one of b's ancestors.
func isAncestor(procs map[int]int, a, b int) bool {
	for i := 0; i < 1000 && b > 0; i++ {
		if b == a {
			return true
		}
		next, ok := procs[b]
		if !ok || next == b {
			return false
		}
		b = next
	}
	return false
}
