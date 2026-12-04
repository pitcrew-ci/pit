// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestUndercutExecFolder(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	if _, err := runRoot(t, "undercut", "exec", "--", t.TempDir()); err == nil || ExitCode(err) != 126 {
		t.Fatalf("err = %v, want exit code 126", err)
	}
}
