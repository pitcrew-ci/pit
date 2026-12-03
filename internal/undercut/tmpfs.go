// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	if err := x.Run(ctx, "sudo", "-n", "true"); err != nil {
		return Result{"tmpfs", "skipped", "no root access: sudo -n failed for " + t.Dir}
	}
	// The calling user makes a missing mount point, so the user owns it and
	// can use it again after the umount. pit never makes it with sudo.
	created := false
	rmdirDir := t.Dir
	if _, err := os.Lstat(t.Dir); errors.Is(err, os.ErrNotExist) {
		if err := addChange(manifest, Change{changeRmdir, rmdirDir}); err != nil {
			return Result{"tmpfs", "failed", "cannot write the revert manifest: " + err.Error()}
		}
		if err := os.MkdirAll(t.Dir, 0o755); err != nil {
			_ = removeChange(manifest, Change{changeRmdir, rmdirDir})
			return Result{"tmpfs", "skipped", fmt.Sprintf("cannot make %s: %v", t.Dir, err)}
		}
		created = true
	}
	undo := func() {
		if created {
			_ = os.Remove(t.Dir) // empty: nothing was mounted
			_ = removeChange(manifest, Change{changeRmdir, rmdirDir})
		}
	}
	t.Dir = resolveDir(t.Dir)
	if err := addChange(manifest, Change{changeUmount, t.Dir}); err != nil {
		undo()
		return Result{"tmpfs", "failed", "cannot write the revert manifest: " + err.Error()}
	}
	// The mount options uid and gid make the calling user the owner of the
	// tmpfs root in the same call as the mount. A chown after the mount needs
	// a second sudo call and leaves a short time with a root-owned root.
	// Mode 1777 stays: a service that runs as another user must still write.
	opts := fmt.Sprintf("size=%dm,uid=%d,gid=%d,mode=1777", t.SizeMB, os.Getuid(), os.Getgid())
	if err := x.Run(ctx, "sudo", "-n", "mount", "-t", "tmpfs", "-o", opts, tmpfsSource, t.Dir); err != nil {
		_ = removeChange(manifest, Change{changeUmount, t.Dir}) // nothing changed
		undo()
		return Result{"tmpfs", "failed", fmt.Sprintf("mount of %s failed: %v", t.Dir, err)}
	}
	return Result{"tmpfs", "applied", fmt.Sprintf("%s, %d MiB", t.Dir, t.SizeMB)}
}
