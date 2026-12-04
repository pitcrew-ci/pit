// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package undercut

import "syscall"

// statfsMount returns the mount that holds dir, from statfs(2).
func statfsMount(dir string) (mountPoint, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return mountPoint{}, err
	}
	return mountPoint{On: cString(st.Mntonname[:]), Type: cString(st.Fstypename[:]), From: cString(st.Mntfromname[:])}, nil
}

func cString(b []int8) string {
	out := make([]byte, 0, len(b))
	for _, c := range b {
		if c == 0 {
			break
		}
		out = append(out, byte(c))
	}
	return string(out)
}
