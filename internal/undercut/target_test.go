// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
)

func TestTargetOS(t *testing.T) {
	cases := []struct {
		runnerOS, goos, want string
	}{
		{"macOS", "linux", "macos"},
		{"Linux", "darwin", "linux"},
		{"WINDOWS", "linux", "windows"},
		{"", "darwin", "macos"},
		{"", "linux", "linux"},
	}
	for _, c := range cases {
		if got := TargetOS(ci.Context{OS: c.runnerOS}, c.goos); got != c.want {
			t.Errorf("TargetOS(%q, %q) = %q, want %q", c.runnerOS, c.goos, got, c.want)
		}
	}
}

func TestLibraryFile(t *testing.T) {
	cases := []struct {
		os, libc, arch, want string
		ok                   bool
	}{
		{"linux", "glibc", "amd64", "libnosync-glibc-x86_64.so", true},
		{"linux", "musl", "arm64", "libnosync-musl-aarch64.so", true},
		{"linux", "glibc", "arm64", "libnosync-glibc-aarch64.so", true},
		{"linux", "glibc", "riscv64", "", false},
		{"macos", "", "arm64", "libnosync-macos-universal.dylib", true},
		{"macos", "", "amd64", "libnosync-macos-universal.dylib", true},
		{"windows", "", "amd64", "", false},
	}
	for _, c := range cases {
		got, ok := LibraryFile(c.os, c.libc, c.arch)
		if got != c.want || ok != c.ok {
			t.Errorf("LibraryFile(%q, %q, %q) = %q, %v; want %q, %v", c.os, c.libc, c.arch, got, ok, c.want, c.ok)
		}
	}
}

func TestPreloadVar(t *testing.T) {
	if got := PreloadVar("macos"); got != "DYLD_INSERT_LIBRARIES" {
		t.Errorf("macos: %s", got)
	}
	if got := PreloadVar("linux"); got != "LD_PRELOAD" {
		t.Errorf("linux: %s", got)
	}
}
