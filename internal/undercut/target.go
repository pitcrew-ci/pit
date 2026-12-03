// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"strings"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// TargetOS returns the system that undercut changes: linux, macos or
// windows. RUNNER_OS (c.OS) wins when it is set. Else the value comes from
// goos, with darwin as macos. This is the only function that reads the Go
// system name for a rule.
func TargetOS(c ci.Context, goos string) string {
	switch strings.ToLower(c.OS) {
	case "linux":
		return "linux"
	case "macos":
		return "macos"
	case "windows":
		return "windows"
	}
	if goos == "darwin" {
		return "macos"
	}
	return goos
}

// LibraryFile returns the name of the libnosync release file for the system,
// the C library (linux only) and the Go architecture. ok is false when
// libnosync has no build for them.
func LibraryFile(osName, libc, goarch string) (file string, ok bool) {
	switch osName {
	case "linux":
		m := ""
		switch goarch {
		case "amd64":
			m = "x86_64"
		case "arm64":
			m = "aarch64"
		default:
			return "", false
		}
		if libc != "glibc" && libc != "musl" {
			return "", false
		}
		return "libnosync-" + libc + "-" + m + ".so", true
	case "macos":
		// One file has the arm64 and the x86_64 slices.
		return "libnosync-macos-universal.dylib", true
	}
	return "", false
}

// PreloadVar returns the name of the variable that makes the loader insert
// a library.
func PreloadVar(osName string) string {
	if osName == "macos" {
		return "DYLD_INSERT_LIBRARIES"
	}
	return "LD_PRELOAD"
}
