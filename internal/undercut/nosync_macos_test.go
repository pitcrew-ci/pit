// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
)

const fullfsyncRecord = "nosync-record 1\npid 5\nmode count\ncomm pit\nfullfsync 0000000001 0000000000001000\n"

// selfTestExec returns a fake Exec for the load self-test. When record is
// true, the fake child writes one fullfsync record in its NOSYNC_DIR.
func selfTestExec(t *testing.T, code int, record bool, out string) *fakeExec {
	t.Helper()
	return &fakeExec{onEnv: func(env []string, line string) ([]byte, int, error) {
		if !strings.Contains(line, " undercut selftest ") {
			t.Errorf("self-test command: %q", line)
		}
		f := strings.Fields(line)
		dir := f[len(f)-1]
		if record {
			if err := os.WriteFile(filepath.Join(dir, "5-1.rec"), []byte(fullfsyncRecord), 0o600); err != nil {
				t.Error(err)
			}
		}
		return []byte(out), code, nil
	}}
}

// runMacOS runs a fast profile for macOS in GitHub Actions and returns the
// nosync result and the text of the env file.
func runMacOS(t *testing.T, x *fakeExec) (Result, string) {
	t.Helper()
	envf := filepath.Join(t.TempDir(), "env")
	c := ci.Context{InActions: true, EnvFile: envf}
	res, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "skip", OS: "macos", CheckBins: []string{}}, x, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	r := find(res, "nosync")
	if r == nil {
		t.Fatalf("no nosync result: %+v", res)
	}
	data, _ := os.ReadFile(envf)
	return *r, string(data)
}

func checkSelfTestEnv(t *testing.T, x *fakeExec) {
	t.Helper()
	if len(x.envs) != 1 {
		t.Fatalf("want 1 self-test call, got %d", len(x.envs))
	}
	env := strings.Join(x.envs[0], "\n")
	if !strings.Contains(env, "DYLD_INSERT_LIBRARIES=") || !strings.Contains(env, "NOSYNC_MODE=count") {
		t.Errorf("self-test env lacks the library or the mode:\n%s", env)
	}
	if strings.Contains(env, "NOSYNC_INHERIT") {
		t.Errorf("self-test env holds NOSYNC_INHERIT")
	}
}

func TestSelfTest(t *testing.T) {
	cases := []struct {
		name   string
		code   int
		record bool
		out    string
		ok     bool
		reason string
	}{
		{"no load", 134, false, "", false, "the library does not load on this host (exit 134)"},
		{"signal", -1, false, "", false, "the library does not load on this host (stopped by a signal)"},
		{"no record", 0, false, "sync ok\nchild 0\n", false, "the library loads but counts no call"},
		{"good", 0, true, "sync ok\nchild 0\n", true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			results := setup(t, false)
			t.Setenv("NOSYNC_INHERIT", "1")
			x := selfTestExec(t, c.code, c.record, c.out)
			r, env := runMacOS(t, x)
			checkSelfTestEnv(t, x)
			if c.ok {
				if r.Result != "applied" || !strings.Contains(env, "PIT_NOSYNC_LIB=") {
					t.Fatalf("result %+v, env file:\n%s", r, env)
				}
			} else {
				if r.Result != "skipped" || r.Reason != c.reason {
					t.Fatalf("result %+v, want skipped: %s", r, c.reason)
				}
				if strings.Contains(env, "PIT_NOSYNC_LIB") {
					t.Fatalf("env file holds PIT_NOSYNC_LIB:\n%s", env)
				}
			}
			if _, err := os.Stat(filepath.Join(results, "nosync-selftest")); !os.IsNotExist(err) {
				t.Errorf("the self-test folder stays: %v", err)
			}
		})
	}
}

func TestSelfTestChildStops(t *testing.T) {
	setup(t, false)
	x := selfTestExec(t, 0, true, "sync ok\nchild 134\n")
	r, env := runMacOS(t, x)
	checkSelfTestEnv(t, x)
	if r.Result != "skipped" || r.Reason != "a system program stops when it inherits the library (child 134)" {
		t.Fatalf("result %+v", r)
	}
	if strings.Contains(env, "PIT_NOSYNC_LIB") {
		t.Fatalf("env file holds PIT_NOSYNC_LIB:\n%s", env)
	}
}

