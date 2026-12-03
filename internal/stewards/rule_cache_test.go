// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"strings"
	"testing"
)

func cacheFindings(t *testing.T, files ...string) []Finding {
	t.Helper()
	ws, pf := Load("testdata/cache", files)
	if len(pf) != 0 {
		t.Fatalf("%+v", pf)
	}
	var out []Finding
	for _, f := range Run(ws, nil, Config{}) {
		if f.RuleID == "PIT003" {
			out = append(out, f)
		}
	}
	return out
}

func TestNormalizeKey(t *testing.T) {
	id, scoped := normalizeKey("build-${{ runner.os }}-${{ hashFiles('go.sum') }}")
	if id != "build-*-*" || scoped {
		t.Errorf("got %q %v", id, scoped)
	}
	id, scoped = normalizeKey("build-${{ github.ref }}-x")
	if id != "build-*-x" || !scoped {
		t.Errorf("got %q %v", id, scoped)
	}
	// The scope word is only a scope inside an expression.
	if _, scoped = normalizeKey("github.ref-literal"); scoped {
		t.Error("literal text must not scope")
	}
}

func TestZones(t *testing.T) {
	cases := []struct {
		file              string
		pr, prTarget, rel bool
	}{
		{"pr-cache.yml", true, false, false},
		{"prt-cache.yml", true, true, false},
		{"rel-cache.yml", false, false, true},
		{"rel-restore.yml", false, false, true},
		{"rel-branch.yml", false, false, true},
		{"main-push.yml", false, false, false},
		{"both.yml", true, true, true},
	}
	for _, c := range cases {
		ws, _ := Load("testdata/cache", []string{c.file})
		pr, prt, rel := zones(ws[0])
		if pr != c.pr || prt != c.prTarget || rel != c.rel {
			t.Errorf("%s: got %v %v %v", c.file, pr, prt, rel)
		}
	}
}

func TestCacheUsesActions(t *testing.T) {
	ws, _ := Load("testdata/cache", []string{"pr-cache.yml", "rel-restore.yml", "pr-save.yml"})
	u := cacheUses(ws[0])
	if len(u) != 1 || !u[0].Write || !u[0].Read || u[0].Kind != "actions" || u[0].Identity != "build-*-*" {
		t.Errorf("cache: %+v", u)
	}
	u = cacheUses(ws[1])
	if len(u) != 1 || u[0].Write || !u[0].Read {
		t.Errorf("restore: %+v", u)
	}
	u = cacheUses(ws[2])
	if len(u) != 1 || !u[0].Write || u[0].Read {
		t.Errorf("save: %+v", u)
	}
}

func TestCacheUsesBuildx(t *testing.T) {
	ws, _ := Load("testdata/cache", []string{"pr-registry.yml", "pr-run.yml"})
	u := cacheUses(ws[0])
	var w, r int
	for _, x := range u {
		if x.Kind != "registry" || x.Identity != "ghcr.io/o/r:cache" {
			t.Errorf("use: %+v", x)
		}
		if x.Write {
			w++
		}
		if x.Read {
			r++
		}
	}
	if w != 1 || r != 1 {
		t.Errorf("with: writes %d reads %d", w, r)
	}
	u = cacheUses(ws[1])
	if len(u) != 2 || !u[0].Write || u[0].Kind != "registry" || !u[1].Read || u[1].Kind != "s3" || u[1].Identity != "b/n" {
		t.Errorf("run: %+v", u)
	}
}

func TestSharedCacheScopes(t *testing.T) {
	if fs := cacheFindings(t, "pr-cache.yml", "rel-cache.yml"); len(fs) != 0 {
		t.Fatalf("pull_request: %+v", fs)
	}
	fs := cacheFindings(t, "prt-cache.yml", "rel-cache.yml")
	if len(fs) != 1 {
		t.Fatalf("pull_request_target: %+v", fs)
	}
	f := fs[0]
	if f.Path != "prt-cache.yml" || f.Pos.Line != 8 || f.Level != LevelWarning ||
		!strings.HasPrefix(f.Message, "A cache that a pull request can write is read by a release workflow.") ||
		!strings.Contains(f.Message, "rel-cache.yml") || strings.Contains(f.Message, "build-") {
		t.Errorf("finding: %+v", f)
	}
}

func TestSharedRegistryCache(t *testing.T) {
	fs := cacheFindings(t, "pr-registry.yml", "rel-registry.yml")
	if len(fs) != 1 || fs[0].Path != "pr-registry.yml" {
		t.Fatalf("%+v", fs)
	}
	fs = cacheFindings(t, "pr-run.yml", "rel-registry.yml")
	if len(fs) != 1 || !strings.Contains(fs[0].Message, "registry") && fs[0].Pos.Line == 8 {
		t.Fatalf("%+v", fs)
	}
}

func TestSharedCacheScopedKey(t *testing.T) {
	if fs := cacheFindings(t, "prt-scoped.yml", "rel-scoped.yml"); len(fs) != 0 {
		t.Fatalf("%+v", fs)
	}
}

func TestSharedCacheOneFile(t *testing.T) {
	if fs := cacheFindings(t, "both.yml"); len(fs) != 1 {
		t.Fatalf("%+v", fs)
	}
}

func TestSharedCacheReadOnlyPR(t *testing.T) {
	if fs := cacheFindings(t, "pr-readonly.yml", "rel-registry.yml"); len(fs) != 0 {
		t.Fatalf("%+v", fs)
	}
}

func TestSharedCacheMainPushNotRelease(t *testing.T) {
	if fs := cacheFindings(t, "prt-cache.yml", "main-push.yml"); len(fs) != 0 {
		t.Fatalf("%+v", fs)
	}
}

func TestSharedCachePRTargetRefNameIsNotScope(t *testing.T) {
	fs := cacheFindings(t, "prt-refname.yml", "rel-refname.yml")
	if len(fs) != 1 {
		t.Fatalf("%+v", fs)
	}
	if _, scoped := normalizeKeyIn("a-${{ github.ref }}", true); scoped {
		t.Error("github.ref must not scope a pull_request_target key")
	}
	if _, scoped := normalizeKeyIn("a-${{ github.head_ref }}", true); !scoped {
		t.Error("github.head_ref must scope a pull_request_target key")
	}
}
