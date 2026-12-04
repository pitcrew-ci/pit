// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
)

// hostGOOS is the Go system name of pit. Tests set it, so that the tests
// of the Linux rules also pass on a macOS host.
var hostGOOS = runtime.GOOS

// OSExec runs real commands with os/exec.
type OSExec struct{}

// Run runs the command and returns its error.
func (OSExec) Run(ctx context.Context, name string, args ...string) error {
	return exec.CommandContext(ctx, name, args...).Run()
}

// Output runs the command and returns its stdout and stderr together.
func (OSExec) Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// OutputEnv runs the command with the environment env. See Exec.
func (OSExec) OutputEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState != nil {
		return out, cmd.ProcessState.ExitCode(), nil
	}
	return out, -1, err
}

// Run applies the profile in this order: guard, profile, nosync, tmpfs,
// hygiene, static check (Linux) or inject check (macOS). It appends one log record for each result.
// It returns an error only for a write failure, or for a skipped or failed
// action when Strict is set.
func Run(ctx context.Context, c ci.Context, o Options, x Exec, fsRoot string, out io.Writer) ([]Result, error) {
	if o.Profile == "" {
		o.Profile = "fast"
	}
	if o.Nosync == "" {
		o.Nosync = "skip"
	}
	if fsRoot == "" {
		fsRoot = "/"
	}
	if o.OS == "" {
		o.OS = TargetOS(c, hostGOOS)
	}
	var results []Result

	if o.Profile == "fast" && !o.AllowFork && isFork(c) {
		o.Profile = "durable"
		results = append(results, Result{"fork_guard", "applied", "pull request from a fork: profile is durable"})
	}

	if o.Profile == "fast" {
		persistent := c.Persistent() && !o.AllowPersistent
		downgraded := false
		if persistent && o.Nosync == "skip" {
			// Skip mode can leave a bad cache on a machine that lives after the job.
			o.Nosync = "count"
			downgraded = true
		}
		if o.Nosync != "off" {
			r := applyNosync(ctx, c, o, x, fsRoot, out)
			if downgraded && r.Result == "applied" {
				// The hint for pit undercut exec stays at the end.
				hint := strings.HasSuffix(r.Reason, execHint)
				r.Reason = strings.TrimSuffix(r.Reason, execHint) + "; persistent runner: mode count, not skip (use --allow-persistent for skip)"
				if hint {
					r.Reason += execHint
				}
			}
			results = append(results, r)
		}
		seccompApplied := false
		if o.Seccomp == "file" {
			sr := applySeccomp(ctx, c, o, x, downgraded, out)
			results = append(results, sr...)
			seccompApplied = len(sr) > 0 && sr[0].Result == "applied"
		}
		manifest := ManifestPath(c)
		for _, t := range o.Tmpfs {
			action := "tmpfs"
			if o.OS == "macos" {
				action = "ramdisk"
			}
			if persistent {
				results = append(results, Result{action, "skipped", persistentReason(c, t.Dir)})
				continue
			}
			switch o.OS {
			case "linux":
				results = append(results, applyTmpfs(ctx, x, o.OS, t, manifest))
			case "macos":
				results = append(results, applyRamdisk(ctx, x, t, manifest))
			default:
				results = append(results, Result{"tmpfs", "skipped", "no RAM disk support for " + o.OS})
			}
		}
		if o.Hygiene {
			if persistent {
				what := "systemd units"
				if o.OS == "macos" {
					what = "Spotlight indexing"
				}
				results = append(results, Result{"hygiene", "skipped", persistentReason(c, what)})
			} else {
				results = append(results, applyHygiene(ctx, x, o.OS, manifest))
			}
		}
		if o.Nosync != "off" {
			bins := o.CheckBins
			switch o.OS {
			case "linux":
				if bins == nil {
					bins = []string{"go", "docker"}
				}
				sc := staticCheck(bins)
				if seccompApplied {
					for i := range sc {
						// The exec filter does not reach containers, so docker gets no hint.
						if !strings.HasPrefix(sc[i].Reason, "docker: ") {
							sc[i].Reason += SeccompHint
						}
					}
				}
				results = append(results, sc...)
			case "macos":
				if bins == nil {
					bins = []string{"postgres", "mysqld", "redis-server", "python3", "node", "go"}
				}
				results = append(results, injectCheck(ctx, x, bins)...)
			}
		}
	} else if o.Seccomp == "file" {
		// No permit for this call: clear a stale permit of an earlier call.
		if _, err := exportVars(c, out, [][2]string{{"PIT_SECCOMP", ""}, {"PIT_SECCOMP_PROFILE", ""}}); err != nil {
			return results, err
		}
	}

	if o.NpmEnv == "quiet" {
		results = append(results, applyNpmEnv(c, os.Environ(), ManifestPath(c), out)...)
	}

	for i := range results {
		results[i].Reason = ci.Scrub(results[i].Reason, os.Getenv)
	}
	if err := Record(c, o, results); err != nil {
		return results, err
	}
	if o.Strict {
		for _, r := range results {
			// Strict fails on a failure, or on a skipped action that the user asked for.
			// The static check, the inject check and the fork guard never
			// fail a strict run.
			if r.Action == "static_check" || r.Action == "inject_check" || r.Action == "fork_guard" {
				continue
			}
			// A variable that the job sets already is not a failure.
			if r.Action == "npm_env" && r.Result == "skipped" {
				continue
			}
			if r.Result == "skipped" || r.Result == "failed" {
				return results, fmt.Errorf("%s %s: %s", r.Action, r.Result, r.Reason)
			}
		}
	}
	return results, nil
}

