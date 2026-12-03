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
		profile, nosync string
		tmpfs, bins     []string
		hygiene, fork   bool
		strict          bool
	)
	cmd := &cobra.Command{
		Use:   "undercut",
		Short: "Make the job faster: no-sync library, tmpfs, hygiene.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if profile != "fast" && profile != "durable" {
				return usageErr(fmt.Errorf("--profile must be fast or durable"))
			}
			if nosync != "skip" && nosync != "count" && nosync != "off" {
				return usageErr(fmt.Errorf("--nosync must be skip, count or off"))
			}
			o := undercut.Options{
				Profile: profile, Nosync: nosync, Hygiene: hygiene,
				CheckBins: bins, AllowFork: fork, Strict: strict, Version: version,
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
	f.StringArrayVar(&tmpfs, "tmpfs", nil, "mount a tmpfs, DIR:SIZE (repeat for more)")
	f.BoolVar(&hygiene, "hygiene", false, "stop background units of the image")
	f.StringArrayVar(&bins, "check-bin", []string{"go", "docker"}, "warn when this program is a static binary")
	f.BoolVar(&fork, "allow-fork", false, "keep the fast profile for pull requests from forks")
	f.BoolVar(&strict, "strict", false, "exit 1 when an action is skipped or fails")
	return cmd
}
