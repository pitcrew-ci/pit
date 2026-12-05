// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package seccomp

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Install puts the no-sync filter on all threads of the process (spec 4.3
// steps 1 to 5). The mode is "no_new_privs" when NO_NEW_PRIVS is set
// before the install or by step 4, else "root".
//
// When the kernel refuses the filter, Install returns ErrRefused and the
// mode that agrees with the NO_NEW_PRIVS state after the attempt. pit
// cannot clear NO_NEW_PRIVS, so a refusal after step 4 gives
// "no_new_privs".
//
// Install locks the calling goroutine to its thread and does not unlock
// it. The caller must call execve next on the same goroutine.
func Install() (mode string, err error) {
	runtime.LockOSThread()

	insns, err := Program(runtime.GOARCH)
	if err != nil {
		return "", err
	}
	filter := make([]unix.SockFilter, len(insns))
	for i, in := range insns {
		filter[i] = unix.SockFilter{Code: in.Code, Jt: in.Jt, Jf: in.Jf, K: in.K}
	}
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}

	mode, err = install(&sys{
		getNNP: func() bool {
			v, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
			return err == nil && v == 1
		},
		setNNP:    func() error { return unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) },
		setFilter: func() error { return setFilter(&prog) },
		probe: func() bool {
			_, _, e := unix.Syscall(unix.SYS_FSYNC, ^uintptr(0), 0, 0)
			return e == 0
		},
	})
	runtime.KeepAlive(filter)
	return mode, err
}

// sys holds the system calls of the install steps 3 to 5.
type sys struct {
	getNNP    func() bool  // reports whether NO_NEW_PRIVS is set
	setNNP    func() error // sets NO_NEW_PRIVS
	setFilter func() error // installs the filter
	probe     func() bool  // reports whether fsync(-1) returns 0
}

// install does the steps 3 to 5 of Install with the calls in s.
func install(s *sys) (mode string, err error) {
	// A parent can set NO_NEW_PRIVS before pit starts. Then set-user-ID
	// programs fail also without step 4, and the mode is no_new_privs.
	mode = "root"
	if s.getNNP() {
		mode = "no_new_privs"
	}
	err = s.setFilter()
	if err == unix.EACCES {
		if err := s.setNNP(); err != nil {
			return mode, refused(err)
		}
		mode = "no_new_privs"
		err = s.setFilter()
	}
	if err != nil {
		return mode, refused(err)
	}
	if !s.probe() {
		return "", ErrProbe
	}
	return mode, nil
}

// refused wraps the reason of a refusal in ErrRefused.
func refused(reason error) error {
	return fmt.Errorf("%w: %v", ErrRefused, reason)
}

// setFilter calls seccomp(SECCOMP_SET_MODE_FILTER) with TSYNC and
// SPEC_ALLOW. On EINVAL it calls it one more time with TSYNC only. It
// returns nil when the filter is installed, else the error of
// seccompResult.
func setFilter(prog *unix.SockFprog) error {
	flags := uintptr(unix.SECCOMP_FILTER_FLAG_TSYNC | unix.SECCOMP_FILTER_FLAG_SPEC_ALLOW)
	r, e := seccompCall(flags, prog)
	if e == unix.EINVAL {
		r, e = seccompCall(unix.SECCOMP_FILTER_FLAG_TSYNC, prog)
	}
	return seccompResult(r, e)
}

// seccompResult converts the result of a seccomp call with TSYNC to an
// error. An errno gives the unix.Errno. A result larger than 0 is the ID
// of a thread that the kernel could not synchronize.
func seccompResult(r uintptr, e unix.Errno) error {
	switch {
	case e != 0:
		return e
	case r > 0:
		return fmt.Errorf("thread %d did not synchronize", r)
	}
	return nil
}

func seccompCall(flags uintptr, prog *unix.SockFprog) (uintptr, unix.Errno) {
	r, _, e := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, flags, uintptr(unsafe.Pointer(prog)))
	return r, e
}
