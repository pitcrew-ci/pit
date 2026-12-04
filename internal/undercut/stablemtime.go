// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// StableMtimeBase is 2000-01-01T00:00:00Z.
const StableMtimeBase int64 = 946684800

var (
	ErrEmptyDir = errors.New("the folder has no file")
	ErrNotGit   = errors.New("git cannot read the index") // wrapped with the first line of the git message
)

// MtimeStats is the result of StableMtime.
type MtimeStats struct {
	Files, Dirs int // entries that got a time
	Errors      int // entries that pit could not change
	FirstError  string
	Elapsed     time.Duration
}

// LsFiles returns the output of `git -C dir ls-files -s -z` (stdout only).
type LsFiles func(ctx context.Context, dir string) ([]byte, error)

// setMtimeFn is replaced in tests.
var setMtimeFn = setMtime

// GitLsFiles runs `git -C dir ls-files -s -z` and returns stdout.
func GitLsFiles(ctx context.Context, dir string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "ls-files", "-s", "-z")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return stdout.Bytes(), nil
}

// BlobSeconds returns the number from the first 7 hex digits of a blob id.
func BlobSeconds(id string) (int64, error) {
	if len(id) < 7 {
		return 0, fmt.Errorf("blob id %q is shorter than 7 digits", id)
	}
	n, err := strconv.ParseInt(id[:7], 16, 64)
	if err != nil {
		return 0, fmt.Errorf("blob id %q is not hex: %w", id, err)
	}
	return n, nil
}

// ParseLsFiles reads the output of `git ls-files -s -z`.
// It returns the seconds for each path. The last stage of a path applies.
func ParseLsFiles(out []byte) (map[string]int64, error) {
	m := map[string]int64{}
	for _, r := range bytes.Split(out, []byte{0}) {
		if len(r) == 0 {
			continue
		}
		meta, path, ok := strings.Cut(string(r), "\t")
		if !ok {
			return nil, fmt.Errorf("bad ls-files record %q: no tab", r)
		}
		f := strings.Fields(meta)
		if len(f) < 3 {
			return nil, fmt.Errorf("bad ls-files record %q", r)
		}
		sec, err := BlobSeconds(f[1])
		if err != nil {
			return nil, err
		}
		m[path] = sec
	}
	return m, nil
}

// StableMtime sets file times under dir. Mode "fixed" gives each entry the
// base time. Mode "blob" gives each tracked file a time from its blob id.
func StableMtime(ctx context.Context, dir, mode string, ls LsFiles) (st MtimeStats, _ error) {
	if mode != "blob" && mode != "fixed" {
		return st, fmt.Errorf("unknown mode %q: use blob or fixed", mode)
	}
	// WalkDir does not go into a link. Resolve a link to the folder first.
	if real, lerr := filepath.EvalSymlinks(dir); lerr == nil {
		dir = real
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return st, fmt.Errorf("%w: %s", ErrEmptyDir, dir)
		}
		return st, err
	}
	empty := true
	for _, e := range entries {
		if e.Name() != ".git" {
			empty = false
			break
		}
	}
	if empty {
		return st, fmt.Errorf("%w: %s", ErrEmptyDir, dir)
	}

	start := time.Now()
	defer func() { st.Elapsed = time.Since(start) }()

	var ids map[string]int64
	if mode == "blob" {
		if ls == nil {
			return st, errors.New("no ls-files function given")
		}
		out, err := ls(ctx, dir)
		if err != nil {
			return st, fmt.Errorf("%w: %v", ErrNotGit, err)
		}
		ids, err = ParseLsFiles(out)
		if err != nil {
			return st, fmt.Errorf("%w: %v", ErrNotGit, err)
		}
		if len(ids) == 0 {
			return st, fmt.Errorf("%w: no tracked file", ErrNotGit)
		}
	}

	fail := func(err error) {
		st.Errors++
		if st.FirstError == "" {
			st.FirstError = err.Error()
		}
	}
	set := func(path string, sec int64, counter *int) {
		switch err := setMtimeFn(path, sec); {
		case err == nil:
			*counter++
		case isSkip(err):
		default:
			fail(err)
		}
	}

	lastDir := ""
	walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			// WalkDir calls again for a folder that it counted but cannot read.
			if d != nil && d.IsDir() && path == lastDir {
				st.Dirs--
			}
			fail(err)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if d.IsDir() {
			if d.Name() == ".git" && path != dir {
				return fs.SkipDir
			}
			lastDir = path
			set(path, StableMtimeBase, &st.Dirs)
			return nil
		}
		if d.Name() == ".git" {
			// A .git file (worktree or submodule) keeps its time in the two modes.
			return nil
		}
		if mode == "fixed" {
			set(path, StableMtimeBase, &st.Files)
			return nil
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			fail(rerr)
			return nil
		}
		if sec, ok := ids[filepath.ToSlash(rel)]; ok {
			set(path, StableMtimeBase+sec, &st.Files)
		}
		return nil
	})
	return st, walkErr
}
