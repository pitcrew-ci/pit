// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/garage"
	"github.com/spf13/cobra"
)

// The two side effects of pit garage prepull. A test replaces them.
var (
	lookDocker = exec.LookPath
	spawnFor   = garage.SpawnDetached
)

const prepullLong = `Pull container images in the background, before the step that starts them.

pit garage prepull IMAGE... starts the pulls in a separate process and
returns at once. --compose FILE takes the images from a Compose file
("docker compose -f FILE config --images"). The job goes on, for example
with the install step. A later "docker compose up" or "docker run" waits
for the same layers. A bench run with the default Docker image store showed
no second pull of a layer. The containerd image store is not measured.

pit garage prepull --wait waits for the pulls and prints one result line
for each image. It reports each call that it has not reported yet, also a
call that is finished. This call is not necessary.

A failed pull does not fail the job. The later start pulls the image again
and reports the error. The log of each pull is in the folder "prepull" of
the results folder.

A Compose service with "build:" has an image name too. The pull of that
name can fail, and --wait then prints a "failed" line.

A "services:" entry gets no gain: the runner pulls those images before the
first step.

Exit codes: 0 for success, also when a pull fails; 1 when there is no
docker program; 2 for a usage error.`

func newGaragePrepullCmd() *cobra.Command {
	var compose string
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "prepull [--compose FILE] [--wait] [--timeout DURATION] [IMAGE...]",
		Short: "Pull container images in the background.",
		Long:  prepullLong,
		RunE: func(cmd *cobra.Command, args []string) error {
			errOut := cmd.ErrOrStderr()
			switch {
			case wait && (len(args) > 0 || compose != ""):
				return usageErr(errors.New("--wait takes no image and no --compose"))
			case !wait && cmd.Flags().Changed("timeout"):
				return usageErr(errors.New("--timeout needs --wait"))
			case wait && timeout <= 0:
				return usageErr(errors.New("--timeout must be more than 0"))
			case compose != "" && len(args) > 0:
				return usageErr(errors.New("--compose and an image cannot go together"))
			case !wait && compose == "" && len(args) == 0:
				return usageErr(errors.New("give an image, --compose FILE or --wait"))
			}
			dir := filepath.Join(ci.ResultsDir(ci.Detect(os.Getenv), os.Getenv), garage.PrepullDirName)
			if wait {
				res := garage.PrepullWait(dir, timeout, garage.PidAlive, time.Sleep)
				if len(res) == 0 {
					fmt.Fprintln(errOut, "pit garage: prepull skipped: no pull to report")
				}
				for _, r := range res {
					fmt.Fprintf(errOut, "pit garage: %s %s: %s\n", r.Setting, r.Result, ci.Scrub(r.Reason, os.Getenv))
				}
				return nil
			}
			if _, err := lookDocker("docker"); err != nil {
				return garage.ErrNoDocker
			}
			images := args
			if compose != "" {
				var err error
				images, err = garage.ComposeImages(cmd.Context(), garage.OSRunner{}, compose)
				if err == nil && len(images) == 0 {
					err = errors.New("the file has no image")
				}
				if err != nil {
					fmt.Fprintf(errOut, "pit garage: prepull skipped: cannot read the images of %s: %s\n", compose, err)
					return nil
				}
			}
			exe, err := os.Executable()
			n := 0
			if err == nil {
				_, n, err = garage.PrepullStart(dir, images, time.Now(), garage.PidAlive, spawnFor(exe))
			}
			if err != nil {
				fmt.Fprintf(errOut, "pit garage: prepull skipped: %s\n", err)
				return nil
			}
			fmt.Fprintf(errOut, "pit garage: prepull applied: started the pull of %d images\n", n)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&compose, "compose", "", "take the images from a Compose file")
	f.BoolVar(&wait, "wait", false, "wait for the pulls and print one result line for each image")
	f.DurationVar(&timeout, "timeout", 10*time.Minute, "with --wait: the longest wait")
	return cmd
}

func newGaragePrepullWorkerCmd() *cobra.Command {
	var dir, id string
	cmd := &cobra.Command{
		Use:    "prepull-worker --dir DIR --id ID -- IMAGE...",
		Short:  "Internal: pull the images of one prepull call.",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return garage.PrepullWorker(cmd.Context(), garage.OSRunner{}, dir, id, args)
		},
	}
	cmd.Flags().SetInterspersed(false)
	cmd.Flags().StringVar(&dir, "dir", "", "state folder")
	cmd.Flags().StringVar(&id, "id", "", "call ID")
	_ = cmd.MarkFlagRequired("dir")
	_ = cmd.MarkFlagRequired("id")
	return cmd
}
