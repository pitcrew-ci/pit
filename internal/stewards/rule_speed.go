// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Speed checks. They need only the workflow files and they save whole jobs.
// PIT006 (timeout) and PIT007 (concurrency) are speed checks too.

// matrixThreshold is the number of matrix jobs from which PIT010 reports.
const matrixThreshold = 4

var ruleDuplicateRun = Rule{
	ID: "PIT008", Name: "duplicate-run", Level: LevelNote,
	Short: "The same commit runs for push and for pull_request.",
	Help: "A push trigger with no branch filter runs on every branch. A pull request from a branch of the same repository then runs the workflow twice. " +
		"Limit the push trigger to the default branch with a branches filter.",
}

var rulePathFilter = Rule{
	ID: "PIT009", Name: "missing-path-filter", Level: LevelNote,
	Short: "The pull_request trigger has no path filter.",
	Help: "A change in docs only runs the full workflow. Add paths-ignore (for example **.md and docs/**) to the pull_request trigger. " +
		"Do not use a path filter on a workflow that a required status check needs, because a skipped workflow blocks the merge.",
}

var ruleFullMatrix = Rule{
	ID: "PIT010", Name: "full-matrix", Level: LevelNote,
	Short: "The job runs a full matrix on every change.",
	Help: "A matrix of four jobs or more on every pull request and every push costs many runner minutes. " +
		"Run a smaller matrix on pull requests, and run the full matrix on the default branch or on a schedule.",
}

// filterKeys returns true when the trigger node has one of the keys.
func filterKeys(n *yaml.Node, keys ...string) bool {
	for _, k := range keys {
		if kn, _ := get(n, k); kn != nil {
			return true
		}
	}
	return false
}

// pushUnfiltered is true when a push trigger runs for every branch.
func pushUnfiltered(w Workflow) bool {
	n, ok := w.Triggers["push"]
	if !ok {
		return false
	}
	if filterKeys(n, "tags") && !filterKeys(n, "branches") {
		return false // only tags: no branch push runs
	}
	if _, b := get(n, "branches"); b != nil {
		if b.Kind != yaml.SequenceNode {
			return false
		}
		for _, e := range b.Content {
			if e.Value == "**" || e.Value == "*" {
				return true
			}
		}
		return false
	}
	return true
}

func checkDuplicateRun(ws []Workflow, _ Config) []Finding {
	var out []Finding
	for _, w := range ws {
		if w.has("pull_request") && pushUnfiltered(w) {
			out = append(out, mk(ruleDuplicateRun, "", w, "", w.TriggerPos["push"],
				"The same commit runs for push and for pull_request. The push trigger has no branch filter."))
		}
	}
	return out
}

func checkPathFilter(ws []Workflow, _ Config) []Finding {
	var out []Finding
	for _, w := range ws {
		n, ok := w.Triggers["pull_request"]
		if !ok || filterKeys(n, "paths", "paths-ignore") {
			continue
		}
		out = append(out, mk(rulePathFilter, "", w, "", w.TriggerPos["pull_request"],
			"The pull_request trigger has no path filter. A change in docs only runs the full workflow."))
	}
	return out
}

func checkFullMatrix(ws []Workflow, _ Config) []Finding {
	var out []Finding
	for _, w := range ws {
		if !w.has("pull_request", "pull_request_target") && !pushUnfiltered(w) {
			continue
		}
		for _, j := range w.Jobs {
			if j.MatrixCells >= matrixThreshold {
				out = append(out, mk(ruleFullMatrix, "", w, j.ID, j.Pos,
					fmt.Sprintf("The job runs a matrix of %d jobs on every change.", j.MatrixCells)))
			}
		}
	}
	return out
}
