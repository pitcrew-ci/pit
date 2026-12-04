// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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

// ramVolume is the HFS+ volume name that pit gives a RAM disk.
const ramVolume = "pitcrew"

// ramImage is one ram:// image in hdiutil info.
type ramImage struct {
	Sectors     int64 // blockcount: the size in 512-byte sectors
	Partitioned bool  // the image has a device with a partition (diskNsM)
}

// ramImages returns the ram:// images in the text of hdiutil info, by their
// whole-disk device.
func ramImages(info string) map[string]ramImage {
	out := map[string]ramImage{}
	ram := false
	var sectors int64
	var devs []string
	parted := false
	flush := func() {
		if ram {
			for _, d := range devs {
				out[d] = ramImage{Sectors: sectors, Partitioned: parted}
			}
		}
		ram, sectors, devs, parted = false, 0, nil, false
	}
	for _, line := range strings.Split(info, "\n") {
		if strings.HasPrefix(line, "=====") {
			flush()
			continue
		}
		if k, v, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, "/dev/") {
			switch strings.TrimSpace(k) {
			case "image-path":
				ram = strings.HasPrefix(strings.TrimSpace(v), "ram://")
			case "blockcount":
				sectors, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			}
			continue
		}
		f := strings.Fields(line)
		if len(f) == 0 || !strings.HasPrefix(f[0], "/dev/disk") {
			continue
		}
		if ramDevice.MatchString(f[0]) {
			devs = append(devs, f[0])
		} else {
			parted = true
		}
	}
	flush()
	return out
}

// hfsMark returns the create date in the HFS+ volume header of dev.
// newfs_hfs writes it, so it marks one file system that pit made. Tests
// change it.
var hfsMark = readHFSMark

// readHFSMark reads the first 4096 bytes of the raw device. The user who
// attached the RAM disk can read it: CI measured that newfs_hfs writes it
// without sudo.
func readHFSMark(dev string) (uint32, error) {
	f, err := os.Open("/dev/r" + strings.TrimPrefix(dev, "/dev/"))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	buf := make([]byte, 4096)
	if _, err := io.ReadFull(f, buf); err != nil {
		return 0, err
	}
	return parseHFSMark(buf)
}

// parseHFSMark reads the volume header at byte 1024: the signature "H+"
// (or "HX" for a case-sensitive volume), and the create date at byte 16 of
// the header.
func parseHFSMark(b []byte) (uint32, error) {
	if len(b) < 1024+20 {
		return 0, errors.New("the device is too small")
	}
	h := b[1024:]
	if sig := string(h[0:2]); sig != "H+" && sig != "HX" {
		return 0, errors.New("no HFS+ volume header")
	}
	c := binary.BigEndian.Uint32(h[16:20])
	if c == 0 {
		return 0, errors.New("the HFS+ volume header has no create date")
	}
	return c, nil
}

// pitRamdisk reads the mount at dir. mounted is true when dir is a mount
// point. ours is true only when the manifest has a ramdisk entry for dir
// and the device, and the device agrees with it: a ram:// image with the
// recorded size, no partitions, and the recorded HFS+ create date. img is
// the image when ours is true.
func pitRamdisk(ctx context.Context, x Exec, dir, manifest string) (dev string, mounted, ours bool, img ramImage, err error) {
	m, err := statMount(dir)
	if err != nil || m.On != dir {
		return "", false, false, img, nil // not a mount point
	}
	if m.Type != "hfs" || !ramDevice.MatchString(m.From) {
		return m.From, true, false, img, nil
	}
	man, err := readManifest(manifest)
	if err != nil {
		return m.From, true, false, img, nil // no entry, so not a RAM disk of pit
	}
	var entry *Change
	for i, ch := range man.Changes {
		if ch.Kind == changeRamdisk && ch.Target == dir && ch.Device == m.From {
			entry = &man.Changes[i]
		}
	}
	if entry == nil {
		return m.From, true, false, img, nil
	}
	info, err := x.Output(ctx, "hdiutil", "info")
	if err != nil {
		return m.From, true, false, img, fmt.Errorf("hdiutil info failed")
	}
	img, ok := ramImages(string(info))[m.From]
	if !ok || img.Partitioned || img.Sectors != entry.Sectors || entry.Created == 0 {
		return m.From, true, false, img, nil
	}
	mark, err := hfsMark(m.From)
	return m.From, true, err == nil && mark == entry.Created, img, nil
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
	// pit accepts only a RAM disk that its manifest records.
	sectors := int64(t.SizeMB) * 2048 // one MiB has 2048 sectors of 512 bytes
	dev, mounted, ours, img, err := pitRamdisk(ctx, x, t.Dir, manifest)
	switch {
	case err != nil:
		return Result{"ramdisk", "failed", "cannot read the mount of " + t.Dir + ": " + err.Error()}
	case mounted && ours:
		note := ""
		if img.Sectors != sectors {
			note = fmt.Sprintf("; size stays %d MiB", img.Sectors/2048)
		}
		return Result{"ramdisk", "applied", t.Dir + " is already a RAM disk of pit (device " + dev + ")" + note}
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

	out, err = x.Output(ctx, "hdiutil", "attach", "-nomount", fmt.Sprintf("ram://%d", sectors))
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
	ch := Change{Kind: changeRamdisk, Target: t.Dir, Device: dev, Sectors: sectors}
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
	if err := x.Run(ctx, "newfs_hfs", "-v", ramVolume, dev); err != nil {
		return fail("newfs_hfs", "")
	}
	// The create date marks the file system. Revert and a second call
	// accept the device only with this mark.
	mark, err := hfsMark(dev)
	if err != nil {
		return fail("reading the HFS+ header ("+err.Error()+")", "")
	}
	marked := ch
	marked.Created = mark
	if err := replaceChange(manifest, ch, marked); err != nil {
		return fail("writing the revert manifest ("+err.Error()+")", "")
	}
	ch = marked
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
