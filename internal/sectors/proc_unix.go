// SPDX-License-Identifier: Apache-2.0

//go:build unix

package sectors

import (
	"os"
	"os/signal"
	"syscall"
)

var forwarded = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGUSR1, syscall.SIGUSR2}

type forwarder struct {
	ch      chan os.Signal
	tty     bool
	stopped chan struct{}
}

// newForwarder catches the signals at once, so that none ends pit.
func newForwarder(stdinIsTerminal bool) *forwarder {
	f := &forwarder{ch: make(chan os.Signal, 16), tty: stdinIsTerminal, stopped: make(chan struct{})}
	signal.Notify(f.ch, forwarded...)
	return f
}

// start sends the caught signals to the child.
func (f *forwarder) start(p *os.Process) {
	go func() {
		for {
			select {
			case s := <-f.ch:
				// The terminal sends SIGINT to the child itself.
				if s == syscall.SIGINT && f.tty {
					continue
				}
				_ = p.Signal(s)
			case <-f.stopped:
				return
			}
		}
	}()
}

func (f *forwarder) stop() {
	signal.Stop(f.ch)
	select {
	case <-f.stopped:
	default:
		close(f.stopped)
	}
}

func exitCode(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}

// isTerminal reports whether f is a terminal. It treats a character device
// other than /dev/null as a terminal.
func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(st, null)
}
