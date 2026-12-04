// SPDX-License-Identifier: Apache-2.0

package seccomp

import "errors"

// Insn has the layout of struct sock_filter (linux/filter.h).
type Insn struct {
	Code   uint16
	Jt, Jf uint8
	K      uint32
}

// ErrArch means that no filter exists for the architecture.
var ErrArch = errors.New("no seccomp filter for this architecture")

// Values from linux/audit.h and linux/seccomp.h.
const (
	auditArchX8664   = 0xc000003e // AUDIT_ARCH_X86_64
	auditArchAarch64 = 0xc00000b7 // AUDIT_ARCH_AARCH64
	retAllow         = 0x7fff0000 // SECCOMP_RET_ALLOW
	retErrno         = 0x00050000 // SECCOMP_RET_ERRNO, with the value 0
	x32Bit           = 0x40000000 // __X32_SYSCALL_BIT

	// Offsets in struct seccomp_data (seccomp(2)).
	offNr   = 0
	offArch = 4

	// Classic BPF opcodes (linux/bpf_common.h).
	opLdWAbs = 0x20 // BPF_LD | BPF_W | BPF_ABS
	opJeqK   = 0x15 // BPF_JMP | BPF_JEQ | BPF_K
	opJgeK   = 0x35 // BPF_JMP | BPF_JGE | BPF_K
	opRetK   = 0x06 // BPF_RET | BPF_K
)

// The numbers follow the order of SyncCalls: fsync, fdatasync, syncfs,
// sync, sync_file_range, msync.
var (
	// x86_64: arch/x86/entry/syscalls/syscall_64.tbl, as exported in
	// asm/unistd_64.h.
	syncAmd64 = []uint32{74, 75, 306, 162, 277, 26}
	// arm64 uses the asm-generic table (include/uapi/asm-generic/unistd.h).
	// sync_file_range is 84 there.
	syncArm64 = []uint32{82, 83, 267, 81, 84, 227}
)

// ArchName gives the machine name of a GOARCH value, or the input.
func ArchName(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	}
	return goarch
}

// SyncNumbers returns the call numbers of SyncCalls for goarch.
// It returns nil for an unknown architecture.
func SyncNumbers(goarch string) []uint32 {
	switch goarch {
	case "amd64":
		return append([]uint32(nil), syncAmd64...)
	case "arm64":
		return append([]uint32(nil), syncArm64...)
	}
	return nil
}

// Program builds the filter. A sync call returns 0. Every other call,
// and every call of another architecture, is allowed.
func Program(goarch string) ([]Insn, error) {
	var arch uint32
	switch goarch {
	case "amd64":
		arch = auditArchX8664
	case "arm64":
		arch = auditArchAarch64
	default:
		return nil, ErrArch
	}
	nums := SyncNumbers(goarch)
	// Instruction count: 2 (arch) + 1 (load nr) + x32 test + tests + 2 returns.
	n := 3 + len(nums) + 2
	if goarch == "amd64" {
		n++
	}
	allow, errno := n-2, n-1
	// off gives the jump distance from instruction i to target.
	off := func(i, target int) uint8 { return uint8(target - (i + 1)) }

	p := make([]Insn, 0, n)
	p = append(p, Insn{Code: opLdWAbs, K: offArch})
	p = append(p, Insn{Code: opJeqK, Jt: 0, Jf: off(len(p), allow), K: arch})
	p = append(p, Insn{Code: opLdWAbs, K: offNr})
	if goarch == "amd64" {
		p = append(p, Insn{Code: opJgeK, Jt: off(len(p), allow), Jf: 0, K: x32Bit})
	}
	for _, nr := range nums {
		p = append(p, Insn{Code: opJeqK, Jt: off(len(p), errno), Jf: 0, K: nr})
	}
	p = append(p, Insn{Code: opRetK, K: retAllow})
	p = append(p, Insn{Code: opRetK, K: retErrno | 0})
	return p, nil
}
