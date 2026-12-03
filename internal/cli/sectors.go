// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
	"unicode/utf8"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/sectors"
	"github.com/spf13/cobra"
)

const (
	minInterval = 100 * time.Millisecond
	maxInterval = 60 * time.Second
	marksEnv    = "PIT_SECTORS_MARKS"
)

func newSectorsCmd(version string) *cobra.Command {
	var name, mark string
	var interval time.Duration
	var noSample bool
	cmd := &cobra.Command{
		Use:   "sectors [flags] -- COMMAND [ARG...]",
		Short: "Run one step and record where its time goes.",
		Long: `Run one step and record a step span, phase spans and machine metrics.
The command keeps its input, output and exit code.
Use "pit sectors --mark PHASE" inside the command to start a phase.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if mark != "" {
				if len(args) > 0 {
					return usageErr(errors.New("--mark does not take a command"))
				}
				path := os.Getenv(marksEnv)
				if path == "" {
					return nil
				}
				if err := sectors.AppendMark(path, mark, time.Now()); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "pit sectors: cannot write the mark: %s\n", ci.Scrub(err.Error(), os.Getenv))
				}
				return nil
			}
			if len(args) == 0 {
				return usageErr(errors.New("no command: use pit sectors -- COMMAND [ARG...]"))
			}
			if interval < minInterval || interval > maxInterval {
				return usageErr(fmt.Errorf("--interval must be from %s to %s", minInterval, maxInterval))
			}
			if cmd.Flags().Changed("name") {
				if n := utf8.RuneCountInString(name); n < 1 || n > sectors.MaxMarkName {
					return usageErr(fmt.Errorf("--name must have 1 to %d characters", sectors.MaxMarkName))
				}
				name = sectors.CleanName(name)
			}
			return runSectors(cmd, version, name, interval, noSample, args)
		},
	}
	cmd.Flags().SetInterspersed(false)
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "step name (default: the program name)")
	f.DurationVar(&interval, "interval", time.Second, "sample period, 100ms to 60s")
	f.BoolVar(&noSample, "no-sample", false, "do not sample the machine")
	f.StringVar(&mark, "mark", "", "start the phase PHASE in the running step")
	return cmd
}

func runSectors(cmd *cobra.Command, version, name string, interval time.Duration, noSample bool, argv []string) error {
	stderr := cmd.ErrOrStderr()
	warn := func(format string, a ...any) {
		fmt.Fprintf(stderr, "pit sectors: "+format+"\n", a...)
	}
	c := ci.Detect(os.Getenv)
	dir := ci.ResultsDir(c, os.Getenv)
	marks := filepath.Join(dir, fmt.Sprintf("sectors-%d.marks", os.Getpid()))
	_ = os.MkdirAll(dir, 0o750)
	defer os.Remove(marks)

	o := sectors.Options{
		Name: name, Interval: interval, Argv: argv,
		Stdin: cmd.InOrStdin(), Stdout: cmd.OutOrStdout(), Stderr: stderr,
		MarksFile: marks,
	}
	if !noSample {
		if runtime.GOOS == "linux" {
			o.Sampler = &sectors.Sampler{ProcRoot: "/proc", SysRoot: "/sys"}
		} else {
			warn("WARN: sampling needs Linux; only the step span is recorded")
		}
	}

	res, runErr := sectors.Run(cmd.Context(), o)
	if runErr != nil {
		warn("%s", ci.Scrub(runErr.Error(), os.Getenv))
	}
	var batch otlpout.Batch
	if runErr != nil {
		batch = sectors.ErrorBatch(c, version, res, ci.Scrub(runErr.Error(), os.Getenv))
	} else {
		ms, capped := sectors.ReadMarksCapped(marks)
		if capped {
			warn("too many marks: kept the first %d, and read at most %d bytes", sectors.MaxMarks, sectors.MaxMarkFile)
		}
		res.Phases = sectors.Phases(res.Start, res.End, ms)
		batch = sectors.Batch(c, version, res)
	}
	if err := otlpout.Append(ci.ResultsFile(c, os.Getenv), batch); err != nil {
		warn("cannot write the results: %s", ci.Scrub(err.Error(), os.Getenv))
	}
	if res.ExitCode != 0 {
		return &ExitError{Code: res.ExitCode, Err: runErr, Silent: true}
	}
	return nil
}
