// SPDX-License-Identifier: Apache-2.0

//go:build unix

package cli

import "syscall"

// execve replaces pit with the program.
func execve(path string, argv, env []string) error {
	return syscall.Exec(path, argv, env)
}