func persistentReason(c ci.Context, what string) string {
	why := "RUNNER_ENVIRONMENT is not github-hosted"
	if !c.InActions {
		why = "not in GitHub Actions"
	}
	return "persistent runner (" + why + "): no change to " + what + "; use --allow-persistent"
}

func kv(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

// Record appends one log record for each result to the results file, with
// the scope pit.undercut. A call with no profile (revert, exec) writes no
// profile and no run id.
func Record(c ci.Context, o Options, results []Result) error {
	now := uint64(time.Now().UnixNano())
	var logs []*logspb.LogRecord
	// Outside GitHub Actions, the results file lives after the job. A run id
	// lets pit summary show only the latest call. In GitHub Actions, one job
	// has one results folder, so the records have no run id.
	run := ""
	// A revert call has no profile and no run id: it must not hide the apply call.
	if !c.InActions && o.Profile != "" {
		run = strconv.FormatUint(now, 10)
	}
	for _, r := range results {
		sev, text := logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "INFO"
		switch {
		case r.Result == "failed":
			sev, text = logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "ERROR"
		case r.Action == "fork_guard" || r.Result == "skipped":
			sev, text = logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "WARN"
		}
		var attrs []*commonpb.KeyValue
		if o.Profile != "" { // a revert run has no profile
			attrs = append(attrs, kv(semconv.PitcrewUndercutProfile, o.Profile))
		}
		if run != "" {
			attrs = append(attrs, kv(semconv.PitcrewUndercutRun, run))
		}
		attrs = append(attrs,
			kv(semconv.PitcrewUndercutAction, r.Action),
			kv(semconv.PitcrewUndercutResult, r.Result),
			kv(semconv.PitcrewUndercutReason, r.Reason))
		logs = append(logs, &logspb.LogRecord{
			TimeUnixNano: now, ObservedTimeUnixNano: now,
			SeverityNumber: sev, SeverityText: text,
			EventName:  semconv.PitcrewUndercutEvent,
			Body:       &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: r.Action + ": " + r.Result}},
			Attributes: attrs,
		})
	}
	if len(results) == 0 {
		logs = append(logs, &logspb.LogRecord{
			TimeUnixNano: now, ObservedTimeUnixNano: now,
			SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_INFO, SeverityText: "INFO",
			EventName:  semconv.PitcrewUndercutEvent,
			Body:       &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "profile: " + o.Profile}},
			Attributes: []*commonpb.KeyValue{kv(semconv.PitcrewUndercutProfile, o.Profile)},
		})
		if run != "" {
			l := logs[len(logs)-1]
			l.Attributes = append(l.Attributes, kv(semconv.PitcrewUndercutRun, run))
		}
	}
	b := otlpout.Batch{
		Resource: otlpout.NewResource(c, o.Version),
		Scope:    "pit.undercut",
		Logs:     logs,
	}
	return otlpout.Append(ci.ResultsFile(c, os.Getenv), b)
}
