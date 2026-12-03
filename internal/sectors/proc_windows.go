// SPDX-License-Identifier: Apache-2.0

package sectors

import (
	"os"
	"os/exec"
	"os/signal"
)

type forwarder struct{}

// newForwarder ignores the interrupt while the child runs. There is no forwarding.
func newForwarder(_ bool, _ *exec.Cmd) *forwarder {
	signal.Ignore(os.Interrupt)
	return &forwarder{}
}

func (f *forwarder) start(*os.Process) {}

func (f *forwarder) stop() { signal.Reset(os.Interrupt) }

func exitCode(ps *os.ProcessState) int { return ps.ExitCode() }

func isTerminal(*os.File) bool { return false }
