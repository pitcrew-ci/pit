// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/garage"
	"github.com/spf13/cobra"
)

func newGarageCmd(version string) *cobra.Command {
	g := &cobra.Command{Use: "garage", Short: "CI-only settings for databases and services."}
	g.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the preset names.",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), strings.Join(garage.Names(), "\n"))
			return err
		},
	})
	var tag, format, tmpfsSize string
	var noTmpfs bool
	p := &cobra.Command{
		Use:   "preset NAME",
		Short: "Print a preset.",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pr, err := garage.Get(args[0], tag)
			if err != nil {
				return usageErr(err)
			}
			var out string
			if format == "services" {
				out, err = garage.Services(pr, garage.ServicesOptions{TmpfsSize: tmpfsSize, NoTmpfs: noTmpfs})
			} else {
				out, err = garage.Format(pr, format)
			}
			if err != nil {
				return usageErr(err)
			}
			fmt.Fprint(cmd.OutOrStdout(), out)
			for _, n := range pr.Notes {
				fmt.Fprintln(cmd.ErrOrStderr(), "note: "+n)
			}
			return nil
		},
	}
	p.Flags().StringVar(&tag, "version", "", "image tag")
	p.Flags().StringVar(&format, "format", "docker-args", "docker-args, compose, env or services")
	p.Flags().StringVar(&tmpfsSize, "tmpfs-size", garage.DefaultTmpfsSize, "tmpfs size in the services format, for example 1g")
	p.Flags().BoolVar(&noTmpfs, "no-tmpfs", false, "services format: do not add a tmpfs")
	g.AddCommand(p)
	g.AddCommand(newGarageApplyCmd(version))
	return g
}

func newGarageApplyCmd(version string) *cobra.Command {
	var o garage.ApplyOptions
	var strict bool
	cmd := &cobra.Command{
		Use:   "apply SERVICE",
		Short: "Apply the preset settings to a running container.",
		Long: "Apply the settings that a services: entry cannot hold to a running container.\n" +
			"Supported: postgres (ALTER SYSTEM), mysql and mariadb (SET GLOBAL), redis and valkey (CONFIG SET).\n" +
			"The exit code is 0 on success, 1 when a setting fails, and 2 for a usage error.",
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pr, err := garage.Get(args[0], "")
			if err != nil {
				return usageErr(err)
			}
			if !garage.SupportsApply(pr.Name) {
				return usageErr(fmt.Errorf("pit garage apply does not support %s", pr.Name))
			}
			res, err := garage.Apply(cmd.Context(), garage.OSRunner{}, pr, o)
			for _, r := range res {
				fmt.Fprintf(cmd.ErrOrStderr(), "pit garage: %s %s: %s\n", r.Setting, r.Result, r.Reason)
			}
			if len(res) > 0 {
				if rerr := garage.Record(ci.Detect(os.Getenv), pr.Name, version, res); rerr != nil {
					fmt.Fprintln(cmd.ErrOrStderr(), "pit garage: results file: "+rerr.Error())
				}
			}
			if err != nil {
				if errors.Is(err, garage.ErrContainer) {
					return usageErr(err)
				}
				return err
			}
			if strict {
				for _, r := range res {
					if r.Result == garage.Skipped {
						return fmt.Errorf("%s skipped: %s", r.Setting, r.Reason)
					}
				}
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.Container, "container", "", "container name or ID (default: find by label pit.garage or by image)")
	f.BoolVar(&o.Restart, "restart", false, "restart the container when a setting needs it (postgres)")
	f.StringVar(&o.DBUser, "db-user", "postgres", "postgres user")
	f.DurationVar(&o.Wait, "wait", 60*time.Second, "wait for the server after a restart")
	f.BoolVar(&strict, "strict", false, "exit 1 when a setting is skipped")
	return cmd
}
