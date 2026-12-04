// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"os"
	"strconv"
	"strings"
)

// tmpfsSource is the source name of each tmpfs that pit mounts. Revert
// unmounts only a mount with this source, so it cannot touch another mount.
const tmpfsSource = "pit-undercut"

// mountInfoPath is the mount table of the process. Tests change it.
var mountInfoPath = "/proc/self/mountinfo"

// topMount returns the file system type and the source of the top mount at dir.
func topMount(dir string) (fstype, source string, found bool, err error) {
	data, err := os.ReadFile(mountInfoPath)
	if err != nil {
		return "", "", false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		left, right, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		lf, rf := strings.Fields(left), strings.Fields(right)
		if len(lf) < 5 || len(rf) < 2 {
			continue
		}
		if unescapeMount(lf[4]) == dir {
			fstype, source, found = rf[0], unescapeMount(rf[1]), true // a later line is a higher mount
		}
	}
	return fstype, source, found, nil
}

// isMountPoint reports whether dir is a mount point. On macOS it reads
// statfs(2); on Linux it reads the mount table.
func isMountPoint(dir string) (bool, error) {
	if m, err := statMount(dir); err == nil {
		return m.On == dir, nil
	}
	_, _, found, err := topMount(dir)
	return found, err
}

// unescapeMount decodes the octal escapes (\040 for a space) of mountinfo.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// isPitTmpfs reports whether the top mount at dir is a tmpfs that pit made.
func isPitTmpfs(dir string) (bool, error) {
	fstype, source, found, err := topMount(dir)
	return err == nil && found && fstype == "tmpfs" && source == tmpfsSource, err
}
