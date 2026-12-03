// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/fetch"
	"github.com/pitcrew-ci/pit/internal/otlpout"
)

// The mount options hold the user and group of the test process.
var uid, gid = fmt.Sprint(os.Getuid()), fmt.Sprint(os.Getgid())

type fakeExec struct {
	calls    []string
	failSudo bool
	active   map[string]bool
	failPref []string          // a command that starts with one of these fails
	failOn   string            // Run fails for a command line that starts with this text
	after    func(line string) // runs after a call, when set
	// outputs maps a full command line to the text of Output and OutputEnv.
	// A missing key gives an error.
	outputs map[string]string
	// envs holds the environment of each OutputEnv call.
	envs [][]string
	// onEnv, when set, gives the result of OutputEnv.
	onEnv func(env []string, line string) ([]byte, int, error)
}

func (f *fakeExec) Run(_ context.Context, name string, args ...string) error {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if f.after != nil {
		defer f.after(line)
	}
	if f.failOn != "" && strings.HasPrefix(line, f.failOn) {
		return errors.New("failed: " + f.failOn)
	}
	for _, p := range f.failPref {
		if strings.HasPrefix(line, p) {
			return errors.New("failed: " + p)
		}
	}
	if name == "sudo" && f.failSudo {
		return errors.New("sudo: a password is required")
	}
	if name == "systemctl" && len(args) > 0 && args[0] == "is-active" {
		if f.active[args[len(args)-1]] {
			return nil
		}
		return errors.New("inactive")
	}
	return nil
}

func (f *fakeExec) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if name == "sudo" && f.failSudo {
		return nil, errors.New("sudo: a password is required")
	}
	out, ok := f.outputs[line]
	if !ok {
		return nil, errors.New("no output for " + line)
	}
	return []byte(out), nil
}

func (f *fakeExec) OutputEnv(_ context.Context, env []string, name string, args ...string) ([]byte, int, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	f.envs = append(f.envs, append([]string(nil), env...))
	if f.onEnv != nil {
		return f.onEnv(env, line)
	}
	out, ok := f.outputs[line]
	if !ok {
		return nil, -1, errors.New("no output for " + line)
	}
	return []byte(out), 0, nil
}

// requests records the paths that the fake release server got.
type requests struct {
	mu    sync.Mutex
	paths []string
}

func (r *requests) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.paths...)
}

// setup serves a fake libnosync release and points pit at temp folders.
func setup(t *testing.T, tamper bool) (results string) {
	t.Helper()
	results, _ = setupServer(t, tamper)
	return results
}

