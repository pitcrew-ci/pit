// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
)

func runRoot(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRoot("test")
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err := root.Execute()
	return out.String() + errOut.String(), err
}

func TestUndercutRevertWithoutManifest(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	t.Setenv("GITHUB_ACTIONS", "")
	out, err := runRoot(t, "undercut", "--revert")
	if err != nil {
		t.Fatalf("err = %v, out = %s", err, out)
	}
}

func TestUndercutRevertRejectsOtherActions(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	_, err := runRoot(t, "undercut", "--revert", "--hygiene")
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("err = %v, want exit code 2", err)
	}
	_, err = runRoot(t, "undercut", "--revert", "--tmpfs", "/x:1g")
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("err = %v, want exit code 2", err)
	}
}

func TestUndercutHelpNamesPersistentFlag(t *testing.T) {
	out, err := runRoot(t, "undercut", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--allow-persistent", "--revert"} {
		if !bytes.Contains([]byte(out), []byte(want)) {
			t.Errorf("help lacks %s", want)
		}
	}
}

func TestUndercutRevertRejectsAnyOtherOption(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	for _, extra := range [][]string{{"--allow-persistent"}, {"--ephemeral"}, {"--strict"}, {"--nosync", "count"}, {"--profile", "durable"}, {"--allow-fork"}} {
		args := append([]string{"undercut", "--revert"}, extra...)
		if _, err := runRoot(t, args...); err == nil || ExitCode(err) != 2 {
			t.Errorf("%v: err = %v, want exit code 2", args, err)
		}
	}
}

func TestUndercutSelftestChild(t *testing.T) {
	dir := t.TempDir()
	out, err := runRoot(t, "undercut", "selftest", dir)
	if err != nil {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	if !strings.Contains(out, "sync ok\n") || !strings.Contains(out, "child 0\n") {
		t.Fatalf("output: %q", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "selftest.dat")); err != nil {
		t.Fatal(err)
	}
	help, _ := runRoot(t, "undercut", "--help")
	if strings.Contains(help, "selftest") {
		t.Error("the help shows the hidden command")
	}
}

func TestUndercutExecNoCommand(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	for _, args := range [][]string{{"undercut", "exec"}, {"undercut", "exec", "--"}, {"undercut", "exec", "--inherit", "--"}} {
		if _, err := runRoot(t, args...); err == nil || ExitCode(err) != 2 {
			t.Errorf("%v: err = %v, want exit code 2", args, err)
		}
	}
}

func TestUndercutExecNotFound(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	if _, err := runRoot(t, "undercut", "exec", "--", "no-such-program-pitcrew"); err == nil || ExitCode(err) != 127 {
		t.Fatalf("err = %v, want exit code 127", err)
	}
	// A file that is not executable gives 126.
	p := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runRoot(t, "undercut", "exec", "--", p); err == nil || ExitCode(err) != 126 {
		t.Fatalf("err = %v, want exit code 126", err)
	}
}

func TestUndercutExecHelp(t *testing.T) {
	out, err := runRoot(t, "undercut", "exec", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "--inherit") {
		t.Errorf("help lacks --inherit:\n%s", out)
	}
}

func TestUndercutExecHelpNamesSeccomp(t *testing.T) {
	out, err := runRoot(t, "undercut", "exec", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--seccomp", "no_new_privs", "PIT_SECCOMP=skip", `go test -exec "pit undercut exec --seccomp --" ./...`} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %s:\n%s", want, out)
		}
	}
}

// A program that is not found stops pit before the install. Thus the test
// process gets no filter.
func TestUndercutExecSeccompNotFound(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("PIT_SECCOMP", "skip")
	if _, err := runRoot(t, "undercut", "exec", "--seccomp", "--", "no-such-program-xyz"); err == nil || ExitCode(err) != 127 {
		t.Fatalf("err = %v, want exit code 127", err)
	}
	checkNoFilter(t)
}

func TestUndercutExecFolder(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	if _, err := runRoot(t, "undercut", "exec", "--", t.TempDir()); err == nil || ExitCode(err) != 126 {
		t.Fatalf("err = %v, want exit code 126", err)
	}
}

func stableDir(t *testing.T) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	file = filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, file
}

