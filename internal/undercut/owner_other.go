// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package undercut

import "os"

// Revert needs Linux, so a non-Unix build has no owner check to make.
func ownedByMe(os.FileInfo) bool { return true }
