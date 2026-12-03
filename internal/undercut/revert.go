// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// ManifestName is the name of the revert manifest in the results folder.
const ManifestName = "undercut-revert.json"

// Change kinds in the revert manifest.
const (
	changeUnmask = "unmask" // Target is a systemd unit
	changeUmount = "umount" // Target is a directory
)

// Change is one host change that pit made and that --revert can undo.
type Change struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

type manifest struct {
	Version int      `json:"version"`
	Changes []Change `json:"changes"`
}

// ManifestPath returns the path of the revert manifest.
func ManifestPath(c ci.Context) string {
	return filepath.Join(ci.ResultsDir(c, os.Getenv), ManifestName)
}

func readManifest(path string) (manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return manifest{Version: 1}, err
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return manifest{Version: 1}, fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	return m, nil
}

func writeManifest(path string, m manifest) error {
	if len(m.Changes) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// addChange appends a change to the manifest. The caller calls it before the
// host change, so a crash between the two steps never leaves an unrecorded change.
func addChange(path string, ch Change) error {
	m, err := readManifest(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, old := range m.Changes {
		if old == ch {
			return nil
		}
	}
	m.Changes = append(m.Changes, ch)
	return writeManifest(path, m)
}

// Revert undoes the host changes in the manifest, newest first. It keeps the
// entries that fail, so a later call can try again. A call with an empty or
// missing manifest changes nothing and returns no error.
// It returns an error when a manifest entry fails or when pit cannot write the log.
func Revert(ctx context.Context, c ci.Context, version string, x Exec) ([]Result, error) {
	path := ManifestPath(c)
	m, err := readManifest(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	o := Options{Profile: "revert", Version: version}
	var results []Result
	if len(m.Changes) == 0 {
		results = append(results, Result{"revert", "skipped", "no recorded host change"})
		return results, record(c, o, results)
	}
	var left []Change
	for i := len(m.Changes) - 1; i >= 0; i-- {
		ch := m.Changes[i]
		r := revertOne(ctx, x, ch)
		results = append(results, r)
		if r.Result == "failed" {
			left = append([]Change{ch}, left...)
		}
	}
	m.Changes = left
	werr := writeManifest(path, m)
	rerr := record(c, o, results)
	if werr != nil {
		return results, werr
	}
	if rerr != nil {
		return results, rerr
	}
	for _, r := range results {
		if r.Result == "failed" {
			return results, fmt.Errorf("%s %s: %s", r.Action, r.Result, r.Reason)
		}
	}
	return results, nil
}

func revertOne(ctx context.Context, x Exec, ch Change) Result {
	switch ch.Kind {
	case changeUnmask:
		if err := x.Run(ctx, "sudo", "-n", "systemctl", "unmask", ch.Target); err != nil {
			return Result{"revert_unmask", "failed", "could not unmask " + ch.Target}
		}
		// The unit ran before pit stopped it, so start it again. A start failure is not fatal.
		if err := x.Run(ctx, "sudo", "-n", "systemctl", "start", ch.Target); err != nil {
			return Result{"revert_unmask", "applied", "unmasked " + ch.Target + "; it did not start"}
		}
		return Result{"revert_unmask", "applied", "unmasked and started " + ch.Target}
	case changeUmount:
		if err := x.Run(ctx, "mountpoint", "-q", ch.Target); err != nil {
			return Result{"revert_umount", "skipped", ch.Target + " is not mounted"}
		}
		if err := x.Run(ctx, "sudo", "-n", "umount", ch.Target); err != nil {
			return Result{"revert_umount", "failed", "could not unmount " + ch.Target}
		}
		return Result{"revert_umount", "applied", "unmounted " + ch.Target}
	}
	return Result{"revert", "failed", "unknown change kind " + ch.Kind}
}
