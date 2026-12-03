// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"fmt"
	"os"
	"strconv"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/fetch"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/telemetry"
	"github.com/spf13/cobra"
)

func newTelemetryCmd(version string) *cobra.Command {
	var diskTest, net bool
	var budget int
	cmd := &cobra.Command{
		Use:   "telemetry",
		Short: "Record runner facts with the probe and check them.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if budget <= 0 {
				return usageErr(fmt.Errorf("--budget must be a positive number of seconds"))
			}
			c := ci.Detect(os.Getenv)
			ctx := cmd.Context()
			probe, err := fetch.Get(ctx, fetch.Tool{Repo: "runner-probe", Tag: fetch.ProbeTag, File: "probe.sh"}, fetch.CacheDir(os.Getenv))
			if err != nil {
				return fmt.Errorf("fetch probe: %w", err)
			}
			args := []string{"--budget", strconv.Itoa(budget)}
			if !diskTest {
				args = append(args, "--no-disk-test")
			}
			if !net {
				args = append(args, "--no-net")
			}
			path, err := telemetry.Run(ctx, c, probe, args)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			batch, err := telemetry.Convert(data, otlpout.NewResource(c, version))
			if err != nil {
				return err
			}
			file := ci.ResultsFile(c, os.Getenv)
			if err := otlpout.Append(file, batch); err != nil {
				return err
			}
			m, err := telemetry.ParseProbe(data)
			if err != nil {
				return err
			}
			findings := telemetry.Doctor(m)
			if len(findings) > 0 {
				err := otlpout.Append(file, otlpout.Batch{
					Resource: batch.Resource, Scope: "pit.telemetry", Logs: telemetry.FindingLogs(findings),
				})
				if err != nil {
					return err
				}
			}
			for _, f := range findings {
				fmt.Fprintf(cmd.ErrOrStderr(), "pit telemetry: %s %s: %s\n", f.Severity, f.Check, f.Message)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "pit telemetry: recorded %s, %d findings\n", path, len(findings))
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&diskTest, "disk-test", false, "run the disk test")
	f.BoolVar(&net, "net", false, "run the network checks")
	f.IntVar(&budget, "budget", 120, "time budget of the probe in seconds")
	return cmd
}
