// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// lintText loads a workflow from text and returns the findings of one rule.
func lintText(t *testing.T, id, text string, cfg Config) []Finding {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "w.yml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, pf := Load(dir, []string{"w.yml"})
	var out []Finding
	for _, f := range Run(ws, pf, cfg) {
		if f.RuleID == id {
			out = append(out, f)
		}
	}
	return out
}

func prWorkflow(trigger, step string) string {
	return "on: " + trigger + "\nconcurrency: x\njobs:\n  a:\n    runs-on: ubuntu-latest\n    timeout-minutes: 5\n    env:\n      JOBREF: ${{ github.event.pull_request.head.sha }}\n    steps:\n" + step
}

const checkoutWith = "      - uses: actions/checkout@v4\n        with:\n          ref: "

func TestPRTargetForms(t *testing.T) {
	bad := []struct{ name, trigger, step string }{
		{"merge_commit_sha", "pull_request_target", checkoutWith + "${{ github.event.pull_request.merge_commit_sha }}\n"},
		{"upper case", "pull_request_target", checkoutWith + "${{ github.event.pull_request.HEAD.sha }}\n"},
		{"brackets", "pull_request_target", checkoutWith + "${{ github['event']['pull_request']['head']['sha'] }}\n"},
		{"env job", "pull_request_target", checkoutWith + "${{ env.JOBREF }}\n"},
		{"env step", "pull_request_target", "      - uses: actions/checkout@v4\n        env:\n          X: ${{ github.head_ref }}\n        with:\n          ref: ${{ env.X }}\n"},
		{"gh pr checkout", "pull_request_target", "      - run: gh pr checkout ${{ github.event.number }}\n"},
		{"git fetch pull head", "pull_request_target", "      - run: |\n          git fetch origin pull/${{ github.event.number }}/head\n"},
		{"git checkout head sha", "pull_request_target", "      - run: git checkout ${{ github.event.pull_request.head.sha }}\n"},
		{"chained", "pull_request_target", "      - run: cd x && git fetch origin ${{ github.event.pull_request.head.sha }}\n"},
		{"sudo and -C", "pull_request_target", "      - run: sudo git -C /tmp/r checkout ${{ github.head_ref }}\n"},
		{"issue_comment", "issue_comment", checkoutWith + "refs/pull/${{ github.event.issue.number }}/head\n"},
		{"issue_comment gh", "issue_comment", "      - run: gh pr checkout 1\n"},
		{"workflow_run", "workflow_run", checkoutWith + "${{ github.event.workflow_run.head_sha }}\n"},
	}
	for _, c := range bad {
		fs := lintText(t, "PIT004", prWorkflow(c.trigger, c.step), Config{})
		if len(fs) != 1 {
			t.Errorf("%s: %+v", c.name, fs)
		}
	}
	ok := []struct{ name, trigger, step string }{
		{"no ref", "pull_request_target", "      - uses: actions/checkout@v4\n"},
		{"plain pull_request", "pull_request", checkoutWith + "${{ github.event.pull_request.head.sha }}\n"},
		{"shell comment", "pull_request_target", "      - run: |\n          # git fetch origin pull/1/head\n          echo hi\n"},
		{"echo only", "pull_request_target", "      - run: echo ${{ github.head_ref }}\n"},
		{"gh api status", "pull_request_target", "      - run: gh api repos/${{ github.repository }}/statuses/${{ github.event.pull_request.head.sha }} -f state=success\n"},
		{"gh pr comment", "workflow_run", "      - run: gh pr comment 1 --body \"checked ${{ github.event.workflow_run.head_sha }}\"\n"},
		{"git log", "pull_request_target", "      - run: git log -1 --format=%s ${{ github.event.pull_request.head.sha }}\n"},
		{"echo git url", "pull_request_target", "      - run: echo \"see https://example.com/repo.git for ${{ github.event.pull_request.head.sha }}\"\n"},
		{"safe env", "pull_request_target", "      - uses: actions/checkout@v4\n        env:\n          X: main\n        with:\n          ref: ${{ env.X }}\n"},
	}
	for _, c := range ok {
		if fs := lintText(t, "PIT004", prWorkflow(c.trigger, c.step), Config{}); len(fs) != 0 {
			t.Errorf("%s: %+v", c.name, fs)
		}
	}
}

func TestRunArtifact(t *testing.T) {
	bad := []string{
		"      - uses: actions/download-artifact@v4\n        with:\n          run-id: ${{ github.event.workflow_run.id }}\n          github-token: ${{ secrets.GITHUB_TOKEN }}\n",
		"      - uses: dawidd6/action-download-artifact@v6\n",
		"      - run: gh run download ${{ github.event.workflow_run.id }}\n",
	}
	for i, step := range bad {
		fs := lintText(t, "PIT011", prWorkflow("workflow_run", step), Config{})
		if len(fs) != 1 || fs[0].Level != LevelWarning || !strings.HasPrefix(fs[0].Message, "A workflow_run workflow downloads an artifact") {
			t.Errorf("bad %d: %+v", i, fs)
		}
	}
	ok := []struct{ trigger, step string }{
		{"workflow_run", "      - uses: actions/download-artifact@v4\n        with:\n          name: x\n"},
		{"push", "      - uses: dawidd6/action-download-artifact@v6\n"},
	}
	for i, c := range ok {
		if fs := lintText(t, "PIT011", prWorkflow(c.trigger, c.step), Config{}); len(fs) != 0 {
			t.Errorf("ok %d: %+v", i, fs)
		}
	}
}
