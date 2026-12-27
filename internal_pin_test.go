// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build linux || darwin

package reaptree

import (
	"os/exec"
	"syscall"
	"testing"
	"time"
)

type sleeper struct {
	*exec.Cmd
	done chan struct{}
}

// startSleeper starts "sleep 30" and waits for it in the background, so
// done is closed once it exits.
func startSleeper(t *testing.T) *sleeper {
	t.Helper()
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &sleeper{cmd, make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(s.done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-s.done
	})
	return s
}

func (s *sleeper) alive() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

func startOfPID(t *testing.T, pid int) uint64 {
	t.Helper()
	_, starts, err := listProcs()
	if err != nil {
		t.Fatal(err)
	}
	s, ok := starts[pid]
	if !ok || s == 0 {
		t.Fatalf("no start time for pid %d", pid)
	}
	if cur, ok := currentStart(pid); !ok || cur != s {
		t.Fatalf("currentStart(%d) = %d, %v; table had %d", pid, cur, ok, s)
	}
	return s
}

func TestPinRefusesReusedPID(t *testing.T) {
	cmd := startSleeper(t)
	pid := cmd.Process.Pid
	start := startOfPID(t, pid)
	// A different start time means the pid now belongs to someone else.
	if tg, ok := pin(pid, start+1); ok {
		tg.release()
		t.Fatal("pin accepted a process with a different start time")
	}
	tg, ok := pin(pid, start)
	if !ok {
		t.Fatal("pin refused the right process")
	}
	tg.release()
}

func TestSendSkipsReusedPID(t *testing.T) {
	cmd := startSleeper(t)
	pid := cmd.Process.Pid
	start := startOfPID(t, pid)
	// The fallback path, as when no pidfd can be opened: the recorded start
	// time no longer matches, so the signal must not be sent.
	tg := &target{pid: pid, start: start + 1, fd: -1}
	if err := tg.send(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	// This can only miss a wrong kill, never report a false one.
	time.Sleep(200 * time.Millisecond)
	if !cmd.alive() {
		t.Fatal("send killed a process whose start time did not match")
	}
	tg.start = start
	if err := tg.send(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for cmd.alive() {
		if time.Now().After(deadline) {
			t.Fatal("send did not kill the matching process")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSendAfterExitIsQuiet(t *testing.T) {
	cmd := startSleeper(t)
	pid := cmd.Process.Pid
	tg, ok := pin(pid, startOfPID(t, pid))
	if !ok {
		t.Fatal("pin failed")
	}
	defer tg.release()
	_ = cmd.Process.Kill()
	<-cmd.done
	// The process is gone and reaped; with a pidfd the signal cannot reach
	// a new owner of the pid, without one the start time check stops it.
	if err := tg.send(syscall.SIGKILL); err != nil {
		t.Errorf("send after exit: %v", err)
	}
}
