// SPDX-License-Identifier: Apache-2.0

//go:build unix

package garage

import (
	"os/exec"
	"syscall"
)

// SpawnDetached returns a Spawn that starts `exe garage prepull-worker` in a
// new session. The worker has no stdin, stdout or stderr and keeps the
// environment of the caller.
func SpawnDetached(exe string) Spawn {
	return func(dir, id string, images []string) (int, error) {
		args := append([]string{"garage", "prepull-worker", "--dir", dir, "--id", id, "--"}, images...)
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return 0, err
		}
		pid := cmd.Process.Pid
		_ = cmd.Process.Release() // the worker runs; a release error is not a start error
		return pid, nil
	}
}

// PidAlive reports whether a process with this id exists.
func PidAlive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}
