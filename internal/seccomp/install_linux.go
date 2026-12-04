// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package seccomp

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// ErrRefused means that the kernel did not install the filter.
var ErrRefused = errors.New("the kernel refused the filter")

// ErrProbe means that the filter is installed but does not work.
var ErrProbe = errors.New("the filter is installed, but fsync(-1) does not return 0")

// Install puts the no-sync filter on all threads of the process (spec 4.3
// steps 1 to 5). The mode is "no_new_privs" when NO_NEW_PRIVS is set
// before the install or by step 4, else "root".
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

	// A parent can set NO_NEW_PRIVS before pit starts. Then set-user-ID
	// programs fail also without step 4, and the mode is no_new_privs.
	mode = "root"
	if v, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0); err == nil && v == 1 {
		mode = "no_new_privs"
	}
	err = setFilter(&prog)
	if err == unix.EACCES {
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			return "", fmt.Errorf("%w: %v", ErrRefused, err)
		}
		mode = "no_new_privs"
		err = setFilter(&prog)
	}
	runtime.KeepAlive(filter)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrRefused, err)
	}

	if _, _, e := unix.Syscall(unix.SYS_FSYNC, ^uintptr(0), 0, 0); e != 0 {
		return "", ErrProbe
	}
	return mode, nil
}

// errThreadSync is the result of setFilter when a thread did not get the
// filter. Its text is the reason in the ErrRefused error.
var errThreadSync = errors.New("thread ID did not synchronize")

// setFilter calls seccomp(SECCOMP_SET_MODE_FILTER) with TSYNC and
// SPEC_ALLOW. On EINVAL it calls it one more time with TSYNC only. It
// returns nil when the filter is installed, else a unix.Errno or
// errThreadSync.
func setFilter(prog *unix.SockFprog) error {
	flags := uintptr(unix.SECCOMP_FILTER_FLAG_TSYNC | unix.SECCOMP_FILTER_FLAG_SPEC_ALLOW)
	r, e := seccompCall(flags, prog)
	if e == unix.EINVAL {
		r, e = seccompCall(unix.SECCOMP_FILTER_FLAG_TSYNC, prog)
	}
	switch {
	case e != 0:
		return e
	case r > 0:
		// With TSYNC, a positive result is the ID of a thread that the
		// kernel could not synchronize.
		return errThreadSync
	}
	return nil
}

func seccompCall(flags uintptr, prog *unix.SockFprog) (uintptr, unix.Errno) {
	r, _, e := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, flags, uintptr(unsafe.Pointer(prog)))
	return r, e
}
