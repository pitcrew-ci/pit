// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"fmt"
	"strings"

	"github.com/pitcrew-ci/pit/internal/garage"
	"github.com/spf13/cobra"
)

func newGarageCmd() *cobra.Command {
	g := &cobra.Command{Use: "garage", Short: "CI-only settings for databases and services."}
	g.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the preset names.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), strings.Join(garage.Names(), "\n"))
			return err
		},
	})
	var version, format string
	p := &cobra.Command{
		Use:   "preset NAME",
		Short: "Print a preset.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pr, err := garage.Get(args[0], version)
			if err != nil {
				return usageErr(err)
			}
			out, err := garage.Format(pr, format)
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
	p.Flags().StringVar(&version, "version", "", "image tag")
	p.Flags().StringVar(&format, "format", "docker-args", "docker-args, compose or env")
	g.AddCommand(p)
	return g
}
