// SPDX-License-Identifier: Apache-2.0

// Package undercut implements the pit undercut command.
package undercut

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// Options are the settings of one undercut run.
type Options struct {
	Profile string // fast or durable
	Nosync  string // skip, count or off
	// NpmEnv is "", off or quiet. Quiet sets the four quiet variables of npm.
	NpmEnv string
	// Seccomp is "", off or file. SeccompDefault is a Docker default
	// seccomp profile that replaces the embedded one.
	Seccomp        string
	SeccompDefault string
	Tmpfs          []TmpfsSpec
	Hygiene        bool
	CheckBins      []string
	AllowFork      bool
	Strict         bool
	// AllowPersistent allows host changes on a runner that can live after the job.
	AllowPersistent bool
	Version         string // the pit version, for the OTLP resource
	// OS is the target system: linux, macos or windows. Run sets it from
	// TargetOS when it is empty.
	OS string
}

// TmpfsSpec is one tmpfs mount request.
type TmpfsSpec struct {
	Dir    string
	SizeMB int
}

// Exec runs an external command.
type Exec interface {
	Run(ctx context.Context, name string, args ...string) error
	// Output runs the command and returns its stdout and stderr together.
	Output(ctx context.Context, name string, args ...string) ([]byte, error)
	// OutputEnv runs the command with the full environment env and returns
	// its stdout and stderr together, and its exit code. The exit code is
	// -1 when a signal stopped the program. The error is not nil only when
	// the program did not start.
	OutputEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, int, error)
}

// Result is the outcome of one action.
type Result struct {
	Action, Result, Reason string
}

// ParseTmpfs parses the DIR:SIZE form. SIZE is a number and the unit m or g.
func ParseTmpfs(s string) (TmpfsSpec, error) {
	i := strings.LastIndex(s, ":")
	if i <= 0 || i == len(s)-1 {
		return TmpfsSpec{}, fmt.Errorf("--tmpfs %q: use DIR:SIZE, for example /var/lib/db:2g", s)
	}
	dir, size := s[:i], strings.ToLower(s[i+1:])
	mult := 0
	switch {
	case strings.HasSuffix(size, "g"):
		mult = 1024
	case strings.HasSuffix(size, "m"):
		mult = 1
	default:
		return TmpfsSpec{}, fmt.Errorf("--tmpfs %q: SIZE needs the unit m or g", s)
	}
	n, err := strconv.Atoi(size[:len(size)-1])
	if err != nil || n <= 0 {
		return TmpfsSpec{}, fmt.Errorf("--tmpfs %q: SIZE is not a positive number", s)
	}
	if !strings.HasPrefix(dir, "/") {
		return TmpfsSpec{}, fmt.Errorf("--tmpfs %q: DIR must be an absolute path", s)
	}
	return TmpfsSpec{Dir: filepath.Clean(dir), SizeMB: n * mult}, nil
}
