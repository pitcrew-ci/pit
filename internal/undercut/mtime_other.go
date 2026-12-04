// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package undercut

import (
	"os"
	"time"
)

// errSkipLink tells the caller that a link got no time and is not counted.
var errSkipLink = errSkip{}

type errSkip struct{}

func (errSkip) Error() string { return "link skipped" }

// setMtime sets the access time and the modification time of path.
// A link is not changed.
func setMtime(path string, sec int64) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return errSkipLink
	}
	t := time.Unix(sec, 0)
	return os.Chtimes(path, t, t)
}

func isSkip(err error) bool { return err == errSkipLink }
