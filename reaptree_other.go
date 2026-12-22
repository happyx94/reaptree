// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build !unix && !windows

package reaptree

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"
)

var errUnsupported = fmt.Errorf("reaptree: unsupported platform: %w", errors.ErrUnsupported)

func prepare(*exec.Cmd)                             {}
func start(cmd *exec.Cmd) error                     { return cmd.Start() }
func kill(*exec.Cmd) error                          { return errUnsupported }
func signal(*exec.Cmd, os.Signal) error             { return errUnsupported }
func stopGracefully(*exec.Cmd, time.Duration) error { return errUnsupported }
func killPID(int) error                             { return errUnsupported }
func processDone(*exec.Cmd) bool                    { return true }
