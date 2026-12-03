// SPDX-License-Identifier: Apache-2.0

package ci

import (
	"path/filepath"
	"regexp"
	"strings"
)

var pathToken = regexp.MustCompile(`(^|[\s"'(=])(/[^\s"')]*)`)

// Scrub removes private paths from text before pit records or prints it as a
// result. A path below the home folder, the runner folders or /home becomes
// its base name. Other text stays as it is.
func Scrub(s string, getenv func(string) string) string {
	var private []string
	for _, k := range []string{"HOME", "RUNNER_TEMP", "RUNNER_TOOL_CACHE", "GITHUB_WORKSPACE", "PIT_DIR", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		if v := strings.TrimRight(getenv(k), "/"); len(v) > 1 {
			private = append(private, v)
		}
	}
	return pathToken.ReplaceAllStringFunc(s, func(m string) string {
		sub := pathToken.FindStringSubmatch(m)
		lead, p := sub[1], sub[2]
		isPrivate := strings.HasPrefix(p, "/home/") || strings.HasPrefix(p, "/Users/")
		for _, v := range private {
			if p == v || strings.HasPrefix(p, v+"/") {
				isPrivate = true
			}
		}
		if !isPrivate {
			return m
		}
		return lead + filepath.Base(p)
	})
}
