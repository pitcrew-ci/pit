// SPDX-License-Identifier: Apache-2.0

package stewards

import "strings"

var rulePRTarget = Rule{
	ID: "PIT004", Name: "pr-target-checkout", Level: LevelError,
	Short: "A workflow with secrets checks out code from the pull request.",
	Help: "The triggers pull_request_target and workflow_run run with secrets and a write token. " +
		"Code from the pull request can then steal them. Check out the base branch, or run the code in a workflow without secrets.",
}

var prRefPatterns = []string{"github.event.pull_request.head", "github.head_ref", "github.event.workflow_run.head", "refs/pull/"}

func checkPRTarget(ws []Workflow, _ Config) []Finding {
	var out []Finding
	for _, w := range ws {
		if !w.has("pull_request_target", "workflow_run") {
			continue
		}
		for _, j := range w.Jobs {
			for _, s := range j.Steps {
				if s.Uses == nil {
					continue
				}
				o, r, _, _, kind := SplitUses(s.Uses.Value)
				if kind != "action" || !strings.EqualFold(o, "actions") || !strings.EqualFold(r, "checkout") {
					continue
				}
				ref, ok := s.With["ref"]
				if !ok {
					continue
				}
				for _, p := range prRefPatterns {
					if strings.Contains(ref.Value, p) {
						out = append(out, mk(rulePRTarget, "", w, j.ID, ref.Pos,
							"This workflow runs with secrets and checks out code from the pull request. The key with.ref names the pull request code."))
						break
					}
				}
			}
		}
	}
	return out
}
