// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"fmt"
	"strings"
)

// Counts returns the number of findings for each level.
func Counts(fs []Finding) (errors, warnings, notes int) {
	for _, f := range fs {
		switch f.Level {
		case LevelError:
			errors++
		case LevelWarning:
			warnings++
		case LevelNote:
			notes++
		}
	}
	return
}

// Text writes one line for each finding and a last line with the counts.
func Text(fs []Finding) string {
	if len(fs) == 0 {
		return "No findings.\n"
	}
	var sb strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&sb, "%s:%d:%d: %s %s %s: %s\n", f.Path, f.Pos.Line, f.Pos.Col, f.Level, f.RuleID, f.RuleName, f.Message)
	}
	e, w, k := Counts(fs)
	fmt.Fprintf(&sb, "%d findings (%d errors, %d warnings, %d notes)\n", len(fs), e, w, k)
	return sb.String()
}
