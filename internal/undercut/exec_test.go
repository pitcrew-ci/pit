// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

func fakeLib(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "libnosync-macos-universal.dylib")
	if err := os.WriteFile(p, []byte("lib"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func found(name string) (string, error) { return "/opt/homebrew/bin/" + name, nil }

func verdict(v Verdict, reason string) func(string) (Verdict, string) {
	return func(string) (Verdict, string) { return v, reason }
}

func prepare(t *testing.T, osName string, env []string, inherit bool, v Verdict) ExecPlan {
	t.Helper()
	plan, err := PrepareExec(osName, []string{"postgres", "-D", "/d"}, env, "/r", inherit, found, verdict(v, "why"))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Path != "/opt/homebrew/bin/postgres" || !reflect.DeepEqual(plan.Argv, []string{"postgres", "-D", "/d"}) {
		t.Fatalf("plan %+v", plan)
	}
	return plan
}

func has(env []string, kv string) bool {
	for _, e := range env {
		if e == kv {
			return true
		}
	}
	return false
}

func hasKey(env []string, key string) bool {
	_, ok := lookupEnv(env, key)
	return ok
}

func TestPrepareExecMacOS(t *testing.T) {
	lib := fakeLib(t)
	plan := prepare(t, "macos", []string{"PATH=/bin", "PIT_NOSYNC_LIB=" + lib}, false, VerdictOK)
	for _, want := range []string{"DYLD_INSERT_LIBRARIES=" + lib, "NOSYNC_MODE=skip", "NOSYNC_DIR=/r/nosync", "PATH=/bin"} {
		if !has(plan.Env, want) {
			t.Errorf("env lacks %s: %v", want, plan.Env)
		}
	}
	if hasKey(plan.Env, "LD_PRELOAD") {
		t.Error("LD_PRELOAD on macOS")
	}
	if !reflect.DeepEqual(plan.Results, []Result{{"exec", "applied", "postgres"}}) {
		t.Errorf("results %+v", plan.Results)
	}
	// An old value keeps its place after the library.
	plan = prepare(t, "macos", []string{"PIT_NOSYNC_LIB=" + lib, "DYLD_INSERT_LIBRARIES=/a.dylib"}, false, VerdictOK)
	if !has(plan.Env, "DYLD_INSERT_LIBRARIES="+lib+":/a.dylib") {
		t.Errorf("env %v", plan.Env)
	}
}

func TestPrepareExecLinux(t *testing.T) {
	lib := fakeLib(t)
	called := false
	inspect := func(string) (Verdict, string) { called = true; return VerdictSystem, "x" }
	plan, err := PrepareExec("linux", []string{"postgres"}, []string{"PIT_NOSYNC_LIB=" + lib}, "/r", false, found, inspect)
	if err != nil {
		t.Fatal(err)
	}
	if !has(plan.Env, "LD_PRELOAD="+lib) || hasKey(plan.Env, "DYLD_INSERT_LIBRARIES") || called {
		t.Errorf("env %v, inspect called %v", plan.Env, called)
	}
	plan = prepare(t, "linux", []string{"PIT_NOSYNC_LIB=" + lib, "LD_PRELOAD=/a.so"}, false, VerdictOK)
	if !has(plan.Env, "LD_PRELOAD="+lib+" /a.so") {
		t.Errorf("env %v", plan.Env)
	}
	// The library is there already: no second entry.
	plan = prepare(t, "linux", []string{"PIT_NOSYNC_LIB=" + lib, "LD_PRELOAD=/a.so " + lib}, false, VerdictOK)
	if !has(plan.Env, "LD_PRELOAD=/a.so "+lib) {
		t.Errorf("env %v", plan.Env)
	}
}

func TestPrepareExecNoLib(t *testing.T) {
	for _, osName := range []string{"macos", "linux"} {
		in := []string{"PATH=/bin", "NOSYNC_MODE=skip"}
		plan := prepare(t, osName, in, true, VerdictOK)
		if !reflect.DeepEqual(plan.Env, in) {
			t.Errorf("%s: env %v", osName, plan.Env)
		}
		want := []Result{{"exec", "skipped", "no library is set; run pit undercut first"}}
		if !reflect.DeepEqual(plan.Results, want) {
			t.Errorf("%s: results %+v", osName, plan.Results)
		}
	}
}

func TestPrepareExecMissingFile(t *testing.T) {
	in := []string{"PIT_NOSYNC_LIB=" + filepath.Join(t.TempDir(), "none.dylib")}
	plan := prepare(t, "macos", in, false, VerdictOK)
	if !reflect.DeepEqual(plan.Env, in) || len(plan.Results) != 1 || plan.Results[0].Result != "skipped" {
		t.Errorf("plan %+v", plan)
	}
}

func TestPrepareExecSystem(t *testing.T) {
	lib := fakeLib(t)
	for _, v := range []Verdict{VerdictSystem, VerdictScript, VerdictArch, VerdictHardened} {
		in := []string{"PATH=/bin", "PIT_NOSYNC_LIB=" + lib}
		plan := prepare(t, "macos", in, true, v)
		if !reflect.DeepEqual(plan.Env, in) {
			t.Errorf("%s: env %v", v, plan.Env)
		}
		if !reflect.DeepEqual(plan.Results, []Result{{"exec", "skipped", "postgres: why"}}) {
			t.Errorf("%s: results %+v", v, plan.Results)
		}
		// A library that the user set by hand goes away; other entries stay.
		plan = prepare(t, "macos", append(in, "DYLD_INSERT_LIBRARIES="+lib+":/other.dylib"), false, v)
		if !has(plan.Env, "DYLD_INSERT_LIBRARIES=/other.dylib") {
			t.Errorf("%s: env %v", v, plan.Env)
		}
		plan = prepare(t, "macos", append(in, "DYLD_INSERT_LIBRARIES="+lib), false, v)
		if !reflect.DeepEqual(plan.Env, in) {
			t.Errorf("%s: env %v", v, plan.Env)
		}
	}
	// The real inspect for /bin/sh, /usr/bin/env and a #!/usr/bin/env script.
	script := writeFile(t, "s", []byte("#!/usr/bin/env python3\n"))
	for _, p := range []string{"/bin/sh", "/usr/bin/env", script} {
		in := []string{"PIT_NOSYNC_LIB=" + lib}
		inspect := func(path string) (Verdict, string) { return Inspect(t.Context(), &fakeExec{}, path) }
		plan, err := PrepareExec("macos", []string{p}, in, "/r", false, func(s string) (string, error) { return s, nil }, inspect)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(plan.Env, in) || plan.Results[0].Result != "skipped" {
			t.Errorf("%s: plan %+v", p, plan)
		}
	}
}

func TestPrepareExecNoInherit(t *testing.T) {
	lib := fakeLib(t)
	for _, osName := range []string{"macos", "linux"} {
		for _, v := range []Verdict{VerdictOK, VerdictLauncher, VerdictSystem} {
			plan := prepare(t, osName, []string{"PIT_NOSYNC_LIB=" + lib}, false, v)
			if hasKey(plan.Env, "NOSYNC_INHERIT") {
				t.Errorf("%s %s: env %v", osName, v, plan.Env)
			}
		}
	}
	// A value that the user set stays.
	plan := prepare(t, "macos", []string{"PIT_NOSYNC_LIB=" + lib, "NOSYNC_INHERIT=2"}, false, VerdictOK)
	if !has(plan.Env, "NOSYNC_INHERIT=2") {
		t.Errorf("env %v", plan.Env)
	}
}

func TestPrepareExecInherit(t *testing.T) {
	lib := fakeLib(t)
	in := []string{"PIT_NOSYNC_LIB=" + lib}
	plan := prepare(t, "macos", in, true, VerdictOK)
	if !has(plan.Env, "NOSYNC_INHERIT=1") || !has(plan.Env, "DYLD_INSERT_LIBRARIES="+lib) {
		t.Errorf("inherit: env %v", plan.Env)
	}
	// pit never sets a larger value.
	plan = prepare(t, "macos", append(in, "NOSYNC_INHERIT=5"), true, VerdictOK)
	if !has(plan.Env, "NOSYNC_INHERIT=1") || has(plan.Env, "NOSYNC_INHERIT=5") {
		t.Errorf("inherit over 5: env %v", plan.Env)
	}

	launcherMsg := Result{"exec", "skipped", "postgres is a launcher: the real program starts without the library; add --inherit"}
	plan = prepare(t, "macos", in, false, VerdictLauncher)
	if !has(plan.Env, "DYLD_INSERT_LIBRARIES="+lib) || hasKey(plan.Env, "NOSYNC_INHERIT") {
		t.Errorf("launcher: env %v", plan.Env)
	}
	if !reflect.DeepEqual(plan.Results, []Result{{"exec", "applied", "postgres"}, launcherMsg}) {
		t.Errorf("launcher: results %+v", plan.Results)
	}

	plan = prepare(t, "macos", in, true, VerdictLauncher)
	if !has(plan.Env, "NOSYNC_INHERIT=1") || !reflect.DeepEqual(plan.Results, []Result{{"exec", "applied", "postgres"}}) {
		t.Errorf("launcher with inherit: %+v", plan)
	}

	plan = prepare(t, "linux", in, true, VerdictOK)
	if hasKey(plan.Env, "NOSYNC_INHERIT") || !has(plan.Env, "LD_PRELOAD="+lib) {
		t.Errorf("linux: env %v", plan.Env)
	}
}

func TestPrepareExecKeepsMode(t *testing.T) {
	lib := fakeLib(t)
	plan := prepare(t, "macos", []string{"PIT_NOSYNC_LIB=" + lib, "NOSYNC_MODE=count", "NOSYNC_DIR=/mine"}, false, VerdictOK)
	if !has(plan.Env, "NOSYNC_MODE=count") || !has(plan.Env, "NOSYNC_DIR=/mine") || has(plan.Env, "NOSYNC_MODE=skip") {
		t.Errorf("env %v", plan.Env)
	}
}

func TestPrepareExecNotFound(t *testing.T) {
	notFound := func(string) (string, error) { return "", errors.New("not in PATH") }
	_, err := PrepareExec("macos", []string{"nope"}, nil, "/r", false, notFound, verdict(VerdictOK, ""))
	if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err %v", err)
	}
	_, err = PrepareExec("macos", nil, nil, "/r", false, found, verdict(VerdictOK, ""))
	if !errors.Is(err, ErrNoCommand) {
		t.Fatalf("err %v", err)
	}
}

func TestPrepareExecDoesNotChangeInput(t *testing.T) {
	lib := fakeLib(t)
	in := []string{"PIT_NOSYNC_LIB=" + lib, "DYLD_INSERT_LIBRARIES=/a.dylib"}
	keep := append([]string(nil), in...)
	prepare(t, "macos", in, true, VerdictOK)
	prepare(t, "macos", in, true, VerdictSystem)
	if !reflect.DeepEqual(in, keep) {
		t.Fatalf("input changed: %v", in)
	}
}

func TestPrepareExecLookPathErrors(t *testing.T) {
	cases := map[error]error{
		exec.ErrDot:      ErrNotFound,
		fs.ErrPermission: ErrNotExecutable,
		syscall.EISDIR:   ErrNotExecutable,
	}
	for in, want := range cases {
		lp := func(string) (string, error) { return "", &exec.Error{Name: "x", Err: in} }
		if _, err := PrepareExec("linux", []string{"x"}, nil, "/r", false, lp, verdict(VerdictOK, "")); !errors.Is(err, want) {
			t.Errorf("%v: err %v", in, err)
		}
	}
}

func TestPrepareExecSpaceInPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a b")
	os.MkdirAll(dir, 0o755)
	lib := filepath.Join(dir, "lib.dylib")
	os.WriteFile(lib, []byte("x"), 0o644)
	// The value holds the library already: no second entry on macOS.
	plan := prepare(t, "macos", []string{"PIT_NOSYNC_LIB=" + lib, "DYLD_INSERT_LIBRARIES=/o.dylib:" + lib}, false, VerdictOK)
	if !has(plan.Env, "DYLD_INSERT_LIBRARIES=/o.dylib:"+lib) {
		t.Errorf("env %v", plan.Env)
	}
}
