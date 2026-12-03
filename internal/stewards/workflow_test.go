// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func loadOne(t *testing.T, name string) Workflow {
	t.Helper()
	ws, pf := Load("testdata/load", []string{name})
	if len(pf) != 0 || len(ws) != 1 {
		t.Fatalf("load %s: %d workflows, findings %+v", name, len(ws), pf)
	}
	return ws[0]
}

func triggerNames(w Workflow) []string {
	var n []string
	for k := range w.Triggers {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

func TestLoadTriggers(t *testing.T) {
	cases := map[string][]string{
		"on-string.yml": {"push"},
		"on-list.yml":   {"pull_request", "push"},
		"on-map.yml":    {"pull_request", "push", "workflow_dispatch"},
	}
	for f, want := range cases {
		if got := triggerNames(loadOne(t, f)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", f, got, want)
		}
	}
}

func TestLoadOnAsTrue(t *testing.T) {
	if got := triggerNames(loadOne(t, "on-true.yml")); !reflect.DeepEqual(got, []string{"push"}) {
		t.Fatalf("got %v", got)
	}
}

func TestLoadJobFields(t *testing.T) {
	w := loadOne(t, "jobs.yml")
	if !w.HasConcurrency || len(w.Jobs) != 2 {
		t.Fatalf("workflow: %+v", w)
	}
	a, b := w.Jobs[0], w.Jobs[1]
	if !a.HasTimeout || !a.HasConcurrency || !a.HasSteps || a.Container == nil || a.Container.Image.Value != "alpine:3" {
		t.Errorf("job a: %+v", a)
	}
	if b.HasTimeout || b.HasConcurrency || b.Container == nil || b.Container.Image.Value != "node:20" || b.Container.Options.Value != "--user 1000" {
		t.Errorf("job b: %+v", b)
	}
	if len(b.Services) != 2 || b.Services[0].Name != "db" || b.Services[0].Options.Value != "--health-cmd pg_isready" ||
		len(b.Services[0].Volumes) != 1 || len(b.Services[1].Volumes) != 2 {
		t.Errorf("services: %+v", b.Services)
	}
	if b.MatrixCells != 6 || a.MatrixCells != 0 {
		t.Errorf("matrix cells: a %d, b %d", a.MatrixCells, b.MatrixCells)
	}
}

func TestLoadStepPositions(t *testing.T) {
	w := loadOne(t, "steps.yml")
	s := w.Jobs[0].Steps[2]
	if s.Uses == nil || s.Uses.Value != "actions/checkout@v4" || s.Uses.Pos != (Pos{Line: 9, Col: 15}) {
		t.Fatalf("step: %+v", s)
	}
}

func TestLoadReusableJob(t *testing.T) {
	j := loadOne(t, "reusable.yml").Jobs[0]
	if j.Uses == nil || j.Uses.Value != "o/r/.github/workflows/x.yml@main" || j.HasSteps {
		t.Fatalf("job: %+v", j)
	}
}

func TestLoadBadYAML(t *testing.T) {
	ws, pf := Load("testdata/load", []string{"bad.yml", "on-string.yml"})
	if len(pf) != 1 || pf[0].RuleID != "PIT000" || pf[0].Path != "bad.yml" || pf[0].Level != LevelError {
		t.Fatalf("findings: %+v", pf)
	}
	if len(ws) != 1 || ws[0].Path != "on-string.yml" {
		t.Fatalf("workflows: %+v", ws)
	}
}

func TestLoadNoJobs(t *testing.T) {
	ws, pf := Load("testdata/load", []string{"nojobs.yml"})
	if len(ws) != 0 || len(pf) != 1 || pf[0].RuleID != "PIT000" {
		t.Fatalf("ws %d, findings %+v", len(ws), pf)
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, pf := Load("testdata/load", []string{"none.yml"})
	if len(pf) != 1 || pf[0].RuleID != "PIT000" {
		t.Fatalf("findings: %+v", pf)
	}
}

func TestSplitUses(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	cases := []struct {
		in                     string
		owner, repo, path, ref string
		kind                   string
	}{
		{"actions/checkout@v4", "actions", "checkout", "", "v4", "action"},
		{"owner/repo/sub/dir@" + sha, "owner", "repo", "sub/dir", sha, "action"},
		{"./local", "", "", "./local", "", "local"},
		{"docker://alpine:3", "", "alpine:3", "", "", "docker"},
		{"docker://alpine@sha256:abc", "", "alpine", "", "sha256:abc", "docker"},
		{"owner/repo/.github/workflows/x.yml@main", "owner", "repo", ".github/workflows/x.yml", "main", "action"},
	}
	for _, c := range cases {
		o, r, p, ref, k := SplitUses(c.in)
		if o != c.owner || r != c.repo || p != c.path || ref != c.ref || k != c.kind {
			t.Errorf("%s: got %q %q %q %q %q", c.in, o, r, p, ref, k)
		}
	}
}

func finding(id string, line int) Finding {
	return Finding{RuleID: id, Path: "ignore.yml", Pos: Pos{Line: line, Col: 1}}
}

func TestSuppressSameLine(t *testing.T) {
	w := loadOne(t, "ignore.yml")
	got := Suppress([]Workflow{w}, []Finding{finding("PIT005", 6), finding("PIT006", 6)})
	if len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestSuppressLineBefore(t *testing.T) {
	w := loadOne(t, "ignore.yml")
	got := Suppress([]Workflow{w}, []Finding{finding("PIT005", 8)})
	if len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestSuppressOtherRule(t *testing.T) {
	w := loadOne(t, "ignore.yml")
	got := Suppress([]Workflow{w}, []Finding{finding("PIT001", 6), finding("PIT005", 9)})
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestFindSorted(t *testing.T) {
	got, err := Find("testdata", "find")
	if err != nil {
		t.Fatal(err)
	}
	var base []string
	for _, p := range got {
		if filepath.Dir(p) != "find" {
			t.Errorf("path %s is not relative to the root", p)
		}
		base = append(base, filepath.Base(p))
	}
	if !reflect.DeepEqual(base, []string{"D.YML", "a.yaml", "b.yml"}) {
		t.Fatalf("got %v", base)
	}
}

func TestSuppressTrailingCoversOwnLineOnly(t *testing.T) {
	ws, _ := Load("testdata/load", []string{"ignore2.yml"})
	got := Suppress(ws, []Finding{
		{RuleID: "PIT005", Path: "ignore2.yml", Pos: Pos{Line: 6}},
		{RuleID: "PIT005", Path: "ignore2.yml", Pos: Pos{Line: 7}},
		{RuleID: "PIT005", Path: "ignore2.yml", Pos: Pos{Line: 8}},
	})
	if len(got) != 1 || got[0].Pos.Line != 7 {
		t.Fatalf("got %+v", got)
	}
}

func TestSuppressOwnLineCoversNext(t *testing.T) {
	w := loadOne(t, "ignore.yml")
	got := Suppress([]Workflow{w}, []Finding{finding("PIT005", 7), finding("PIT005", 8), finding("PIT005", 9)})
	if len(got) != 1 || got[0].Pos.Line != 9 {
		t.Fatalf("got %+v", got)
	}
}
