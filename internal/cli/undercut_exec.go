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
	"github.com/pitcrew-ci/pit/internal/seccomp"
	"github.com/pitcrew-ci/pit/internal/undercut"
	"github.com/spf13/cobra"
)

func newUndercutExecCmd(version string) *cobra.Command {
	var inherit, withSeccomp bool
	cmd := &cobra.Command{
		Use:   "exec [--inherit] [--seccomp] -- COMMAND [ARGUMENT...]",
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

With --seccomp on Linux, pit also installs the no-sync seccomp filter before
it starts the program. The filter makes fsync, fdatasync, syncfs, sync,
sync_file_range and msync return 0 with no work. pit installs the filter
only when PIT_SECCOMP=skip is set, which pit undercut --seccomp file writes.
Without this permit, pit starts the program without the filter. The program
and each child of it keep the filter, also after exec. No process can remove
it. Put the filter around the test command only.

The filter has two modes. As root, the mode is root, and sudo works in the
tree. Else pit sets NO_NEW_PRIVS, and the mode is no_new_privs. When a parent
set NO_NEW_PRIVS before, the mode is no_new_privs also for root. In the mode
no_new_privs, sudo, su and other set-user-ID programs in the tree fail.
To get the mode root, use
sudo --preserve-env=PIT_DIR,PIT_NOSYNC_LIB,PIT_SECCOMP,PIT_SECCOMP_PROFILE,NOSYNC_MODE,NOSYNC_DIR,NOSYNC_INHERIT,LD_PRELOAD pit undercut exec --seccomp -- COMMAND.
sudo-rs (ubuntu-26.04) ignores sudo -E.
When the kernel refuses the filter, pit starts the program without it. pit
cannot clear NO_NEW_PRIVS. When the flag is set after the refusal, pit says
so in the result. When the filter is installed but fsync(-1) does not return 0, pit does not start
the program.

Exit codes: the exit code of the program; 127 when the program is not found;
126 when pit cannot start it; 2 when there is no command.`,
		Example: `  pit undercut exec -- postgres -D "$PGDATA"
  pit undercut exec --inherit -- "$(brew --prefix)/bin/python3" -m pytest
  go test -exec "pit undercut exec --" ./...
  go test -exec "pit undercut exec --seccomp --" ./...`,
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
			stop := false
			if withSeccomp {
				// Install locks this goroutine to its thread. execve below
				// runs on the same goroutine.
				var r undercut.Result
				r, stop = undercut.ExecSeccomp(osName, runtime.GOARCH, os.Environ(), seccomp.Install)
				plan.Results = append(plan.Results, r)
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
			if stop {
				// The loop above printed the reason. Silent stops a second print.
				return &ExitError{Code: 126, Err: errors.New(plan.Results[len(plan.Results)-1].Reason), Silent: true}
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
	cmd.Flags().BoolVar(&withSeccomp, "seccomp", false, "Linux: install the no-sync seccomp filter for the command and its children (needs pit undercut --seccomp file)")
	cmd.Flags().BoolVar(&inherit, "inherit", false, "macOS: keep the library for one more program, for a launcher such as the Homebrew python3")
	// The flags of pit end at the command name.
	cmd.Flags().SetInterspersed(false)
	return cmd
}
