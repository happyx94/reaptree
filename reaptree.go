// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

// Package reaptree kills a whole process tree started with os/exec.
//
// exec.Cmd.Process.Kill and exec.CommandContext only kill the direct child.
// Anything that child started (a shell running a pipeline, "npm run dev", a
// test server) keeps running. If those grandchildren inherited the child's
// stdout or stderr, cmd.Wait also blocks until they exit, see
// https://go.dev/issue/23019.
//
// reaptree puts the child in its own process group on Unix and in a Job
// Object on Windows, so the whole tree can be signalled or killed at once:
//
//	cmd := exec.Command("sh", "-c", "sleep 100 & sleep 100")
//	if err := reaptree.Start(cmd); err != nil {
//		return err
//	}
//	defer reaptree.Kill(cmd)
//
// For context cancellation, use [CommandContext], or set exec.Cmd.Cancel to
// the function returned by [Cancel] to send a polite signal first.
//
// Platform notes:
//
//   - Unix: [Prepare] sets SysProcAttr.Setpgid. A descendant that moves to a
//     new process group or session (setsid, daemons, shells with job control)
//     leaves the group and is not reached.
//   - Windows: [Start] creates the child suspended, assigns it to a Job Object
//     with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE and then resumes it, so every
//     descendant is in the job from the first instruction. Because of
//     KILL_ON_JOB_CLOSE the tree is also killed when the Go process exits.
//     Commands started with cmd.Start or cmd.Run instead of [Start] get no
//     job, and [Kill] walks the process list instead.
//   - Commands that were not prepared fall back to [KillPID], which walks the
//     process table. That only works while the direct child has not been
//     waited for, because the tree is found through its pid.
package reaptree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

// ErrNotStarted is returned when a function needs a started command.
var ErrNotStarted = errors.New("reaptree: command not started")

// errUnsupportedSignal is returned by Signal for signals the platform cannot
// deliver to a tree.
var errUnsupportedSignal = errors.New("reaptree: unsupported signal")

// Prepare sets up cmd so that its whole tree can be killed later. Call it
// before cmd.Start or cmd.Run. Existing SysProcAttr fields are kept.
//
// On Unix it sets SysProcAttr.Setpgid, so the child leads a new process
// group that its descendants join. On Windows it sets
// CREATE_NEW_PROCESS_GROUP, which is needed to send os.Interrupt. Prefer
// [Start] on Windows, which also puts the tree in a Job Object.
func Prepare(cmd *exec.Cmd) {
	prepare(cmd)
}

// Start calls [Prepare] and starts cmd. Use it instead of cmd.Start. The
// caller must still call cmd.Wait.
//
// On Windows the child is started suspended, assigned to a Job Object and
// then resumed, so no descendant can be created outside the job.
func Start(cmd *exec.Cmd) error {
	prepare(cmd)
	return start(cmd)
}

// Kill kills cmd's process and all of its descendants. It returns nil if
// they have already exited.
//
// Kill can be called after cmd.Wait returns to clean up descendants that
// outlived the direct child, as long as the command was started with
// [Start] or prepared with [Prepare]. A deferred Kill is a good way to make
// sure nothing is left behind.
func Kill(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return ErrNotStarted
	}
	return kill(cmd)
}

// Signal sends sig to cmd's process and all of its descendants. It returns
// nil if they have already exited.
//
// On Unix any syscall.Signal is accepted. On Windows only os.Kill and
// os.Interrupt are supported; os.Interrupt is sent as CTRL_BREAK_EVENT to
// the console process group, which requires [Prepare] or [Start] and a
// console shared with the child.
func Signal(cmd *exec.Cmd, sig os.Signal) error {
	if cmd == nil || cmd.Process == nil {
		return ErrNotStarted
	}
	return signal(cmd, sig)
}

// KillPID kills the process with the given pid and all of its descendants,
// found by walking the system process table. Use it for processes that were
// not started through this package. It returns nil if pid does not exist.
//
// On Unix every process in the tree is stopped with SIGSTOP before any is
// killed, so the tree cannot grow while it is being walked. On Windows
// processes are terminated parent first and the table is walked again until
// nothing new shows up.
//
// The pid must belong to a live process: a stale pid may have been reused by
// an unrelated process.
func KillPID(pid int) error {
	if pid <= 0 {
		return errors.New("reaptree: invalid pid")
	}
	return killPID(pid)
}

// CommandContext is like exec.CommandContext, but cancelling ctx kills the
// whole tree instead of only the direct child. The command is prepared with
// [Prepare]; it can be run with cmd.Run, or with [Start] and cmd.Wait.
//
// To send a polite signal before killing, replace cmd.Cancel with the
// function returned by [Cancel]. Setting cmd.WaitDelay is still a good idea
// as a last resort for descendants that escaped the tree.
func CommandContext(ctx context.Context, name string, arg ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, arg...)
	prepare(cmd)
	cmd.Cancel = func() error { return Kill(cmd) }
	return cmd
}

// Cancel returns a function for exec.Cmd.Cancel that stops the whole tree.
//
// If grace is zero or less it kills the tree right away. Otherwise it sends
// SIGTERM (os.Interrupt on Windows) to the tree and returns; if the tree is
// still running after grace, it is killed. The returned function does not
// block, so cmd.Wait returns as soon as the tree exits. Set cmd.WaitDelay
// larger than grace, or exec kills only the direct child when WaitDelay
// expires.
func Cancel(cmd *exec.Cmd, grace time.Duration) func() error {
	return func() error {
		if grace <= 0 {
			return Kill(cmd)
		}
		if err := Signal(cmd, gracefulSignal); err != nil {
			return Kill(cmd)
		}
		go func() {
			deadline := time.Now().Add(grace)
			for time.Now().Before(deadline) {
				if !treeAlive(cmd) {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			_ = Kill(cmd)
		}()
		return nil
	}
}
