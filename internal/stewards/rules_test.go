// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func runFixture(t *testing.T, dir, name string, cfg Config) []Finding {
	t.Helper()
	ws, pf := Load(dir, []string{name})
	if len(pf) != 0 {
		t.Fatalf("%s: %+v", name, pf)
	}
	return Run(ws, nil, cfg)
}

func lines(fs []Finding) []int {
	var l []int
	for _, f := range fs {
		l = append(l, f.Pos.Line)
	}
	return l
}

func ids(fs []Finding) []string {
	var l []string
	for _, f := range fs {
		l = append(l, f.RuleID)
	}
	return l
}

func TestRules(t *testing.T) {
	cases := []struct {
		id    string
		lines []int
	}{
		{"PIT001", []int{8, 11, 15}},
		{"PIT002", []int{9, 10, 12}},
		{"PIT004", []int{11}},
		{"PIT005", []int{7, 9}},
		{"PIT006", []int{3}},
		{"PIT007", []int{2}},
		{"PIT008", []int{3}},
		{"PIT009", []int{3}},
		{"PIT010", []int{6}},
	}
	for _, c := range cases {
		lc := strings.ToLower(c.id)
		bad := runFixture(t, "testdata/rules", lc+"-bad.yml", Config{})
		for _, f := range bad {
			if f.RuleID != c.id {
				t.Errorf("%s-bad: other rule %s at line %d", lc, f.RuleID, f.Pos.Line)
			}
		}
		if !reflect.DeepEqual(lines(bad), c.lines) {
			t.Errorf("%s-bad: lines %v, want %v", lc, lines(bad), c.lines)
		}
		if ok := runFixture(t, "testdata/rules", lc+"-ok.yml", Config{}); len(ok) != 0 {
			t.Errorf("%s-ok: %+v", lc, ok)
		}
	}
}

func TestMessagesStart(t *testing.T) {
	starts := map[string]string{
		"PIT001": "A privileged container gives the job root access to the runner.",
		"PIT002": "The Docker socket gives the job root access to the runner.",
		"PIT004": "This workflow runs with secrets and checks out code from the pull request.",
		"PIT005": "The action is not pinned to a full commit SHA.",
		"PIT006": "The job has no timeout-minutes.",
		"PIT007": "The workflow has no concurrency group for pull requests.",
	}
	for id, want := range starts {
		fs := runFixture(t, "testdata/rules", strings.ToLower(id)+"-bad.yml", Config{})
		if len(fs) == 0 || !strings.HasPrefix(fs[0].Message, want) {
			t.Errorf("%s: %+v", id, fs)
		}
	}
}

func TestPrivilegedLevelByVisibility(t *testing.T) {
	for _, name := range []string{"pit001-bad.yml", "pit002-bad.yml"} {
		src, err := os.ReadFile(filepath.Join("testdata/rules", name))
		if err != nil {
			t.Fatal(err)
		}
		cases := []struct {
			runsOn string
			public bool
			want   string
		}{
			{"ubuntu-latest", true, LevelWarning},
			{"ubuntu-latest", false, LevelWarning},
			{"self-hosted", true, LevelError},
			{"self-hosted", false, LevelWarning},
			{"${{ matrix.os }}", true, LevelError},
			{"[self-hosted, linux]", true, LevelError},
		}
		for _, c := range cases {
			text := strings.Replace(string(src), "runs-on: ubuntu-latest", "runs-on: "+c.runsOn, 1)
			id := strings.ToUpper(name[:6])
			fs := lintText(t, id, text, Config{Public: c.public})
			if len(fs) == 0 {
				t.Fatalf("%s: no finding", name)
			}
			for _, f := range fs {
				if f.Level != c.want {
					t.Errorf("%s runs-on %s public=%v: level %s", name, c.runsOn, c.public, f.Level)
				}
			}
		}
	}
}

func TestDindNameMatch(t *testing.T) {
	mk := func(img string) string {
		return "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    timeout-minutes: 5\n    services:\n      d:\n        image: " + img + "\n    steps:\n      - run: echo a\n"
	}
	for img, want := range map[string]int{"docker:27-dind": 1, "docker:dind": 1, "ghcr.io/acme/findinds:1": 0, "alpine:3": 0} {
		if fs := lintText(t, "PIT001", mk(img), Config{}); len(fs) != want {
			t.Errorf("%s: %+v", img, fs)
		}
	}
}

func TestPrivilegedShellComment(t *testing.T) {
	text := "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    timeout-minutes: 5\n    steps:\n      - run: |\n          # docker run --privileged is not used\n          echo a\n"
	if fs := lintText(t, "PIT001", text, Config{}); len(fs) != 0 {
		t.Fatalf("%+v", fs)
	}
}

