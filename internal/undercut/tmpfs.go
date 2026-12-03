// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"fmt"
	"runtime"
)

func applyTmpfs(ctx context.Context, x Exec, t TmpfsSpec, manifest string) Result {
	if runtime.GOOS != "linux" {
		return Result{"tmpfs", "skipped", "tmpfs needs Linux"}
	}
	// The mount table holds resolved paths, so use one in the check, the manifest and the mount.
	t.Dir = resolveDir(t.Dir)
	// A second run must not stack a second tmpfs on the first one.
	if mounted, _ := isPitTmpfs(t.Dir); mounted {
		if err := addChange(manifest, Change{changeUmount, t.Dir}); err != nil {
			return Result{"tmpfs", "failed", "cannot write the revert manifest: " + err.Error()}
		}
		return Result{"tmpfs", "applied", t.Dir + " is already mounted"}
	}
	if err := x.Run(ctx, "sudo", "-n", "mkdir", "-p", "--", t.Dir); err != nil {
		return Result{"tmpfs", "skipped", "no root access: sudo -n failed for " + t.Dir}
	}
	t.Dir = resolveDir(t.Dir) // mkdir can have made a new directory
	if mounted, _ := isPitTmpfs(t.Dir); mounted {
		return Result{"tmpfs", "applied", t.Dir + " is already mounted"}
	}
	if err := addChange(manifest, Change{changeUmount, t.Dir}); err != nil {
		return Result{"tmpfs", "failed", "cannot write the revert manifest: " + err.Error()}
	}
	opts := fmt.Sprintf("size=%dm,mode=1777", t.SizeMB)
	if err := x.Run(ctx, "sudo", "-n", "mount", "-t", "tmpfs", "-o", opts, tmpfsSource, t.Dir); err != nil {
		_ = removeChange(manifest, Change{changeUmount, t.Dir}) // nothing changed
		return Result{"tmpfs", "failed", fmt.Sprintf("mount of %s failed: %v", t.Dir, err)}
	}
	return Result{"tmpfs", "applied", fmt.Sprintf("%s, %d MiB", t.Dir, t.SizeMB)}
}
