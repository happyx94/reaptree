// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/happyx94/reaptree"
)

func TestStartKill(t *testing.T) {
	cmd, dir := helper(t)
	if err := reaptree.Start(cmd); err != nil {
		t.Fatal(err)
	}
	parent, leaf := readPID(t, dir, "parent"), readPID(t, dir, "leaf")
	cleanup(t, parent, leaf)
	if !alive(leaf) {
		t.Fatal("leaf not running before Kill")
	}
	if err := reaptree.Kill(cmd); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if err := cmd.Wait(); err == nil {
		t.Error("Wait returned nil for a killed process")
	}
	waitGone(t, parent)
	waitGone(t, leaf)
	if err := reaptree.Kill(cmd); err != nil {
		t.Errorf("second Kill: %v", err)
	}
}

// The direct child exits on its own and leaves the leaf running. Kill after
// Wait still reaches it.
func TestKillAfterChildExit(t *testing.T) {
	cmd, dir := helper(t, envExit+"=1")
	if err := reaptree.Start(cmd); err != nil {
		t.Fatal(err)
	}
	leaf := readPID(t, dir, "leaf")
	cleanup(t, leaf)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if !alive(leaf) {
		t.Fatal("leaf exited with its parent; test is not meaningful")
	}
	if err := reaptree.Kill(cmd); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	waitGone(t, leaf)
}

// Regression test for https://go.dev/issue/23019: with plain
// exec.CommandContext, cancelling kills only the direct child, the leaf keeps
// the stdout pipe open and Wait does not return.
func TestWaitHangsWithPlainExec(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	cmd := exec.CommandContext(ctx, testExe(t))
	cmd.Env = append(os.Environ(), envMode+"=parent", envDir+"="+dir)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	parent, leaf := readPID(t, dir, "parent"), readPID(t, dir, "leaf")
	cleanup(t, parent, leaf)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	cancel()
	waitGone(t, parent)
	select {
	case err := <-done:
		t.Fatalf("Wait returned (%v) while the leaf still holds stdout", err)
	case <-time.After(time.Second):
	}
	if err := reaptree.KillPID(leaf); err != nil {
		t.Fatalf("KillPID: %v", err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Wait still blocked after the leaf was killed")
	}
}

func TestCommandContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*exec.Cmd) error
	}{
		{"Run", (*exec.Cmd).Run},
		{"Start", func(cmd *exec.Cmd) error {
			if err := reaptree.Start(cmd); err != nil {
				return err
			}
			return cmd.Wait()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dir := t.TempDir()
			cmd := reaptree.CommandContext(ctx, testExe(t))
			cmd.Env = append(os.Environ(), envMode+"=parent", envDir+"="+dir)
			var out bytes.Buffer
			cmd.Stdout = &out
			done := make(chan error, 1)
			go func() { done <- tc.run(cmd) }()
			parent, leaf := readPID(t, dir, "parent"), readPID(t, dir, "leaf")
			cleanup(t, parent, leaf)
			cancel()
			select {
			case err := <-done:
				if err == nil {
					t.Error("Wait returned nil for a cancelled command")
				}
			case <-time.After(15 * time.Second):
				t.Fatal("Wait did not return after cancel")
			}
			waitGone(t, parent)
			waitGone(t, leaf)
			if !bytes.Contains(out.Bytes(), []byte("leaf ready")) {
				t.Errorf("stdout = %q, want the leaf's output", out.String())
			}
		})
	}
}

func TestCancelGraceKills(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*exec.Cmd) error
	}{
		{"Start", func(cmd *exec.Cmd) error {
			if err := reaptree.Start(cmd); err != nil {
				return err
			}
			return cmd.Wait()
		}},
		// On Windows this has no job and uses the snapshot taken at signal time.
		{"Run", (*exec.Cmd).Run},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dir := t.TempDir()
			cmd := reaptree.CommandContext(ctx, testExe(t))
			cmd.Env = append(os.Environ(), envMode+"=parent", envDir+"="+dir, envTerm+"=ignore")
			cmd.Cancel = reaptree.Cancel(cmd, 500*time.Millisecond)
			cmd.WaitDelay = 20 * time.Second
			done := make(chan error, 1)
			go func() { done <- tc.run(cmd) }()
			parent, leaf := readPID(t, dir, "parent"), readPID(t, dir, "leaf")
			cleanup(t, parent, leaf)
			cancel()
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("Wait did not return after cancel")
			}
			waitGone(t, parent)
			waitGone(t, leaf)
		})
	}
}

