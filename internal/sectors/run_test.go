// SPDX-License-Identifier: Apache-2.0

//go:build unix

package sectors

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func run(t *testing.T, o Options) (StepResult, string, error) {
	t.Helper()
	var out bytes.Buffer
	o.Stdout = &out
	if o.Stderr == nil {
		o.Stderr = &bytes.Buffer{}
	}
	r, err := Run(context.Background(), o)
	return r, out.String(), err
}

func sh(script string) []string { return []string{"sh", "-c", script} }

func TestRunExitCode(t *testing.T) {
	r, _, err := run(t, Options{Argv: sh("exit 7")})
	if err != nil || r.ExitCode != 7 {
		t.Fatalf("code %d err %v", r.ExitCode, err)
	}
}

func TestRunSuccess(t *testing.T) {
	r, out, err := run(t, Options{Argv: sh("echo hello")})
	if err != nil || r.ExitCode != 0 || out != "hello\n" {
		t.Fatalf("code %d out %q err %v", r.ExitCode, out, err)
	}
	if r.Name != "sh" || r.Program != "sh" {
		t.Fatalf("name %q program %q", r.Name, r.Program)
	}
}

func TestRunSignalExit(t *testing.T) {
	r, _, err := run(t, Options{Argv: sh("kill -TERM $$")})
	if err != nil || r.ExitCode != 143 {
		t.Fatalf("code %d err %v", r.ExitCode, err)
	}
}

func TestRunNotFound(t *testing.T) {
	r, _, err := run(t, Options{Argv: []string{"pit-no-such-command-xyz"}})
	if err == nil || r.ExitCode != 127 {
		t.Fatalf("code %d err %v", r.ExitCode, err)
	}
}

func TestRunNotExecutable(t *testing.T) {
	p := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _, err := run(t, Options{Argv: []string{p}})
	if err == nil || r.ExitCode != 126 {
		t.Fatalf("code %d err %v", r.ExitCode, err)
	}
}

func TestForwardSigterm(t *testing.T) {
	start := time.Now()
	r, _, err := run(t, Options{
		Argv: sh(`trap "exit 42" TERM; sleep 30 & wait`),
		Started: func() {
			// Give the shell time to set its trap.
			time.Sleep(300 * time.Millisecond)
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		},
	})
	if err != nil || r.ExitCode != 42 {
		t.Fatalf("code %d err %v", r.ExitCode, err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestMarksEnv(t *testing.T) {
	_, out, err := run(t, Options{Argv: sh(`echo "$PIT_SECTORS_MARKS"`), MarksFile: "/x/marks"})
	if err != nil || strings.TrimSpace(out) != "/x/marks" {
		t.Fatalf("out %q err %v", out, err)
	}
}

func TestSamplesTaken(t *testing.T) {
	s := tree("proc-a")
	r, _, err := run(t, Options{Argv: []string{"sleep", "0.2"}, Interval: 20 * time.Millisecond, Sampler: &s})
	if err != nil || len(r.Samples) < 3 {
		t.Fatalf("samples %d err %v", len(r.Samples), err)
	}
}

func TestNoSampler(t *testing.T) {
	r, _, err := run(t, Options{Argv: []string{"true"}, Interval: time.Millisecond})
	if err != nil || len(r.Samples) != 0 {
		t.Fatalf("samples %d err %v", len(r.Samples), err)
	}
}

func TestForwardGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	r, _, err := run(t, Options{
		Argv: sh(`sleep 30 & echo $! > ` + pidFile + `; wait`),
		Started: func() {
			time.Sleep(300 * time.Millisecond)
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		},
	})
	if err != nil || r.ExitCode != 143 {
		t.Fatalf("code %d err %v", r.ExitCode, err)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	dead := false
	for i := 0; i < 50 && !dead; i++ {
		dead = syscall.Kill(pid, 0) != nil
		time.Sleep(20 * time.Millisecond)
	}
	if !dead {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatal("grandchild still alive")
	}
}
