// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package reaptree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"
)

const lsofTimeout = 20 * time.Second

// System locations first, so an lsof earlier on PATH is only a last resort.
var lsofPaths = []string{"/usr/sbin/lsof", "/usr/bin/lsof", "/usr/local/sbin/lsof", "/usr/local/bin/lsof", "lsof"}

// lsofPortOwners runs lsof with fixed arguments. Only the port number, a
// checked integer, comes from the caller.
func lsofPortOwners(port int, proto Protocol) ([]int, error) {
	args := []string{"-nP", "-Fpn"}
	if proto == TCP {
		args = append(args, "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN")
	} else {
		args = append(args, "-iUDP:"+strconv.Itoa(port))
	}
	var path string
	for _, p := range lsofPaths {
		lp, err := exec.LookPath(p)
		if err != nil {
			continue
		}
		if fi, err := os.Stat(lp); err == nil && fi.Mode().IsRegular() {
			path = lp
			break
		}
	}
	if path == "" {
		return nil, fmt.Errorf("reaptree: finding a port owner needs lsof on this system: %w", errors.ErrUnsupported)
	}
	ctx, cancel := context.WithTimeout(context.Background(), lsofTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("reaptree: lsof did not finish within %v", lsofTimeout)
	}
	pids := parseLsof(out, port)
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return nil, fmt.Errorf("reaptree: lsof: %w", err)
		}
		stderr := bytes.TrimSpace(ee.Stderr)
		// lsof exits 1 with nothing on stderr when nothing matched
		if len(pids) == 0 && (ee.ExitCode() != 1 || len(stderr) > 0) {
			return nil, fmt.Errorf("reaptree: lsof: %w: %s", err, stderr)
		}
	}
	return pids, nil
}
