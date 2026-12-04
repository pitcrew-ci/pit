// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/fetch"
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// execHint ends the reason of an applied nosync result on macOS.
const execHint = "; start one program with: pit undercut exec -- COMMAND"

// applyNosync downloads libnosync and writes the variables for it. On Linux
// the variables are LD_PRELOAD, NOSYNC_MODE, NOSYNC_DIR and PIT_NOSYNC_LIB.
// On macOS pit never writes DYLD_INSERT_LIBRARIES: the variables are
// PIT_NOSYNC_LIB, NOSYNC_MODE and NOSYNC_DIR, and only pit undercut exec
// inserts the library into one program. On macOS the load self-test must
// pass before pit writes a variable.
func applyNosync(ctx context.Context, c ci.Context, o Options, x Exec, fsRoot string, out io.Writer) Result {
	libc := ""
	if o.OS == "linux" {
		libc = DetectLibc(fsRoot)
	}
	file, ok := LibraryFile(o.OS, libc, runtime.GOARCH)
	if !ok {
		what := o.OS
		if o.OS == "linux" {
			what += "/" + runtime.GOARCH
		}
		return Result{"nosync", "skipped", "libnosync has no build for " + what}
	}
	path, err := fetch.Get(ctx, fetch.Tool{Repo: "libnosync", Tag: fetch.LibnosyncTag, File: file}, fetch.CacheDir(os.Getenv))
	if err != nil {
		return Result{"nosync", "failed", err.Error()}
	}
	// LD_PRELOAD splits at a space or a colon. DYLD_INSERT_LIBRARIES splits
	// at a colon only.
	if o.OS == "macos" {
		if strings.Contains(path, ":") {
			return Result{"nosync", "skipped", "the library path holds a colon, so DYLD_INSERT_LIBRARIES cannot use it"}
		}
	} else if strings.ContainsAny(path, " :") {
		return Result{"nosync", "skipped", "the library path holds a space or a colon, so LD_PRELOAD cannot use it"}
	}
	results := ci.ResultsDir(c, os.Getenv)
	if o.OS == "macos" {
		self, err := os.Executable()
		if err != nil {
			return Result{"nosync", "skipped", "cannot find the pit program for the load self-test: " + err.Error()}
		}
		if ok, reason := SelfTest(ctx, x, self, path, filepath.Join(results, "nosync-selftest"), os.Environ()); !ok {
			return Result{"nosync", "skipped", reason}
		}
	}
	// This value is the same as ci.NosyncDir without the variable NOSYNC_DIR:
	// the exported value replaces an old NOSYNC_DIR. It is an absolute path,
	// because a job can run its processes in any folder.
	dir := filepath.Join(results, "nosync")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return Result{"nosync", "failed", err.Error()}
	}
	if !c.InActions {
		clearOldRecords(dir)
	}
	var vars [][2]string
	hint := ""
	if o.OS == "macos" {
		vars = [][2]string{{"PIT_NOSYNC_LIB", path}, {"NOSYNC_MODE", o.Nosync}, {"NOSYNC_DIR", dir}}
		hint = execHint
	} else {
		preload := path
		if old := os.Getenv("LD_PRELOAD"); old != "" {
			preload = old
			if !hasField(old, path) {
				preload = path + " " + old
			}
		}
		vars = [][2]string{{"LD_PRELOAD", preload}, {"NOSYNC_MODE", o.Nosync}, {"NOSYNC_DIR", dir}, {"PIT_NOSYNC_LIB", path}}
	}
	if c.InActions && c.EnvFile != "" {
		f, err := os.OpenFile(c.EnvFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return Result{"nosync", "failed", err.Error()}
		}
		defer f.Close()
		for _, v := range vars {
			if _, err := fmt.Fprintf(f, "%s=%s\n", v[0], v[1]); err != nil {
				return Result{"nosync", "failed", err.Error()}
			}
		}
		return Result{"nosync", "applied", "mode " + o.Nosync + ", " + file + hint}
	}
	for _, v := range vars {
		fmt.Fprintf(out, "export %s=%s\n", v[0], shellQuote(v[1]))
	}
	return Result{"nosync", "applied", "mode " + o.Nosync + ", " + file + " (export lines printed)" + hint}
}

// clearOldRecords removes the record files and the .last-convert file of an
// earlier undercut call, so that pit summary shows only the new call. It
// removes only the files that pit and libnosync create. It keeps all other files.
func clearOldRecords(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		n := e.Name()
		if e.Type().IsRegular() && (n == ".last-convert" || recName.MatchString(n)) {
			os.Remove(filepath.Join(dir, n))
		}
	}
}

// recName matches the name of a libnosync record file: PID-number.rec.
var recName = regexp.MustCompile(`^[0-9]+-[0-9]+\.rec$`)

// hasEntry reports whether a preload value already holds path. A
// DYLD_INSERT_LIBRARIES value (macos) splits at a colon only; an LD_PRELOAD
// value splits at a space or a colon.
func hasEntry(value, path, osName string) bool {
	if osName == "macos" {
		for _, f := range strings.Split(value, ":") {
			if f == path {
				return true
			}
		}
		return false
	}
	return hasField(value, path)
}

// hasField reports whether the LD_PRELOAD value already holds path.
func hasField(value, path string) bool {
	for _, f := range strings.FieldsFunc(value, func(r rune) bool { return r == ' ' || r == ':' }) {
		if f == path {
			return true
		}
	}
	return false
}
