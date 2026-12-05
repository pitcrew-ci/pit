// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/seccomp"
)

const dockerVer = "docker version --format {{.Server.Version}}"

func dockerExec(out string) *fakeExec {
	return &fakeExec{outputs: map[string]string{dockerVer: out}}
}

func seccompRun(t *testing.T, c ci.Context, o Options, x *fakeExec) ([]Result, string, error) {
	t.Helper()
	if o.Profile == "" {
		o.Profile = "fast"
	}
	if o.OS == "" {
		o.OS = "linux" // the Linux rules also on a macOS host
	}
	if o.Seccomp == "" {
		o.Seccomp = "file"
	}
	var out strings.Builder
	res, err := Run(context.Background(), c, o, x, t.TempDir(), &out)
	return res, out.String(), err
}

func wantResult(t *testing.T, res []Result, action, result, reason string) {
	t.Helper()
	r := find(res, action)
	if r == nil {
		t.Fatalf("no %s result in %+v", action, res)
	}
	if r.Result != result || (reason != "" && r.Reason != reason) {
		t.Fatalf("%s = %+v, want %s %q", action, *r, result, reason)
	}
}

func TestSeccompOffWritesNothing(t *testing.T) {
	setup(t, false)
	x := dockerExec("28.0.4\n")
	var out strings.Builder
	res, err := Run(context.Background(), ci.Context{}, Options{Profile: "fast", Nosync: "count"}, x, t.TempDir(), &out)
	if err != nil {
		t.Fatal(err)
	}
	if find(res, "seccomp") != nil || find(res, "seccomp_profile") != nil || strings.Contains(out.String(), "PIT_SECCOMP") {
		t.Fatalf("seccomp output without the option: %+v %q", res, out.String())
	}
	if len(x.calls) != 0 {
		t.Fatalf("calls: %v", x.calls)
	}
}

