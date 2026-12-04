// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package garage

// SpawnDetached returns a Spawn that always fails on this system.
func SpawnDetached(exe string) Spawn {
	return func(string, string, []string) (int, error) { return 0, ErrPrepullUnsupported }
}

// PidAlive returns false on this system.
func PidAlive(pid int) bool { return false }