func TestStableMtimeFixedDir(t *testing.T) {
	results := t.TempDir()
	t.Setenv("PIT_DIR", results)
	dir, file := stableDir(t)
	out, err := runRoot(t, "undercut", "stable-mtime", "--time", "fixed", dir)
	if err != nil {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	for _, want := range []string{
		"stable_mtime warning: --time fixed",
		"stable_mtime applied: fixed: 1 files and 1 folders in ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("out lacks %q: %s", want, out)
		}
	}
	fi, serr := os.Stat(file)
	if serr != nil || fi.ModTime().Unix() != 946684800 {
		t.Fatalf("mtime = %v, err = %v", fi, serr)
	}
	bs, _, rerr := otlpout.ReadFile(filepath.Join(results, "results.otlp.jsonl"))
	if rerr != nil || len(bs) != 1 || len(bs[0].Logs) != 1 {
		t.Fatalf("records: %v %+v", rerr, bs)
	}
	lg := bs[0].Logs[0]
	if lg.EventName != semconv.PitcrewUndercutEvent {
		t.Errorf("event = %q", lg.EventName)
	}
	found := false
	for _, a := range lg.Attributes {
		if a.Key == semconv.PitcrewUndercutAction && a.Value.GetStringValue() == "stable_mtime" {
			found = true
		}
	}
	if !found {
		t.Errorf("no action stable_mtime in %+v", lg.Attributes)
	}
}

func TestStableMtimeDefaultsToWorkspace(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	dir, file := stableDir(t)
	t.Setenv("GITHUB_WORKSPACE", dir)
	out, err := runRoot(t, "undercut", "stable-mtime", "--time", "fixed")
	if err != nil {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	fi, serr := os.Stat(file)
	if serr != nil || fi.ModTime().Unix() != 946684800 {
		t.Fatalf("mtime = %v, err = %v", fi, serr)
	}
}

func TestStableMtimeEmptyDir(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	dir := t.TempDir()
	out, err := runRoot(t, "undercut", "stable-mtime", "--time", "fixed", dir)
	want := "stable_mtime skipped: " + dir + " is empty; run this step after the checkout"
	if err != nil || !strings.Contains(out, want) {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	_, err = runRoot(t, "undercut", "stable-mtime", "--time", "fixed", "--strict", dir)
	if err == nil || ExitCode(err) != 1 {
		t.Fatalf("strict: err = %v, want exit code 1", err)
	}
}

func TestStableMtimeBlobNotGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not in PATH")
	}
	t.Setenv("PIT_DIR", t.TempDir())
	dir, file := stableDir(t)
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	before, _ := os.Stat(file)
	out, err := runRoot(t, "undercut", "stable-mtime", dir)
	if err != nil || !strings.Contains(out, "stable_mtime skipped: blob mode needs a git work tree") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	after, _ := os.Stat(file)
	if !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("mtime changed: %v to %v", before.ModTime(), after.ModTime())
	}
}

func TestStableMtimeUsage(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	dir, _ := stableDir(t)
	if _, err := runRoot(t, "undercut", "stable-mtime", "--time", "commit", dir); ExitCode(err) != 2 {
		t.Errorf("bad --time: err = %v, want exit code 2", err)
	}
	if _, err := runRoot(t, "undercut", "stable-mtime", dir, dir); ExitCode(err) != 2 {
		t.Errorf("two arguments: err = %v, want exit code 2", err)
	}
}

func TestUndercutSeccompDaemonIsUsageError(t *testing.T) {
	_, err := runRoot(t, "undercut", "--seccomp", "daemon")
	if err == nil || ExitCode(err) != 2 || !strings.Contains(err.Error(), "--seccomp daemon is not in this version; use file") {
		t.Fatalf("err = %v", err)
	}
}

func TestUndercutSeccompBadValue(t *testing.T) {
	_, err := runRoot(t, "undercut", "--seccomp", "x")
	if err == nil || ExitCode(err) != 2 || !strings.Contains(err.Error(), "--seccomp must be off or file") {
		t.Fatalf("err = %v", err)
	}
}

func TestUndercutSeccompDefaultNeedsFile(t *testing.T) {
	_, err := runRoot(t, "undercut", "--seccomp-default", "f")
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("err = %v, want exit code 2", err)
	}
}

func TestUndercutRevertRejectsSeccomp(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	_, err := runRoot(t, "undercut", "--revert", "--seccomp", "file")
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("err = %v, want exit code 2", err)
	}
}

func TestUndercutNpmEnvBadValue(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	_, err := runRoot(t, "undercut", "--npm-env", "loud")
	if err == nil || ExitCode(err) != 2 || !strings.Contains(err.Error(), "--npm-env must be quiet or off") {
		t.Fatalf("err = %v, want exit code 2 and the message", err)
	}
}
