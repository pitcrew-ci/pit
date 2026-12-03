// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package pgtemplate

import "syscall"

// fsTypeName returns the file system type name of path. A test replaces it.
var fsTypeName = func(path string) (string, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return "", err
	}
	var b []byte
	for _, c := range st.Fstypename {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(b), nil
}

// Reflink reports whether dataDir is on APFS: yes, no or unknown.
func Reflink(dataDir string) string {
	name, err := fsTypeName(dataDir)
	if err != nil {
		return "unknown"
	}
	if name == "apfs" {
		return "yes"
	}
	return "no"
}
