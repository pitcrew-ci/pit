// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// NewRoot builds the root pit command.
func NewRoot(version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "pit",
		Short:         "Speed up and measure CI jobs.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageErr(fmt.Errorf("unknown command %q", args[0]))
			}
			return cmd.Help()
		},
	}
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageErr(err) })
	root.AddCommand(newVersionCmd(version), newUndercutCmd(version), newTelemetryCmd(version), newGarageCmd(version), newSummaryCmd(version), newExportCmd(), newSectorsCmd(version), newLapsCmd(version), newStewardsCmd(version))
	return root
}
