// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"regexp"
	"strings"
)

var ignoreRe = regexp.MustCompile(`(?:^|\s)#\s*pit-ignore:\s*([A-Za-z0-9, \t]+)`)

// parseIgnores finds the comments "# pit-ignore: ID[, ID]" in the source.
// A comment on line N covers the lines N and N+1. The map key is N.
func parseIgnores(src []byte) map[int][]string {
	out := map[int][]string{}
	for i, line := range strings.Split(string(src), "\n") {
		m := ignoreRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		for _, id := range strings.Split(m[1], ",") {
			if id = strings.ToUpper(strings.TrimSpace(id)); id != "" {
				out[i+1] = append(out[i+1], id)
			}
		}
	}
	return out
}

// Suppress removes the findings that a pit-ignore comment covers.
func Suppress(ws []Workflow, fs []Finding) []Finding {
	byPath := map[string]map[int][]string{}
	for _, w := range ws {
		byPath[w.Path] = w.Ignores
	}
	has := func(ig map[int][]string, line int, id string) bool {
		for _, x := range ig[line] {
			if x == id {
				return true
			}
		}
		return false
	}
	var out []Finding
	for _, f := range fs {
		ig := byPath[f.Path]
		if has(ig, f.Pos.Line, f.RuleID) || has(ig, f.Pos.Line-1, f.RuleID) {
			continue
		}
		out = append(out, f)
	}
	return out
}
