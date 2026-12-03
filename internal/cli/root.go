// SPDX-License-Identifier: Apache-2.0

package cli

import "github.com/spf13/cobra"

// NewRoot builds the root pit command.
func NewRoot(version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "pit",
		Short:         "Speed up and measure CI jobs.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageErr(err) })
	root.AddCommand(newVersionCmd(version), newUndercutCmd(version), newTelemetryCmd(version), newGarageCmd(), newSummaryCmd(version), newExportCmd())
	return root
}