func TestCancelAfterExit(t *testing.T) {
	cmd := exec.Command(testExe(t))
	cmd.Env = append(os.Environ(), envMode+"=noop")
	reaptree.Prepare(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	for _, grace := range []time.Duration{0, time.Second} {
		if err := reaptree.Cancel(cmd, grace)(); !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("grace=%v: Cancel after exit = %v, want os.ErrProcessDone", grace, err)
		}
	}
}

func TestKillPIDRefusesOwnTree(t *testing.T) {
	if err := reaptree.KillPID(os.Getpid()); err == nil {
		t.Error("KillPID(self) = nil, want error")
	}
	if err := reaptree.KillPID(os.Getppid()); err == nil {
		t.Error("KillPID(parent) = nil, want error")
	}
}

// Without Prepare, Kill falls back to walking the process table.
func TestKillUnprepared(t *testing.T) {
	cmd, dir := helper(t)
	if err := cmd.Start(); err != nil {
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
	if err := reaptree.Kill(cmd); err != nil {
		t.Errorf("Kill after Wait: %v", err)
	}
}

func TestKillPID(t *testing.T) {
	cmd, dir := helper(t)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	parent, leaf := readPID(t, dir, "parent"), readPID(t, dir, "leaf")
	cleanup(t, parent, leaf)
	if err := reaptree.KillPID(cmd.Process.Pid); err != nil {
		t.Fatalf("KillPID: %v", err)
	}
	_ = cmd.Wait()
	waitGone(t, parent)
	waitGone(t, leaf)
}

func TestKillPIDInvalid(t *testing.T) {
	for _, pid := range []int{0, -1} {
		if err := reaptree.KillPID(pid); err == nil {
			t.Errorf("KillPID(%d) = nil, want error", pid)
		}
	}
}

func TestKillPIDGone(t *testing.T) {
	cmd := exec.Command(testExe(t))
	cmd.Env = append(os.Environ(), envMode+"=noop")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if err := reaptree.KillPID(cmd.Process.Pid); err != nil {
		t.Errorf("KillPID on an exited pid: %v", err)
	}
}

func TestExited(t *testing.T) {
	for _, prepare := range []bool{true, false} {
		cmd := exec.Command(testExe(t))
		cmd.Env = append(os.Environ(), envMode+"=noop")
		if prepare {
			reaptree.Prepare(cmd)
		}
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		if err := reaptree.Kill(cmd); err != nil {
			t.Errorf("prepare=%v: Kill after exit: %v", prepare, err)
		}
		if err := reaptree.Signal(cmd, os.Kill); err != nil {
			t.Errorf("prepare=%v: Signal after exit: %v", prepare, err)
		}
	}
}

func TestNotStarted(t *testing.T) {
	cmd := exec.Command(testExe(t))
	if err := reaptree.Kill(cmd); !errors.Is(err, reaptree.ErrNotStarted) {
		t.Errorf("Kill = %v, want ErrNotStarted", err)
	}
	if err := reaptree.Signal(cmd, os.Kill); !errors.Is(err, reaptree.ErrNotStarted) {
		t.Errorf("Signal = %v, want ErrNotStarted", err)
	}
	if err := reaptree.Kill(nil); !errors.Is(err, reaptree.ErrNotStarted) {
		t.Errorf("Kill(nil) = %v, want ErrNotStarted", err)
	}
}

func TestStartError(t *testing.T) {
	cmd := exec.Command(t.TempDir() + "/does-not-exist")
	if err := reaptree.Start(cmd); err == nil {
		t.Fatal("Start of a missing binary returned nil")
	}
}

func TestPrepareKeepsAttrs(t *testing.T) {
	cmd := exec.Command(testExe(t))
	setOtherAttr(cmd)
	reaptree.Prepare(cmd)
	if !otherAttrKept(cmd) {
		t.Error("Prepare dropped an existing SysProcAttr field")
	}
}
