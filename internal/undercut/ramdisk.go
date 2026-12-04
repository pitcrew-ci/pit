// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ramDevice matches the device that hdiutil attach prints.
var ramDevice = regexp.MustCompile(`^/dev/disk[0-9]+$`)

// anyDevice finds a whole-disk device in a text.
var anyDevice = regexp.MustCompile(`/dev/disk[0-9]+`)

// mountPoint is the mount that holds a folder (macOS statfs data).
type mountPoint struct {
	On, Type, From string
}

// statMount returns the mount that holds a folder. Tests change it.
var statMount = statfsMount

// resolvePath resolves the symbolic links of the longest part of p that
// exists. On macOS /tmp resolves to /private/tmp, and statfs gives the
// resolved path.
func resolvePath(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(resolvePath(parent), filepath.Base(p))
}

// ramImages returns the whole-disk devices of the ram:// images in the text
// of hdiutil info.
func ramImages(info string) map[string]bool {
	out := map[string]bool{}
	ram := false
	for _, line := range strings.Split(info, "\n") {
		if strings.HasPrefix(line, "=====") {
			ram = false
			continue
		}
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "image-path" {
			ram = strings.HasPrefix(strings.TrimSpace(v), "ram://")
			continue
		}
		f := strings.Fields(line)
		if !ram || len(f) == 0 || !strings.HasPrefix(f[0], "/dev/disk") {
			continue
		}
		if d := anyDevice.FindString(f[0]); d != "" {
			out[d] = true
		}
	}
	return out
}

// pitRamdisk reads the mount at dir. mounted is true when dir is a mount
// point. ours is true when the mount is HFS+ on a device of a ram:// image
// in hdiutil info.
func pitRamdisk(ctx context.Context, x Exec, dir string) (dev string, mounted, ours bool, err error) {
	m, err := statMount(dir)
	if err != nil || m.On != dir {
		return "", false, false, nil // not a mount point
	}
	if m.Type != "hfs" || !ramDevice.MatchString(m.From) {
		return m.From, true, false, nil
	}
	info, err := x.Output(ctx, "hdiutil", "info")
	if err != nil {
		return m.From, true, false, fmt.Errorf("hdiutil info failed")
	}
	return m.From, true, ramImages(string(info))[m.From], nil
}

// applyRamdisk makes a RAM disk on macOS and mounts it on t.Dir. It is the
// macOS form of --tmpfs. pit records each folder that it makes and the RAM
// disk in the revert manifest. When a step after the attach fails, pit
// detaches the device.
func applyRamdisk(ctx context.Context, x Exec, t TmpfsSpec, manifest string) Result {
	t.Dir = resolvePath(t.Dir)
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
	// A second call must not stack a second RAM disk on the first one.
	dev, mounted, ours, err := pitRamdisk(ctx, x, t.Dir)
	switch {
	case err != nil:
		return Result{"ramdisk", "failed", "cannot read the mount of " + t.Dir + ": " + err.Error()}
	case mounted && ours:
		if err := addChange(manifest, Change{Kind: changeRamdisk, Target: t.Dir, Device: dev}); err != nil {
			return Result{"ramdisk", "failed", "cannot write the revert manifest: " + err.Error()}
		}
		return Result{"ramdisk", "applied", t.Dir + " is already a RAM disk (device " + dev + ")"}
	case mounted:
		return Result{"ramdisk", "skipped", t.Dir + " is already a mount point; pit does not mount on it"}
	}
	if err := x.Run(ctx, "sudo", "-n", "true"); err != nil {
		return Result{"ramdisk", "skipped", "no root access: sudo -n failed for " + t.Dir}
	}
	made, _, res := makeMountPoint(ctx, x, t.Dir, manifest)
	if res != nil {
		r := *res
		r.Action = "ramdisk"
		return r
	}
	undoDirs := func() {
		for i := len(made) - 1; i >= 0; i-- {
			_ = os.Remove(made[i]) // empty: nothing was mounted
			_ = removeChange(manifest, Change{Kind: changeRmdir, Target: made[i]})
		}
	}

	// One sector has 512 bytes, so one MiB has 2048 sectors.
	out, err = x.Output(ctx, "hdiutil", "attach", "-nomount", fmt.Sprintf("ram://%d", t.SizeMB*2048))
	dev = ""
	if f := strings.Fields(strings.TrimSpace(string(out))); len(f) > 0 {
		dev = f[0]
	}
	if err != nil || !ramDevice.MatchString(dev) {
		note := ""
		// A device can be attached when the text has an unexpected form.
		if other := anyDevice.FindString(string(out)); err == nil && other != "" {
			note = detach(ctx, x, other, "")
		}
		undoDirs()
		return Result{"ramdisk", "failed", "hdiutil attach gave no RAM device for " + t.Dir + note}
	}
	ch := Change{Kind: changeRamdisk, Target: t.Dir, Device: dev}
	if err := addChange(manifest, ch); err != nil {
		note := detach(ctx, x, dev, "")
		undoDirs()
		return Result{"ramdisk", "failed", "cannot write the revert manifest: " + err.Error() + note}
	}
	fail := func(step, mountedOn string) Result {
		note := detach(ctx, x, dev, mountedOn)
		if note == "" {
			// Nothing stays: the entries are not necessary.
			_ = removeChange(manifest, ch)
			undoDirs()
		}
		return Result{"ramdisk", "failed", step + " failed for " + t.Dir + note}
	}
	if err := x.Run(ctx, "newfs_hfs", "-v", "pitcrew", dev); err != nil {
		return fail("newfs_hfs", "")
	}
	if err := x.Run(ctx, "sudo", "-n", "mount", "-t", "hfs", "-o", "noatime,nobrowse", dev, t.Dir); err != nil {
		return fail("mount", "")
	}
	if err := x.Run(ctx, "sudo", "-n", "chmod", "1777", t.Dir); err != nil {
		return fail("chmod", t.Dir)
	}
	return Result{"ramdisk", "applied", fmt.Sprintf("%s, %d MiB, hfs, device %s", t.Dir, t.SizeMB, dev)}
}

// detach removes a RAM device. When mountedOn is set, it unmounts that
// folder first. It returns "" on success, else a note for the reason text.
func detach(ctx context.Context, x Exec, dev, mountedOn string) string {
	if mountedOn != "" {
		if err := x.Run(ctx, "sudo", "-n", "umount", mountedOn); err != nil {
			return "; device " + dev + " stays attached and mounted"
		}
	}
	if err := x.Run(ctx, "hdiutil", "detach", dev); err != nil {
		return "; device " + dev + " stays attached"
	}
	return ""
}
