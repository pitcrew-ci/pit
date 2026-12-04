// SPDX-License-Identifier: Apache-2.0

package seccomp

import (
	"errors"
	"slices"
	"testing"
)

// Classic BPF opcodes that the interpreter accepts.
const (
	tOpLd  = 0x20 // BPF_LD | BPF_W | BPF_ABS
	tOpJeq = 0x15 // BPF_JMP | BPF_JEQ | BPF_K
	tOpJge = 0x35 // BPF_JMP | BPF_JGE | BPF_K
	tOpRet = 0x06 // BPF_RET | BPF_K
)

// run interprets prog for a call number and an architecture word.
// It fails the test through panic on an unknown instruction or a bad jump.
func run(t *testing.T, prog []Insn, nr, arch uint32) uint32 {
	t.Helper()
	var acc uint32
	for pc := 0; pc < len(prog); pc++ {
		in := prog[pc]
		switch in.Code {
		case tOpLd:
			switch in.K {
			case 0:
				acc = nr
			case 4:
				acc = arch
			default:
				t.Fatalf("pc %d: load at offset %d", pc, in.K)
			}
		case tOpJeq, tOpJge:
			cond := acc == in.K
			if in.Code == tOpJge {
				cond = acc >= in.K
			}
			off := int(in.Jf)
			if cond {
				off = int(in.Jt)
			}
			pc += off
			if pc+1 >= len(prog) {
				t.Fatalf("jump out of range at pc %d", pc-off)
			}
		case tOpRet:
			return in.K
		default:
			t.Fatalf("pc %d: unsupported code 0x%x", pc, in.Code)
		}
	}
	t.Fatal("program ends without a return")
	return 0
}

func TestSyncNumbers(t *testing.T) {
	want := map[string][]uint32{
		"amd64": {74, 75, 306, 162, 277, 26},
		"arm64": {82, 83, 267, 81, 84, 227},
	}
	for arch, w := range want {
		if got := SyncNumbers(arch); !slices.Equal(got, w) {
			t.Errorf("%s: got %v, want %v", arch, got, w)
		}
		if len(SyncNumbers(arch)) != len(SyncCalls) {
			t.Errorf("%s: length differs from SyncCalls", arch)
		}
	}
	if SyncNumbers("riscv64") != nil {
		t.Error("unknown architecture must give nil")
	}
}

func TestArchName(t *testing.T) {
	for in, want := range map[string]string{"amd64": "x86_64", "arm64": "aarch64", "386": "386"} {
		if got := ArchName(in); got != want {
			t.Errorf("ArchName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProgram(t *testing.T) {
	const allow, errno0 = 0x7fff0000, 0x00050000
	const archAmd, archArm, archI386 = 0xc000003e, 0xc00000b7, 0x40000003
	cases := []struct {
		goarch      string
		arch, other uint32
	}{
		{"amd64", archAmd, archArm},
		{"arm64", archArm, archAmd},
	}
	for _, c := range cases {
		t.Run(c.goarch, func(t *testing.T) {
			prog, err := Program(c.goarch)
			if err != nil {
				t.Fatal(err)
			}
			if len(prog) > 16 {
				t.Errorf("program has %d instructions", len(prog))
			}
			nums := SyncNumbers(c.goarch)
			for _, nr := range nums {
				if got := run(t, prog, nr, c.arch); got != errno0 {
					t.Errorf("nr %d: got 0x%x, want errno0", nr, got)
				}
				if got := run(t, prog, nr, c.other); got != allow {
					t.Errorf("nr %d, other arch: got 0x%x, want allow", nr, got)
				}
				if got := run(t, prog, nr, archI386); got != allow {
					t.Errorf("nr %d, i386: got 0x%x, want allow", nr, got)
				}
			}
			for _, nr := range []uint32{0, 1, 63, 64, 9999} {
				if slices.Contains(nums, nr) {
					continue
				}
				if got := run(t, prog, nr, c.arch); got != allow {
					t.Errorf("nr %d: got 0x%x, want allow", nr, got)
				}
			}
			if c.goarch == "amd64" {
				if got := run(t, prog, 74|0x40000000, c.arch); got != allow {
					t.Errorf("x32 nr: got 0x%x, want allow", got)
				}
			}
		})
	}
}

func TestProgramUnknownArch(t *testing.T) {
	for _, a := range []string{"riscv64", "386"} {
		if p, err := Program(a); !errors.Is(err, ErrArch) || p != nil {
			t.Errorf("Program(%q) = %v, %v", a, p, err)
		}
	}
}
