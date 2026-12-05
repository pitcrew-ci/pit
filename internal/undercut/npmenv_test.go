// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
)

var npmNames = []string{"NPM_CONFIG_AUDIT", "NPM_CONFIG_FUND", "NPM_CONFIG_UPDATE_NOTIFIER", "NPM_CONFIG_PROGRESS"}

// npmSetup prepares the test folders and clears the quiet variables in the
// environment of the test. It returns the results folder and the env file.
func npmSetup(t *testing.T) (results, envf string) {
	t.Helper()
	results = setup(t, false)
	for _, n := range npmNames {
		t.Setenv(n, "")
		t.Setenv(strings.ToLower(n), "")
	}
	t.Setenv(NpmTokenVar, "")
	return results, filepath.Join(t.TempDir(), "github_env")
}

func npmResults(res []Result) (out []Result) {
	for _, r := range res {
		if r.Action == "npm_env" {
			out = append(out, r)
		}
	}
	return out
}

func npmLines(t *testing.T, envf string) []string {
	t.Helper()
	b, err := os.ReadFile(envf)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "NPM_CONFIG_") {
			lines = append(lines, l)
		}
	}
	return lines
}

func actionsCtx(envf string) ci.Context {
	return ci.Context{InActions: true, RunnerEnvironment: "github-hosted", EnvFile: envf}
}

func TestNpmEnvOffWritesNothing(t *testing.T) {
	_, envf := npmSetup(t)
	c := actionsCtx(envf)
	for _, o := range []Options{{Profile: "fast", Nosync: "off"}, {Profile: "fast", Nosync: "off", NpmEnv: "off"}} {
		res, err := Run(context.Background(), c, o, &fakeExec{}, t.TempDir(), &strings.Builder{})
		if err != nil {
			t.Fatal(err)
		}
		if n := npmResults(res); len(n) != 0 {
			t.Fatalf("results: %+v", n)
		}
		if l := npmLines(t, envf); len(l) != 0 {
			t.Fatalf("lines: %v", l)
		}
		if _, err := os.Stat(ManifestPath(c)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("manifest: %v", err)
		}
	}
}

func TestNpmEnvInActions(t *testing.T) {
	_, envf := npmSetup(t)
	c := actionsCtx(envf)
	res, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"NPM_CONFIG_AUDIT=false", "NPM_CONFIG_FUND=false", "NPM_CONFIG_UPDATE_NOTIFIER=false", "NPM_CONFIG_PROGRESS=false"}
	if got := npmLines(t, envf); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("lines: %v", got)
	}
	n := npmResults(res)
	if len(n) != 4 {
		t.Fatalf("results: %+v", res)
	}
	for i, r := range n {
		if r.Result != "applied" || r.Reason != "set "+npmNames[i]+"=false" {
			t.Errorf("result %d: %+v", i, r)
		}
	}
	m, err := readManifest(ManifestPath(c))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Changes) != 4 {
		t.Fatalf("manifest: %+v", m)
	}
	token := envToken(t, envf)
	if len(token) != 32 {
		t.Fatalf("token = %q", token)
	}
	for i, ch := range m.Changes {
		if ch != (Change{Kind: "env", Target: npmNames[i], Value: "false", Job: jobID(c), Token: token}) {
			t.Errorf("change %d: %+v", i, ch)
		}
	}
}

// envToken returns the value of the last NpmTokenVar line in the env file.
func envToken(t *testing.T, envf string) string {
	t.Helper()
	b, _ := os.ReadFile(envf)
	token := ""
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, NpmTokenVar+"="); ok {
			token = v
		}
	}
	return token
}

func TestNpmEnvOutsideActions(t *testing.T) {
	npmSetup(t)
	var sb strings.Builder
	res, err := Run(context.Background(), ci.Context{}, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet", AllowPersistent: true}, &fakeExec{}, t.TempDir(), &sb)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range npmNames {
		if !strings.Contains(sb.String(), "export "+n+"='false'\n") {
			t.Errorf("no export line for %s in %q", n, sb.String())
		}
	}
	n := npmResults(res)
	if len(n) != 4 {
		t.Fatalf("results: %+v", res)
	}
	for i, r := range n {
		if r.Reason != "set "+npmNames[i]+"=false (export lines printed)" {
			t.Errorf("reason %d: %q", i, r.Reason)
		}
	}
}

