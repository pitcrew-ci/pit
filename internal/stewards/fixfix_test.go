// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func writeDir(t *testing.T, name, text string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLoadSecondDocument(t *testing.T) {
	text := "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n---\non: pull_request_target\njobs: {}\n"
	ws, pf := Load(writeDir(t, "w.yml", text), []string{"w.yml"})
	if len(ws) != 0 || len(pf) != 1 || pf[0].RuleID != "PIT000" {
		t.Fatalf("%d workflows, %+v", len(ws), pf)
	}
}

func TestLoadTooBig(t *testing.T) {
	text := "on: push\njobs:\n  a:\n    runs-on: x\n#" + strings.Repeat("x", maxFileSize)
	_, pf := Load(writeDir(t, "w.yml", text), []string{"w.yml"})
	if len(pf) != 1 || !strings.Contains(pf[0].Message, "4 MiB") {
		t.Fatalf("%+v", pf)
	}
}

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

func TestDockerDigestNeedsFullHash(t *testing.T) {
	step := func(u string) string {
		return "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    timeout-minutes: 5\n    steps:\n      - uses: " + u + "\n"
	}
	if fs := lintText(t, "PIT005", step("docker://alpine@sha256:abc"), Config{}); len(fs) != 1 {
		t.Errorf("short digest: %+v", fs)
	}
}

func TestAliasDuplicatesRemoved(t *testing.T) {
	text := "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    timeout-minutes: 5\n    steps: &s\n      - uses: o/a@v1\n  b:\n    runs-on: ubuntu-latest\n    timeout-minutes: 5\n    steps: *s\n"
	fs := lintText(t, "PIT005", text, Config{})
	// The alias gives the same position twice. Run keeps one finding.
	if len(fs) != 1 {
		t.Fatalf("%+v", fs)
	}
}

func TestSARIFEqualFindingsDiffer(t *testing.T) {
	f := sample()[0]
	data, err := SARIF([]Finding{f, f}, Rules(), "v")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Runs []struct {
			Results []struct {
				PF map[string]string `json:"partialFingerprints"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	r := doc.Runs[0].Results
	if len(r) != 2 || r[0].PF["pitFinding/v1"] == r[1].PF["pitFinding/v1"] || r[0].PF["pitFinding/v1"] != Fingerprint(f) {
		t.Fatalf("%+v", r)
	}
}
