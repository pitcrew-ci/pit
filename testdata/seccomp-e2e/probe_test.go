// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The tests pass only under the no-sync filter:
//
//	go test -exec "pit undercut exec --seccomp --" ./...
//
// Without the filter, they fail. scripts/seccomp-e2e.sh runs both.

func TestFsyncBadFD(t *testing.T) {
	if got := fsyncBadFD(); got != "0" {
		t.Fatalf("fsync(%d) = %s; want 0 (the no-sync filter is not installed)", badFD, got)
	}
}

func TestChild(t *testing.T) {
	out, err := exec.Command("sh", "-c", "sync; echo ok").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("sh -c 'sync; echo ok': %v, output %q", err, out)
	}
	// A child of the test binary, after execve, must get the same result.
	child := exec.Command(os.Args[0], "-test.run=^TestFsyncBadFD$", "-test.count=1")
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("child of the test binary: %v\n%s", err, out)
	}
}
