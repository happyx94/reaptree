// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// stat builds a /proc/<pid>/stat line with the given command name, parent
// and start time (field 22).
func stat(comm string, ppid int, start string) string {
	f := []string{"1234", "(" + comm + ")", "S", fmt.Sprint(ppid)}
	for i := 5; i < 22; i++ {
		f = append(f, "0")
	}
	return strings.Join(append(f, start, "0", "0"), " ")
}

func TestParseStat(t *testing.T) {
	for _, tc := range []struct {
		in    string
		ppid  int
		start uint64
		ok    bool
	}{
		{stat("sleep", 99, "4242"), 99, 4242, true},
		{stat("a b) c)", 7, "18446744073709551615"), 7, 18446744073709551615, true},
		{stat("x", 7, "y"), 0, 0, false},
		{"1234 (x", 0, 0, false},
		{"1234 (x) S 7 1 1", 0, 0, false},
		{"1234 (x) S y" + strings.Repeat(" 0", 20), 0, 0, false},
	} {
		ppid, start, ok := parseStat([]byte(tc.in))
		if ppid != tc.ppid || start != tc.start || ok != tc.ok {
			t.Errorf("parseStat(%q) = %d, %d, %v; want %d, %d, %v", tc.in, ppid, start, ok, tc.ppid, tc.start, tc.ok)
		}
	}
}

func TestPinUsesPidfd(t *testing.T) {
	fd, err := unix.PidfdOpen(os.Getpid(), 0)
	if err != nil {
		t.Skipf("pidfd not available here: %v", err)
	}
	_ = unix.Close(fd)
	cmd := startSleeper(t)
	tg, ok := pin(cmd.Process.Pid, 0)
	if !ok {
		t.Fatal("pin failed on a live process")
	}
	defer tg.release()
	if tg.fd < 0 {
		t.Fatal("pin did not open a pidfd although the kernel supports it")
	}
}