// setupServer is setup that also returns the request paths of the server.
func setupServer(t *testing.T, tamper bool) (results string, reqs *requests) {
	t.Helper()
	body := []byte("fake library")
	sum := sha256.Sum256(body)
	hexSum := hex.EncodeToString(sum[:])
	if tamper {
		hexSum = strings.Repeat("0", 64)
	}
	pins := map[string]string{}
	for _, libc := range []string{"glibc", "musl"} {
		for _, m := range []string{"x86_64", "aarch64"} {
			pins[fetch.Key(fetch.Tool{Repo: "libnosync", Tag: fetch.LibnosyncTag, File: fmt.Sprintf("libnosync-%s-%s.so", libc, m)})] = hexSum
		}
	}
	pins[fetch.Key(fetch.Tool{Repo: "libnosync", Tag: fetch.LibnosyncTag, File: "libnosync-macos-universal.dylib"})] = hexSum
	t.Cleanup(fetch.SetPinnedForTest(pins))
	reqs = &requests{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs.mu.Lock()
		reqs.paths = append(reqs.paths, r.URL.Path)
		reqs.mu.Unlock()
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	results = t.TempDir()
	t.Setenv("PIT_DIR", results)
	return results, reqs
}

func writeEvent(t *testing.T, head, base string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "event.json")
	js := fmt.Sprintf(`{"pull_request":{"head":{"repo":{"full_name":%q}}},"repository":{"full_name":%q}}`, head, base)
	if err := os.WriteFile(p, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestForkGuard(t *testing.T) {
	setup(t, false)
	c := ci.Context{EventName: "pull_request", EventPath: writeEvent(t, "evil/r", "org/r"), Repository: "org/r"}
	res, err := Run(context.Background(), c, Options{Profile: "fast"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Action != "fork_guard" || res[0].Result != "applied" {
		t.Fatalf("results: %+v", res)
	}
	// With --allow-fork the profile stays fast.
	var sb strings.Builder
	res, _ = Run(context.Background(), c, Options{Profile: "fast", AllowFork: true}, &fakeExec{}, t.TempDir(), &sb)
	if res[0].Action != "nosync" {
		t.Fatalf("allow-fork results: %+v", res)
	}
}

func TestSameRepoPRStaysFast(t *testing.T) {
	setup(t, false)
	c := ci.Context{EventName: "pull_request", EventPath: writeEvent(t, "org/r", "org/r"), Repository: "org/r"}
	res, err := Run(context.Background(), c, Options{Profile: "fast"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Action == "fork_guard" {
			t.Fatal("same-repo PR must not trigger the guard")
		}
	}
}

func TestDurableChangesNothing(t *testing.T) {
	xd := resolveDir(t.TempDir())
	setup(t, false)
	envf := filepath.Join(t.TempDir(), "env")
	c := ci.Context{InActions: true, EnvFile: envf}
	x := &fakeExec{}
	o := Options{Profile: "durable", Tmpfs: []TmpfsSpec{{xd, 64}}, Hygiene: true}
	res, err := Run(context.Background(), c, o, x, t.TempDir(), &strings.Builder{})
	if err != nil || len(res) != 0 || len(x.calls) != 0 {
		t.Fatalf("res=%v err=%v calls=%v", res, err, x.calls)
	}
	if _, err := os.Stat(envf); !os.IsNotExist(err) {
		t.Fatal("env file was touched")
	}
}

func TestNosyncInActions(t *testing.T) {
	results := setup(t, false)
	envf := filepath.Join(t.TempDir(), "env")
	c := ci.Context{InActions: true, EnvFile: envf}
	_, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "count"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(envf)
	s := string(data)
	for _, want := range []string{"LD_PRELOAD=", "NOSYNC_MODE=count", "NOSYNC_DIR=" + filepath.Join(results, "nosync"), "PIT_NOSYNC_LIB="} {
		if !strings.Contains(s, want) {
			t.Fatalf("env file lacks %q:\n%s", want, s)
		}
	}
}

func TestNosyncOutsideActions(t *testing.T) {
	results := setup(t, false)
	var out strings.Builder
	_, err := Run(context.Background(), ci.Context{}, Options{Profile: "fast", Nosync: "skip"}, &fakeExec{}, t.TempDir(), &out)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), "export "); n != 4 {
		t.Fatalf("want 4 export lines, got %d:\n%s", n, out.String())
	}
	if !strings.Contains(out.String(), "export PIT_NOSYNC_LIB=") {
		t.Fatalf("no PIT_NOSYNC_LIB line:\n%s", out.String())
	}
	// Only the results folder and the cache change.
	if _, err := os.Stat(filepath.Join(results, "results.otlp.jsonl")); err != nil {
		t.Fatal(err)
	}
}

// writeELF writes a minimal ELF64 file with one PT_INTERP header.
func writeELF(t *testing.T, path, interp string) {
	t.Helper()
	var buf bytes.Buffer
	ident := [16]byte{0x7f, 'E', 'L', 'F', 2, 1, 1}
	data := append([]byte(interp), 0)
	hdr := []any{
		ident, uint16(3), uint16(62), uint32(1), uint64(0), uint64(64), uint64(0),
		uint32(0), uint16(64), uint16(56), uint16(1), uint16(64), uint16(0), uint16(0),
	}
	for _, v := range hdr {
		binary.Write(&buf, binary.LittleEndian, v)
	}
	ph := []any{uint32(3), uint32(4), uint64(120), uint64(120), uint64(120), uint64(len(data)), uint64(len(data)), uint64(1)}
	for _, v := range ph {
		binary.Write(&buf, binary.LittleEndian, v)
	}
	buf.Write(data)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, buf.Bytes(), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestLibcDetect(t *testing.T) {
	root := t.TempDir()
	if got := DetectLibc(root); got != "glibc" {
		t.Fatalf("got %s", got)
	}
	// Fallback: no /bin/sh, but a musl loader file.
	os.MkdirAll(filepath.Join(root, "lib"), 0o755)
	os.WriteFile(filepath.Join(root, "lib", "ld-musl-x86_64.so.1"), nil, 0o644)
	if got := DetectLibc(root); got != "musl" {
		t.Fatalf("fallback: got %s", got)
	}
	// A glibc /bin/sh wins over a musl file (a musl package on a glibc host).
	writeELF(t, filepath.Join(root, "bin", "sh"), "/lib64/ld-linux-x86-64.so.2")
	if got := DetectLibc(root); got != "glibc" {
		t.Fatalf("glibc host with musl package: got %s", got)
	}
	// A musl /bin/sh.
	musl := t.TempDir()
	writeELF(t, filepath.Join(musl, "bin", "sh"), "/lib/ld-musl-x86_64.so.1")
	if got := DetectLibc(musl); got != "musl" {
		t.Fatalf("musl sh: got %s", got)
	}
}

func TestMuslLibraryChosen(t *testing.T) {
	setup(t, false)
	root := t.TempDir()
	writeELF(t, filepath.Join(root, "bin", "sh"), "/lib/ld-musl-x86_64.so.1")
	res, _ := Run(context.Background(), ci.Context{}, Options{Profile: "fast", Nosync: "skip"}, &fakeExec{}, root, &strings.Builder{})
	if !strings.Contains(res[0].Reason, "libnosync-musl-") {
		t.Fatalf("reason: %s", res[0].Reason)
	}
}

func TestTmpfsNeedsSize(t *testing.T) {
	for _, bad := range []string{"/x", "/x:", "/x:2", "/x:0m", "x:2g"} {
		if _, err := ParseTmpfs(bad); err == nil {
			t.Fatalf("%q must fail", bad)
		}
	}
	s, err := ParseTmpfs("/x:2g")
	if err != nil || s.SizeMB != 2048 {
		t.Fatalf("%+v %v", s, err)
	}
	s, _ = ParseTmpfs("/x:512m")
	if s.SizeMB != 512 {
		t.Fatalf("%+v", s)
	}
}

func TestNoSudoSkips(t *testing.T) {
	xd := resolveDir(t.TempDir())
	setup(t, false)
	x := &fakeExec{failSudo: true, active: map[string]bool{"man-db.timer": true}}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{xd, 64}}, Hygiene: true, AllowPersistent: true}
	res, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].Result != "skipped" || res[1].Result != "skipped" {
		t.Fatalf("results: %+v", res)
	}
}

func TestTmpfsAndHygieneCommands(t *testing.T) {
	xd := resolveDir(t.TempDir())
	setup(t, false)
	x := &fakeExec{active: map[string]bool{"man-db.timer": true}}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{xd, 64}}, Hygiene: true, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(x.calls, "\n")
	for _, want := range []string{
		"sudo -n true",
		"sudo -n mount -t tmpfs -o size=64m,uid=" + uid + ",gid=" + gid + ",mode=1777 pit-undercut " + xd,
		"sudo -n systemctl stop -- man-db.timer",
		"sudo -n systemctl mask --runtime -- man-db.timer",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing call %q in:\n%s", want, all)
		}
	}
}

