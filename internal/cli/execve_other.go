// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package cli

import "errors"

// execve is not available on this system.
func execve(path string, argv, env []string) error {
	return errors.New("pit undercut exec is not supported on this system")
}
