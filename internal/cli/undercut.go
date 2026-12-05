// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"fmt"
	"os"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/undercut"
	"github.com/spf13/cobra"
)

func newUndercutCmd(version string) *cobra.Command {
	var (
		profile, nosync, npmEnv     string
		seccompMode, seccompDefault string
		tmpfs, bins                 []string
		hygiene, fork               bool
		strict                      bool
		persistent                  bool
		revert                      bool
	)
	cmd := &cobra.Command{
		Use:   "undercut",
		Short: "Make the job faster: no-sync library, tmpfs, hygiene.",
		Long: `Make the job faster: no-sync library, tmpfs, hygiene.

On macOS, pit does not insert the library into the job. It writes
PIT_NOSYNC_LIB, and "pit undercut exec -- COMMAND" starts one program with
the library. --tmpfs makes a RAM disk, and --hygiene stops Spotlight
indexing.

--seccomp file writes the profile file seccomp-nosync.json for containers
and sets two variables: PIT_SECCOMP_PROFILE (the path of the file, for
docker run --security-opt seccomp=$PIT_SECCOMP_PROFILE) and PIT_SECCOMP=skip
(the permit for pit undercut exec --seccomp). The filter makes fsync and the
other sync calls return 0, so it hides sync errors from the program.

Host changes (tmpfs mounts, stopped and masked units) are for a runner that
ends with the job. pit treats a runner as persistent when it is not in GitHub
Actions, or when RUNNER_ENVIRONMENT is not github-hosted. On a persistent
runner, pit refuses the host changes unless you give --allow-persistent, and
it uses the nosync mode count in place of skip. The nosync library changes
only the environment of the job, so it stays on.

--npm-env quiet sets NPM_CONFIG_AUDIT, NPM_CONFIG_FUND,
NPM_CONFIG_UPDATE_NOTIFIER and NPM_CONFIG_PROGRESS to false for the later
steps. A variable that the job sets already keeps its value. An environment
variable is stronger than the .npmrc file of the project, so a project with
audit=true in .npmrc loses that setting. The default is off, and then pit
writes nothing.

pit records each host change in the revert manifest (undercut-revert.json)
in the results folder. On macOS this includes each RAM disk and each volume
where pit stopped Spotlight indexing. Run pit undercut --revert to undo the changes. It also clears the npm variables
that --npm-env quiet set, when they still have the value false and belong to the
same job (the same GitHub Actions run, attempt and job, and the same token in
PIT_NPM_ENV_TOKEN). It is
safe to run it more than once.
On a persistent runner, the manifest is in the state folder
($XDG_STATE_HOME/pitcrew or ~/.local/state/pitcrew), because the runner
empties RUNNER_TEMP after each job. A mask is a runtime mask: a reboot
removes it. Use --ephemeral (or PIT_RUNNER_EPHEMERAL=1) on a runner that
ends with the job, for example an ARC pod.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if revert {
				if cmd.Flags().NFlag() > 1 {
					return usageErr(fmt.Errorf("--revert does not combine with other options"))
				}
				c := ci.Detect(os.Getenv)
				res, err := undercut.Revert(cmd.Context(), c, version, undercut.OSExec{}, cmd.OutOrStdout())
				for _, r := range res {
					fmt.Fprintf(cmd.ErrOrStderr(), "pit undercut: %s %s: %s\n", r.Action, r.Result, r.Reason)
				}
				return err
			}
			if profile != "fast" && profile != "durable" {
				return usageErr(fmt.Errorf("--profile must be fast or durable"))
			}
			if seccompMode == "daemon" {
				return usageErr(fmt.Errorf("--seccomp daemon is not in this version; use file"))
			}
			if seccompMode != "off" && seccompMode != "file" {
				return usageErr(fmt.Errorf("--seccomp must be off or file"))
			}
			if seccompDefault != "" && seccompMode != "file" {
				return usageErr(fmt.Errorf("--seccomp-default needs --seccomp file"))
			}
			if nosync != "skip" && nosync != "count" && nosync != "off" {
				return usageErr(fmt.Errorf("--nosync must be skip, count or off"))
			}
			if npmEnv != "quiet" && npmEnv != "off" {
				return usageErr(fmt.Errorf("--npm-env must be quiet or off"))
			}
			o := undercut.Options{
				Profile: profile, Nosync: nosync, NpmEnv: npmEnv, Hygiene: hygiene,
				Seccomp: seccompMode, SeccompDefault: seccompDefault,
				CheckBins: bins, AllowFork: fork, Strict: strict, Version: version,
				AllowPersistent: persistent || os.Getenv("PIT_RUNNER_EPHEMERAL") == "1",
			}
			// Without --check-bin, Run uses the list for the target system.
			if !cmd.Flags().Changed("check-bin") {
				o.CheckBins = nil
			}
			for _, s := range tmpfs {
				t, err := undercut.ParseTmpfs(s)
				if err != nil {
					return usageErr(err)
				}
				o.Tmpfs = append(o.Tmpfs, t)
			}
			c := ci.Detect(os.Getenv)
			res, err := undercut.Run(cmd.Context(), c, o, undercut.OSExec{}, "/", cmd.OutOrStdout())
			for _, r := range res {
				fmt.Fprintf(cmd.ErrOrStderr(), "pit undercut: %s %s: %s\n", r.Action, r.Result, r.Reason)
			}
			return err
		},
	}
	f := cmd.Flags()
	f.StringVar(&profile, "profile", "fast", "fast or durable")
	f.StringVar(&nosync, "nosync", "skip", "skip, count or off")
	f.StringVar(&npmEnv, "npm-env", "off", "off or quiet: set NPM_CONFIG_AUDIT, NPM_CONFIG_FUND, NPM_CONFIG_UPDATE_NOTIFIER and NPM_CONFIG_PROGRESS to false for later steps")
	f.StringVar(&seccompMode, "seccomp", "off", "off or file: write the no-sync seccomp profile for containers and permit pit undercut exec --seccomp")
	f.StringVar(&seccompDefault, "seccomp-default", "", "a Docker default seccomp profile to use in place of the embedded one")
	f.StringArrayVar(&tmpfs, "tmpfs", nil, "mount a tmpfs (a RAM disk on macOS), DIR:SIZE (repeat for more)")
	f.BoolVar(&hygiene, "hygiene", false, "stop background units of the image (macOS: Spotlight indexing)")
	f.StringArrayVar(&bins, "check-bin", []string{"go", "docker"}, "warn when this program cannot get the library (repeat for more; macOS default: postgres, mysqld, redis-server, python3, node, go)")
	f.BoolVar(&fork, "allow-fork", false, "keep the fast profile for pull requests from forks")
	f.BoolVar(&strict, "strict", false, "exit 1 when an action is skipped or fails")
	f.BoolVar(&persistent, "allow-persistent", false, "allow host changes (tmpfs, hygiene) and nosync skip on a persistent runner")
	f.BoolVar(&persistent, "ephemeral", false, "same as --allow-persistent: this runner ends with the job (also PIT_RUNNER_EPHEMERAL=1)")
	f.BoolVar(&revert, "revert", false, "undo the host changes that pit recorded, and clear the npm variables that pit set (safe to repeat)")
	cmd.AddCommand(newUndercutSelftestCmd(), newUndercutExecCmd(version), newUndercutStableMtimeCmd(version))
	return cmd
}
