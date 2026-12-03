// SPDX-License-Identifier: Apache-2.0

package fetch

import "strings"

// pinned holds the checksums that Get uses. It starts as the generated table.
var pinned = pinnedSums

func pinnedSum(t Tool) (string, bool) {
	s, ok := pinned[t.Repo+"/"+t.Tag+"/"+t.File]
	return strings.ToLower(s), ok && s != ""
}

// SetPinnedForTest replaces the pinned checksums. The key is
// "repo/tag/file". It returns a function that restores the old table.
// Only tests call it.
func SetPinnedForTest(m map[string]string) (restore func()) {
	old := pinned
	pinned = m
	return func() { pinned = old }
}

// Key returns the key of a tool in the pinned table.
func Key(t Tool) string { return t.Repo + "/" + t.Tag + "/" + t.File }