func TestSeccompApplied(t *testing.T) {
	results := setup(t, false)
	envf := filepath.Join(t.TempDir(), "env")
	c := ci.Context{InActions: true, RunnerEnvironment: "github-hosted", EnvFile: envf}
	res, _, err := seccompRun(t, c, Options{}, dockerExec("28.0.4\n"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(results, "seccomp-nosync.json")
	wantResult(t, res, "seccomp", "applied", "host filter permitted"+SeccompHint)
	wantResult(t, res, "seccomp_profile", "applied", "Docker 28.0, seccomp-nosync.json") // Run scrubs the private folder from a reason
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Syscalls []struct {
			ErrnoRet *int `json:"errnoRet"`
		} `json:"syscalls"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Syscalls) == 0 || p.Syscalls[0].ErrnoRet == nil || *p.Syscalls[0].ErrnoRet != 0 {
		t.Fatalf("first rule: %+v", p.Syscalls)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", st.Mode())
	}
	env, _ := os.ReadFile(envf)
	for _, want := range []string{"PIT_SECCOMP=skip\n", "PIT_SECCOMP_PROFILE=" + path + "\n"} {
		if !strings.Contains(string(env), want) {
			t.Fatalf("env file lacks %q:\n%s", want, env)
		}
	}
}

func TestSeccompExportLines(t *testing.T) {
	results := setup(t, false)
	_, out, err := seccompRun(t, hosted(), Options{}, dockerExec("28.0.4\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"export PIT_SECCOMP='skip'", "export PIT_SECCOMP_PROFILE='" + filepath.Join(results, "seccomp-nosync.json") + "'"} {
		if !strings.Contains(out, want) {
			t.Fatalf("out lacks %q:\n%s", want, out)
		}
	}
}

func TestSeccompDurableNoRecord(t *testing.T) {
	setup(t, false)
	unset := []string{"unset PIT_SECCOMP\n", "unset PIT_SECCOMP_PROFILE\n"}
	check := func(name string, res []Result, out string) {
		t.Helper()
		if find(res, "seccomp") != nil || find(res, "seccomp_profile") != nil {
			t.Fatalf("%s: seccomp result: %+v", name, res)
		}
		for _, want := range unset {
			if !strings.Contains(out, want) {
				t.Fatalf("%s: out lacks %q:\n%s", name, want, out)
			}
		}
	}
	res, out, err := seccompRun(t, hosted(), Options{Profile: "durable"}, dockerExec("28.0.4\n"))
	if err != nil {
		t.Fatal(err)
	}
	check("durable", res, out)
	c := ci.Context{EventName: "pull_request", EventPath: writeEvent(t, "evil/r", "org/r"), Repository: "org/r"}
	res, out, _ = seccompRun(t, c, Options{}, dockerExec("28.0.4\n"))
	check("fork", res, out)
	// In GitHub Actions the env file gets empty values.
	envf := filepath.Join(t.TempDir(), "env")
	ca := ci.Context{InActions: true, RunnerEnvironment: "github-hosted", EnvFile: envf}
	if _, _, err := seccompRun(t, ca, Options{Profile: "durable"}, dockerExec("28.0.4\n")); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(envf)
	if string(data) != "PIT_SECCOMP=\nPIT_SECCOMP_PROFILE=\n" {
		t.Fatalf("env file:\n%s", data)
	}
}

func TestSeccompNotLinux(t *testing.T) {
	setup(t, false)
	res, _, _ := seccompRun(t, hosted(), Options{OS: "macos"}, dockerExec("28.0.4\n"))
	wantResult(t, res, "seccomp", "skipped", "the seccomp filter needs Linux")
	if find(res, "seccomp_profile") != nil {
		t.Fatal("seccomp_profile result after a skipped seccomp")
	}
}

func TestSeccompNosyncOff(t *testing.T) {
	setup(t, false)
	res, _, _ := seccompRun(t, hosted(), Options{Nosync: "off"}, dockerExec("28.0.4\n"))
	wantResult(t, res, "seccomp", "skipped", "--nosync off: this version has no filter without the library")
}

func TestSeccompCount(t *testing.T) {
	setup(t, false)
	res, _, _ := seccompRun(t, hosted(), Options{Nosync: "count"}, dockerExec("28.0.4\n"))
	wantResult(t, res, "seccomp", "skipped", "nosync mode count: the filter changes the times that count measures")
}

func TestSeccompPersistent(t *testing.T) {
	setup(t, false)
	res, _, _ := seccompRun(t, ci.Context{}, Options{}, dockerExec("28.0.4\n"))
	wantResult(t, res, "seccomp", "skipped", "nosync mode count: the filter changes the times that count measures; use --allow-persistent")
	res, _, _ = seccompRun(t, ci.Context{}, Options{AllowPersistent: true}, dockerExec("28.0.4\n"))
	wantResult(t, res, "seccomp", "applied", "")
}

func TestSeccompNoDocker(t *testing.T) {
	setup(t, false)
	res, out, err := seccompRun(t, hosted(), Options{}, &fakeExec{})
	if err != nil {
		t.Fatal(err)
	}
	wantResult(t, res, "seccomp", "applied", "")
	wantResult(t, res, "seccomp_profile", "skipped", "Docker does not answer; the host filter does not need Docker")
	if !strings.Contains(out, "export PIT_SECCOMP='skip'") || !strings.Contains(out, "unset PIT_SECCOMP_PROFILE") {
		t.Fatalf("out:\n%s", out)
	}
}

func TestSeccompProfileDockerNoise(t *testing.T) {
	results := setup(t, false)
	res, _, _ := seccompRun(t, hosted(), Options{}, dockerExec("WARNING: x\n28.0.4"))
	wantResult(t, res, "seccomp_profile", "skipped", "")
	if _, err := os.Stat(filepath.Join(results, "seccomp-nosync.json")); !os.IsNotExist(err) {
		t.Fatal("profile file exists")
	}
}

func TestSeccompUnknownDocker(t *testing.T) {
	setup(t, false)
	res, _, _ := seccompRun(t, hosted(), Options{}, dockerExec("99.1.0\n"))
	wantResult(t, res, "seccomp_profile", "skipped", "no default profile for Docker 99.1 in this pit version; use --seccomp-default FILE")
}

func TestSeccompDefaultFile(t *testing.T) {
	setup(t, false)
	data, _, ok := seccomp.DefaultProfile("28.0.4")
	if !ok {
		t.Fatal("no embedded profile")
	}
	f := filepath.Join(t.TempDir(), "default.json")
	os.WriteFile(f, data, 0o600)
	x := &fakeExec{}
	res, _, err := seccompRun(t, hosted(), Options{SeccompDefault: f}, x)
	if err != nil {
		t.Fatal(err)
	}
	r := find(res, "seccomp_profile")
	if r == nil || r.Result != "applied" || !strings.HasPrefix(r.Reason, "from --seccomp-default, ") {
		t.Fatalf("seccomp_profile = %+v", r)
	}
	for _, c := range x.calls {
		if strings.HasPrefix(c, "docker") {
			t.Fatalf("docker call: %v", x.calls)
		}
	}
}

func TestSeccompDefaultFileBad(t *testing.T) {
	setup(t, false)
	f := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(f, []byte("x"), 0o600)
	res, _, _ := seccompRun(t, hosted(), Options{SeccompDefault: f}, &fakeExec{})
	r := find(res, "seccomp_profile")
	if r == nil || r.Result != "failed" || !strings.HasPrefix(r.Reason, "seccomp profile: ") {
		t.Fatalf("seccomp_profile = %+v", r)
	}
}

func TestSeccompSpaceInPath(t *testing.T) {
	setup(t, false)
	t.Setenv("PIT_DIR", filepath.Join(t.TempDir(), "a b"))
	res, _, _ := seccompRun(t, hosted(), Options{}, dockerExec("28.0.4\n"))
	r := find(res, "seccomp_profile")
	if r == nil || r.Result != "skipped" || !strings.Contains(r.Reason, "space") {
		t.Fatalf("seccomp_profile = %+v", r)
	}
}

func TestSeccompStrict(t *testing.T) {
	setup(t, false)
	_, _, err := seccompRun(t, hosted(), Options{Strict: true}, dockerExec("99.1.0\n"))
	if err == nil || !strings.HasPrefix(err.Error(), "seccomp_profile skipped") {
		t.Fatalf("err = %v", err)
	}
}

func TestSeccompClearsStalePermit(t *testing.T) {
	setup(t, false)
	_, out, _ := seccompRun(t, hosted(), Options{Nosync: "count"}, dockerExec("28.0.4\n"))
	for _, want := range []string{"unset PIT_SECCOMP\n", "unset PIT_SECCOMP_PROFILE\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("out lacks %q:\n%s", want, out)
		}
	}
}

func TestSeccompStaticHint(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the static check reads ELF files")
	}
	setup(t, false)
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
	res, _, _ := seccompRun(t, hosted(), Options{CheckBins: []string{"statictool"}}, dockerExec("28.0.4\n"))
	r := find(res, "static_check")
	if r == nil || !strings.HasSuffix(r.Reason, SeccompHint) {
		t.Fatalf("static_check = %+v", r)
	}
	// The exec filter does not reach containers: docker gets no hint.
	if err := os.Link(filepath.Join(bin, "statictool"), filepath.Join(bin, "docker")); err != nil {
		t.Fatal(err)
	}
	res, _, _ = seccompRun(t, hosted(), Options{CheckBins: []string{"docker"}}, dockerExec("28.0.4\n"))
	r = find(res, "static_check")
	if r == nil || !strings.HasPrefix(r.Reason, "docker: ") || strings.Contains(r.Reason, SeccompHint) {
		t.Fatalf("docker static_check = %+v", r)
	}
	var out strings.Builder
	res, _ = Run(context.Background(), hosted(), Options{Profile: "fast", CheckBins: []string{"statictool"}}, dockerExec(""), t.TempDir(), &out)
	r = find(res, "static_check")
	if r == nil || strings.Contains(r.Reason, SeccompHint) {
		t.Fatalf("static_check without the option = %+v", r)
	}
}

func TestSeccompPermit(t *testing.T) {
	if ok, r := SeccompPermit("linux", "amd64", []string{"PIT_SECCOMP=skip"}); !ok || r != "" {
		t.Fatalf("permit = %v %q", ok, r)
	}
	const run = "run pit undercut --seccomp file first"
	for _, env := range [][]string{{"PIT_SECCOMP="}, {"PIT_SECCOMP=count"}, nil} {
		if ok, r := SeccompPermit("linux", "amd64", env); ok || r != run {
			t.Fatalf("%v: %v %q", env, ok, r)
		}
	}
	if ok, r := SeccompPermit("macos", "arm64", []string{"PIT_SECCOMP=skip"}); ok || r != "the seccomp filter needs Linux" {
		t.Fatalf("macos: %v %q", ok, r)
	}
	if ok, r := SeccompPermit("linux", "riscv64", []string{"PIT_SECCOMP=skip"}); ok || r != "no seccomp filter for linux/riscv64" {
		t.Fatalf("riscv64: %v %q", ok, r)
	}
}

// fakeInstall gives an installer that returns mode and err and counts its
// calls.
func fakeInstall(mode string, err error) (func() (string, error), *int) {
	n := 0
	return func() (string, error) {
		n++
		return mode, err
	}, &n
}

var permit = []string{"PIT_SECCOMP=skip"}

func wantExec(t *testing.T, r Result, result, reason string) {
	t.Helper()
	if r.Action != "exec" || r.Result != result || r.Reason != reason {
		t.Fatalf("result = %+v, want exec %s %q", r, result, reason)
	}
}

func TestExecSeccompAppliedNamesMode(t *testing.T) {
	install, n := fakeInstall("no_new_privs", nil)
	r, stop := ExecSeccomp("linux", "amd64", permit, install)
	wantExec(t, r, "applied", "seccomp filter, x86_64, no_new_privs")
	if stop || *n != 1 {
		t.Fatalf("stop = %v, calls = %d", stop, *n)
	}
}

func TestExecSeccompRootArm(t *testing.T) {
	install, _ := fakeInstall("root", nil)
	r, stop := ExecSeccomp("linux", "arm64", permit, install)
	wantExec(t, r, "applied", "seccomp filter, aarch64, root")
	if stop {
		t.Fatal("stop = true")
	}
}

func TestExecSeccompNoPermit(t *testing.T) {
	install, n := fakeInstall("root", nil)
	r, stop := ExecSeccomp("linux", "amd64", []string{"PIT_SECCOMP=", "PATH=/bin"}, install)
	wantExec(t, r, "skipped", "seccomp: run pit undercut --seccomp file first")
	if stop || *n != 0 {
		t.Fatalf("stop = %v, calls = %d", stop, *n)
	}
}

func TestExecSeccompRefused(t *testing.T) {
	install, _ := fakeInstall("", fmt.Errorf("%w: %v", seccomp.ErrRefused, syscall.EPERM))
	r, stop := ExecSeccomp("linux", "amd64", permit, install)
	if r.Action != "exec" || r.Result != "skipped" || !strings.Contains(r.Reason, "the kernel refused the filter: operation not permitted") {
		t.Fatalf("result = %+v", r)
	}
	if stop {
		t.Fatal("stop = true")
	}
}

func TestExecSeccompRefusedNamesNNP(t *testing.T) {
	refused := fmt.Errorf("%w: %v", seccomp.ErrRefused, syscall.EPERM)
	install, _ := fakeInstall("no_new_privs", refused)
	r, _ := ExecSeccomp("linux", "amd64", permit, install)
	wantExec(t, r, "skipped", "seccomp: the kernel refused the filter: operation not permitted; NO_NEW_PRIVS is set: set-user-ID programs fail")
	install, _ = fakeInstall("root", refused)
	r, _ = ExecSeccomp("linux", "amd64", permit, install)
	wantExec(t, r, "skipped", "seccomp: the kernel refused the filter: operation not permitted")
}

func TestExecSeccompProbe(t *testing.T) {
	install, _ := fakeInstall("", seccomp.ErrProbe)
	r, stop := ExecSeccomp("linux", "amd64", permit, install)
	wantExec(t, r, "failed", "seccomp: the filter is installed, but fsync(-1) does not return 0")
	if !stop {
		t.Fatal("stop = false")
	}
}

func TestExecSeccompMacOS(t *testing.T) {
	install, n := fakeInstall("root", nil)
	r, stop := ExecSeccomp("macos", "arm64", permit, install)
	wantExec(t, r, "skipped", "seccomp: the seccomp filter needs Linux")
	if stop || *n != 0 {
		t.Fatalf("stop = %v, calls = %d", stop, *n)
	}
}

func TestExecSeccompUnsupported(t *testing.T) {
	install, _ := fakeInstall("", seccomp.ErrUnsupported)
	r, stop := ExecSeccomp("linux", "amd64", permit, install)
	wantExec(t, r, "skipped", "seccomp: the seccomp filter needs Linux")
	if stop {
		t.Fatal("stop = true")
	}
}
