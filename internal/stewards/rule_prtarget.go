// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"regexp"
	"strings"
)

var rulePRTarget = Rule{
	ID: "PIT004", Name: "pr-target-checkout", Level: LevelError,
	Short: "A workflow with secrets checks out code from the pull request.",
	Help: "The triggers pull_request_target, workflow_run and issue_comment run with secrets and a write token. " +
		"Code from the pull request can then steal them. Check out the base branch, or run the code in a workflow without secrets.",
}

var ruleRunArtifact = Rule{
	ID: "PIT011", Name: "workflow-run-artifact", Level: LevelWarning,
	Short: "A workflow_run workflow downloads an artifact of the run that started it.",
	Help: "A workflow_run workflow has secrets. The artifact of the first run can come from code of a pull request. " +
		"Treat the artifact as data that is not trusted. Do not run it, and do not read it into a shell or an expression.",
}

// prRefPatterns are in lower case and without spaces, quotes and brackets.
var prRefPatterns = []string{
	"github.event.pull_request.head",
	"github.event.pull_request.merge_commit_sha",
	"github.head_ref",
	"github.event.workflow_run.head",
	"refs/pull/",
}

var (
	// A command start: the line start, or after ; & | ( and then sudo or
	// environment assignments.
	cmdStart       = `(?:^|[;&|(])\s*(?:sudo\s+|\w+=\S*\s+)*`
	ghPRCheckoutRe = regexp.MustCompile(cmdStart + `gh\s+pr\s+checkout\b`)
	gitGetCodeRe   = regexp.MustCompile(cmdStart + `git\s+(?:-C\s+\S+\s+|-\S+\s+)*(?:fetch|pull|checkout|switch|clone|worktree\s+add|reset|merge|cherry-pick)\b`)
	pullHeadRe     = regexp.MustCompile(`\bpull/.+?/(head|merge)\b`)
	envRefRe       = regexp.MustCompile(`\benv\.([a-z0-9_]+)`)
	ghRunDownload  = regexp.MustCompile(`\bgh\s+run\s+download\b`)
)

// canon makes an expression text comparable. It uses lower case, because
// expressions do not depend on case. It removes spaces and quotes, and it
// reads github['event']['x'] as github.event.x.
func canon(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer(" ", "", "\t", "", "\n", "", "'", "", `"`, "", "][", ".", "[", ".", "]", "").Replace(s)
	return s
}

func hasPRPattern(s string) bool {
	c := canon(s)
	for _, p := range prRefPatterns {
		if strings.Contains(c, p) {
			return true
		}
	}
	return pullHeadRe.MatchString(strings.ToLower(s))
}

func isCheckout(u *Str) bool {
	if u == nil {
		return false
	}
	o, r, _, _, kind := SplitUses(u.Value)
	return kind == "action" && strings.EqualFold(o, "actions") && strings.EqualFold(r, "checkout")
}

// refViaEnv tells if a ref that names env.X holds a pull request pattern.
func refViaEnv(ref string, w Workflow, j Job, s Step) bool {
	for _, m := range envRefRe.FindAllStringSubmatch(canon(ref), -1) {
		for _, env := range []map[string]Str{s.Env, j.Env, w.Env} {
			for k, v := range env {
				if strings.ToLower(k) == m[1] && hasPRPattern(v.Value) {
					return true
				}
			}
		}
	}
	return false
}

func checkPRTarget(ws []Workflow, _ Config) []Finding {
	const msg = "This workflow runs with secrets and checks out code from the pull request."
	var out []Finding
	for _, w := range ws {
		if !w.has("pull_request_target", "workflow_run", "issue_comment") {
			continue
		}
		for _, j := range w.Jobs {
			for _, s := range j.Steps {
				if isCheckout(s.Uses) {
					if ref, ok := s.With["ref"]; ok && (hasPRPattern(ref.Value) || refViaEnv(ref.Value, w, j, s)) {
						out = append(out, mk(rulePRTarget, "", w, j.ID, ref.Pos, msg+" The key with.ref names the pull request code."))
					}
				}
				if s.Run == nil {
					continue
				}
				for _, l := range runLines(*s.Run) {
					t := strings.TrimSpace(l.Text)
					if strings.HasPrefix(t, "#") {
						continue
					}
					// Only a command that gets code counts. A line that names
					// the head SHA for a status or a log is not a checkout.
					if ghPRCheckoutRe.MatchString(t) || gitGetCodeRe.MatchString(t) && hasPRPattern(t) {
						out = append(out, mk(rulePRTarget, "", w, j.ID, l.Pos, msg+" A run line gets the pull request code."))
					}
				}
			}
		}
	}
	return out
}

func checkRunArtifact(ws []Workflow, _ Config) []Finding {
	const msg = "A workflow_run workflow downloads an artifact of the run that started it. "
	var out []Finding
	for _, w := range ws {
		if !w.has("workflow_run") {
			continue
		}
		for _, j := range w.Jobs {
			for _, s := range j.Steps {
				if s.Uses != nil {
					o, r, _, _, kind := SplitUses(s.Uses.Value)
					switch {
					case kind != "action":
					case strings.EqualFold(o, "actions") && strings.EqualFold(r, "download-artifact"):
						_, runID := s.With["run-id"]
						_, tok := s.With["github-token"]
						if runID || tok {
							out = append(out, mk(ruleRunArtifact, "", w, j.ID, s.Uses.Pos, msg+"The step reads an artifact of another run."))
						}
					case strings.EqualFold(o, "dawidd6") && strings.EqualFold(r, "action-download-artifact"):
						out = append(out, mk(ruleRunArtifact, "", w, j.ID, s.Uses.Pos, msg+"The step reads an artifact of another run."))
					}
				}
				if s.Run == nil {
					continue
				}
				for _, l := range runLines(*s.Run) {
					t := strings.TrimSpace(l.Text)
					if !strings.HasPrefix(t, "#") && ghRunDownload.MatchString(t) {
						out = append(out, mk(ruleRunArtifact, "", w, j.ID, l.Pos, msg+"A run line reads an artifact of another run."))
					}
				}
			}
		}
	}
	return out
}
