// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

//go:build !unix && !windows

package reaptree

import (
	"errors"
	"os"
	"os/exec"
)

var errUnsupported = errors.New("reaptree: unsupported platform")

var gracefulSignal = os.Interrupt

func prepare(*exec.Cmd)                 {}
func start(cmd *exec.Cmd) error         { return cmd.Start() }
func kill(*exec.Cmd) error              { return errUnsupported }
func signal(*exec.Cmd, os.Signal) error { return errUnsupported }
func treeAlive(*exec.Cmd) bool          { return false }
func killPID(int) error                 { return errUnsupported }