func TestDindImage(t *testing.T) {
	fs := runFixture(t, "testdata/rules", "dind.yml", Config{})
	if !reflect.DeepEqual(ids(fs), []string{"PIT001"}) || fs[0].Pos.Line != 8 {
		t.Fatalf("%+v", fs)
	}
}

func TestSocketInRunLine(t *testing.T) {
	fs := runFixture(t, "testdata/rules", "socket-run.yml", Config{})
	if !reflect.DeepEqual(ids(fs), []string{"PIT002"}) || fs[0].Pos.Line != 8 {
		t.Fatalf("%+v", fs)
	}
}

func TestPRTargetSafeCheckout(t *testing.T) {
	if fs := runFixture(t, "testdata/rules", "pit004-safe.yml", Config{}); len(fs) != 0 {
		t.Fatalf("%+v", fs)
	}
}

func TestPRTargetWorkflowRun(t *testing.T) {
	fs := runFixture(t, "testdata/rules", "pit004-workflow-run.yml", Config{})
	if !reflect.DeepEqual(ids(fs), []string{"PIT004"}) {
		t.Fatalf("%+v", fs)
	}
}

func TestUnpinnedTable(t *testing.T) {
	cfg := Config{TrustedOwners: []string{"pitcrew-ci"}}
	fs := runFixture(t, "testdata/rules", "unpinned.yml", cfg)
	// o/a@v4, o/b@main, o/c@1a2b3c4, docker alpine:3.20, reusable @main
	if want := []int{7, 8, 9, 14, 17}; !reflect.DeepEqual(lines(fs), want) {
		t.Fatalf("lines %v, want %v", lines(fs), want)
	}
	// Without the trusted owner the pitcrew-ci action is a finding too.
	fs = runFixture(t, "testdata/rules", "unpinned.yml", Config{})
	if len(fs) != 6 {
		t.Fatalf("got %d findings", len(fs))
	}
}

func TestTimeoutReusableJob(t *testing.T) {
	if fs := runFixture(t, "testdata/rules", "pit006-reusable.yml", Config{}); len(fs) != 0 {
		t.Fatalf("%+v", fs)
	}
}

func TestConcurrencyAllJobs(t *testing.T) {
	if fs := runFixture(t, "testdata/rules", "pit007-alljobs.yml", Config{}); len(fs) != 0 {
		t.Fatalf("%+v", fs)
	}
}

func TestDuplicateRunStarBranches(t *testing.T) {
	fs := runFixture(t, "testdata/rules", "dup-branches-star.yml", Config{})
	if !reflect.DeepEqual(ids(fs), []string{"PIT008"}) {
		t.Fatalf("%+v", fs)
	}
}

func TestDisabledRule(t *testing.T) {
	fs := runFixture(t, "testdata/rules", "pit006-bad.yml", Config{Disabled: map[string]bool{"PIT006": true}})
	if len(fs) != 0 {
		t.Fatalf("%+v", fs)
	}
}

func TestRunSorted(t *testing.T) {
	ws, pf := Load("testdata/rules", []string{"pit006-bad.yml", "pit001-bad.yml", "pit005-bad.yml"})
	fs := Run(ws, pf, Config{})
	for i := 1; i < len(fs); i++ {
		a, b := fs[i-1], fs[i]
		if a.Path > b.Path || (a.Path == b.Path && a.Pos.Line > b.Pos.Line) {
			t.Fatalf("not sorted: %+v then %+v", a, b)
		}
	}
	if len(fs) == 0 {
		t.Fatal("no findings")
	}
}

func TestRunParseFindingsAndDisable(t *testing.T) {
	_, pf := Load("testdata/load", []string{"bad.yml"})
	if fs := Run(nil, pf, Config{}); len(fs) != 1 {
		t.Fatalf("%+v", fs)
	}
	if fs := Run(nil, pf, Config{Disabled: map[string]bool{"PIT000": true}}); len(fs) != 0 {
		t.Fatalf("%+v", fs)
	}
}

func TestRulesSortedAndComplete(t *testing.T) {
	rs := Rules()
	if len(rs) != 12 || rs[0].ID != "PIT000" || rs[0].Check != nil {
		t.Fatalf("%d rules", len(rs))
	}
	for i, r := range rs {
		if i > 0 && rs[i-1].ID >= r.ID {
			t.Errorf("order: %s", r.ID)
		}
		if r.Short == "" || r.Help == "" || r.Name == "" {
			t.Errorf("%s: empty text", r.ID)
		}
		if i > 0 && r.Check == nil {
			t.Errorf("%s: no check", r.ID)
		}
	}
}
