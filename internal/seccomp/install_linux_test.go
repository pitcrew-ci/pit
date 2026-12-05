// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package seccomp

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// roleEnv selects the role of a test process. The test process itself has
// no role and never installs a filter.
const roleEnv = "PIT_SECCOMP_TEST_ROLE"

// exitRefused is the exit code of a child when the kernel refuses the filter.
const exitRefused = 77

func TestMain(m *testing.M) {
	switch os.Getenv(roleEnv) {
	case "child":
		os.Exit(runChild())
	case "grandchild":
		if _, _, e := unix.Syscall(unix.SYS_FSYNC, ^uintptr(0), 0, 0); e != 0 {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// runChild installs the filter and runs the checks. It prints one line for
// each check and returns the exit code.
func runChild() int {
	mode, err := Install()
	if errors.Is(err, ErrRefused) {
		fmt.Println(err)
		return exitRefused
	}
	if err != nil {
		fmt.Println("install:", err)
		return 1
	}
	fmt.Println("mode:", mode)
	ok := true
	check := func(name string, good bool, detail any) {
		if good {
			fmt.Printf("%s: ok\n", name)
			return
		}
		ok = false
		fmt.Printf("%s: FAIL (%v)\n", name, detail)
	}

	_, _, e := unix.Syscall(unix.SYS_FSYNC, ^uintptr(0), 0, 0)
	check("fsync(-1)", e == 0, e)
	_, _, e = unix.Syscall(unix.SYS_FDATASYNC, ^uintptr(0), 0, 0)
	check("fdatasync(-1)", e == 0, e)
	buf := []byte("x")
	_, _, e = unix.Syscall(unix.SYS_WRITE, ^uintptr(0), uintptr(unsafe.Pointer(&buf[0])), 1)
	check("write(-1)", e == unix.EBADF, e)
	if mode == "no_new_privs" {
		v, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
		check("no_new_privs", err == nil && v == 1, fmt.Sprint(v, " ", err))
	}
	_, err = Install()
	check("second install", err == nil, err)

	cmd := exec.Command("/proc/self/exe", "-test.run=^$")
	cmd.Env = append(os.Environ(), roleEnv+"=grandchild")
	out, err := cmd.CombinedOutput()
	check("grandchild", err == nil, fmt.Sprintf("%v: %s", err, out))

	if !ok {
		return 1
	}
	return 0
}

var (
	childOnce sync.Once
	childOut  string
	childCode int
	childErr  error
)

// startChild runs the test binary one time with the role child and keeps
// the result for all tests.
func startChild(t *testing.T) (string, int) {
	t.Helper()
	childOnce.Do(func() {
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), roleEnv+"=child")
		out, err := cmd.CombinedOutput()
		childOut = string(out)
		var ee *exec.ExitError
		switch {
		case err == nil:
		case errors.As(err, &ee):
			childCode = ee.ExitCode()
		default:
			childErr = err
		}
	})
	if childErr != nil {
		t.Fatalf("start child: %v", childErr)
	}
	return childOut, childCode
}

func TestInstallInChild(t *testing.T) {
	out, code := startChild(t)
	switch code {
	case 0:
		t.Logf("child output:\n%s", out)
	case exitRefused:
		t.Skipf("the kernel refused the filter:\n%s", out)
	default:
		t.Fatalf("child exit code %d, output:\n%s", code, out)
	}
}

func TestInstallTwice(t *testing.T) {
	out, code := startChild(t)
	if code == exitRefused {
		t.Skipf("the kernel refused the filter:\n%s", out)
	}
	if !strings.Contains(out, "second install: ok\n") {
		t.Fatalf("no line %q in the child output:\n%s", "second install: ok", out)
	}
}

func TestParentHasNoFilter(t *testing.T) {
	startChild(t)
	_, _, e := unix.Syscall(unix.SYS_FSYNC, ^uintptr(0), 0, 0)
	if e != unix.EBADF {
		t.Fatalf("fsync(-1) in the test process: errno %v, want EBADF", e)
	}
}

func TestSeccompResult(t *testing.T) {
	if err := seccompResult(0, 0); err != nil {
		t.Errorf("result 0: got %v, want nil", err)
	}
	if err := seccompResult(0, unix.EACCES); err != unix.EACCES {
		t.Errorf("EACCES: got %v, want EACCES", err)
	}
	err := refused(seccompResult(1234, 0))
	if !errors.Is(err, ErrRefused) {
		t.Errorf("thread result: %v does not match ErrRefused", err)
	}
	want := "the kernel refused the filter: thread 1234 did not synchronize"
	if err.Error() != want {
		t.Errorf("thread result: got %q, want %q", err, want)
	}
}

// fakeSys gives a sys whose NO_NEW_PRIVS state starts at nnp. setFilter
// returns the next error of filterErrs on each call.
func fakeSys(nnp bool, setNNPErr error, filterErrs ...error) *sys {
	s := &sys{}
	s.getNNP = func() bool { return nnp }
	s.setNNP = func() error {
		if setNNPErr == nil {
			nnp = true
		}
		return setNNPErr
	}
	s.setFilter = func() error {
		err := filterErrs[0]
		filterErrs = filterErrs[1:]
		return err
	}
	s.probe = func() bool { return true }
	return s
}

func TestInstallRefusedModeIsRealState(t *testing.T) {
	tests := []struct {
		name string
		s    *sys
		want string
	}{
		// pit set NO_NEW_PRIVS, then the kernel refused the filter: the
		// flag stays set.
		{"refused after set", fakeSys(false, nil, unix.EACCES, unix.EPERM), "no_new_privs"},
		// The kernel refused NO_NEW_PRIVS: the flag is not set.
		{"set refused", fakeSys(false, unix.EPERM, unix.EACCES), "root"},
		// The first refusal is not EACCES: pit does not set the flag.
		{"refused as root", fakeSys(false, nil, unix.EPERM), "root"},
		// A parent set the flag.
		{"parent set", fakeSys(true, nil, unix.EPERM), "no_new_privs"},
	}
	for _, tt := range tests {
		mode, err := install(tt.s)
		if !errors.Is(err, ErrRefused) {
			t.Errorf("%s: err = %v, want ErrRefused", tt.name, err)
		}
		if mode != tt.want {
			t.Errorf("%s: mode = %q, want %q", tt.name, mode, tt.want)
		}
	}
}

func TestInstallFakeApplied(t *testing.T) {
	mode, err := install(fakeSys(false, nil, unix.EACCES, nil))
	if err != nil || mode != "no_new_privs" {
		t.Fatalf("mode = %q, err = %v", mode, err)
	}
	mode, err = install(fakeSys(false, nil, nil))
	if err != nil || mode != "root" {
		t.Fatalf("mode = %q, err = %v", mode, err)
	}
}
