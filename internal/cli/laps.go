// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/fetch"
	"github.com/pitcrew-ci/pit/internal/laps"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/spf13/cobra"
)

// lapsAPIBase replaces the GitHub API base URL when it is not empty. Tests set it.
var lapsAPIBase string

type lapsFlags struct {
	from                                      []string
	github, current                           bool
	repo, workflow, branch, artifactPrefix    string
	runs, recent, minRuns                     int
	threshold                                 float64
	minDelta                                  time.Duration
	stat, format, out                         string
	includeFailed, failOnRegression, noRecord bool
	steps                                     []string
	event                                     string
}

func newLapsCmd(version string) *cobra.Command {
	var f lapsFlags
	cmd := &cobra.Command{
		Use:   "laps",
		Short: "Find steps that got slower than the history of runs.",
		Long: "Read the step spans of many runs, calculate p50 and p95 for each step,\n" +
			"and mark the steps of the recent runs that are slower than the baseline.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := f.validate(os.Getenv); err != nil {
				return usageErr(err)
			}
			return runLaps(cmd.Context(), f, version, os.Getenv, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	fl := cmd.Flags()
	fl.StringArrayVar(&f.from, "from", nil, "results file or folder to read (repeatable)")
	fl.BoolVar(&f.github, "github", false, "read the results artifacts of earlier runs from GitHub")
	fl.StringVar(&f.repo, "repo", "", "repository OWNER/NAME (default: GITHUB_REPOSITORY)")
	fl.StringVar(&f.workflow, "workflow", "", "workflow file name, for example ci.yml (default: all workflows)")
	fl.StringVar(&f.event, "event", "push", "trigger event of the runs: push, schedule, workflow_dispatch, pull_request or any")
	fl.StringVar(&f.branch, "branch", "", "branch of the runs (default: all branches)")
	fl.StringVar(&f.artifactPrefix, "artifact-prefix", "pitcrew-results-", "name prefix of the results artifacts")
	fl.IntVar(&f.runs, "runs", 30, "baseline runs to use, 1 to 100")
	fl.IntVar(&f.recent, "recent", 1, "recent runs to compare, 1 to 10")
	fl.BoolVar(&f.current, "current", false, "add the results file of this job as the newest run")
	fl.IntVar(&f.minRuns, "min-runs", 5, "baseline runs needed for a verdict")
	fl.Float64Var(&f.threshold, "threshold", 20, "slower than the baseline by this percent is a regression")
	fl.DurationVar(&f.minDelta, "min-delta", time.Second, "smallest time difference for a verdict")
	fl.StringVar(&f.stat, "stat", "p50", "statistic to compare: p50 or p95")
	fl.BoolVar(&f.includeFailed, "include-failed", false, "use failed steps and runs that did not succeed")
	fl.StringArrayVar(&f.steps, "step", nil, "keep only the steps that match this glob pattern (repeatable)")
	fl.StringVar(&f.format, "format", "markdown", "output format: markdown or json")
	fl.StringVar(&f.out, "out", "", "write the output to this file")
	fl.BoolVar(&f.failOnRegression, "fail-on-regression", false, "exit 1 when a regression is found")
	fl.BoolVar(&f.noRecord, "no-record", false, "do not append the verdicts to the results file")
	return cmd
}

func validEvent(e string) bool {
	switch e {
	case "push", "schedule", "workflow_dispatch", "pull_request", "any":
		return true
	}
	return false
}

func lapsToken(getenv func(string) string) string {
	if t := getenv("GITHUB_TOKEN"); t != "" {
		return t
	}
	return getenv("GH_TOKEN")
}

func (f *lapsFlags) validate(getenv func(string) string) error {
	if len(f.from) == 0 && !f.github && !f.current {
		return errors.New("no source: use --from, --github or --current")
	}
	switch {
	case f.threshold <= 0:
		return errors.New("--threshold must be larger than 0")
	case f.stat != "p50" && f.stat != "p95":
		return fmt.Errorf("--stat must be p50 or p95, not %q", f.stat)
	case f.runs < 1 || f.runs > laps.MaxRuns:
		return fmt.Errorf("--runs must be from 1 to %d", laps.MaxRuns)
	case f.recent < 1 || f.recent > 10:
		return errors.New("--recent must be from 1 to 10")
	case f.minRuns < 1:
		return errors.New("--min-runs must be 1 or more")
	case f.minDelta < 0:
		return errors.New("--min-delta must not be negative")
	case !validEvent(f.event):
		return fmt.Errorf("--event must be push, schedule, workflow_dispatch, pull_request or any, not %q", f.event)
	case f.format != "markdown" && f.format != "json":
		return fmt.Errorf("--format must be markdown or json, not %q", f.format)
	}
	for _, p := range f.steps {
		if _, err := path.Match(p, ""); err != nil {
			return fmt.Errorf("--step: bad pattern %q", p)
		}
	}
	if f.github {
		if f.repo == "" {
			f.repo = getenv("GITHUB_REPOSITORY")
		}
		if f.repo == "" {
			return errors.New("--github needs a repository: use --repo or set GITHUB_REPOSITORY")
		}
		if err := laps.CheckRepo(f.repo); err != nil {
			return err
		}
		if f.workflow != "" {
			if err := laps.CheckWorkflow(f.workflow); err != nil {
				return err
			}
		}
		if lapsToken(getenv) == "" {
			return errors.New("--github needs a token: set GITHUB_TOKEN or GH_TOKEN")
		}
	}
	return nil
}

func runLaps(ctx context.Context, f lapsFlags, version string, getenv func(string) string, stdout, stderr io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	c := ci.Detect(getenv)
	token := lapsToken(getenv)
	warn := func(format string, a ...any) {
		msg := fmt.Sprintf(format, a...)
		if token != "" {
			msg = strings.ReplaceAll(msg, token, "***")
		}
		fmt.Fprintf(stderr, "pit laps: %s\n", ci.Scrub(msg, getenv))
	}

	var samples []laps.Sample
	batches := 0
	add := func(files map[string][]otlpout.Batch) {
		keys := make([]string, 0, len(files))
		for k := range files {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			batches += len(files[k])
			samples = append(samples, laps.Collect(files[k], k)...)
		}
	}

	if len(f.from) > 0 {
		files, warns := laps.ReadLocal(f.from)
		for _, w := range warns {
			warn("%s", w)
		}
		add(files)
	}
	if f.current {
		p := ci.ResultsFile(c, getenv)
		files, warns := laps.ReadLocal([]string{p})
		for _, w := range warns {
			warn("%s", w)
		}
		add(files)
	}
	if f.github {
		if err := readGitHub(ctx, f, version, getenv, token, c, warn, add); err != nil {
			return fmt.Errorf("pit laps: %s", ci.Scrub(redact(err.Error(), token), getenv))
		}
	}
	if batches == 0 {
		return fmt.Errorf("pit laps: no results to read")
	}

	if len(f.steps) > 0 {
		kept := samples[:0]
		for _, s := range samples {
			for _, p := range f.steps {
				if ok, _ := path.Match(p, s.Key.Step); ok {
					kept = append(kept, s)
					break
				}
			}
		}
		samples = kept
	}

	o := laps.DefaultOptions()
	o.Recent, o.MaxRuns, o.MinRuns = f.recent, f.runs, f.minRuns
	o.ThresholdPct, o.MinDelta, o.Stat, o.IncludeFailed = f.threshold, f.minDelta, f.stat, f.includeFailed
	rows := laps.Compare(samples, o)
	runs := countRuns(samples, f.includeFailed)

	var text string
	if f.format == "json" {
		data, err := laps.JSON(rows, o)
		if err != nil {
			return err
		}
		text = string(data) + "\n"
	} else {
		text = laps.Markdown(rows, o, runs)
	}
	if err := writeLapsOutput(f, c, text, stdout); err != nil {
		return fmt.Errorf("pit laps: cannot write the output: %s", ci.Scrub(err.Error(), getenv))
	}

	regressions := 0
	for _, r := range rows {
		if r.Verdict == laps.VerdictRegression {
			regressions++
		}
	}
	baseline, _ := laps.RunCounts(o, runs)
	fmt.Fprintf(stderr, "pit laps: %d steps, %d baseline runs, %d regressions\n", len(rows), baseline, regressions)

	if !f.noRecord {
		b := laps.Batch(c, version, rows, o)
		if err := otlpout.Append(ci.ResultsFile(c, getenv), b); err != nil {
			warn("cannot write the results: %s", err)
		}
	}
	if f.failOnRegression && regressions > 0 {
		return fmt.Errorf("pit laps: %d regressions found", regressions)
	}
	return nil
}

func redact(s, token string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "***")
}

