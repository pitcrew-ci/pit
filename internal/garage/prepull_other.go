// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package garage

import "errors"

// SpawnDetached returns a Spawn that always fails on this system.
func SpawnDetached(exe string) Spawn {
	return func(string, string, []string) (int, error) { return 0, ErrPrepullUnsupported }
}

// SpawnStartDetached returns a SpawnStart that always fails on this system.
func SpawnStartDetached(exe string) SpawnStart {
	return func(string, string) (int, error) {
		return 0, errors.New("pit garage start is not supported on this system")
	}
}

// PidAlive returns false on this system.
func PidAlive(pid int) bool { return false }