func TestStrict(t *testing.T) {
	xd := resolveDir(t.TempDir())
	setup(t, false)
	x := &fakeExec{failSudo: true}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{xd, 64}}, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatalf("no strict: %v", err)
	}
	o.Strict = true
	if _, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{}); err == nil {
		t.Fatal("strict must fail")
	}
}

func TestChecksumMismatchInRun(t *testing.T) {
	results := setup(t, true)
	o := Options{Profile: "fast", Nosync: "skip"}
	res, err := Run(context.Background(), ci.Context{}, o, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil || res[0].Result != "failed" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	bs, _, _ := otlpout.ReadFile(filepath.Join(results, "results.otlp.jsonl"))
	if len(bs) == 0 || bs[0].Logs[0].SeverityText != "ERROR" {
		t.Fatal("no ERROR log record")
	}
	o.Strict = true
	if _, err := Run(context.Background(), ci.Context{}, o, &fakeExec{}, t.TempDir(), &strings.Builder{}); err == nil {
		t.Fatal("strict must fail")
	}
}

func TestStaticCheck(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	os.WriteFile(src, []byte("package main\nfunc main(){}\n"), 0o644)
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	cmd := exec.Command("go", "build", "-o", filepath.Join(bin, "statictool"), src)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	t.Setenv("PATH", bin)
	res := staticCheck([]string{"statictool", "missing"})
	if len(res) != 1 || res[0].Result != "skipped" || !strings.Contains(res[0].Reason, "static binary: LD_PRELOAD has no effect") {
		t.Fatalf("%+v", res)
	}
}

func TestResultsLogged(t *testing.T) {
	xd := resolveDir(t.TempDir())
	results := setup(t, false)
	x := &fakeExec{failSudo: true}
	o := Options{Profile: "fast", Nosync: "skip", Tmpfs: []TmpfsSpec{{xd, 64}}, AllowPersistent: true}
	res, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	bs, bad, err := otlpout.ReadFile(filepath.Join(results, "results.otlp.jsonl"))
	if err != nil || bad != 0 {
		t.Fatal(err, bad)
	}
	n := 0
	for _, b := range bs {
		for _, l := range b.Logs {
			n++
			if l.EventName != "pitcrew.undercut.action" {
				t.Fatalf("event %q", l.EventName)
			}
			keys := map[string]bool{}
			for _, a := range l.Attributes {
				keys[a.Key] = true
			}
			for _, k := range []string{"pitcrew.undercut.profile", "pitcrew.undercut.action", "pitcrew.undercut.result", "pitcrew.undercut.reason"} {
				if !keys[k] {
					t.Fatalf("missing attribute %s", k)
				}
			}
		}
	}
	if n != len(res) {
		t.Fatalf("%d log records for %d results", n, len(res))
	}
}

func TestStrictIgnoresStaticCheckAndGuard(t *testing.T) {
	setup(t, false)
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	os.WriteFile(src, []byte("package main\nfunc main(){}\n"), 0o644)
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	cmd := exec.Command("go", "build", "-o", filepath.Join(bin, "go"), src)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Setenv("PATH", bin)
	o := Options{Profile: "fast", Nosync: "skip", Strict: true, CheckBins: []string{"go", "docker"}}
	res, err := Run(context.Background(), ci.Context{}, o, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatalf("strict must pass: %v", err)
	}
	found := false
	for _, r := range res {
		if r.Action == "static_check" {
			found = true
		}
	}
	if !found {
		t.Fatal("static check result missing")
	}
}

func TestReasonHasNoHomePath(t *testing.T) {
	setup(t, false)
	home := t.TempDir()
	t.Setenv("HOME", home)
	// A cache folder below a regular file makes the download fail with a path in the error.
	file := filepath.Join(home, "file")
	os.WriteFile(file, []byte("x"), 0o600)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(file, "sub"))
	res, err := Run(context.Background(), ci.Context{}, Options{Profile: "fast", Nosync: "skip"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil || res[0].Result != "failed" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if strings.Contains(res[0].Reason, home) {
		t.Fatalf("reason holds the home path: %s", res[0].Reason)
	}
}

func TestNosyncNoDoublePreload(t *testing.T) {
	setup(t, false)
	envf := filepath.Join(t.TempDir(), "env")
	c := ci.Context{InActions: true, EnvFile: envf}
	run := func() {
		if _, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "skip"}, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
			t.Fatal(err)
		}
	}
	run()
	data, _ := os.ReadFile(envf)
	var first string
	for _, l := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(l, "LD_PRELOAD=") {
			first = strings.TrimPrefix(l, "LD_PRELOAD=")
		}
	}
	if first == "" {
		t.Fatal("no LD_PRELOAD")
	}
	t.Setenv("LD_PRELOAD", first)
	os.Remove(envf)
	run()
	data, _ = os.ReadFile(envf)
	if !strings.Contains(string(data), "LD_PRELOAD="+first+"\n") {
		t.Fatalf("library added twice:\n%s", data)
	}
	t.Setenv("LD_PRELOAD", "/usr/lib/libjemalloc.so")
	os.Remove(envf)
	run()
	data, _ = os.ReadFile(envf)
	if !strings.Contains(string(data), " /usr/lib/libjemalloc.so\n") {
		t.Fatalf("old value lost:\n%s", data)
	}
}

