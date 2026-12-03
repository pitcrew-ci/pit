// SPDX-License-Identifier: Apache-2.0

//go:build linux

package pgtemplate

import "syscall"

// statfsType returns the file system magic number of path. A test replaces it.
var statfsType = func(path string) (uint32, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return uint32(st.Type), nil
}

// Reflink reports whether dataDir is on a file system with reflink: yes, no
// or unknown.
func Reflink(dataDir string) string {
	magic, err := statfsType(dataDir)
	if err != nil {
		return "unknown"
	}
	switch magic {
	case 0x58465342, 0x9123683E, 0x2FC12FC1: // XFS, Btrfs, ZFS
		return "yes"
	}
	return "no"
}
