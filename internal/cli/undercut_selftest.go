// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"
)

// newUndercutSelftestCmd is the child of the load self-test of pit undercut
// on macOS. pit undercut starts it with the library inserted. It writes a
// file in DIR, calls Sync, starts /bin/sh, and prints the exit code of the
// shell. It needs no network.
func newUndercutSelftestCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "selftest DIR",
		Short:  "Child of the load self-test (internal).",
		Hidden: true,
		Args:   exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := os.Create(filepath.Join(args[0], "selftest.dat"))
			if err != nil {
				return err
			}
			if _, err := f.WriteString("pitcrew self-test\n"); err != nil {
				f.Close()
				return err
			}
			if err := f.Sync(); err != nil {
				f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "sync ok")
			sh := exec.Command("/bin/sh", "-c", "exit 0")
			sh.Env = os.Environ()
			_ = sh.Run()
			fmt.Fprintf(cmd.OutOrStdout(), "child %d\n", childCode(sh.ProcessState))
			return nil
		},
	}
}

// childCode returns the exit code of a child as a shell shows it: 128 plus
// the signal number when a signal stopped the child, and -1 when the child
// did not start.
func childCode(ps *os.ProcessState) int {
	if ps == nil {
		return -1
	}
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}
