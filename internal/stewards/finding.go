// SPDX-License-Identifier: Apache-2.0

// Package stewards reads GitHub workflow files and reports risky and slow
// patterns. It never runs a workflow and never calls an API.
package stewards

import "sort"

// Level names are the SARIF levels.
const (
	LevelError   = "error"
	LevelWarning = "warning"
	LevelNote    = "note"
)

// Finding is one result of one rule.
type Finding struct {
	RuleID, RuleName, Level, Message, Path, Job string
	Pos                                         Pos
	// Source is the trimmed source line. Only the SARIF fingerprint uses it.
	// No writer prints it.
	Source string
}

// LevelRank returns a number for a level. A higher number is more severe.
func LevelRank(level string) int {
	switch level {
	case LevelError:
		return 3
	case LevelWarning:
		return 2
	case LevelNote:
		return 1
	}
	return 0
}

func sortFindings(fs []Finding) {
	sort.SliceStable(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Pos.Line != b.Pos.Line {
			return a.Pos.Line < b.Pos.Line
		}
		if a.Pos.Col != b.Pos.Col {
			return a.Pos.Col < b.Pos.Col
		}
		return a.RuleID < b.RuleID
	})
}
