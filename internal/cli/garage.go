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
	var noTmpfs, noPorts, noCommand, health, noStartInterval bool
	var hostPort int
	var dbUser, password string
	p := &cobra.Command{
		Use:   "preset NAME",
		Short: "Print a preset.",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pr, err := garage.Get(args[0], tag)
			if err != nil {
				return usageErr(err)
			}
			for _, f := range ignoredPresetFlags(format) {
				if cmd.Flags().Changed(f) {
					fmt.Fprintf(cmd.ErrOrStderr(), "pit garage: --%s has no effect in the %s format\n", f, format)
				}
			}
			if format == "docker-args" && !health && cmd.Flags().Changed("no-start-interval") {
				fmt.Fprintln(cmd.ErrOrStderr(), "pit garage: --no-start-interval has no effect without --health")
			}
			if cmd.Flags().Changed("db-user") && pr.Name != "postgres" && containerFormat(format) {
				fmt.Fprintln(cmd.ErrOrStderr(), "pit garage: --db-user has no effect for "+pr.Name)
			}
			if cmd.Flags().Changed("password") {
				if password == "" {
					return usageErr(errors.New("--password needs a value that is not empty"))
				}
				if pr.Name != "postgres" {
					return usageErr(fmt.Errorf("preset %q has no password variable; --password applies to postgres only", pr.Name))
				}
			}
			var out string
			if format == "services" {
				out, err = garage.Services(pr, garage.ServicesOptions{TmpfsSize: tmpfsSize, NoTmpfs: noTmpfs, HostPort: hostPort, NoPorts: noPorts, DBUser: dbUser, Password: password, NoCommand: noCommand, NoStartInterval: noStartInterval})
			} else {
				out, err = garage.FormatWith(pr, format, garage.FormatOptions{Health: health, DBUser: dbUser, NoStartInterval: noStartInterval, Password: password})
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
	p.Flags().StringVar(&tag, "version", "", "image tag or formula version")
	p.Flags().StringVar(&format, "format", "docker-args", "docker-args, compose, env, services, args, conf or brew")
	p.Flags().StringVar(&tmpfsSize, "tmpfs-size", garage.DefaultTmpfsSize, "tmpfs size in the services format, for example 1g")
	p.Flags().BoolVar(&noTmpfs, "no-tmpfs", false, "services format: do not add a tmpfs")
	p.Flags().IntVar(&hostPort, "host-port", 0, "services format: host port (default: the port of the container)")
	p.Flags().BoolVar(&noPorts, "no-ports", false, "services format: leave out ports (for a job that runs in a container)")
	p.Flags().StringVar(&dbUser, "db-user", "postgres", "postgres: the user for the health check and POSTGRES_USER (services, compose, docker-args, env)")
	p.Flags().StringVar(&password, "password", "", "postgres: the value of POSTGRES_PASSWORD (services, compose, docker-args, env), default postgres; other presets have no password variable and refuse it")
	p.Flags().BoolVar(&noStartInterval, "no-start-interval", false, "leave out the health start period and start interval (Docker before 25, API 1.44)")
	p.Flags().BoolVar(&health, "health", false, "docker-args format: add the health options (the output then needs eval)")
	p.Flags().BoolVar(&noCommand, "no-command", false, "services format: leave out the command key (GitHub Enterprise Server); use pit garage apply")
	g.AddCommand(p)
	g.AddCommand(newGarageApplyCmd(version))
	g.AddCommand(newPgTemplateCmd(version))
	g.AddCommand(newGaragePrepullCmd())
	g.AddCommand(newGaragePrepullWorkerCmd())
	g.AddCommand(newGarageStartCmd())
	g.AddCommand(newGarageStartWorkerCmd())
	return g
}

// containerFormat reports whether a format holds the env of a container.
func containerFormat(format string) bool {
	switch format {
	case "services", "compose", "docker-args", "env":
		return true
	}
	return false
}

// ignoredPresetFlags returns the flags of pit garage preset that have no
// effect in a format.
func ignoredPresetFlags(format string) []string {
	var out []string
	if format != "services" {
		out = append(out, "tmpfs-size", "no-tmpfs", "host-port", "no-ports", "no-command")
	}
	if !containerFormat(format) {
		out = append(out, "db-user", "password")
	}
	if format != "docker-args" {
		out = append(out, "health")
	}
	if format != "docker-args" && format != "compose" && format != "services" {
		out = append(out, "no-start-interval")
	}
	return out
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
			if cmd.Flags().Changed("container") {
				if err := garage.ValidContainer(o.Container); err != nil {
					return usageErr(err)
				}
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
				if errors.Is(err, garage.ErrNoDocker) {
					return err // exit 1: the host has no docker
				}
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