func TestNosyncMacOSInActions(t *testing.T) {
	results, reqs := setupServer(t, false)
	x := selfTestExec(t, 0, true, "sync ok\nchild 0\n")
	r, env := runMacOS(t, x)
	if r.Result != "applied" || !strings.HasSuffix(r.Reason, "; start one program with: pit undercut exec -- COMMAND") {
		t.Fatalf("result %+v", r)
	}
	for _, want := range []string{"PIT_NOSYNC_LIB=", "NOSYNC_MODE=", "NOSYNC_DIR=" + filepath.Join(results, "nosync")} {
		if !strings.Contains(env, want) {
			t.Errorf("env file lacks %q:\n%s", want, env)
		}
	}
	for _, bad := range []string{"DYLD_", "LD_PRELOAD"} {
		if strings.Contains(env, bad) {
			t.Errorf("env file holds %q:\n%s", bad, env)
		}
	}
	if n := strings.Count(env, "\n"); n != 3 {
		t.Errorf("want 3 lines, got %d:\n%s", n, env)
	}
	for _, p := range reqs.list() {
		if !strings.HasSuffix(p, "/libnosync-macos-universal.dylib") {
			t.Errorf("request for %s", p)
		}
	}
}

func TestNosyncLaptopDarwin(t *testing.T) {
	_, reqs := setupServer(t, false)
	x := selfTestExec(t, 0, true, "sync ok\nchild 0\n")
	var out strings.Builder
	res, err := Run(context.Background(), ci.Context{}, Options{Profile: "fast", Nosync: "skip", OS: "macos", CheckBins: []string{}}, x, t.TempDir(), &out)
	if err != nil {
		t.Fatal(err)
	}
	if r := find(res, "nosync"); r == nil || r.Result != "applied" {
		t.Fatalf("results %+v", res)
	}
	s := out.String()
	if n := strings.Count(s, "export "); n != 3 {
		t.Fatalf("want 3 export lines, got %d:\n%s", n, s)
	}
	for _, want := range []string{"export PIT_NOSYNC_LIB=", "export NOSYNC_MODE=", "export NOSYNC_DIR="} {
		if !strings.Contains(s, want) {
			t.Errorf("no line %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "DYLD_") || strings.Contains(s, "LD_PRELOAD") {
		t.Errorf("preload variable printed:\n%s", s)
	}
	got := reqs.list()
	if len(got) == 0 {
		t.Fatal("no download")
	}
	for _, p := range got {
		if strings.HasSuffix(p, ".so") {
			t.Errorf("request for a Linux library: %s", p)
		}
	}
}

func TestNosyncMacOSPathWithColon(t *testing.T) {
	setup(t, false)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "a:b"))
	x := selfTestExec(t, 0, true, "sync ok\nchild 0\n")
	r, _ := runMacOS(t, x)
	if r.Result != "skipped" || !strings.Contains(r.Reason, "colon") {
		t.Fatalf("result %+v", r)
	}
	if len(x.envs) != 0 {
		t.Error("the self-test ran")
	}
	// A space is allowed on macOS: the value is not split.
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "a b"))
	x = selfTestExec(t, 0, true, "sync ok\nchild 0\n")
	if r, _ := runMacOS(t, x); r.Result != "applied" {
		t.Fatalf("space: result %+v", r)
	}
}

func TestSelfTestTimeout(t *testing.T) {
	old := selfTestTimeout
	selfTestTimeout = time.Millisecond
	t.Cleanup(func() { selfTestTimeout = old })
	x := &fakeExec{onEnv: func([]string, string) ([]byte, int, error) {
		time.Sleep(20 * time.Millisecond)
		return nil, -1, nil
	}}
	ok, reason := SelfTest(context.Background(), x, "pit", "/lib.dylib", filepath.Join(t.TempDir(), "st"), nil)
	if ok || reason != "the load self-test timed out after 1ms" {
		t.Fatalf("%v %q", ok, reason)
	}
}
