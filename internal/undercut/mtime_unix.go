// SPDX-License-Identifier: Apache-2.0

//go:build unix

package undercut

import "golang.org/x/sys/unix"

// setMtime sets the access time and the modification time of path.
// It does not follow a link.
func setMtime(path string, sec int64) error {
	ts := []unix.Timespec{{Sec: sec}, {Sec: sec}}
	return unix.UtimesNanoAt(unix.AT_FDCWD, path, ts, unix.AT_SYMLINK_NOFOLLOW)
}

// isSkip reports whether err means "no time for this entry, not an error".
func isSkip(error) bool { return false }
