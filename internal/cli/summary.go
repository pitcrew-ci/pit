// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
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
	now := time.Now()
	start := lastConvert(dir, recs, now)
	b := otlpout.Batch{
		Resource: otlpout.NewResource(c, version),
		Scope:    "pit.nosync",
		Metrics:  nosyncrec.MetricsSince(recs, start, now),
	}
	if v, ok := nosyncrec.ComputeVerdict(recs); ok {
		b.Logs = append(b.Logs, nosyncrec.VerdictLog(v, now))
	}
	if err := otlpout.Append(ci.ResultsFile(c, getenv), b); err != nil {
		return err
	}
	for _, r := range recs {
		if err := os.Remove(r.File); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, lastConvertFile), []byte(now.Format(time.RFC3339Nano)), 0o600)
}

const lastConvertFile = ".last-convert"

// lastConvert returns the start of the new interval: the time of the previous
// conversion, else the oldest record file time.
func lastConvert(dir string, recs []nosyncrec.Record, now time.Time) time.Time {
	if data, err := os.ReadFile(filepath.Join(dir, lastConvertFile)); err == nil {
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(data))); err == nil && t.Before(now) {
			return t
		}
	}
	oldest := now
	for _, r := range recs {
		if st, err := os.Stat(r.File); err == nil && st.ModTime().Before(oldest) {
			oldest = st.ModTime()
		}
	}
	return oldest
}

func readResults(c ci.Context, getenv func(string) string) ([]otlpout.Batch, error) {
	bs, skipped, err := otlpout.ReadFile(ci.ResultsFile(c, getenv))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if skipped > 0 {
		fmt.Fprintf(os.Stderr, "pit: skipped %d bad lines in %s\n", skipped, ci.ResultsFileName)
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
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSummary(ci.Detect(os.Getenv), version, os.Getenv, cmd.OutOrStdout())
		},
	}
}
