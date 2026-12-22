// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package reaptree_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/happyx94/reaptree"
)

var termSignal os.Signal = syscall.SIGTERM

func setOtherAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Noctty: true}
}

func otherAttrKept(cmd *exec.Cmd) bool {
	return cmd.SysProcAttr.Noctty && cmd.SysProcAttr.Setpgid
}

func TestCancelGraceful(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	cmd := reaptree.CommandContext(ctx, testExe(t))
	cmd.Env = append(os.Environ(), envMode+"=parent", envDir+"="+dir, envTerm+"=exit")
	cmd.Cancel = reaptree.Cancel(cmd, 10*time.Second)
	cmd.WaitDelay = 20 * time.Second
	if err := reaptree.Start(cmd); err != nil {
		t.Fatal(err)
	}
	parent, leaf := readPID(t, dir, "parent"), readPID(t, dir, "leaf")
	cleanup(t, parent, leaf)
	start := time.Now()
	cancel()
	// The helpers exit 0 on SIGTERM, so exec reports the cancellation.
	if err := cmd.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		t.Errorf("Wait: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Wait took %v; Cancel should not wait out the grace period", d)
	}
	waitGone(t, leaf)
	for _, m := range []string{"parent.term", "leaf.term"} {
		if !hasMarker(dir, m) {
			t.Errorf("%s missing: SIGTERM did not reach the whole tree", m)
		}
	}
}

func TestCancelGraceExpires(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	cmd := reaptree.CommandContext(ctx, testExe(t))
	cmd.Env = append(os.Environ(), envMode+"=parent", envDir+"="+dir, envTerm+"=ignore")
	const grace = 300 * time.Millisecond
	cmd.Cancel = reaptree.Cancel(cmd, grace)
	cmd.WaitDelay = 20 * time.Second
	if err := reaptree.Start(cmd); err != nil {
		t.Fatal(err)
	}
	parent, leaf := readPID(t, dir, "parent"), readPID(t, dir, "leaf")
	cleanup(t, parent, leaf)
	start := time.Now()
	cancel()
	err := cmd.Wait()
	if d := time.Since(start); d < grace {
		t.Errorf("tree killed after %v, before the %v grace period", d, grace)
	}
	if ee, ok := err.(*exec.ExitError); !ok || ee.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Errorf("Wait = %v, want killed by SIGKILL", err)
	}
	waitGone(t, leaf)
}

func TestSignalTree(t *testing.T) {
	for _, prepare := range []bool{true, false} {
		cmd, dir := helper(t, envTerm+"=exit")
		if prepare {
			reaptree.Prepare(cmd)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		parent, leaf := readPID(t, dir, "parent"), readPID(t, dir, "leaf")
		cleanup(t, parent, leaf)
		if err := reaptree.Signal(cmd, syscall.SIGTERM); err != nil {
			t.Fatalf("prepare=%v: Signal: %v", prepare, err)
		}
		if err := cmd.Wait(); err != nil {
			t.Errorf("prepare=%v: Wait: %v", prepare, err)
		}
		waitGone(t, leaf)
		if !hasMarker(dir, "leaf.term") {
			t.Errorf("prepare=%v: leaf did not get SIGTERM", prepare)
		}
	}
}

type fakeSignal struct{}

func (fakeSignal) String() string { return "fake" }
func (fakeSignal) Signal()        {}

func TestSignalUnsupported(t *testing.T) {
	cmd := exec.Command(testExe(t))
	cmd.Env = append(os.Environ(), envMode+"=noop")
	if err := reaptree.Start(cmd); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	if err := reaptree.Signal(cmd, fakeSignal{}); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Signal with a non-syscall signal = %v, want errors.ErrUnsupported", err)
	}
}

func TestKillPIDRefusesInit(t *testing.T) {
	if err := reaptree.KillPID(1); err == nil {
		t.Error("KillPID(1) = nil, want error")
	}
}

// A command that joined another process's group with Pgid does not own that
// group. Kill must not take the other process down with it.
func TestKillForeignGroup(t *testing.T) {
	dirA := t.TempDir()
	other := exec.Command(testExe(t))
	other.Env = append(os.Environ(), envMode+"=leaf", envDir+"="+dirA)
	if err := reaptree.Start(other); err != nil {
		t.Fatal(err)
	}
	defer other.Wait()
	defer reaptree.Kill(other)
	otherPID := readPID(t, dirA, "leaf")
	cleanup(t, otherPID)

	cmd, dir := helper(t)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: other.Process.Pid}
	if err := reaptree.Start(cmd); err != nil {
		t.Fatal(err)
	}
	parent, leaf := readPID(t, dir, "parent"), readPID(t, dir, "leaf")
	cleanup(t, parent, leaf)
	if err := reaptree.Kill(cmd); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	_ = cmd.Wait()
	waitGone(t, parent)
	waitGone(t, leaf)
	time.Sleep(100 * time.Millisecond)
	if !alive(otherPID) {
		t.Error("Kill took down the process that owns the group")
	}
}
