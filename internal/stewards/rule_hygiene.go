// SPDX-License-Identifier: Apache-2.0

package stewards

var ruleTimeout = Rule{
	ID: "PIT006", Name: "missing-timeout", Level: LevelNote,
	Short: "The job has no timeout-minutes.",
	Help: "A job that hangs runs for 360 minutes by default. Set timeout-minutes to a value that fits the job. " +
		"This also saves minutes, so it is a speed check.",
}

var ruleConcurrency = Rule{
	ID: "PIT007", Name: "missing-concurrency", Level: LevelNote,
	Short: "The workflow has no concurrency group for pull requests.",
	Help: "A new push to a pull request does not cancel the old run. Add a concurrency group with cancel-in-progress. " +
		"This saves whole runs, so it is a speed check.",
}

func checkTimeout(ws []Workflow, _ Config) []Finding {
	var out []Finding
	for _, w := range ws {
		for _, j := range w.Jobs {
			if j.HasSteps && !j.HasTimeout {
				out = append(out, mk(ruleTimeout, "", w, j.ID, j.Pos, "The job has no timeout-minutes."))
			}
		}
	}
	return out
}

func checkConcurrency(ws []Workflow, _ Config) []Finding {
	var out []Finding
	for _, w := range ws {
		if !w.has("pull_request", "pull_request_target") || w.HasConcurrency {
			continue
		}
		all := len(w.Jobs) > 0
		for _, j := range w.Jobs {
			if !j.HasConcurrency {
				all = false
			}
		}
		if all {
			continue
		}
		p := w.OnPos
		if tp, ok := w.TriggerPos["pull_request"]; ok {
			p = tp
		} else if tp, ok := w.TriggerPos["pull_request_target"]; ok {
			p = tp
		}
		out = append(out, mk(ruleConcurrency, "", w, "", p, "The workflow has no concurrency group for pull requests."))
	}
	return out
}
