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
	for i, ch := range m.Changes {
		if ch != (Change{Kind: "env", Target: npmNames[i], Value: "false"}) {
			t.Errorf("change %d: %+v", i, ch)
		}
	}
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

func TestRevertEnvEntryIsDropped(t *testing.T) {
	npmSetup(t)
	c := ci.Context{}
	if err := addChange(ManifestPath(c), Change{Kind: changeEnv, Target: "NPM_CONFIG_AUDIT", Value: "false"}); err != nil {
		t.Fatal(err)
	}
	res, err := Revert(context.Background(), c, "", &fakeExec{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Action != "revert_env" || res[0].Result != "skipped" {
		t.Fatalf("results: %+v", res)
	}
}
