// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"debug/elf"
	"io"
	"path/filepath"
	"runtime"
	"strings"
)

// DetectLibc returns musl or glibc. It reads the program interpreter of
// <fsRoot>/bin/sh. When that file has no interpreter (static, or missing),
// it returns musl if a musl loader file exists below fsRoot, else glibc.
func DetectLibc(fsRoot string) string {
	if interp, ok := interpreter(filepath.Join(fsRoot, "bin", "sh")); ok {
		if strings.Contains(interp, "ld-musl-") {
			return "musl"
		}
		return "glibc"
	}
	m, _ := filepath.Glob(filepath.Join(fsRoot, "lib", "ld-musl-*.so.1"))
	if len(m) > 0 {
		return "musl"
	}
	return "glibc"
}

func interpreter(path string) (string, bool) {
	f, err := elf.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	for _, p := range f.Progs {
		if p.Type != elf.PT_INTERP {
			continue
		}
		b, err := io.ReadAll(p.Open())
		if err != nil {
			return "", false
		}
		return strings.TrimRight(string(b), "\x00"), true
	}
	return "", false
}

func machine() string {
	if runtime.GOARCH == "arm64" {
		return "aarch64"
	}
	return "x86_64"
}
