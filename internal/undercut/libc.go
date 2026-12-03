// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"path/filepath"
	"runtime"
)

// DetectLibc returns musl when a musl loader exists below fsRoot, else glibc.
func DetectLibc(fsRoot string) string {
	m, _ := filepath.Glob(filepath.Join(fsRoot, "lib", "ld-musl-*.so.1"))
	if len(m) > 0 {
		return "musl"
	}
	return "glibc"
}

func machine() string {
	if runtime.GOARCH == "arm64" {
		return "aarch64"
	}
	return "x86_64"
}
