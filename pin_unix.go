// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package reaptree

import "syscall"

// target is one process found in the process table, pinned so that a later
// signal cannot reach a different process that took over its pid.
//
// On Linux 5.3+ it holds a pidfd, which refers to the process itself, so the
// signal goes to the right process or nowhere. Elsewhere, or when a pidfd
// cannot be opened, the start time seen in the table is checked again right
// before every signal. That leaves a tiny gap between the check and the
// signal, but no longer the whole time since the table was read.
type target struct {
	pid   int
	start uint64 // 0: unknown, not checked (also true start of boot-time processes on Linux)
	fd    int    // pidfd, or -1
}

// pin returns a target for pid if the process there is still the one that
// had start time start when the table was read. start 0 skips the check.
func pin(pid int, start uint64) (*target, bool) {
	fd, err := openPidfd(pid)
	if err != nil {
		return nil, false // gone
	}
	t := &target{pid: pid, start: start, fd: fd}
	// Checked after opening the pidfd: if the start time still matches, the
	// pidfd was opened on the same process.
	if !t.same() {
		t.release()
		return nil, false
	}
	return t, true
}

// same reports whether pid still belongs to the process that was pinned.
func (t *target) same() bool {
	if t.start == 0 {
		return true
	}
	cur, ok := currentStart(t.pid)
	return ok && cur == t.start
}

// send delivers sig. A process that has exited, or whose pid now belongs to
// someone else, is not an error.
func (t *target) send(sig syscall.Signal) error {
	if t.fd >= 0 {
		err := pidfdSignal(t.fd, sig)
		if err != syscall.ENOSYS {
			return ignoreGone(err)
		}
		// Some sandboxes allow pidfd_open but not pidfd_send_signal.
		t.release()
	}
	if !t.same() {
		return nil
	}
	return ignoreGone(syscall.Kill(t.pid, sig))
}

func (t *target) release() {
	if t.fd >= 0 {
		_ = syscall.Close(t.fd)
		t.fd = -1
	}
}