// ramExec returns a fake Exec for a host with 7 GiB of memory. hdiutil
// prints dev.
func ramExec(dev string) *fakeExec {
	return &fakeExec{outputs: map[string]string{
		"sysctl -n hw.memsize":                 "7516192768\n",
		"hdiutil attach -nomount ram://524288": dev,
	}}
}

func TestRamdiskCommands(t *testing.T) {
	setup(t, false)
	x := ramExec("/dev/disk4          \t\n")
	o := Options{Profile: "fast", Nosync: "off", OS: "macos", Tmpfs: []TmpfsSpec{{"/x", 256}}, AllowPersistent: true}
	res, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"sysctl -n hw.memsize",
		"hdiutil attach -nomount ram://524288",
		"newfs_hfs -v pitcrew /dev/disk4",
		"sudo -n mkdir -p /x",
		"sudo -n mount -t hfs -o noatime,nobrowse /dev/disk4 /x",
		"sudo -n chmod 1777 /x",
	}
	if strings.Join(x.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(x.calls, "\n"))
	}
	if len(res) != 1 || res[0] != (Result{"ramdisk", "applied", "/x, 256 MiB, hfs, device /dev/disk4"}) {
		t.Fatalf("results %+v", res)
	}
}

func TestRamdiskTooLarge(t *testing.T) {
	x := ramExec("/dev/disk4\n")
	r := applyRamdisk(context.Background(), x, TmpfsSpec{"/x", 4096})
	if r.Result != "skipped" || r.Reason != "4096 MiB is more than 50 % of the memory (7168 MiB)" {
		t.Fatalf("result %+v", r)
	}
	if len(x.calls) != 1 || x.calls[0] != "sysctl -n hw.memsize" {
		t.Fatalf("calls %v", x.calls)
	}
}

