// SPDX-License-Identifier: Apache-2.0

//go:build !darwin

package undercut

import "errors"

// statfsMount reads a macOS mount. Other systems use the mount table.
func statfsMount(string) (mountPoint, error) {
	return mountPoint{}, errors.New("no statfs mount data on this system")
}
