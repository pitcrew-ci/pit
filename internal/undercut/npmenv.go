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
	var failed []Result
	var ok [][2]string
	for _, v := range vars {
		if err := addChange(manifest, Change{Kind: changeEnv, Target: v[0], Value: v[1]}); err != nil {
			failed = append(failed, Result{a, "failed", err.Error()})
			continue
		}
		ok = append(ok, v)
	}
	results = append(results, failed...)
	if len(ok) == 0 {
		return results
	}
	printed, err := exportVars(c, out, ok)
	for _, v := range ok {
		switch {
		case err != nil:
			results = append(results, Result{a, "failed", err.Error()})
		case printed:
			results = append(results, Result{a, "applied", "set " + v[0] + "=" + v[1] + " (export lines printed)"})
		default:
			results = append(results, Result{a, "applied", "set " + v[0] + "=" + v[1]})
		}
	}
	return results
}
