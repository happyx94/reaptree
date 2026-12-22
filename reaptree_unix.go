// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package reaptree

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	if !cmd.SysProcAttr.Setsid {
		cmd.SysProcAttr.Setpgid = true
	}
}

func start(cmd *exec.Cmd) error {
	return cmd.Start()
}

// groupID returns the process group cmd leads, if it was started as the
// leader of a group of its own. A group joined through Pgid belongs to some
// other process and is never signalled as a whole.
func groupID(cmd *exec.Cmd) (int, bool) {
	a := cmd.SysProcAttr
	pid := cmd.Process.Pid
	switch {
	case a == nil:
		return 0, false
	case a.Setsid:
		return pid, true
	case a.Setpgid && (a.Pgid == 0 || a.Pgid == pid):
		return pid, true
	}
	return 0, false
}

func kill(cmd *exec.Cmd) error {
	if pg, ok := groupID(cmd); ok {
		return ignoreGone(syscall.Kill(-pg, syscall.SIGKILL))
	}
	if processDone(cmd) {
		return nil
	}
	return killPID(cmd.Process.Pid)
}

func signal(cmd *exec.Cmd, sig os.Signal) error {
	s, ok := sig.(syscall.Signal)
	if !ok {
		return unsupportedSignal(sig)
	}
	if s == syscall.SIGKILL {
		return kill(cmd)
	}
	if pg, ok := groupID(cmd); ok {
		return ignoreGone(syscall.Kill(-pg, s))
	}
	if processDone(cmd) {
		return nil
	}
	return signalTree(cmd.Process.Pid, s)
}

func stopGracefully(cmd *exec.Cmd, grace time.Duration) error {
	if err := signal(cmd, syscall.SIGTERM); err != nil {
		return kill(cmd)
	}
	go func() {
		pollUntil(grace, func() bool { return treeAlive(cmd) })
		_ = kill(cmd)
	}()
	return nil
}

func treeAlive(cmd *exec.Cmd) bool {
	if pg, ok := groupID(cmd); ok {
		return syscall.Kill(-pg, 0) != syscall.ESRCH
	}
	return !processDone(cmd)
}

// processDone reports whether cmd's process has been waited for. After that
// its pid may belong to someone else.
func processDone(cmd *exec.Cmd) bool {
	return errors.Is(cmd.Process.Signal(syscall.Signal(0)), os.ErrProcessDone)
}

func ignoreGone(err error) error {
	if err == syscall.ESRCH {
		return nil
	}
	return err
}

var errInTree = errors.New("reaptree: refusing to kill a tree that contains the calling process")

func killPID(pid int) error {
	if pid == 1 {
		return errors.New("reaptree: refusing to kill pid 1")
	}
	self := os.Getpid()
	procs, err := listProcs()
	if err != nil {
		return err
	}
	if isAncestor(procs, pid, self) {
		return errInTree
	}
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		return ignoreGone(err)
	}
	// Stop every descendant before killing anything. A stopped process
	// cannot fork, so repeating the walk until nothing new appears gives the
	// whole tree.
	order := []int{pid}
	seen := map[int]bool{pid: true, self: true}
	var walkErr error
	for i := 0; i < 50; i++ {
		grew := false
		for _, p := range descendants(procs, pid) {
			if seen[p] {
				continue
			}
			seen[p] = true
			if syscall.Kill(p, syscall.SIGSTOP) != nil {
				continue
			}
			// The table was read before the stop; p may have exited and its
			// pid been reused since. Keep it only if its parent is still one
			// of ours.
			if ppid, err := parentOf(p); err != nil || !seen[ppid] || ppid == self {
				_ = syscall.Kill(p, syscall.SIGCONT)
				continue
			}
			order = append(order, p)
			grew = true
		}
		if !grew {
			break
		}
		if procs, err = listProcs(); err != nil {
			walkErr = err
			break
		}
	}
	firstErr := walkErr
	for i := len(order) - 1; i >= 0; i-- {
		if err := ignoreGone(syscall.Kill(order[i], syscall.SIGKILL)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func signalTree(pid int, sig syscall.Signal) error {
	procs, err := listProcs()
	if err != nil {
		return err
	}
	kids := descendants(procs, pid)
	var firstErr error
	for i := len(kids) - 1; i >= 0; i-- {
		if err := ignoreGone(syscall.Kill(kids[i], sig)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := ignoreGone(syscall.Kill(pid, sig)); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}
