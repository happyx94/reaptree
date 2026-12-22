// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package reaptree

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

var gracefulSignal os.Signal = syscall.SIGTERM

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

// groupID returns the process group the command was started in, if it was
// started in a group of its own.
func groupID(cmd *exec.Cmd) (int, bool) {
	a := cmd.SysProcAttr
	switch {
	case a == nil:
		return 0, false
	case a.Setsid:
		return cmd.Process.Pid, true
	case a.Setpgid && a.Pgid != 0:
		return a.Pgid, true
	case a.Setpgid:
		return cmd.Process.Pid, true
	}
	return 0, false
}

func kill(cmd *exec.Cmd) error {
	if pg, ok := groupID(cmd); ok {
		return ignoreGone(syscall.Kill(-pg, syscall.SIGKILL))
	}
	if !processLive(cmd) {
		return nil
	}
	return killPID(cmd.Process.Pid)
}

func signal(cmd *exec.Cmd, sig os.Signal) error {
	s, ok := sig.(syscall.Signal)
	if !ok {
		return errUnsupportedSignal
	}
	if s == syscall.SIGKILL {
		return kill(cmd)
	}
	if pg, ok := groupID(cmd); ok {
		return ignoreGone(syscall.Kill(-pg, s))
	}
	if !processLive(cmd) {
		return nil
	}
	return signalTree(cmd.Process.Pid, s)
}

func treeAlive(cmd *exec.Cmd) bool {
	if pg, ok := groupID(cmd); ok {
		return syscall.Kill(-pg, 0) != syscall.ESRCH
	}
	return processLive(cmd)
}

// processLive reports whether cmd's process has not been reaped yet. Once it
// has, its pid may belong to someone else and must not be used.
func processLive(cmd *exec.Cmd) bool {
	return !errors.Is(cmd.Process.Signal(syscall.Signal(0)), os.ErrProcessDone)
}

func ignoreGone(err error) error {
	if err == syscall.ESRCH {
		return nil
	}
	return err
}

func killPID(pid int) error {
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		return ignoreGone(err)
	}
	// Stop every descendant before killing anything. A stopped process
	// cannot fork, so repeating the walk until nothing new appears gives the
	// whole tree.
	order := []int{pid}
	seen := map[int]bool{pid: true}
	var walkErr error
	for i := 0; i < 50; i++ {
		procs, err := listProcs()
		if err != nil {
			walkErr = err
			break
		}
		grew := false
		for _, p := range descendants(procs, pid) {
			if seen[p] {
				continue
			}
			seen[p] = true
			order = append(order, p)
			_ = syscall.Kill(p, syscall.SIGSTOP)
			grew = true
		}
		if !grew {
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
