// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"crypto/rand"
	"encoding/hex"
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

// NpmTokenVar holds a random token for each job where --npm-env quiet set
// a variable. Matrix legs of one run have the same job id (see jobID), but
// each leg has its own GITHUB_ENV. Thus a leg sees only its own token.
const NpmTokenVar = "PIT_NPM_ENV_TOKEN"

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
	byName := map[string]Result{}
	var vars [][2]string
	for _, v := range NpmQuietVars {
		if userSet(environ, v[0]) {
			byName[v[0]] = Result{a, "skipped", v[0] + ": the job sets it already; pit keeps that value"}
			continue
		}
		vars = append(vars, v)
	}
	// ordered gives the results in the order of NpmQuietVars.
	ordered := func() []Result {
		var res []Result
		for _, v := range NpmQuietVars {
			res = append(res, byName[v[0]])
		}
		return res
	}
	// The write is all or nothing. When a manifest write or the export
	// fails, pit takes back the entries that it wrote, so that no entry stays
	// for a variable that pit did not export.
	var added []Change
	fail := func(err error) []Result {
		msg := err.Error()
		for _, ch := range added {
			if rerr := removeChange(manifest, ch); rerr != nil {
				msg += "; could not take back the manifest entry for " + ch.Target + ": " + rerr.Error()
			}
		}
		for _, v := range vars {
			byName[v[0]] = Result{a, "failed", msg}
		}
		return ordered()
	}
	if len(vars) == 0 {
		return ordered()
	}
	// In GitHub Actions, each entry holds the token of this job. A new
	// token goes to GITHUB_ENV in the same write as the variables.
	token, export := "", vars
	if c.InActions {
		token = envValue(environ, NpmTokenVar)
		if token == "" {
			t, err := newToken()
			if err != nil {
				return fail(err)
			}
			token = t
			export = append(append([][2]string{}, vars...), [2]string{NpmTokenVar, token})
		}
	}
	for _, v := range vars {
		ch := Change{Kind: changeEnv, Target: v[0], Value: v[1], Job: jobID(c), Token: token}
		had := hasChange(manifest, ch)
		if err := addChange(manifest, ch); err != nil {
			return fail(err)
		}
		if !had {
			added = append(added, ch)
		}
	}
	printed, err := exportVars(c, out, export)
	if err != nil {
		return fail(err)
	}
	for _, v := range vars {
		reason := "set " + v[0] + "=" + v[1]
		if printed {
			reason += " (export lines printed)"
		}
		byName[v[0]] = Result{a, "applied", reason}
	}
	return ordered()
}

// newToken returns 16 random bytes as hexadecimal text.
func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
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
