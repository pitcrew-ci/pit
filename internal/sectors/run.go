// SPDX-License-Identifier: Apache-2.0

package sectors

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// MaxPoints is the largest number of samples that one step keeps.
const MaxPoints = 600

// Options controls one step.
type Options struct {
	Name     string
	Interval time.Duration
	Argv     []string
	Stdin    io.Reader
	Stdout   io.Writer
	Stderr   io.Writer
	// Sampler is nil when there is no sampling.
	Sampler   *Sampler
	MarksFile string
	// Started is a test hook. Run calls it after the command starts.
	Started func()
}

// Run starts the command, samples while it runs and returns the result.
// The error is only for a command that did not start. The context does not
// stop the command.
func Run(ctx context.Context, o Options) (StepResult, error) {
	_ = ctx
	res := StepResult{Interval: o.Interval}
	if len(o.Argv) == 0 {
		return res, errors.New("no command")
	}
	res.Program = filepath.Base(o.Argv[0])
	res.Name = o.Name
	if res.Name == "" {
		res.Name = CleanName(res.Program)
	}

	cmd := exec.Command(o.Argv[0], o.Argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = o.Stdin, o.Stdout, o.Stderr
	cmd.Env = os.Environ()
	if o.MarksFile != "" {
		cmd.Env = append(cmd.Env, "PIT_SECTORS_MARKS="+o.MarksFile)
	}
	// A background process of the command can hold the output pipes open.
	cmd.WaitDelay = time.Second

	tty := false
	if f, ok := o.Stdin.(*os.File); ok {
		tty = isTerminal(f)
	}
	sigs := newForwarder(tty, cmd)
	defer sigs.stop()

	// The first sample has the time of the start, so no counter point is
	// older than its start time.
	res.Start = time.Now()
	var series Series
	sampling := o.Sampler != nil
	if sampling {
		series = Series{Max: MaxPoints, Stride: 1}
		if s, err := o.Sampler.Read(res.Start); err == nil {
			series.Add(s)
		}
	}
	if err := cmd.Start(); err != nil {
		res.End = time.Now()
		res.ExitCode = 126
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			res.ExitCode = 127
		}
		return res, fmt.Errorf("cannot start %s: %w", res.Program, err)
	}
	sigs.start(cmd.Process)

	stopSampling := make(chan struct{})
	sampled := make(chan struct{})
	if sampling && o.Interval > 0 {
		go func() {
			defer close(sampled)
			t := time.NewTicker(o.Interval)
			defer t.Stop()
			for {
				select {
				case <-stopSampling:
					return
				case now := <-t.C:
					if s, err := o.Sampler.Read(now); err == nil {
						series.Add(s)
					}
				}
			}
		}()
	} else {
		close(sampled)
	}

	if o.Started != nil {
		o.Started()
	}
	err := cmd.Wait()
	res.End = time.Now()
	close(stopSampling)
	<-sampled

	if cmd.ProcessState == nil {
		res.ExitCode = 126
		return res, fmt.Errorf("wait for %s: %w", res.Program, err)
	}
	res.ExitCode = exitCode(cmd.ProcessState)

	if sampling {
		if s, err := o.Sampler.Read(res.End); err == nil {
			series.Close(s)
		}
		res.Samples = series.Samples()
		res.Interval = o.Interval * time.Duration(series.Stride)
	}
	return res, nil
}
