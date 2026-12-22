// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree_test

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/happyx94/reaptree"

	"golang.org/x/sys/windows"
)

var termSignal = os.Interrupt

func setOtherAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

func otherAttrKept(cmd *exec.Cmd) bool {
	return cmd.SysProcAttr.HideWindow && cmd.SysProcAttr.CreationFlags&windows.CREATE_NEW_PROCESS_GROUP != 0
}

func alive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	ev, err := windows.WaitForSingleObject(h, 0)
	return err == nil && ev == uint32(windows.WAIT_TIMEOUT)
}

func TestCtrlBreak(t *testing.T) {
	cmd, dir := helper(t, envTerm+"=exit")
	if err := reaptree.Start(cmd); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer reaptree.Kill(cmd)
	parent, leaf := readPID(t, dir, "parent"), readPID(t, dir, "leaf")
	cleanup(t, parent, leaf)
	if err := reaptree.Signal(cmd, os.Interrupt); err != nil {
		t.Skipf("GenerateConsoleCtrlEvent: %v (no shared console?)", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if hasMarker(dir, "parent.term") && hasMarker(dir, "leaf.term") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("CTRL_BREAK did not reach the tree: parent=%v leaf=%v",
		hasMarker(dir, "parent.term"), hasMarker(dir, "leaf.term"))
}

func TestSignalUnsupported(t *testing.T) {
	cmd := exec.Command(testExe(t))
	cmd.Env = append(os.Environ(), envMode+"=noop")
	if err := reaptree.Start(cmd); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	if err := reaptree.Signal(cmd, syscall.SIGTERM); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Signal(SIGTERM) = %v, want errors.ErrUnsupported", err)
	}
}
