// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/undercut"
	"github.com/spf13/cobra"
)

const stableMtimeAction = "stable_mtime"

func newUndercutStableMtimeCmd(version string) *cobra.Command {
	var (
		mode   string
		strict bool
	)
	cmd := &cobra.Command{
		Use:   "stable-mtime [DIR]",
		Short: "Set a stable modification time on each file of a checkout.",
		Long: `Set a stable modification time on each file of a checkout.

go test records the size and the modification time of each file that a test
opens. A new checkout gives each file a new time, so go test runs the
packages again. With stable times, go test uses its cache. Run this command
after the checkout and before go test.

--time blob (default): each file that git tracks gets 2000-01-01 plus a
number of seconds from its git blob id. A file with new content gets a new
time. A file that git does not track keeps its time. pit reads the ids with
one "git ls-files -s -z" call. It reads no file content. The time comes
from the committed content, so run the command directly after the checkout,
before a step changes tracked files.

--time fixed: each file gets 2000-01-01. WARNING: go test can report an old
result when a test data file changes and keeps its size.

Each folder gets 2000-01-01. pit does not go into a .git folder. DIR is
GITHUB_WORKSPACE by default, and the current folder when that variable is
empty. There is no revert: a new checkout gives new times.

Exit codes: 0 for success and for a skip; 1 for a failure, and for a skip
with --strict; 2 for a usage error.`,
		Example: `  pit undercut stable-mtime
  pit undercut stable-mtime --time fixed ./src`,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.MaximumNArgs(1)(cmd, args); err != nil {
				return usageErr(err)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if mode != "blob" && mode != "fixed" {
				return usageErr(fmt.Errorf("--time must be blob or fixed"))
			}
			dir := os.Getenv("GITHUB_WORKSPACE")
			if len(args) == 1 {
				dir = args[0]
			}
			if dir == "" {
				dir = "."
			}
			errOut := cmd.ErrOrStderr()
			if mode == "fixed" {
				fmt.Fprintln(errOut, "pit undercut: "+stableMtimeAction+" warning: --time fixed can give an old go test result when a test data file changes and keeps its size; use --time blob")
			}
			st, err := undercut.StableMtime(cmd.Context(), dir, mode, undercut.GitLsFiles)
			res := undercut.Result{Action: stableMtimeAction}
			skipped := false
			switch {
			case err == nil:
				res.Result = "applied"
				res.Reason = fmt.Sprintf("%s: %d files and %d folders in %d ms", mode, st.Files, st.Dirs, st.Elapsed.Milliseconds())
				if st.Errors > 0 {
					res.Reason += fmt.Sprintf("; %d not changed (%s)", st.Errors, st.FirstError)
				}
			case errors.Is(err, undercut.ErrEmptyDir):
				res.Result, skipped = "skipped", true
				res.Reason = dir + " is empty; run this step after the checkout"
			case errors.Is(err, undercut.ErrNotGit):
				res.Result, skipped = "skipped", true
				res.Reason = "blob mode needs a git work tree: " + strings.TrimPrefix(err.Error(), undercut.ErrNotGit.Error()+": ")
			default:
				res.Result = "failed"
				res.Reason = err.Error()
			}
			res.Reason = ci.Scrub(res.Reason, os.Getenv)
			c := ci.Detect(os.Getenv)
			if rerr := undercut.Record(c, undercut.Options{Version: version}, []undercut.Result{res}); rerr != nil {
				fmt.Fprintf(errOut, "pit undercut: warning: cannot write the results file: %v\n", rerr)
			}
			fmt.Fprintf(errOut, "pit undercut: %s %s: %s\n", res.Action, res.Result, res.Reason)
			switch {
			case res.Result == "failed":
				return &ExitError{Code: 1, Err: errors.New(res.Reason), Silent: true}
			case skipped && strict:
				return &ExitError{Code: 1, Err: errors.New(res.Reason), Silent: true}
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&mode, "time", "blob", "blob or fixed")
	f.BoolVar(&strict, "strict", false, "exit 1 when the command skips")
	return cmd
}
