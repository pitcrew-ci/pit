// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package stewards

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestNonRegularEntryGivesParseError(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.yml"), []byte("on: push\njobs:\n  a:\n    runs-on: x\n"), 0o600)
	if err := syscall.Mkfifo(filepath.Join(dir, "f.yml"), 0o600); err != nil {
		t.Skip("no fifo")
	}
	os.Symlink("/dev/zero", filepath.Join(dir, "z.yml"))
	os.Mkdir(filepath.Join(dir, "d.yml"), 0o700)
	got, err := Find(dir, ".")
	if err != nil || len(got) != 3 {
		t.Fatalf("%v %v", got, err)
	}
	ws, pf := Load(dir, got)
	if len(ws) != 1 || len(pf) != 2 || pf[0].RuleID != "PIT000" || !strings.Contains(pf[0].Message, "not a regular file") {
		t.Fatalf("%d workflows, %+v", len(ws), pf)
	}
}
