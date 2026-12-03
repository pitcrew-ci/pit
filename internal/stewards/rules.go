// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"sort"
	"strings"
)

// Config holds the settings of a lint run.
type Config struct {
	Public        bool
	TrustedOwners []string
	Disabled      map[string]bool
}

// Rule describes one lint rule.
type Rule struct {
	ID, Name, Level, Short, Help string
	Check                        func(ws []Workflow, cfg Config) []Finding
}

// Rules returns all rules, sorted by ID. PIT000 has no Check function: the
// loader makes its findings.
func Rules() []Rule {
	rs := []Rule{
		{ID: "PIT000", Name: "parse-error", Level: LevelError,
			Short: "The file cannot be read or parsed.",
			Help:  "The file is not valid YAML, or it has no jobs map. The other files are still checked."},
		rulePrivileged, ruleDockerSocket, ruleSharedCache, rulePRTarget, ruleUnpinned,
		ruleTimeout, ruleConcurrency, ruleDuplicateRun, rulePathFilter, ruleFullMatrix, ruleRunArtifact,
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].ID < rs[j].ID })
	return rs
}

// Run applies all rules that are not disabled, removes the suppressed
// findings and sorts the result by path, line, column and rule ID.
func Run(ws []Workflow, parse []Finding, cfg Config) []Finding {
	var fs []Finding
	for _, f := range parse {
		if !cfg.Disabled[f.RuleID] {
			fs = append(fs, f)
		}
	}
	for _, r := range Rules() {
		if r.Check == nil || cfg.Disabled[r.ID] {
			continue
		}
		fs = append(fs, r.Check(ws, cfg)...)
	}
	fs = dedupe(Suppress(ws, fs))
	fillSource(ws, fs)
	sortFindings(fs)
	return fs
}

// mk builds a finding for a rule.
func mk(r Rule, level string, w Workflow, job string, p Pos, msg string) Finding {
	if level == "" {
		level = r.Level
	}
	return Finding{RuleID: r.ID, RuleName: r.Name, Level: level, Message: msg, Path: w.Path, Job: job, Pos: p}
}

func (w Workflow) has(triggers ...string) bool {
	for _, t := range triggers {
		if _, ok := w.Triggers[t]; ok {
			return true
		}
	}
	return false
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// The Check functions use the rule values through mk. The assignment is in
// init to avoid an initialization cycle.
func init() {
	rulePrivileged.Check = checkPrivileged
	ruleDockerSocket.Check = checkDockerSocket
	ruleSharedCache.Check = checkSharedCache
	rulePRTarget.Check = checkPRTarget
	ruleUnpinned.Check = checkUnpinned
	ruleTimeout.Check = checkTimeout
	ruleConcurrency.Check = checkConcurrency
	ruleDuplicateRun.Check = checkDuplicateRun
	rulePathFilter.Check = checkPathFilter
	ruleFullMatrix.Check = checkFullMatrix
	ruleRunArtifact.Check = checkRunArtifact
}

func fillSource(ws []Workflow, fs []Finding) {
	lines := map[string][]string{}
	for _, w := range ws {
		lines[w.Path] = w.Lines
	}
	for i := range fs {
		l := lines[fs[i].Path]
		if n := fs[i].Pos.Line; n >= 1 && n <= len(l) {
			fs[i].Source = strings.TrimSpace(l[n-1])
		}
	}
}

// dedupe removes equal findings. An alias in the YAML can make the same
// finding more than one time.
func dedupe(fs []Finding) []Finding {
	type key struct {
		id, path, msg string
		pos           Pos
	}
	seen := map[key]bool{}
	var out []Finding
	for _, f := range fs {
		k := key{f.RuleID, f.Path, f.Message, f.Pos}
		if !seen[k] {
			seen[k] = true
			out = append(out, f)
		}
	}
	return out
}
