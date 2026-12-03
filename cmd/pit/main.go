// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/pitcrew-ci/pit/internal/cli"
)

var version = "dev"

func main() {
	cmd := cli.NewRoot(version)
	if err := cmd.Execute(); err != nil {
		var ee *cli.ExitError
		if !errors.As(err, &ee) || !ee.Silent {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(cli.ExitCode(err))
	}
}
