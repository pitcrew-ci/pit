// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package seccomp

import (
	"runtime"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSyncNumbersMatchUnix(t *testing.T) {
	want := []uint32{
		unix.SYS_FSYNC, unix.SYS_FDATASYNC, unix.SYS_SYNCFS,
		unix.SYS_SYNC, unix.SYS_SYNC_FILE_RANGE, unix.SYS_MSYNC,
	}
	if got := SyncNumbers(runtime.GOARCH); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if auditArchX8664 != unix.AUDIT_ARCH_X86_64 || auditArchAarch64 != unix.AUDIT_ARCH_AARCH64 {
		t.Error("audit architecture constants differ from x/sys/unix")
	}
	if retAllow != unix.SECCOMP_RET_ALLOW || retErrno != unix.SECCOMP_RET_ERRNO {
		t.Error("return constants differ from x/sys/unix")
	}
}
