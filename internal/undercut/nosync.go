// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/fetch"
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// hostOS is the operating system of this process. Tests change it.
var hostOS = runtime.GOOS

func applyNosync(ctx context.Context, c ci.Context, o Options, fsRoot string, out io.Writer) Result {
	// RUNNER_OS is empty outside GitHub Actions, so check the host too.
	if hostOS != "linux" || (c.OS != "" && !strings.EqualFold(c.OS, "linux")) {
		return Result{"nosync", "skipped", "libnosync works on Linux only"}
	}
	file := fmt.Sprintf("libnosync-%s-%s.so", DetectLibc(fsRoot), machine())
	path, err := fetch.Get(ctx, fetch.Tool{Repo: "libnosync", Tag: fetch.LibnosyncTag, File: file}, fetch.CacheDir(os.Getenv))
	if err != nil {
		return Result{"nosync", "failed", err.Error()}
	}
	if strings.ContainsAny(path, " :") {
		return Result{"nosync", "skipped", "the library path holds a space or a colon, so LD_PRELOAD cannot use it"}
	}
	preload := path
	if old := os.Getenv("LD_PRELOAD"); old != "" {
		preload = old
		if !hasField(old, path) {
			preload = path + " " + old
		}
	}
	// NOSYNC_DIR must be an absolute path: a job can run its processes in any folder.
	dir := filepath.Join(ci.ResultsDir(c, os.Getenv), "nosync")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return Result{"nosync", "failed", err.Error()}
	}
	vars := [][2]string{{"LD_PRELOAD", preload}, {"NOSYNC_MODE", o.Nosync}, {"NOSYNC_DIR", dir}}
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
		return Result{"nosync", "applied", "mode " + o.Nosync + ", " + file}
	}
	for _, v := range vars {
		fmt.Fprintf(out, "export %s=%s\n", v[0], shellQuote(v[1]))
	}
	return Result{"nosync", "applied", "mode " + o.Nosync + ", " + file + " (export lines printed)"}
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
