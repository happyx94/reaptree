// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix || windows

package reaptree_test

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/happyx94/reaptree"
)

// readPort waits for the parent helper to write the port it listens on.
func readPort(t *testing.T, dir string) int {
	t.Helper()
	path := filepath.Join(dir, "port")
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil {
			s := strings.TrimSpace(string(b))
			if strings.HasPrefix(s, "skip") {
				t.Skip(s)
			}
			port, err := strconv.Atoi(s)
			if err != nil {
				t.Fatalf("bad port file: %q", b)
			}
			return port
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("helper did not listen")
	return 0
}

// waitFree fails the test if old still owns the port after a few seconds.
// Another process on the machine may take the port in the meantime, so
// only old's absence is checked.
func waitFree(t *testing.T, port int, proto reaptree.Protocol, old int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		pids, err := reaptree.PIDsOnPort(port, proto)
		if err == nil && !slices.Contains(pids, old) {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("port %d still held: %v %v", port, pids, err)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestKillPortTCP(t *testing.T)  { testKillPort(t, "tcp", reaptree.TCP) }
func TestKillPortTCP6(t *testing.T) { testKillPort(t, "tcp6", reaptree.TCP) }
func TestKillPortUDP(t *testing.T)  { testKillPort(t, "udp", reaptree.UDP) }

// testKillPort starts parent and leaf helpers with plain cmd.Start, the
// parent holding a port, and frees the port with KillPort.
func testKillPort(t *testing.T, mode string, proto reaptree.Protocol) {
	cmd, dir := helper(t, envListen+"="+mode)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	port := readPort(t, dir)
	parent, leaf := readPID(t, dir, "parent"), readPID(t, dir, "leaf")
	cleanup(t, parent, leaf)

	pids, err := reaptree.PIDsOnPort(port, proto)
	if err != nil {
		t.Fatalf("PIDsOnPort: %v", err)
	}
	if !slices.Equal(pids, []int{parent}) {
		t.Fatalf("PIDsOnPort(%d) = %v, want [%d]", port, pids, parent)
	}
	killed, err := reaptree.KillPort(port, proto)
	if err != nil {
		t.Fatalf("KillPort: %v", err)
	}
	if !slices.Equal(killed, []int{parent}) {
		t.Errorf("KillPort(%d) = %v, want [%d]", port, killed, parent)
	}
	_ = cmd.Wait()
	waitGone(t, leaf)
	waitFree(t, port, proto, parent)
}

func TestKillPortSkipsCaller(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	pids, err := reaptree.PIDsOnPort(port, reaptree.TCP)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pids, []int{os.Getpid()}) {
		t.Fatalf("PIDsOnPort = %v, want [%d]", pids, os.Getpid())
	}
	killed, err := reaptree.KillPort(port, reaptree.TCP)
	if err != nil || len(killed) != 0 {
		t.Fatalf("KillPort = %v, %v; want nothing killed", killed, err)
	}
}

func TestPortFree(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	waitFree(t, port, reaptree.TCP, os.Getpid())
}

func TestPortInvalid(t *testing.T) {
	for _, c := range []struct {
		port  int
		proto reaptree.Protocol
	}{{0, reaptree.TCP}, {65536, reaptree.UDP}, {80, "sctp"}} {
		if _, err := reaptree.PIDsOnPort(c.port, c.proto); err == nil {
			t.Errorf("PIDsOnPort(%d, %q) succeeded", c.port, c.proto)
		}
		if _, err := reaptree.KillPort(c.port, c.proto); err == nil {
			t.Errorf("KillPort(%d, %q) succeeded", c.port, c.proto)
		}
	}
	var hidden *reaptree.PortOwnerError
	_, err := reaptree.PIDsOnPort(0, reaptree.TCP)
	if errors.As(err, &hidden) {
		t.Error("an invalid port is not a PortOwnerError")
	}
}
