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
	Profile   string // fast or durable
	Nosync    string // skip, count or off
	Tmpfs     []TmpfsSpec
	Hygiene   bool
	CheckBins []string
	AllowFork bool
	Strict    bool
	// AllowPersistent allows host changes on a runner that can live after the job.
	AllowPersistent bool
	Version         string // the pit version, for the OTLP resource
}

// TmpfsSpec is one tmpfs mount request.
type TmpfsSpec struct {
	Dir    string
	SizeMB int
}

// Exec runs an external command.
type Exec interface {
	Run(ctx context.Context, name string, args ...string) error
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
