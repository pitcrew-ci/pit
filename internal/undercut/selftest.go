// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/pitcrew-ci/pit/internal/nosyncrec"
)

// selfTestTimeout is the longest time that the self-test child can run.
// Tests change it.
var selfTestTimeout = 30 * time.Second

// SelfTest is the load self-test of the macOS library. It starts
// "<self> undercut selftest <dir>" with the library inserted, in count mode,
// with the records in dir. The child writes a file, calls Sync, and starts
// /bin/sh. ok is true when the child exits with code 0, a record in dir
// counts one fullfsync call or more, and the child prints "child 0". Else
// reason tells which step failed. SelfTest deletes dir in each case.
func SelfTest(ctx context.Context, x Exec, self, lib, dir string, env []string) (ok bool, reason string) {
	// Old records must not count.
	_ = os.RemoveAll(dir)
	defer os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return false, "cannot make the self-test folder: " + err.Error()
	}
	var childEnv []string
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "DYLD_INSERT_LIBRARIES", "NOSYNC_MODE", "NOSYNC_DIR", "NOSYNC_INHERIT":
			continue
		}
		childEnv = append(childEnv, kv)
	}
	childEnv = append(childEnv, "DYLD_INSERT_LIBRARIES="+lib, "NOSYNC_MODE=count", "NOSYNC_DIR="+dir)

	ctx, cancel := context.WithTimeout(ctx, selfTestTimeout)
	defer cancel()
	out, code, err := x.OutputEnv(ctx, childEnv, self, "undercut", "selftest", dir)
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return false, "the load self-test timed out after " + selfTestTimeout.String()
	case err != nil:
		return false, "cannot start the load self-test: " + err.Error()
	case code == -1:
		return false, "the library does not load on this host (stopped by a signal)"
	case code != 0:
		return false, fmt.Sprintf("the library does not load on this host (exit %d)", code)
	}

	recs, _, err := nosyncrec.ParseDir(dir)
	counted := false
	if err == nil {
		for _, r := range recs {
			if r.Calls["fullfsync"] >= 1 {
				counted = true
				break
			}
		}
	}
	if !counted {
		return false, "the library loads but counts no call"
	}

	child := "no child line"
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "child ") {
			child = line
			break
		}
	}
	if child != "child 0" {
		return false, "a system program stops when it inherits the library (" + child + ")"
	}
	return true, ""
}
