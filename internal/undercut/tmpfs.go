// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func applyTmpfs(ctx context.Context, x Exec, osName string, t TmpfsSpec, manifest string) Result {
	if osName != "linux" {
		return Result{"tmpfs", "skipped", "tmpfs needs Linux"}
	}
	// The mount table holds resolved paths, so use one in the check, the manifest and the mount.
	t.Dir = resolveDir(t.Dir)
	// A second run must not stack a second tmpfs on the first one.
	if mounted, _ := isPitTmpfs(t.Dir); mounted {
		if err := addChange(manifest, Change{Kind: changeUmount, Target: t.Dir}); err != nil {
			return Result{"tmpfs", "failed", "cannot write the revert manifest: " + err.Error()}
		}
		return Result{"tmpfs", "applied", t.Dir + " is already mounted"}
	}
	if err := x.Run(ctx, "sudo", "-n", "true"); err != nil {
		return Result{"tmpfs", "skipped", "no root access: sudo -n failed for " + t.Dir}
	}
	// The calling user makes each missing folder, so the user owns it and
	// can use it again after the umount. pit records each folder that it
	// made (kind rmdir), and revert removes it when it is empty. When the
	// user cannot make a folder (no write access to the parent), pit makes
	// the rest with sudo. Revert keeps a folder that root made.
	made, byRoot, res := makeMountPoint(ctx, x, t.Dir, manifest)
	if res != nil {
		return *res
	}
	undo := func() {
		for i := len(made) - 1; i >= 0; i-- {
			_ = os.Remove(made[i]) // empty: nothing was mounted
			_ = removeChange(manifest, Change{Kind: changeRmdir, Target: made[i]})
		}
	}
	t.Dir = resolveDir(t.Dir)
	if err := addChange(manifest, Change{Kind: changeUmount, Target: t.Dir}); err != nil {
		undo()
		return Result{"tmpfs", "failed", "cannot write the revert manifest: " + err.Error()}
	}
	// The mount options uid and gid make the calling user the owner of the
	// tmpfs root in the same call as the mount. A chown after the mount needs
	// a second sudo call and leaves a short time with a root-owned root.
	// Mode 1777 stays: a service that runs as another user must still write.
	opts := fmt.Sprintf("size=%dm,uid=%d,gid=%d,mode=1777", t.SizeMB, os.Getuid(), os.Getgid())
	if err := x.Run(ctx, "sudo", "-n", "mount", "-t", "tmpfs", "-o", opts, tmpfsSource, t.Dir); err != nil {
		_ = removeChange(manifest, Change{Kind: changeUmount, Target: t.Dir}) // nothing changed
		undo()
		return Result{"tmpfs", "failed", fmt.Sprintf("mount of %s failed: %v", t.Dir, err)}
	}
	note := ""
	if byRoot {
		note = "; folder made by root, revert keeps it"
	}
	return Result{"tmpfs", "applied", fmt.Sprintf("%s, %d MiB%s", t.Dir, t.SizeMB, note)}
}

// makeMountPoint makes the missing folders of dir, the shallowest first. It
// returns the folders that the calling user made. byRoot is true when sudo
// made the rest. A folder that another process made first is not recorded.
// On a failure it undoes its work and returns the result.
func makeMountPoint(ctx context.Context, x Exec, dir, manifest string) (made []string, byRoot bool, res *Result) {
	var missing []string
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(d); !errors.Is(err, os.ErrNotExist) {
			break
		}
		missing = append([]string{d}, missing...)
		if filepath.Dir(d) == d {
			break
		}
	}
	fail := func(r Result) ([]string, bool, *Result) {
		for i := len(made) - 1; i >= 0; i-- {
			_ = os.Remove(made[i])
			_ = removeChange(manifest, Change{Kind: changeRmdir, Target: made[i]})
		}
		return nil, false, &r
	}
	for _, d := range missing {
		if err := addChange(manifest, Change{Kind: changeRmdir, Target: d}); err != nil {
			return fail(Result{"tmpfs", "failed", "cannot write the revert manifest: " + err.Error()})
		}
		err := os.Mkdir(d, 0o755)
		switch {
		case err == nil:
			made = append(made, d)
		case errors.Is(err, os.ErrExist):
			_ = removeChange(manifest, Change{Kind: changeRmdir, Target: d}) // not made by pit
		case errors.Is(err, os.ErrPermission):
			_ = removeChange(manifest, Change{Kind: changeRmdir, Target: d})
			if err := x.Run(ctx, "sudo", "-n", "mkdir", "-p", "--", dir); err != nil {
				return fail(Result{"tmpfs", "failed", fmt.Sprintf("cannot make %s: %v", dir, err)})
			}
			return made, true, nil
		default:
			_ = removeChange(manifest, Change{Kind: changeRmdir, Target: d})
			return fail(Result{"tmpfs", "skipped", fmt.Sprintf("cannot make %s: %v", d, err)})
		}
	}
	return made, false, nil
}
