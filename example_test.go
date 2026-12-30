// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree_test

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"time"

	"github.com/happyx94/reaptree"
)

func ExampleCommandContext() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Cancelling ctx kills "go" and anything it started.
	cmd := reaptree.CommandContext(ctx, "go", "version")
	if err := reaptree.Start(cmd); err != nil {
		log.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		log.Fatal(err)
	}
	// Clean up anything that outlived the direct child.
	if err := reaptree.Kill(cmd); err != nil {
		log.Fatal(err)
	}
	fmt.Println("done")
	// Output: done
}

func ExampleCancel() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := reaptree.CommandContext(ctx, "npm", "run", "dev")
	// On cancel, send SIGTERM to the tree and kill it 5s later if needed.
	cmd.Cancel = reaptree.Cancel(cmd, 5*time.Second)
	cmd.WaitDelay = 10 * time.Second
	if err := reaptree.Start(cmd); err != nil {
		log.Fatal(err)
	}
	// ... use the dev server, then:
	cancel()
	_ = cmd.Wait()
}

func ExampleKillPort() {
	// Free port 3000 for a new dev server: whatever listens there goes,
	// with everything it started.
	killed, err := reaptree.KillPort(3000, reaptree.TCP)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("killed", killed)
}

func ExampleStart() {
	cmd := exec.Command("sh", "-c", "sleep 60 & sleep 60")
	if err := reaptree.Start(cmd); err != nil {
		log.Fatal(err)
	}
	defer cmd.Wait()
	defer reaptree.Kill(cmd) // runs first: kills sh and both sleeps
}
