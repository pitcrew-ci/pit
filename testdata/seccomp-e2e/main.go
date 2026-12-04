// SPDX-License-Identifier: Apache-2.0

// Command seccompe2e is the probe of scripts/seccomp-e2e.sh. It calls
// fsync on the descriptor 999, which is not open. Without the no-sync
// filter, the call gives EBADF. With the filter, the call gives 0.
//
// With no argument, the probe prints one line: fsync_badfd=0 or
// fsync_badfd=EBADF (or the text of another error). With the argument
// child, the probe prints its line, then starts itself with no argument.
// Thus the second line shows the result in a child after execve.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// badFD is a descriptor number that the probe does not open.
const badFD = 999

// fsyncBadFD gives "0" when fsync(999) returns 0, "EBADF" when it returns
// EBADF, and else the text of the error.
func fsyncBadFD() string {
	err := syscall.Fsync(badFD)
	switch {
	case err == nil:
		return "0"
	case errors.Is(err, syscall.EBADF):
		return "EBADF"
	}
	return err.Error()
}

func main() {
	fmt.Printf("fsync_badfd=%s\n", fsyncBadFD())
	if len(os.Args) < 2 || os.Args[1] != "child" {
		return
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "seccompe2e:", err)
		os.Exit(1)
	}
	cmd := exec.Command(self)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "seccompe2e: child:", err)
		os.Exit(1)
	}
}
