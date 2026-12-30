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
// To free a port, [KillPort] kills whatever listens on it together with
// everything it started. [PIDsOnPort] only looks.
//
// Platform notes:
//
//   - Unix: [Prepare] sets SysProcAttr.Setpgid. A descendant that moves to a
//     new process group or session (setsid, daemons, shells with job control)
//     leaves the group and is not reached. The group keeps running if the Go
//     process exits for any reason, so kill it before exiting.
//   - Windows: [Start] creates the child suspended, assigns it to a Job Object
//     with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE and then resumes it, so every
//     descendant is in the job from the first instruction. Because of
//     KILL_ON_JOB_CLOSE the tree is also killed when the Go process exits.
//     The job is released when its last process exits, or by [Kill].
//     Commands started with cmd.Start or cmd.Run instead of [Start] get no
//     job, and [Kill] walks the process list instead.
//   - Commands that were not prepared fall back to [KillPID], which walks the
//     process table. That only works while the direct child has not been
//     waited for, because the tree is found through its pid.
package reaptree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// ErrNotStarted is returned when a function needs a started command.
var ErrNotStarted = errors.New("reaptree: command not started")

var errInTree = errors.New("reaptree: refusing to kill a tree that contains the calling process")

// unsupportedSignal is returned by Signal for signals the platform cannot
// deliver to a tree. It wraps errors.ErrUnsupported.
func unsupportedSignal(sig os.Signal) error {
	return fmt.Errorf("reaptree: signal %v: %w", sig, errors.ErrUnsupported)
}

// Prepare sets up cmd so that its whole tree can be killed later. Call it
// before cmd.Start or cmd.Run. Existing SysProcAttr fields are kept.
//
// On Unix it sets SysProcAttr.Setpgid, so the child leads a new process
// group that its descendants join. If the caller already set
// SysProcAttr.Pgid to join another process's group, that group is not
// owned by cmd: Kill and Signal then walk the process table instead of
// signalling the group.
//
// On Windows it sets CREATE_NEW_PROCESS_GROUP, which is needed to send
// os.Interrupt. A side effect is that the child ignores Ctrl+C from the
// console until it re-enables it. Prefer [Start] on Windows, which also puts
// the tree in a Job Object.
func Prepare(cmd *exec.Cmd) {
	prepare(cmd)
}

// Start calls [Prepare] and starts cmd. Use it instead of cmd.Start. The
// caller must still call cmd.Wait, and should defer [Kill] to make sure
// nothing is left behind.
//
// On Windows the child is started suspended, assigned to a Job Object and
// then resumed, so no descendant can be created outside the job. A
// CREATE_SUSPENDED flag set by the caller is ignored: the child is always
// resumed. If the job cannot be created (for example a parent job that
// forbids nesting on old Windows versions), Start still succeeds and Kill
// falls back to walking the process list. The job is released when its last
// process exits; Windows does not guarantee that notification, so call Kill
// to release it for sure.
func Start(cmd *exec.Cmd) error {
	prepare(cmd)
	return start(cmd)
}

// Kill kills cmd's process and all of its descendants. It returns nil if
// they have already exited.
//
// Kill can be called after cmd.Wait returns to clean up descendants that
// outlived the direct child, as long as the command was started with
// [Start] or prepared with [Prepare]. Do it soon after Wait: on Unix the
// group id can be reused once every member has exited. A deferred Kill is
// a good way to make sure nothing is left behind.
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
// console shared with the child. Other signals return an error wrapping
// errors.ErrUnsupported.
func Signal(cmd *exec.Cmd, sig os.Signal) error {
	if cmd == nil || cmd.Process == nil {
		return ErrNotStarted
	}
	return signal(cmd, sig)
}

// KillPID kills the process with the given pid and all of its descendants,
// found by walking the system process table. Use it for processes that were
// not started through this package. It returns nil if pid does not exist.
// It refuses to kill the calling process, any of its ancestors, or pid 1.
//
// On Unix every process in the tree is stopped with SIGSTOP before any is
// killed, so the tree cannot grow while it is being walked. On Windows
// processes are terminated parent first and the table is walked again until
// nothing new shows up.
//
// On Linux and macOS each process found in the table is checked against its
// start time before it is signalled, so a pid reused by an unrelated process
// in the meantime is skipped. On Linux the signal goes through a pidfd when
// the kernel has them, so it can only reach the process found in the table.
// [Signal] and [Kill] on a command without its own process group work the
// same way.
//
// The pid must belong to a live process: a stale pid may have been reused by
// an unrelated process.
func KillPID(pid int) error {
	if pid <= 0 {
		return errors.New("reaptree: invalid pid")
	}
	if pid == os.Getpid() {
		return errors.New("reaptree: refusing to kill the calling process")
	}
	return killPID(pid)
}

// CommandContext is like exec.CommandContext, but cancelling ctx kills the
// whole tree instead of only the direct child. The command is prepared with
// [Prepare].
//
// Run it with [Start] and cmd.Wait. cmd.Run works too, but on Windows it
// starts the child without a Job Object, so cancelling falls back to walking
// the process list.
//
// To send a polite signal before killing, replace cmd.Cancel with the
// function returned by [Cancel]. Setting cmd.WaitDelay is still a good idea
// as a last resort for descendants that escaped the tree.
func CommandContext(ctx context.Context, name string, arg ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, arg...)
	prepare(cmd)
	cmd.Cancel = Cancel(cmd, 0)
	return cmd
}

// Cancel returns a function for exec.Cmd.Cancel that stops the whole tree.
// cmd must be prepared with [Prepare] or started with [Start]; commands
// from [CommandContext] already are.
//
// If grace is zero or less it kills the tree right away. Otherwise it sends
// SIGTERM (os.Interrupt on Windows) to the tree and returns; if the tree is
// still running after grace, it is killed. The returned function does not
// block, so cmd.Wait returns as soon as the tree exits. Set cmd.WaitDelay
// larger than grace, or exec kills only the direct child when WaitDelay
// expires.
//
// If the direct child has already exited, the returned function kills any
// leftovers and returns os.ErrProcessDone, so cmd.Wait reports the child's
// own exit status instead of the context error.
//
// On Windows without a Job Object (cmd.Run instead of [Start]) the tree is
// snapshotted when the signal is sent; descendants started after that are
// not killed when grace expires.
func Cancel(cmd *exec.Cmd, grace time.Duration) func() error {
	return func() error {
		if processDone(cmd) {
			_ = Kill(cmd)
			return os.ErrProcessDone
		}
		if grace <= 0 {
			return Kill(cmd)
		}
		return stopGracefully(cmd, grace)
	}
}

// pollUntil calls alive every 20ms until it returns false or grace passes.
func pollUntil(grace time.Duration, alive func() bool) {
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) && alive() {
		time.Sleep(20 * time.Millisecond)
	}
}
