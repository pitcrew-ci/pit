// SPDX-License-Identifier: Apache-2.0

//go:build linux

package garage

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The worker must not keep the stdin, stdout or stderr of the caller, and it
// must run in its own session. Otherwise a CI runner waits for the worker
// before it ends the step, or kills it with the step.
func TestSpawnDetachedStdioAndSession(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "probe.txt")
	exe := filepath.Join(dir, "probe.sh")
	script := "#!/bin/sh\na=$(readlink /proc/$$/fd/0)\nb=$(readlink /proc/$$/fd/1)\nc=$(readlink /proc/$$/fd/2)\nd=$(awk '{print $6}' /proc/$$/stat)\necho \"$a $b $c $d\" > \"$PROBE_OUT.tmp\"\nmv \"$PROBE_OUT.tmp\" \"$PROBE_OUT\"\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PROBE_OUT", out)
	pid, err := SpawnDetached(exe)(dir, "id", []string{"img"})
	if err != nil || pid <= 0 {
		t.Fatalf("spawn: pid %d, err %v", pid, err)
	}
	var b []byte
	for i := 0; i < 200; i++ {
		if b, err = os.ReadFile(out); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("the probe wrote no file: %v", err)
	}
	lines := strings.Fields(string(b))
	if len(lines) != 4 {
		t.Fatalf("probe output %q", b)
	}
	for i, l := range lines[:3] {
		if l != os.DevNull {
			t.Errorf("fd %d is %q, want %s", i, l, os.DevNull)
		}
	}
	if lines[3] != strconv.Itoa(pid) {
		t.Errorf("session id %s, want the pid %d (own session)", lines[3], pid)
	}
}