func TestNpmEnvKeepsUserValueAnyCase(t *testing.T) {
	_, envf := npmSetup(t)
	t.Setenv("npm_config_audit", "true")
	c := actionsCtx(envf)
	res, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range npmLines(t, envf) {
		if strings.HasPrefix(l, "NPM_CONFIG_AUDIT=") {
			t.Fatalf("line written: %s", l)
		}
	}
	applied, skipped := 0, 0
	for _, r := range npmResults(res) {
		switch r.Result {
		case "skipped":
			skipped++
			if r.Reason != "NPM_CONFIG_AUDIT: the job sets it already; pit keeps that value" {
				t.Errorf("reason: %q", r.Reason)
			}
		case "applied":
			applied++
		}
	}
	if applied != 3 || skipped != 1 {
		t.Fatalf("applied %d, skipped %d", applied, skipped)
	}
	m, err := readManifest(ManifestPath(c))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Changes) != 3 {
		t.Fatalf("manifest: %+v", m)
	}
	for _, ch := range m.Changes {
		if ch.Target == "NPM_CONFIG_AUDIT" {
			t.Fatalf("manifest has %+v", ch)
		}
	}
}

func TestNpmEnvEmptyValueIsNotSet(t *testing.T) {
	_, envf := npmSetup(t)
	t.Setenv("NPM_CONFIG_FUND", "")
	if _, err := Run(context.Background(), actionsCtx(envf), Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range npmLines(t, envf) {
		found = found || l == "NPM_CONFIG_FUND=false"
	}
	if !found {
		t.Fatalf("lines: %v", npmLines(t, envf))
	}
}

func TestNpmEnvDurableAndForkGuard(t *testing.T) {
	_, envf := npmSetup(t)
	c := actionsCtx(envf)
	res, err := Run(context.Background(), c, Options{Profile: "durable", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if n := npmResults(res); len(n) != 4 || n[0].Result != "applied" {
		t.Fatalf("durable: %+v", res)
	}
	_, envf2 := npmSetup(t)
	cf := actionsCtx(envf2)
	cf.EventName, cf.EventPath, cf.Repository = "pull_request", writeEvent(t, "evil/r", "org/r"), "org/r"
	res, err = Run(context.Background(), cf, Options{Profile: "fast", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	guard := 0
	for _, r := range res {
		if r.Action == "fork_guard" && r.Result == "applied" {
			guard++
		}
	}
	n := npmResults(res)
	if guard != 1 || len(n) != 4 {
		t.Fatalf("fork: %+v", res)
	}
	for _, r := range n {
		if r.Result != "applied" {
			t.Errorf("result: %+v", r)
		}
	}
}

func TestNpmEnvPersistentRunner(t *testing.T) {
	npmSetup(t)
	var sb strings.Builder
	res, err := Run(context.Background(), ci.Context{}, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &sb)
	if err != nil {
		t.Fatal(err)
	}
	n := npmResults(res)
	if len(n) != 4 {
		t.Fatalf("results: %+v", res)
	}
	for _, r := range n {
		if r.Result != "applied" || strings.Contains(r.Reason, "persistent runner") {
			t.Errorf("result: %+v", r)
		}
	}
}

func TestNpmEnvStrictIgnoresUserValue(t *testing.T) {
	_, envf := npmSetup(t)
	t.Setenv("NPM_CONFIG_PROGRESS", "true")
	res, err := Run(context.Background(), actionsCtx(envf), Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet", Strict: true}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatalf("err = %v, results %+v", err, res)
	}
}

func TestNpmEnvStrictFailsOnWriteError(t *testing.T) {
	npmSetup(t)
	c := actionsCtx(filepath.Join(t.TempDir(), "no-such-dir", "github_env"))
	res, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet", Strict: true}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err == nil {
		t.Fatalf("no error, results %+v", res)
	}
	n := npmResults(res)
	if len(n) != 4 || n[0].Result != "failed" {
		t.Fatalf("results: %+v", n)
	}
	// The write is all or nothing: no entry stays for a variable that pit did not export.
	if _, err := os.Stat(ManifestPath(c)); !errors.Is(err, os.ErrNotExist) {
		m, _ := readManifest(ManifestPath(c))
		t.Fatalf("manifest stays: %+v", m)
	}
}

func TestNpmEnvRecorded(t *testing.T) {
	results, envf := npmSetup(t)
	if _, err := Run(context.Background(), actionsCtx(envf), Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	bs, bad, err := otlpout.ReadFile(filepath.Join(results, "results.otlp.jsonl"))
	if err != nil || bad != 0 {
		t.Fatal(err, bad)
	}
	n := 0
	for _, b := range bs {
		for _, l := range b.Logs {
			for _, a := range l.Attributes {
				if a.Key == "pitcrew.undercut.action" && a.Value.GetStringValue() == "npm_env" {
					n++
				}
			}
		}
	}
	if n != 4 {
		t.Fatalf("records: %d", n)
	}
}

// applyQuiet runs the quiet apply and sets the four variables in the test
// environment to false, as the next step of a job sees them.
func applyQuiet(t *testing.T, c ci.Context) {
	t.Helper()
	if _, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	for _, n := range npmNames {
		t.Setenv(n, "false")
	}
	t.Setenv(NpmTokenVar, envToken(t, c.EnvFile))
}

func revertEnvResults(res []Result) (out []Result) {
	for _, r := range res {
		if r.Action == "revert_env" {
			out = append(out, r)
		}
	}
	return out
}

func envChanges(t *testing.T, c ci.Context) (n int) {
	t.Helper()
	m, err := readManifest(ManifestPath(c))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, ch := range m.Changes {
		if ch.Kind == changeEnv {
			n++
		}
	}
	return n
}

func TestRevertEnvInActions(t *testing.T) {
	_, envf := npmSetup(t)
	c := actionsCtx(envf)
	applyQuiet(t, c)
	res, err := Revert(context.Background(), c, "", &fakeExec{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	r := revertEnvResults(res)
	if len(r) != 4 {
		t.Fatalf("results: %+v", res)
	}
	// Revert runs the newest entry first.
	for i, x := range r {
		if want := npmNames[len(npmNames)-1-i]; x.Result != "applied" || x.Reason != "cleared "+want {
			t.Errorf("result %d: %+v", i, x)
		}
	}
	b, _ := os.ReadFile(envf)
	for _, n := range npmNames {
		if !strings.Contains(string(b), "\n"+n+"=\n") {
			t.Errorf("no empty line for %s in %q", n, b)
		}
	}
	if envChanges(t, c) != 0 {
		t.Fatal("env entries stay")
	}
}

func TestRevertEnvOutsideActions(t *testing.T) {
	npmSetup(t)
	c := ci.Context{}
	if _, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet", AllowPersistent: true}, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	for _, n := range npmNames {
		t.Setenv(n, "false")
	}
	var sb strings.Builder
	if _, err := Revert(context.Background(), c, "", &fakeExec{}, &sb); err != nil {
		t.Fatal(err)
	}
	for _, n := range npmNames {
		if !strings.Contains(sb.String(), "unset "+n+"\n") {
			t.Errorf("no unset line for %s in %q", n, sb.String())
		}
	}
}

func TestRevertEnvKeepsChangedValue(t *testing.T) {
	_, envf := npmSetup(t)
	c := actionsCtx(envf)
	if err := addChange(ManifestPath(c), Change{Kind: changeEnv, Target: "NPM_CONFIG_FUND", Value: "false", Job: jobID(c), Token: "t1"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(NpmTokenVar, "t1")
	t.Setenv("NPM_CONFIG_FUND", "true")
	res, err := Revert(context.Background(), c, "", &fakeExec{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	r := revertEnvResults(res)
	if len(r) != 1 || r[0].Result != "skipped" || r[0].Reason != "NPM_CONFIG_FUND has a value that pit did not set; pit keeps it" {
		t.Fatalf("results: %+v", res)
	}
	if b, _ := os.ReadFile(envf); len(b) != 0 {
		t.Fatalf("env file: %q", b)
	}
	if envChanges(t, c) != 0 {
		t.Fatal("entry stays")
	}
}

func TestRevertEnvUnknownName(t *testing.T) {
	_, envf := npmSetup(t)
	c := actionsCtx(envf)
	t.Setenv("LD_PRELOAD", "false")
	if err := addChange(ManifestPath(c), Change{Kind: changeEnv, Target: "LD_PRELOAD", Value: "false"}); err != nil {
		t.Fatal(err)
	}
	res, err := Revert(context.Background(), c, "", &fakeExec{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	r := revertEnvResults(res)
	if len(r) != 1 || r[0].Result != "skipped" || r[0].Reason != "entry dropped: LD_PRELOAD is not a variable that pit sets" {
		t.Fatalf("results: %+v", res)
	}
	if b, _ := os.ReadFile(envf); len(b) != 0 {
		t.Fatalf("env file: %q", b)
	}
	if envChanges(t, c) != 0 {
		t.Fatal("entry stays")
	}
}

func TestNpmEnvSecondCall(t *testing.T) {
	_, envf := npmSetup(t)
	c := actionsCtx(envf)
	applyQuiet(t, c)
	res, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	n := npmResults(res)
	if len(n) != 4 {
		t.Fatalf("results: %+v", n)
	}
	for _, r := range n {
		if r.Result != "skipped" {
			t.Errorf("result: %+v", r)
		}
	}
	if envChanges(t, c) != 4 {
		t.Fatalf("env entries: %d", envChanges(t, c))
	}
	rv, err := Revert(context.Background(), c, "", &fakeExec{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	applied := 0
	for _, r := range revertEnvResults(rv) {
		if r.Result == "applied" {
			applied++
		}
	}
	if applied != 4 {
		t.Fatalf("revert: %+v", rv)
	}
}

func jobCtx(envf, run, job string) ci.Context {
	c := actionsCtx(envf)
	c.RunID, c.RunAttempt, c.Job = run, "1", job
	return c
}

func TestRevertEnvOtherJobKeepsUserValue(t *testing.T) {
	_, envf := npmSetup(t)
	// Job 1 applies and ends with no revert. The manifest outlives the job.
	c1 := jobCtx(envf, "1", "build")
	if _, err := Run(context.Background(), c1, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envf, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Job 2 sets the value itself and reverts.
	c2 := jobCtx(envf, "2", "build")
	t.Setenv("NPM_CONFIG_AUDIT", "false")
	res, err := Revert(context.Background(), c2, "", &fakeExec{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(envf); len(b) != 0 {
		t.Fatalf("env file: %q", b)
	}
	for _, r := range revertEnvResults(res) {
		if r.Result != "skipped" || !strings.Contains(r.Reason, "belongs to another job") {
			t.Errorf("result: %+v", r)
		}
	}
	if len(revertEnvResults(res)) != 4 || envChanges(t, c2) != 0 {
		t.Fatalf("results: %+v, entries %d", res, envChanges(t, c2))
	}
}

// Matrix legs of one run have the same job id. On a persistent runner, a
// later leg must not clear a value that it set itself.
func TestRevertEnvOtherMatrixLegKeepsUserValue(t *testing.T) {
	_, envf := npmSetup(t)
	// Leg 1 applies and ends with no revert. The manifest outlives the leg.
	c := jobCtx(envf, "1", "test")
	if _, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envf, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Leg 2 has the same job id and no token. It sets the value itself and
	// reverts.
	t.Setenv("NPM_CONFIG_AUDIT", "false")
	res, err := Revert(context.Background(), c, "", &fakeExec{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(envf); len(b) != 0 {
		t.Fatalf("env file: %q", b)
	}
	for _, r := range revertEnvResults(res) {
		if r.Result != "skipped" || !strings.Contains(r.Reason, noTokenReason) {
			t.Errorf("result: %+v", r)
		}
	}
	if len(revertEnvResults(res)) != 4 || envChanges(t, c) != 0 {
		t.Fatalf("results: %+v, entries %d", res, envChanges(t, c))
	}
}

// An entry of pit 0.4.2 has no token. When the process has no token
// either, revert must keep the value of the user.
func TestRevertEnvOldEntryKeepsUserValue(t *testing.T) {
	for _, unset := range []bool{false, true} {
		_, envf := npmSetup(t)
		c := jobCtx(envf, "1", "test")
		if unset {
			os.Unsetenv(NpmTokenVar)
		}
		if err := addChange(ManifestPath(c), Change{Kind: changeEnv, Target: "NPM_CONFIG_AUDIT", Value: "false", Job: jobID(c)}); err != nil {
			t.Fatal(err)
		}
		t.Setenv("NPM_CONFIG_AUDIT", "false")
		res, err := Revert(context.Background(), c, "", &fakeExec{}, &strings.Builder{})
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(envf); len(b) != 0 {
			t.Fatalf("unset %v: env file: %q", unset, b)
		}
		r := revertEnvResults(res)
		if len(r) != 1 || r[0].Result != "skipped" || !strings.HasPrefix(r[0].Reason, "entry dropped: ") {
			t.Fatalf("unset %v: results: %+v", unset, res)
		}
		if envChanges(t, c) != 0 {
			t.Fatalf("unset %v: entry stays", unset)
		}
	}
}

const noTokenReason = "this environment has no " + NpmTokenVar + ", so pit cannot tell that the entry belongs to this job; pit keeps the value"

// A leg with its own token drops the entry of another leg as an entry of
// another job.
func TestRevertEnvOtherLegToken(t *testing.T) {
	_, envf := npmSetup(t)
	c := jobCtx(envf, "1", "test")
	if err := addChange(ManifestPath(c), Change{Kind: changeEnv, Target: "NPM_CONFIG_AUDIT", Value: "false", Job: jobID(c), Token: "t1"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(NpmTokenVar, "t2")
	t.Setenv("NPM_CONFIG_AUDIT", "false")
	res, err := Revert(context.Background(), c, "", &fakeExec{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	r := revertEnvResults(res)
	if len(r) != 1 || r[0].Reason != "entry dropped: NPM_CONFIG_AUDIT belongs to another job; pit keeps the value" {
		t.Fatalf("results: %+v", res)
	}
}

// A revert in the step that ran the apply has no token in its process
// environment. The reason must not name another job.
func TestRevertEnvSameStepReason(t *testing.T) {
	_, envf := npmSetup(t)
	c := jobCtx(envf, "1", "test")
	if _, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	res, err := Revert(context.Background(), c, "", &fakeExec{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	r := revertEnvResults(res)
	if len(r) != 4 {
		t.Fatalf("results: %+v", res)
	}
	// Revert runs the newest entry first.
	for i, x := range r {
		want := "entry dropped: " + npmNames[len(npmNames)-1-i] + ": " + noTokenReason
		if x.Result != "skipped" || x.Reason != want {
			t.Errorf("result %d: %+v, want %q", i, x, want)
		}
	}
}

// An entry with no token comes from an older pit version.
func TestRevertEnvOldEntryReason(t *testing.T) {
	_, envf := npmSetup(t)
	c := jobCtx(envf, "1", "test")
	if err := addChange(ManifestPath(c), Change{Kind: changeEnv, Target: "NPM_CONFIG_AUDIT", Value: "false", Job: jobID(c)}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(NpmTokenVar, "t2")
	t.Setenv("NPM_CONFIG_AUDIT", "false")
	res, err := Revert(context.Background(), c, "", &fakeExec{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	r := revertEnvResults(res)
	if len(r) != 1 || r[0].Reason != "entry dropped: NPM_CONFIG_AUDIT has no token (an older pit version wrote it); pit keeps the value" {
		t.Fatalf("results: %+v", res)
	}
}

// A second apply in the same job keeps the token of the first apply.
func TestNpmEnvKeepsToken(t *testing.T) {
	_, envf := npmSetup(t)
	c := actionsCtx(envf)
	t.Setenv(NpmTokenVar, "t1")
	if _, err := Run(context.Background(), c, Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if got := envToken(t, envf); got != "" {
		t.Fatalf("token written again: %q", got)
	}
	m, err := readManifest(ManifestPath(c))
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range m.Changes {
		if ch.Token != "t1" {
			t.Errorf("change: %+v", ch)
		}
	}
}

func TestRevertEnvSameJob(t *testing.T) {
	_, envf := npmSetup(t)
	c := jobCtx(envf, "7", "build")
	applyQuiet(t, c)
	res, err := Revert(context.Background(), c, "", &fakeExec{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range revertEnvResults(res) {
		if r.Result != "applied" {
			t.Errorf("result: %+v", r)
		}
	}
}

func TestRevertEnvNotSet(t *testing.T) {
	_, envf := npmSetup(t)
	c := actionsCtx(envf)
	if err := addChange(ManifestPath(c), Change{Kind: changeEnv, Target: "NPM_CONFIG_FUND", Value: "false", Job: jobID(c), Token: "t1"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(NpmTokenVar, "t1")
	res, err := Revert(context.Background(), c, "", &fakeExec{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	r := revertEnvResults(res)
	if len(r) != 1 || r[0].Result != "skipped" || r[0].Reason != "NPM_CONFIG_FUND is not set in this environment; pit keeps it as it is" {
		t.Fatalf("results: %+v", res)
	}
}

func TestNpmEnvResultsInListOrder(t *testing.T) {
	_, envf := npmSetup(t)
	t.Setenv("NPM_CONFIG_FUND", "true")
	res, err := Run(context.Background(), actionsCtx(envf), Options{Profile: "fast", Nosync: "off", NpmEnv: "quiet"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	n := npmResults(res)
	if len(n) != 4 {
		t.Fatalf("results: %+v", n)
	}
	for i, r := range n {
		if !strings.Contains(r.Reason, npmNames[i]) {
			t.Errorf("result %d out of order: %+v", i, r)
		}
	}
}