func countRuns(samples []laps.Sample, includeFailed bool) int {
	seen := map[string]bool{}
	for _, s := range samples {
		if s.Failed && !includeFailed {
			continue
		}
		seen[s.RunID] = true
	}
	return len(seen)
}

func writeLapsOutput(f lapsFlags, c ci.Context, text string, stdout io.Writer) error {
	if f.out != "" {
		return os.WriteFile(f.out, []byte(text), 0o644)
	}
	if f.format == "markdown" && c.InActions && c.SummaryFile != "" {
		file, err := os.OpenFile(c.SummaryFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_, werr := file.WriteString(text)
		cerr := file.Close()
		return errors.Join(werr, cerr)
	}
	_, err := io.WriteString(stdout, text)
	return err
}

// readGitHub reads the results artifacts of the last completed runs.
// A failure to list the runs is an error. A failure for one run is a warning.
func readGitHub(ctx context.Context, f lapsFlags, version string, getenv func(string) string, token string,
	c ci.Context, warn func(string, ...any), add func(map[string][]otlpout.Batch)) error {
	base := lapsAPIBase
	if base == "" {
		base = getenv("GITHUB_API_URL")
	}
	g := laps.GitHub{BaseURL: base, Token: token, Version: version, HTTP: &http.Client{}, CacheDir: fetch.CacheDir(getenv)}
	if f.event != "any" {
		g.Event = f.event
	}
	if f.branch == "" {
		if f.failOnRegression {
			b, err := g.DefaultBranch(ctx, f.repo)
			if err != nil {
				return fmt.Errorf("cannot get the default branch (use --branch): %w", err)
			}
			f.branch = b
			warn("no --branch: using the default branch %s", b)
		} else {
			warn("no --branch: the runs of all branches and of pull requests are in the baseline; use --branch")
		}
	}
	matched := 0
	n := f.runs + f.recent
	if f.current {
		n--
	}
	runs, err := g.Runs(ctx, f.repo, f.workflow, f.branch, n)
	if err != nil {
		return err
	}
	considered := 0
	defer func() {
		if considered > 0 {
			if matched == 0 {
				warn("no artifact name starts with %q; use --artifact-prefix when the action has another results-name", f.artifactPrefix)
			}
		}
	}()
	for _, r := range runs {
		if r.Conclusion != "success" && !f.includeFailed {
			continue
		}
		if c.RunID != "" && fmt.Sprint(r.ID) == c.RunID {
			continue // This is the current run. --current reads it.
		}
		arts, err := g.Artifacts(ctx, f.repo, r.ID)
		if err != nil {
			warn("run %d: %s", r.ID, err)
			if isRateLimit(err) {
				warn("stopped at the rate limit")
				return nil
			}
			continue
		}
		considered++
		for _, a := range arts {
			if !strings.HasPrefix(a.Name, f.artifactPrefix) {
				continue
			}
			matched++
			p, err := g.Results(ctx, f.repo, a)
			if err != nil {
				warn("run %d, artifact %s: %s", r.ID, a.Name, err)
				if isRateLimit(err) {
					warn("stopped at the rate limit")
					return nil
				}
				continue
			}
			bs, err := laps.ReadResults(p)
			if err != nil {
				warn("run %d, artifact %s: %s", r.ID, a.Name, err)
				continue
			}
			// A file without a run ID in the resource counts as the run of the API.
			add(map[string][]otlpout.Batch{fmt.Sprintf("github-run-%d", r.ID): bs})
		}
	}
	return nil
}

func isRateLimit(err error) bool {
	var ae *laps.APIError
	return errors.As(err, &ae) && ae.RateLimited
}
