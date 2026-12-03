// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ramDevice matches the device that hdiutil attach prints.
var ramDevice = regexp.MustCompile(`^/dev/disk[0-9]+$`)

// applyRamdisk makes a RAM disk on macOS and mounts it on t.Dir. It is the
// macOS form of --tmpfs. The sequence is: read the memory size, attach a RAM
// device, make an HFS+ file system on it, then mount it with sudo -n. When a
// step after the attach fails, pit detaches the device.
func applyRamdisk(ctx context.Context, x Exec, t TmpfsSpec) Result {
	out, err := x.Output(ctx, "sysctl", "-n", "hw.memsize")
	if err != nil {
		return Result{"ramdisk", "skipped", "cannot read the memory size"}
	}
	memBytes, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	if err != nil || memBytes == 0 {
		return Result{"ramdisk", "skipped", "cannot read the memory size"}
	}
	memMB := memBytes / (1024 * 1024)
	if uint64(t.SizeMB)*2 > memMB {
		return Result{"ramdisk", "skipped", fmt.Sprintf("%d MiB is more than 50 %% of the memory (%d MiB)", t.SizeMB, memMB)}
	}
	// One sector has 512 bytes, so one MiB has 2048 sectors.
	out, err = x.Output(ctx, "hdiutil", "attach", "-nomount", fmt.Sprintf("ram://%d", t.SizeMB*2048))
	dev := ""
	if f := strings.Fields(strings.TrimSpace(string(out))); len(f) > 0 {
		dev = f[0]
	}
	if err != nil || !ramDevice.MatchString(dev) {
		return Result{"ramdisk", "failed", "hdiutil attach gave no RAM device for " + t.Dir}
	}
	fail := func(step string) Result {
		_ = x.Run(ctx, "hdiutil", "detach", dev)
		return Result{"ramdisk", "failed", step + " failed for " + t.Dir}
	}
	if err := x.Run(ctx, "newfs_hfs", "-v", "pitcrew", dev); err != nil {
		return fail("newfs_hfs")
	}
	if err := x.Run(ctx, "sudo", "-n", "mkdir", "-p", t.Dir); err != nil {
		_ = x.Run(ctx, "hdiutil", "detach", dev)
		return Result{"ramdisk", "skipped", "no root access: sudo -n failed for " + t.Dir}
	}
	if err := x.Run(ctx, "sudo", "-n", "mount", "-t", "hfs", "-o", "noatime,nobrowse", dev, t.Dir); err != nil {
		return fail("mount")
	}
	if err := x.Run(ctx, "sudo", "-n", "chmod", "1777", t.Dir); err != nil {
		return fail("chmod")
	}
	return Result{"ramdisk", "applied", fmt.Sprintf("%s, %d MiB, hfs, device %s", t.Dir, t.SizeMB, dev)}
}
