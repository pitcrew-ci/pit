// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"regexp"
	"strings"
)

var (
	ignoreRe  = regexp.MustCompile(`(?i)(?:^|\s)#\s*pit-ignore:\s*(PIT\d{3}(?:\s*,\s*PIT\d{3})*)`)
	ownLineRe = regexp.MustCompile(`^\s*#`)
)

// parseIgnores finds the comments "# pit-ignore: ID[, ID]" in the source. The
// result maps a line to the rule IDs that are off for it. A comment alone on
// its line covers that line and the next line. A comment after other text
// covers its own line only.
func parseIgnores(src []byte) map[int][]string {
	out := map[int][]string{}
	for i, line := range strings.Split(string(src), "\n") {
		m := ignoreRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		lines := []int{i + 1}
		if ownLineRe.MatchString(line) {
			lines = append(lines, i+2)
		}
		for _, id := range strings.Split(m[1], ",") {
			id = strings.ToUpper(strings.TrimSpace(id))
			for _, l := range lines {
				out[l] = append(out[l], id)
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
		if has(ig, f.Pos.Line, f.RuleID) {
			continue
		}
		out = append(out, f)
	}
	return out
}
