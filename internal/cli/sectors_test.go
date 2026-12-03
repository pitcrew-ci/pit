// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/otlpout"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

func runPit(t *testing.T, args ...string) (error, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	cmd := NewRoot("test")
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return err, out.String(), errb.String()
}

func sectorsDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PIT_DIR", dir)
	t.Setenv("PIT_SECTORS_MARKS", "")
	return dir
}

func spansOf(t *testing.T, dir string) []*tracepb.Span {
	t.Helper()
	bs, _, err := otlpout.ReadFile(filepath.Join(dir, "results.otlp.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []*tracepb.Span
	for _, b := range bs {
		out = append(out, b.Spans...)
	}
	return out
}

func TestSectorsUsage(t *testing.T) {
	sectorsDir(t)
	cases := [][]string{
		{"sectors"},
		{"sectors", "--interval", "1ms", "--", "true"},
		{"sectors", "--interval", "2m", "--", "true"},
		{"sectors", "--mark", "x", "--", "true"},
		{"sectors", "--name", "", "--", "true"},
	}
	for _, args := range cases {
		err, _, _ := runPit(t, args...)
		if err == nil || ExitCode(err) != 2 {
			t.Errorf("%v: err %v code %d", args, err, ExitCode(err))
		}
	}
}

func TestSectorsMarkNoEnv(t *testing.T) {
	dir := sectorsDir(t)
	err, _, _ := runPit(t, "sectors", "--mark", "x")
	if err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("files made: %v", ents)
	}
}

func TestSectorsMarkAppends(t *testing.T) {
	dir := sectorsDir(t)
	p := filepath.Join(dir, "m")
	t.Setenv("PIT_SECTORS_MARKS", p)
	for _, n := range []string{"a", "b"} {
		if err, _, _ := runPit(t, "sectors", "--mark", n); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(p)
	if strings.Count(string(data), "\n") != 2 || !strings.Contains(string(data), " b\n") {
		t.Fatalf("marks %q", data)
	}
}

func TestSectorsPassesExitCode(t *testing.T) {
	sectorsDir(t)
	err, _, _ := runPit(t, "sectors", "--no-sample", "--", "sh", "-c", "exit 5")
	var ee *ExitError
	if !errorsAs(err, &ee) || ee.Code != 5 || !ee.Silent || ExitCode(err) != 5 {
		t.Fatalf("err %v", err)
	}
}

func TestSectorsChildFlags(t *testing.T) {
	sectorsDir(t)
	err, _, _ := runPit(t, "sectors", "--no-sample", "--", "sh", "-c", "exit 0", "--name", "x")
	if err != nil {
		t.Fatal(err)
	}
	err, _, _ = runPit(t, "sectors", "--no-sample", "sh", "-c", "exit 0", "--name", "x")
	if err != nil {
		t.Fatal(err)
	}
}

func TestNoArgsRecorded(t *testing.T) {
	dir := sectorsDir(t)
	if err, _, _ := runPit(t, "sectors", "--", "sh", "-c", "exit 0", "SECRET123"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "results.otlp.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "SECRET123") {
		t.Fatal("argument in the results file")
	}
	if !strings.Contains(string(data), `"process.executable.name"`) || !strings.Contains(string(data), `"stringValue":"sh"`) {
		t.Fatal("no executable name")
	}
}

func TestRecordFailureKeepsExitCode(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	os.WriteFile(f, nil, 0o600)
	t.Setenv("PIT_DIR", f)
	err, _, errb := runPit(t, "sectors", "--no-sample", "--", "sh", "-c", "exit 4")
	if ExitCode(err) != 4 {
		t.Fatalf("code %d err %v", ExitCode(err), err)
	}
	if !strings.Contains(errb, "cannot write the results") {
		t.Fatalf("stderr %q", errb)
	}
}

func TestDefaultStepName(t *testing.T) {
	dir := sectorsDir(t)
	if err, _, _ := runPit(t, "sectors", "--no-sample", "--", "/bin/sh", "-c", "true"); err != nil {
		t.Fatal(err)
	}
	sp := spansOf(t, dir)
	if len(sp) != 1 || sp[0].Name != "sh" {
		t.Fatalf("spans %+v", sp)
	}
}

func TestSectorsPhases(t *testing.T) {
	dir := sectorsDir(t)
	// Write the marks file the way the child does.
	err, _, _ := runPit(t, "sectors", "--no-sample", "--", "sh", "-c", `echo "$(date +%s%N) build" >> "$PIT_SECTORS_MARKS"; sleep 0.05`)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, sp := range spansOf(t, dir) {
		if sp.Name == "build" && len(sp.ParentSpanId) == 8 {
			found = true
		}
	}
	if !found {
		t.Fatalf("no build phase span in %+v", spansOf(t, dir))
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "sectors-*.marks")); len(m) != 0 {
		t.Fatalf("marks file left: %v", m)
	}
}

func errorsAs(err error, target **ExitError) bool { return errors.As(err, target) }

func TestNotFoundWritesEventOnly(t *testing.T) {
	dir := sectorsDir(t)
	err, _, _ := runPit(t, "sectors", "--no-sample", "--", "pit-no-such-command-xyz")
	if ExitCode(err) != 127 {
		t.Fatalf("code %d", ExitCode(err))
	}
	if sp := spansOf(t, dir); len(sp) != 0 {
		t.Fatalf("spans %+v", sp)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "results.otlp.jsonl"))
	if !strings.Contains(string(data), "pitcrew.sectors.error") {
		t.Fatalf("no error event: %s", data)
	}
}
