// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"io"
	"strings"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// NpmQuietVars are the npm variables that --npm-env quiet sets. Each one
// turns off a network request or a line of output of npm ci and npm install.
var NpmQuietVars = [][2]string{
	{"NPM_CONFIG_AUDIT", "false"},
	{"NPM_CONFIG_FUND", "false"},
	{"NPM_CONFIG_UPDATE_NOTIFIER", "false"},
	{"NPM_CONFIG_PROGRESS", "false"},
}

// userSet reports whether environ (a list of NAME=VALUE entries) holds the
// variable name with a value that is not empty. It ignores the letter case
// of the name. An empty value counts as not set.
func userSet(environ []string, name string) bool {
	for _, e := range environ {
		k, v, ok := strings.Cut(e, "=")
		if ok && v != "" && strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// applyNpmEnv gives the quiet variables of npm to the next steps of the job.
// It keeps a variable that the job sets already. It records each change in
// the manifest before the write, and it writes all new variables in one call.
// The write is all or nothing: after a failure, no new manifest entry stays.
// It gives one result for each variable.
func applyNpmEnv(c ci.Context, environ []string, manifest string, out io.Writer) []Result {
	const a = "npm_env"
	var results []Result
	var vars [][2]string
	for _, v := range NpmQuietVars {
		if userSet(environ, v[0]) {
			results = append(results, Result{a, "skipped", v[0] + ": the job sets it already; pit keeps that value"})
			continue
		}
		vars = append(vars, v)
	}
	// The write is all or nothing. When a manifest write or the export
	// fails, pit takes back the entries that it wrote, so that no entry stays
	// for a variable that pit did not export.
	var added []Change
	rollback := func() {
		for _, ch := range added {
			removeChange(manifest, ch)
		}
	}
	fail := func(err error) []Result {
		rollback()
		for range vars {
			results = append(results, Result{a, "failed", err.Error()})
		}
		return results
	}
	for _, v := range vars {
		ch := Change{Kind: changeEnv, Target: v[0], Value: v[1]}
		had := hasChange(manifest, ch)
		if err := addChange(manifest, ch); err != nil {
			return fail(err)
		}
		if !had {
			added = append(added, ch)
		}
	}
	if len(vars) == 0 {
		return results
	}
	printed, err := exportVars(c, out, vars)
	if err != nil {
		return fail(err)
	}
	for _, v := range vars {
		reason := "set " + v[0] + "=" + v[1]
		if printed {
			reason += " (export lines printed)"
		}
		results = append(results, Result{a, "applied", reason})
	}
	return results
}

// hasChange reports whether the manifest holds the change already.
func hasChange(path string, ch Change) bool {
	m, err := readManifest(path)
	if err != nil {
		return false
	}
	for _, old := range m.Changes {
		if old == ch {
			return true
		}
	}
	return false
}
