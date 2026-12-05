// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/seccomp"
)

// SeccompHint ends the reason of a static_check result when the seccomp
// permit is set.
const SeccompHint = "; use pit undercut exec --seccomp -- COMMAND"

// SeccompPermit reports whether pit undercut exec --seccomp may install
// the host filter. The permit is PIT_SECCOMP=skip in env, which pit undercut
// --seccomp file writes after it checks the guards.
func SeccompPermit(osName, goarch string, env []string) (ok bool, reason string) {
	if osName != "linux" {
		return false, "the seccomp filter needs Linux"
	}
	if goarch != "amd64" && goarch != "arm64" {
		return false, "no seccomp filter for linux/" + goarch
	}
	if envValue(env, "PIT_SECCOMP") != "skip" {
		return false, "run pit undercut --seccomp file first"
	}
	return true, ""
}

// ExecSeccomp installs the no-sync filter for pit undercut exec --seccomp
// (spec 4.2 to 4.4). It calls install only when SeccompPermit gives the
// permit. The action of r is always "exec". stop is true only when the
// filter is installed but the probe fails: then the command must not start.
func ExecSeccomp(osName, goarch string, env []string, install func() (string, error)) (r Result, stop bool) {
	if ok, reason := SeccompPermit(osName, goarch, env); !ok {
		return Result{"exec", "skipped", "seccomp: " + reason}, false
	}
	mode, err := install()
	switch {
	case err == nil:
		return Result{"exec", "applied", "seccomp filter, " + seccomp.ArchName(goarch) + ", " + mode}, false
	case errors.Is(err, seccomp.ErrProbe):
		return Result{"exec", "failed", "seccomp: " + err.Error()}, true
	}
	// ErrUnsupported, ErrRefused or another error before the install: the
	// command starts without the filter. After a refusal, mode tells the
	// NO_NEW_PRIVS state, which stays for the command.
	reason := "seccomp: " + err.Error()
	if errors.Is(err, seccomp.ErrRefused) && mode == "no_new_privs" {
		reason += "; NO_NEW_PRIVS is set: set-user-ID programs fail"
	}
	return Result{"exec", "skipped", reason}, false
}

var dockerLine = regexp.MustCompile(`^[0-9]+\.[0-9]+`)

// applySeccomp writes the permit for the host filter and the seccomp
// profile file for containers. downgraded is true when the persistent
// runner rule changed the nosync mode from skip to count.
func applySeccomp(ctx context.Context, c ci.Context, o Options, x Exec, downgraded bool, out io.Writer) []Result {
	sec := seccompGuard(o, downgraded)
	var results []Result
	vars := [][2]string{{"PIT_SECCOMP", ""}, {"PIT_SECCOMP_PROFILE", ""}}
	if sec.Result == "applied" {
		vars[0][1] = "skip"
		prof, path := seccompProfile(ctx, c, o, x)
		if prof.Result == "applied" {
			vars[1][1] = path
		}
		results = []Result{sec, prof}
	} else {
		results = []Result{sec}
	}
	if _, err := exportVars(c, out, vars); err != nil {
		results[0] = Result{"seccomp", "failed", err.Error()}
		results = results[:1]
	}
	return results
}

// seccompGuard evaluates the guards 2 to 6 of the seccomp action.
func seccompGuard(o Options, downgraded bool) Result {
	switch {
	case o.OS != "linux":
		return Result{"seccomp", "skipped", "the seccomp filter needs Linux"}
	case runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64":
		return Result{"seccomp", "skipped", "no seccomp filter for linux/" + runtime.GOARCH}
	case o.Nosync == "off":
		return Result{"seccomp", "skipped", "--nosync off: this version has no filter without the library"}
	case o.Nosync == "count":
		r := "nosync mode count: the filter changes the times that count measures"
		if downgraded {
			r += "; use --allow-persistent"
		}
		return Result{"seccomp", "skipped", r}
	}
	return Result{"seccomp", "applied", "host filter permitted" + SeccompHint}
}

// seccompProfile makes the profile file for containers.
func seccompProfile(ctx context.Context, c ci.Context, o Options, x Exec) (Result, string) {
	res := func(r, reason string) (Result, string) {
		return Result{"seccomp_profile", r, reason}, ""
	}
	var def []byte
	how := ""
	if o.SeccompDefault != "" {
		b, err := os.ReadFile(o.SeccompDefault)
		if err != nil {
			return res("failed", err.Error())
		}
		def = b
		how = "from --seccomp-default, "
	} else {
		dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		raw, err := x.Output(dctx, "docker", "version", "--format", "{{.Server.Version}}")
		cancel()
		text := strings.TrimSpace(string(raw))
		if err != nil || text == "" || text[0] < '0' || text[0] > '9' {
			return res("skipped", "Docker does not answer; the host filter does not need Docker")
		}
		b, line, ok := seccomp.DefaultProfile(text)
		if !ok {
			line = dockerLine.FindString(text)
			if line == "" {
				line = text
			}
			return res("skipped", "no default profile for Docker "+line+" in this pit version; use --seccomp-default FILE")
		}
		def = b
		how = "Docker " + line + ", "
	}
	data, err := seccomp.Transform(def)
	if err != nil {
		return res("failed", err.Error())
	}
	dir := ci.ResultsDir(c, os.Getenv)
	path := filepath.Join(dir, "seccomp-nosync.json")
	if strings.ContainsAny(path, " \t") {
		return res("skipped", "the profile path holds a space, and --security-opt seccomp=PATH cannot use it: "+path)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return res("failed", err.Error())
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return res("failed", err.Error())
	}
	if err := os.Chmod(path, 0o644); err != nil {
		return res("failed", err.Error())
	}
	return Result{"seccomp_profile", "applied", how + path}, path
}
