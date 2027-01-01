// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/garage"
	"github.com/spf13/cobra"
)

// spawnStartFor starts the worker of pit garage start. A test replaces it.
var spawnStartFor = garage.SpawnStartDetached

const defaultStartName = "pit-postgres"

const startLong = `Start a PostgreSQL container with the garage preset in the background.

pit garage start postgres:19 starts docker run in a separate process and
returns at once. The image pull and the start of the server run during the
next steps, for example the install step. Call it as early as possible.

pit garage start --wait waits until the database is healthy. Put it before
the tests. It is necessary: without it, the tests can start too early.

pit garage start --stop removes the containers that this command started. A
GitHub-hosted runner does not need it.

The database listens on localhost:5432. The user, the password and the
database are postgres, unless you set --db-user or --password.

Only postgres is supported. A bench run showed no clear gain for mysql over
a start in a later step. For other databases see
` + garage.StartRecipe + `

For CI only. The data is not durable.

Exit codes: 0 for success; 1 when docker is missing, or when the database
does not start or is not healthy in time; 2 for a usage error.`

func newGarageStartCmd() *cobra.Command {
	var wait, stop bool
	var timeout time.Duration
	var o garage.StartOptions
	cmd := &cobra.Command{
		Use:   "start IMAGE | --wait | --stop",
		Short: "Start a PostgreSQL container in the background.",
		Long:  startLong,
		RunE: func(cmd *cobra.Command, args []string) error {
			errOut := cmd.ErrOrStderr()
			fl := cmd.Flags()
			switch {
			case wait && stop:
				return usageErr(errors.New("--wait and --stop cannot go together"))
			case (wait || stop) && len(args) > 0:
				return usageErr(errors.New("--wait and --stop take no image"))
			case !wait && !stop && len(args) != 1:
				return usageErr(errors.New("give one image, for example postgres:19, or --wait or --stop"))
			case !wait && fl.Changed("timeout"):
				return usageErr(errors.New("--timeout needs --wait"))
			case wait && timeout <= 0:
				return usageErr(errors.New("--timeout must be more than 0"))
			}
			if wait || stop {
				for _, f := range []string{"host-port", "db-user", "password", "no-start-interval"} {
					if fl.Changed(f) {
						return usageErr(fmt.Errorf("--%s goes with the image, not with --wait or --stop", f))
					}
				}
			} else if fl.Changed("password") && o.Password == "" {
				return usageErr(errors.New("--password needs a value that is not empty"))
			}
			dir := filepath.Join(ci.ResultsDir(ci.Detect(os.Getenv), os.Getenv), garage.StartDirName)
			if stop {
				name := ""
				if fl.Changed("name") {
					name = o.Name
				}
				res := garage.StopStarted(cmd.Context(), garage.OSRunner{}, dir, name)
				failed := false
				for _, r := range res {
					fmt.Fprintf(errOut, "pit garage: stop %s %s: %s\n", r.Setting, r.Result, r.Reason)
					failed = failed || r.Result == garage.Failed
				}
				if len(res) == 0 {
					fmt.Fprintln(errOut, "pit garage: stop skipped: no container to stop")
				}
				if failed {
					return errors.New("a container was not removed")
				}
				return nil
			}
			if !wait {
				o.Image = args[0]
				dockerArgs, err := garage.StartArgs(o)
				if err != nil {
					return usageErr(err)
				}
				if _, err := lookDocker("docker"); err != nil {
					return garage.ErrNoDocker
				}
				exe, err := os.Executable()
				if err != nil {
					return err
				}
				if err := garage.Start(dir, o.Name, dockerArgs, spawnStartFor(exe)); err != nil {
					return fmt.Errorf("start %s: %w", o.Name, err)
				}
				fmt.Fprintf(errOut, "pit garage: start %s applied: started %s in the background; run pit garage start --wait before the tests\n", o.Name, o.Image)
				return nil
			}
			t0 := time.Now()
			if err := garage.StartWait(cmd.Context(), garage.OSRunner{}, dir, o.Name, timeout, garage.PidAlive, time.Sleep); err != nil {
				return fmt.Errorf("start %s: %w", o.Name, err)
			}
			fmt.Fprintf(errOut, "pit garage: start %s applied: healthy after a wait of %.1f s\n", o.Name, time.Since(t0).Seconds())
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&wait, "wait", false, "wait until the database is healthy")
	f.BoolVar(&stop, "stop", false, "remove the containers that this command started (with --name: one container)")
	f.DurationVar(&timeout, "timeout", 5*time.Minute, "with --wait: the longest wait")
	f.StringVar(&o.Name, "name", defaultStartName, "container name; a second database needs another name and --host-port")
	f.IntVar(&o.HostPort, "host-port", 0, "host port (default 5432)")
	f.StringVar(&o.DBUser, "db-user", "postgres", "POSTGRES_USER and the user of the health check")
	f.StringVar(&o.Password, "password", "", "POSTGRES_PASSWORD (default postgres)")
	f.BoolVar(&o.NoStartInterval, "no-start-interval", false, "leave out the health start period and start interval (Docker before 25, API 1.44)")
	return cmd
}

func newGarageStartWorkerCmd() *cobra.Command {
	var dir, name string
	cmd := &cobra.Command{
		Use:    "start-worker --dir DIR --name NAME",
		Short:  "Internal: run docker for one start call.",
		Hidden: true,
		Args:   noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return garage.StartWorker(cmd.Context(), garage.OSRunner{}, dir, name)
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "state folder")
	cmd.Flags().StringVar(&name, "name", "", "container name")
	_ = cmd.MarkFlagRequired("dir")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}
