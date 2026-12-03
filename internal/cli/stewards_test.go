// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
)

func lint(t *testing.T, args ...string) (stdout string, code int) {
	t.Helper()
	t.Setenv("PIT_DIR", filepath.Join(t.TempDir(), "res"))
	t.Setenv("GITHUB_EVENT_PATH", "")
	cmd := NewRoot("test")
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(append([]string{"stewards", "lint"}, args...))
	err := cmd.Execute()
	code = 0
	if err != nil {
		code = ExitCode(err)
	}
	return out.String(), code
}

func fx(name string) string { return filepath.Join("testdata", "stewards", name) }

func TestLintExitCodes(t *testing.T) {
	cases := []struct {
		name string
		args []string
		code int
	}{
		{"clean", []string{fx("clean")}, 0},
		{"warning only", []string{fx("warn")}, 0},
		{"warning with fail-on warning", []string{fx("warn"), "--fail-on", "warning"}, 1},
		{"error", []string{fx("err")}, 1},
		{"error with fail-on never", []string{fx("err"), "--fail-on", "never"}, 0},
		{"broken yaml", []string{fx("bad")}, 1},
		{"broken yaml with fail-on never", []string{fx("bad"), "--fail-on", "never"}, 1},
		{"missing path", []string{fx("nope")}, 2},
		{"bad fail-on", []string{fx("clean"), "--fail-on", "high"}, 2},
		{"unknown rule", []string{fx("clean"), "--disable", "PIT999"}, 2},
		{"disable parse error", []string{fx("clean"), "--disable", "PIT000"}, 2},
		{"sarif to stdout", []string{fx("clean"), "--sarif", "-"}, 2},
		{"bad flag", []string{fx("clean"), "--nope"}, 2},
		{"disable the error", []string{fx("err"), "--disable", "PIT004"}, 0},
	}
	for _, c := range cases {
		args := append(c.args, "--no-record")
		if _, code := lint(t, args...); code != c.code {
			t.Errorf("%s: exit %d, want %d", c.name, code, c.code)
		}
	}
}

func TestLintBadYAMLStillChecksOthers(t *testing.T) {
	out, code := lint(t, fx("bad"), "--no-record")
	if code != 1 || !strings.Contains(out, "broken.yml:1:1: error PIT000") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestLintNoWorkflowsDir(t *testing.T) {
	out, code := lint(t, fx("nowf"), "--no-record")
	if code != 0 || !strings.Contains(out, "No workflow files.") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestLintSARIFFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "out.sarif")
	if _, code := lint(t, fx("err"), "--sarif", file, "--no-record"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil || doc["version"] != "2.1.0" {
		t.Fatalf("sarif: %v %v", err, doc)
	}
}

func TestLintJSONFormat(t *testing.T) {
	out, code := lint(t, fx("err"), "--format", "json", "--no-record")
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	var fs []map[string]any
	if err := json.Unmarshal([]byte(out), &fs); err != nil || len(fs) != 1 {
		t.Fatalf("json: %v\n%s", err, out)
	}
	f := fs[0]
	if f["rule_id"] != "PIT004" || f["level"] != "error" || f["path"] != ".github/workflows/ci.yml" || f["line"].(float64) != 11 || f["job"] != "a" {
		t.Fatalf("finding: %v", f)
	}
	for _, k := range []string{"rule_name", "message", "column"} {
		if f[k] == nil {
			t.Errorf("no %s", k)
		}
	}
}

func TestLintJSONFormatClean(t *testing.T) {
	out, _ := lint(t, fx("clean"), "--format", "json", "--no-record")
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("got %q", out)
	}
}

func TestLintPublicAuto(t *testing.T) {
	event := filepath.Join(t.TempDir(), "event.json")
	run := func(content string, extra ...string) string {
		if content != "" {
			os.WriteFile(event, []byte(content), 0o600)
		}
		t.Setenv("PIT_DIR", filepath.Join(t.TempDir(), "res"))
		t.Setenv("GITHUB_EVENT_PATH", event)
		cmd := NewRoot("test")
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"stewards", "lint", fx("priv"), "--no-record"}, extra...))
		cmd.Execute()
		return out.String()
	}
	if out := run(`{"repository":{"private":false}}`); !strings.Contains(out, "error PIT001") {
		t.Errorf("public: %s", out)
	}
	if out := run(`{"repository":{"private":true}}`); !strings.Contains(out, "warning PIT001") {
		t.Errorf("private: %s", out)
	}
	if out := run(`not json`); !strings.Contains(out, "warning PIT001") {
		t.Errorf("bad event file: %s", out)
	}
	if out := run(`{"repository":{"private":true}}`, "--public", "true"); !strings.Contains(out, "error PIT001") {
		t.Errorf("--public true: %s", out)
	}
}

func TestLintRecords(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "res")
	t.Setenv("PIT_DIR", dir)
	t.Setenv("GITHUB_EVENT_PATH", "")
	run := func(args ...string) {
		cmd := NewRoot("test")
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs(append([]string{"stewards", "lint"}, args...))
		cmd.Execute()
	}
	run(fx("err"), "--no-record")
	if _, err := os.Stat(filepath.Join(dir, "results.otlp.jsonl")); err == nil {
		t.Fatal("--no-record wrote a file")
	}
	run(fx("err"))
	bs, _, err := otlpout.ReadFile(filepath.Join(dir, "results.otlp.jsonl"))
	if err != nil || len(bs) != 1 || len(bs[0].Logs) != 1 || bs[0].Logs[0].EventName != "pitcrew.stewards.finding" {
		t.Fatalf("records: %v %+v", err, bs)
	}
}

func TestLintSARIFNoWorkflows(t *testing.T) {
	file := filepath.Join(t.TempDir(), "out.sarif")
	if _, code := lint(t, fx("nowf"), "--sarif", file, "--no-record"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	data, err := os.ReadFile(file)
	var doc map[string]any
	if err != nil || json.Unmarshal(data, &doc) != nil || doc["version"] != "2.1.0" {
		t.Fatalf("sarif: %v", err)
	}
}

func TestTrustedOwnerFromRepository(t *testing.T) {
	got := trustedOwners([]string{"a"}, ci.Context{Repository: "acme/tool"})
	if len(got) != 2 || got[1] != "acme" {
		t.Fatalf("got %v", got)
	}
	if got := trustedOwners(nil, ci.Context{}); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}
