// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/undercut"
	"github.com/spf13/cobra"
)

func newUndercutExecCmd(version string) *cobra.Command {
	var inherit bool
	cmd := &cobra.Command{
		Use:   "exec [--inherit] -- COMMAND [ARGUMENT...]",
		Short: "Start one program with the no-sync library.",
		Long: `Start one program with the no-sync library.

pit reads the library path from PIT_NOSYNC_LIB, which pit undercut writes.
It inserts the library into the one program (LD_PRELOAD on Linux,
DYLD_INSERT_LIBRARIES on macOS), then pit replaces itself with the program.

On macOS, the library removes itself from DYLD_INSERT_LIBRARIES when it
loads. Thus only the program gets the library. A program that it starts with
exec, posix_spawn, system() or a shell runs without the library. A forked
child keeps the library. On macOS, pit does not insert the library into a
system program, a script with a system interpreter, an arm64e program or a
program with the hardened runtime.

When PIT_NOSYNC_LIB is not set (the durable profile, a pull request from a
fork) or the library is refused, pit starts the program without the library.

Exit codes: the exit code of the program; 127 when the program is not found;
126 when pit cannot start it; 2 when there is no command.`,
		Example: `  pit undercut exec -- postgres -D "$PGDATA"
  pit undercut exec --inherit -- "$(brew --prefix)/bin/python3" -m pytest
  go test -exec "pit undercut exec --" ./...`,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.MinimumNArgs(1)(cmd, args); err != nil {
				return usageErr(undercut.ErrNoCommand)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			c := ci.Detect(os.Getenv)
			osName := undercut.TargetOS(c, runtime.GOOS)
			x := undercut.OSExec{}
			inspect := func(p string) (undercut.Verdict, string) {
				return undercut.Inspect(cmd.Context(), x, p)
			}
			plan, err := undercut.PrepareExec(osName, args, os.Environ(), ci.ResultsDir(c, os.Getenv), inherit, exec.LookPath, inspect)
			switch {
			case errors.Is(err, undercut.ErrNoCommand):
				return usageErr(err)
			case errors.Is(err, undercut.ErrNotExecutable):
				return &ExitError{Code: 126, Err: err}
			case errors.Is(err, undercut.ErrNotFound):
				return &ExitError{Code: 127, Err: err}
			case err != nil:
				return &ExitError{Code: 126, Err: err}
			}
			errOut := cmd.ErrOrStderr()
			applied := false
			for _, r := range plan.Results {
				if r.Result == "applied" {
					applied = true
				}
			}
			if applied {
				old, set := os.LookupEnv("NOSYNC_INHERIT")
				switch {
				case set && !inherit:
					fmt.Fprintln(errOut, "pit undercut exec: warning: NOSYNC_INHERIT is set by hand")
				case set && inherit && osName == "macos" && old != "1":
					fmt.Fprintf(errOut, "pit undercut exec: note: NOSYNC_INHERIT=%s replaced by 1\n", old)
				}
				for _, kv := range plan.Env {
					if k, v, _ := strings.Cut(kv, "="); k == "NOSYNC_DIR" && v != "" {
						if err := os.MkdirAll(v, 0o750); err != nil {
							fmt.Fprintf(errOut, "pit undercut exec: warning: cannot make %s: %v\n", v, err)
						}
					}
				}
			}
			for i := range plan.Results {
				plan.Results[i].Reason = ci.Scrub(plan.Results[i].Reason, os.Getenv)
			}
			if err := undercut.Record(c, undercut.Options{Version: version}, plan.Results); err != nil {
				fmt.Fprintf(errOut, "pit undercut exec: warning: cannot write the results file: %v\n", err)
			}
			for _, r := range plan.Results {
				fmt.Fprintf(errOut, "pit undercut exec: %s: %s\n", r.Result, r.Reason)
			}
			if err := execve(plan.Path, plan.Argv, plan.Env); err != nil {
				err = fmt.Errorf("cannot start %s: %w", plan.Argv[0], err)
				// Best effort: the results file must not say only "applied".
				failed := []undercut.Result{{Action: "exec", Result: "failed", Reason: ci.Scrub(err.Error(), os.Getenv)}}
				_ = undercut.Record(c, undercut.Options{Version: version}, failed)
				return &ExitError{Code: 126, Err: err}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&inherit, "inherit", false, "macOS: keep the library for one more program, for a launcher such as the Homebrew python3")
	// The flags of pit end at the command name.
	cmd.Flags().SetInterspersed(false)
	return cmd
}