func TestRamdiskNoMemorySize(t *testing.T) {
	for _, out := range []string{"", "abc\n", "0\n"} {
		x := &fakeExec{outputs: map[string]string{"sysctl -n hw.memsize": out}}
		if out == "" {
			x.outputs = nil // an error
		}
		r := applyRamdisk(context.Background(), x, TmpfsSpec{"/x", 256})
		if r.Result != "skipped" || r.Reason != "cannot read the memory size" || len(x.calls) != 1 {
			t.Fatalf("%q: result %+v, calls %v", out, r, x.calls)
		}
	}
}

func TestRamdiskDetachOnFailure(t *testing.T) {
	for _, step := range []string{"newfs_hfs", "sudo -n mount", "sudo -n chmod"} {
		x := ramExec("/dev/disk4\n")
		x.failOn = step
		r := applyRamdisk(context.Background(), x, TmpfsSpec{"/x", 256})
		if r.Result != "failed" || !strings.HasSuffix(r.Reason, " failed for /x") {
			t.Fatalf("%s: result %+v", step, r)
		}
		if last := x.calls[len(x.calls)-1]; last != "hdiutil detach /dev/disk4" {
			t.Fatalf("%s: last call %q", step, last)
		}
	}
}

func TestRamdiskNoSudo(t *testing.T) {
	x := ramExec("/dev/disk4\n")
	x.failSudo = true
	r := applyRamdisk(context.Background(), x, TmpfsSpec{"/x", 256})
	if r.Result != "skipped" || r.Reason != "no root access: sudo -n failed for /x" {
		t.Fatalf("result %+v", r)
	}
	if last := x.calls[len(x.calls)-1]; last != "hdiutil detach /dev/disk4" {
		t.Fatalf("last call %q", last)
	}
}

func TestRamdiskBadDevice(t *testing.T) {
	x := ramExec("error\n")
	r := applyRamdisk(context.Background(), x, TmpfsSpec{"/x", 256})
	if r.Result != "failed" {
		t.Fatalf("result %+v", r)
	}
	for _, c := range x.calls {
		if strings.HasPrefix(c, "newfs_hfs") {
			t.Fatal("newfs_hfs ran")
		}
	}
}

func TestRamdiskOtherSystem(t *testing.T) {
	setup(t, false)
	x := &fakeExec{}
	o := Options{Profile: "fast", Nosync: "off", OS: "windows", Tmpfs: []TmpfsSpec{{"/x", 256}}, AllowPersistent: true}
	res, _ := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if len(res) != 1 || res[0] != (Result{"tmpfs", "skipped", "no RAM disk support for windows"}) || len(x.calls) != 0 {
		t.Fatalf("results %+v, calls %v", res, x.calls)
	}
}

func TestRamdiskPersistentRunner(t *testing.T) {
	setup(t, false)
	x := ramExec("/dev/disk4\n")
	o := Options{Profile: "fast", Nosync: "off", OS: "macos", Tmpfs: []TmpfsSpec{{"/x", 256}}}
	res, _ := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if len(res) != 1 || res[0].Action != "ramdisk" || res[0].Result != "skipped" || len(x.calls) != 0 {
		t.Fatalf("results %+v, calls %v", res, x.calls)
	}
}
