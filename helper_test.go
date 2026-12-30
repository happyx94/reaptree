// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree_test

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as the process tree under test, so no shell is
// needed on any platform:
//
//	test binary -> "parent" helper -> "leaf" helper
//
// The parent passes its stdout and stderr to the leaf, like a shell does.
const (
	envMode   = "REAPTREE_TEST_MODE"   // "parent", "leaf" or "noop"
	envDir    = "REAPTREE_TEST_DIR"    // where helpers write <role>.pid
	envExit   = "REAPTREE_TEST_EXIT"   // "1": parent exits after starting the leaf
	envTerm   = "REAPTREE_TEST_TERM"   // "exit": write <role>.term and exit on SIGTERM/Interrupt; "ignore"
	envListen = "REAPTREE_TEST_LISTEN" // "tcp", "tcp6" or "udp": parent holds a loopback port and writes it to "port"
)

func TestMain(m *testing.M) {
	switch os.Getenv(envMode) {
	case "":
		os.Exit(m.Run())
	case "parent":
		runParent()
	case "leaf":
		runLeaf()
	case "noop":
	}
	os.Exit(0)
}

func runParent() {
	handleTerm("parent")
	if mode := os.Getenv(envListen); mode != "" {
		listen(mode)
	}
	exe, err := os.Executable()
	if err != nil {
		fail(err)
	}
	leaf := exec.Command(exe)
	leaf.Env = append(os.Environ(), envMode+"=leaf")
	leaf.Stdout = os.Stdout
	leaf.Stderr = os.Stderr
	if err := leaf.Start(); err != nil {
		fail(err)
	}
	writeMarker("parent.pid", strconv.Itoa(os.Getpid()))
	if os.Getenv(envExit) == "1" {
		os.Exit(0)
	}
	time.Sleep(10 * time.Minute)
}

// held keeps the parent's socket open (and away from finalizers).
var held io.Closer

// listen opens a loopback socket in the parent helper. The leaf does not
// inherit it, so the parent is the only owner.
func listen(mode string) {
	var port int
	switch mode {
	case "tcp", "tcp6":
		addr := "127.0.0.1:0"
		if mode == "tcp6" {
			addr = "[::1]:0"
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			if mode == "tcp6" {
				writeMarker("port", "skip: no IPv6 loopback: "+err.Error())
				os.Exit(0)
			}
			fail(err)
		}
		held, port = ln, ln.Addr().(*net.TCPAddr).Port
	case "udp":
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			fail(err)
		}
		held, port = pc, pc.LocalAddr().(*net.UDPAddr).Port
	default:
		fail(fmt.Errorf("unknown listen mode %q", mode))
	}
	writeMarker("port", strconv.Itoa(port))
}

func runLeaf() {
	handleTerm("leaf")
	writeMarker("leaf.pid", strconv.Itoa(os.Getpid()))
	fmt.Println("leaf ready")
	time.Sleep(10 * time.Minute)
}

func handleTerm(role string) {
	switch os.Getenv(envTerm) {
	case "exit":
		c := make(chan os.Signal, 1)
		signal.Notify(c, termSignal)
		go func() {
			<-c
			writeMarker(role+".term", "")
			os.Exit(0)
		}()
	case "ignore":
		signal.Ignore(termSignal)
	}
}

func writeMarker(name, content string) {
	dir := os.Getenv(envDir)
	tmp := filepath.Join(dir, name+".tmp")
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		fail(err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "helper:", err)
	os.Exit(2)
}

// helper returns a command running the parent helper. Extra env entries are
// passed to both helpers.
func helper(t *testing.T, env ...string) (*exec.Cmd, string) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command(testExe(t))
	cmd.Env = append(os.Environ(), envMode+"=parent", envDir+"="+dir)
	cmd.Env = append(cmd.Env, env...)
	return cmd, dir
}

func testExe(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// readPID waits for a helper to write its pid.
func readPID(t *testing.T, dir, role string) int {
	t.Helper()
	path := filepath.Join(dir, role+".pid")
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil {
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				t.Fatalf("bad pid file %s: %q", path, b)
			}
			return pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s helper did not start", role)
	return 0
}

func hasMarker(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

// waitGone fails the test if pid is still running after a few seconds.
func waitGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if !alive(pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("process %d is still running", pid)
}

// cleanup makes sure a failed test does not leave helpers behind.
func cleanup(t *testing.T, pids ...int) {
	t.Cleanup(func() {
		for _, pid := range pids {
			if alive(pid) {
				if p, err := os.FindProcess(pid); err == nil {
					_ = p.Kill()
				}
			}
		}
	})
}
