// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/nosyncrec"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/report"
	"github.com/spf13/cobra"
)

// convertNosync turns the nosync records into metrics in the results file.
// It removes each converted .rec file, so a second call adds nothing.
func convertNosync(c ci.Context, version string, getenv func(string) string) error {
	dir := filepath.Join(ci.ResultsDir(c, getenv), "nosync")
	recs, _, err := nosyncrec.ParseDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(recs) == 0 {
		return nil
	}
	b := otlpout.Batch{
		Resource: otlpout.NewResource(c, version),
		Scope:    "pit.nosync",
		Metrics:  nosyncrec.Metrics(recs, time.Now()),
	}
	if err := otlpout.Append(ci.ResultsFile(c, getenv), b); err != nil {
		return err
	}
	for _, r := range recs {
		if err := os.Remove(r.File); err != nil {
			return err
		}
	}
	return nil
}

func readResults(c ci.Context, getenv func(string) string) ([]otlpout.Batch, error) {
	bs, _, err := otlpout.ReadFile(ci.ResultsFile(c, getenv))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return bs, nil
}

func runSummary(c ci.Context, version string, getenv func(string) string, stdout io.Writer) error {
	if err := convertNosync(c, version, getenv); err != nil {
		return err
	}
	bs, err := readResults(c, getenv)
	if err != nil {
		return err
	}
	md := report.Markdown(bs)
	if c.InActions && c.SummaryFile != "" {
		f, err := os.OpenFile(c.SummaryFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = fmt.Fprint(f, md)
		return err
	}
	_, err = fmt.Fprint(stdout, md)
	return err
}

func newSummaryCmd(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "summary",
		Short: "Write the job summary as Markdown.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSummary(ci.Detect(os.Getenv), version, os.Getenv, cmd.OutOrStdout())
		},
	}
}
