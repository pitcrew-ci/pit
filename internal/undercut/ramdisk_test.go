// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// hdiutilInfo is the text of hdiutil info on macos-15 arm64 (CI run
// 47240301052): one system Cryptex image (/dev/disk3, /dev/disk4 with a
// partition) and the RAM disk of pit (/dev/disk5, 524288 sectors).
const hdiutilInfo = `framework       : 671.140.2.703.1
driver          : 671.140.2.703.1
images          : 2
================================================
image-path      : /System/Library/AssetsV2/com_apple_MobileAsset_PKITrustStore/purpose_auto/6dd55b0d06633a00de6f57ccb910a66a5ba2409a.asset/AssetData/Restore/SECUREPKITRUSTSTOREASSETS_SECUREPKITRUSTSTORE_Cryptex.dmg
image-alias     : /System/Library/AssetsV2/com_apple_MobileAsset_PKITrustStore/purpose_auto/6dd55b0d06633a00de6f57ccb910a66a5ba2409a.asset/AssetData/Restore/SECUREPKITRUSTSTOREASSETS_SECUREPKITRUSTSTORE_Cryptex.dmg
shadow-path     : <none>
icon-path       : <none>
image-type      : <unknown>
system-image    : false
blockcount      : 8192
blocksize       : 512
writeable       : TRUE
autodiskmount   : <unknown>
removable       : TRUE
image-encrypted : <false>
mounting user   : root
mounting mode   : <unknown>
process ID      : <in-kernel>
framework name  : DiskImages
/dev/disk3		
/dev/disk4	EF57347C-0000-11AA-AA11-00306543ECAC	
/dev/disk4s1	41504653-0000-11AA-AA11-00306543ECAC	/System/Library/AssetsV2/com_apple_MobileAsset_PKITrustStore/purpose_auto/6dd55b0d06633a00de6f57ccb910a66a5ba2409a.asset/.AssetData
================================================
image-path      : ram://524288
shadow-path     : <none>
icon-path       : /System/Library/PrivateFrameworks/DiskImages.framework/Resources/CDiskImage.icns
image-type      : read/write
system-image    : false
blockcount      : 524288
blocksize       : 512
writeable       : TRUE
autodiskmount   : false
removable       : TRUE
image-encrypted : false
mounting user   : runner
mounting mode   : <unknown>
process ID      : 2626
framework name  : DiskImages
/dev/disk5		/private/tmp/pit-ram
`

// diskutilPlist is a part of the text of diskutil info -plist for the RAM
// disk of pit. The form is from the diskutil manual page. CI prints the real
// text (macos-e2e, "diskutil info -plist").
const diskutilPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "https://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>DeviceIdentifier</key>
	<string>disk5</string>
	<key>FilesystemType</key>
	<string>hfs</string>
	<key>VolumeName</key>
	<string>pitcrew</string>
</dict>
</plist>
`

// attachText is the text of hdiutil attach -nomount on macos-15 (od -c in
// CI run 47240301052): the device, spaces, a tab, spaces, a tab.
const attachText = "/dev/disk4" + "          " + "\t" + "                             " + "\t\n"

// pitEntry is the manifest entry of the RAM disk in hdiutilInfo.
func pitEntry(dir string) Change {
	return Change{Kind: "ramdisk", Target: dir, Device: "/dev/disk5", Sectors: 524288, Volume: "pitcrew"}
}

// ramExec returns a fake Exec for a host with 7 GiB of memory. hdiutil
// attach prints dev.
func ramExec(dev string) *fakeExec {
	return &fakeExec{outputs: map[string]string{
		"sysctl -n hw.memsize":                 "7516192768\n",
		"hdiutil attach -nomount ram://524288": dev,
		"hdiutil info":                         hdiutilInfo,
		"diskutil info -plist /dev/disk5":      diskutilPlist,
	}}
}

// fakeMount makes statMount give m for the folder m.On.
func fakeMount(t *testing.T, m mountPoint) {
	t.Helper()
	old := statMount
	statMount = func(dir string) (mountPoint, error) {
		if dir == m.On {
			return m, nil
		}
		return mountPoint{On: "/", Type: "apfs", From: "/dev/disk3s1"}, nil
	}
	t.Cleanup(func() { statMount = old })
}

func readChanges(t *testing.T, path string) []Change {
	t.Helper()
	m, err := readManifest(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return m.Changes
}

func ramDir(t *testing.T) (dir, manifest string) {
	t.Helper()
	base := t.TempDir()
	return filepath.Join(resolveDir(base), "ram"), filepath.Join(base, ManifestName)
}

func TestRamdiskCommands(t *testing.T) {
	setup(t, false)
	dir := filepath.Join(resolveDir(t.TempDir()), "ram")
	x := ramExec(attachText)
	o := Options{Profile: "fast", Nosync: "off", OS: "macos", Tmpfs: []TmpfsSpec{{dir, 256}}, AllowPersistent: true}
	res, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"sysctl -n hw.memsize",
		"sudo -n true",
		"hdiutil attach -nomount ram://524288",
		"newfs_hfs -v pitcrew /dev/disk4",
		"sudo -n mount -t hfs -o noatime,nobrowse /dev/disk4 " + dir,
		"sudo -n chmod 1777 " + dir,
	}
	if strings.Join(x.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(x.calls, "\n"))
	}
	if len(res) != 1 || res[0] != (Result{"ramdisk", "applied", dir + ", 256 MiB, hfs, device /dev/disk4"}) {
		t.Fatalf("results %+v", res)
	}
	// The folder entry comes first, so revert removes the folder after the RAM disk.
	wantCh := []Change{{Kind: "rmdir", Target: dir}, {Kind: "ramdisk", Target: dir, Device: "/dev/disk4", Sectors: 524288, Volume: "pitcrew"}}
	if got := readChanges(t, stateManifest()); !reflect.DeepEqual(got, wantCh) {
		t.Fatalf("manifest %+v", got)
	}
}

func TestRamdiskTooLarge(t *testing.T) {
	dir, mf := ramDir(t)
	x := ramExec("/dev/disk4\n")
	r := applyRamdisk(context.Background(), x, TmpfsSpec{dir, 4096}, mf)
	if r.Result != "skipped" || r.Reason != "4096 MiB is more than 50 % of the memory (7168 MiB)" {
		t.Fatalf("result %+v", r)
	}
	if len(x.calls) != 1 || x.calls[0] != "sysctl -n hw.memsize" {
		t.Fatalf("calls %v", x.calls)
	}
}

func TestRamdiskNoMemorySize(t *testing.T) {
	dir, mf := ramDir(t)
	for _, out := range []string{"", "abc\n", "0\n"} {
		x := &fakeExec{outputs: map[string]string{"sysctl -n hw.memsize": out}}
		if out == "" {
			x.outputs = nil // an error
		}
		r := applyRamdisk(context.Background(), x, TmpfsSpec{dir, 256}, mf)
		if r.Result != "skipped" || r.Reason != "cannot read the memory size" || len(x.calls) != 1 {
			t.Fatalf("%q: result %+v, calls %v", out, r, x.calls)
		}
	}
}

func TestRamdiskDetachOnFailure(t *testing.T) {
	for _, step := range []string{"newfs_hfs", "sudo -n mount", "sudo -n chmod"} {
		dir, mf := ramDir(t)
		x := ramExec("/dev/disk4\n")
		x.failOn = step
		r := applyRamdisk(context.Background(), x, TmpfsSpec{dir, 256}, mf)
		if r.Result != "failed" || !strings.HasSuffix(r.Reason, " failed for "+dir) {
			t.Fatalf("%s: result %+v", step, r)
		}
		if last := x.calls[len(x.calls)-1]; last != "hdiutil detach /dev/disk4" {
			t.Fatalf("%s: last call %q", step, last)
		}
		if step == "sudo -n chmod" {
			if prev := x.calls[len(x.calls)-2]; prev != "sudo -n umount "+dir {
				t.Fatalf("chmod: no umount before the detach: %v", x.calls)
			}
		}
		// Nothing stays, so the manifest is empty and the folder is gone.
		if got := readChanges(t, mf); len(got) != 0 {
			t.Fatalf("%s: manifest %+v", step, got)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("%s: folder stays", step)
		}
	}
}

func TestRamdiskDetachFails(t *testing.T) {
	dir, mf := ramDir(t)
	x := ramExec("/dev/disk4\n")
	x.failPref = []string{"sudo -n mount", "hdiutil detach"}
	r := applyRamdisk(context.Background(), x, TmpfsSpec{dir, 256}, mf)
	if r.Result != "failed" || r.Reason != "mount failed for "+dir+"; device /dev/disk4 stays attached" {
		t.Fatalf("result %+v", r)
	}
	// The entry stays for revert.
	got := readChanges(t, mf)
	if len(got) != 2 || got[1] != (Change{Kind: "ramdisk", Target: dir, Device: "/dev/disk4", Sectors: 524288, Volume: "pitcrew"}) {
		t.Fatalf("manifest %+v", got)
	}
}

func TestRamdiskNoSudo(t *testing.T) {
	dir, mf := ramDir(t)
	x := ramExec("/dev/disk4\n")
	x.failSudo = true
	r := applyRamdisk(context.Background(), x, TmpfsSpec{dir, 256}, mf)
	if r.Result != "skipped" || r.Reason != "no root access: sudo -n failed for "+dir {
		t.Fatalf("result %+v", r)
	}
	for _, c := range x.calls {
		if strings.HasPrefix(c, "hdiutil") {
			t.Fatalf("hdiutil ran: %v", x.calls)
		}
	}
}

func TestRamdiskBadDevice(t *testing.T) {
	dir, mf := ramDir(t)
	x := ramExec("error\n")
	r := applyRamdisk(context.Background(), x, TmpfsSpec{dir, 256}, mf)
	if r.Result != "failed" {
		t.Fatalf("result %+v", r)
	}
	for _, c := range x.calls {
		if strings.HasPrefix(c, "newfs_hfs") || strings.HasPrefix(c, "hdiutil detach") {
			t.Fatalf("calls %v", x.calls)
		}
	}
	// A device in a text of an unexpected form is detached.
	x = ramExec("created: /dev/disk7\n")
	r = applyRamdisk(context.Background(), x, TmpfsSpec{dir, 256}, mf)
	if r.Result != "failed" || x.calls[len(x.calls)-1] != "hdiutil detach /dev/disk7" {
		t.Fatalf("result %+v, calls %v", r, x.calls)
	}
	if got := readChanges(t, mf); len(got) != 0 {
		t.Fatalf("manifest %+v", got)
	}
}

func TestRamdiskSecondCall(t *testing.T) {
	dir, mf := ramDir(t)
	os.Mkdir(dir, 0o755)
	fakeMount(t, mountPoint{On: dir, Type: "hfs", From: "/dev/disk5"})
	if err := addChange(mf, pitEntry(dir)); err != nil {
		t.Fatal(err)
	}
	x := ramExec("/dev/disk9\n")
	r := applyRamdisk(context.Background(), x, TmpfsSpec{dir, 256}, mf)
	if r != (Result{"ramdisk", "applied", dir + " is already a RAM disk of pit (device /dev/disk5)"}) {
		t.Fatalf("result %+v", r)
	}
	if want := []string{"sysctl -n hw.memsize", "hdiutil info", "diskutil info -plist /dev/disk5"}; !reflect.DeepEqual(x.calls, want) {
		t.Fatalf("calls %v", x.calls)
	}
	if got := readChanges(t, mf); len(got) != 1 || got[0] != pitEntry(dir) {
		t.Fatalf("manifest %+v", got)
	}
	// Another size: the RAM disk stays, and the reason says so.
	x = ramExec("/dev/disk9\n")
	r = applyRamdisk(context.Background(), x, TmpfsSpec{dir, 2048}, mf)
	if r.Result != "applied" || !strings.HasSuffix(r.Reason, "; size stays 256 MiB") {
		t.Fatalf("size: %+v", r)
	}
}

func TestRamdiskForeignMount(t *testing.T) {
	dir, _ := ramDir(t)
	os.Mkdir(dir, 0o755)
	other := pitEntry(dir)
	other.Sectors = 2048
	named := diskutilPlist
	cases := []struct {
		name  string
		mount mountPoint
		entry *Change
		plist string
	}{
		// A RAM disk of the user or of another tool: no manifest entry.
		{"no entry", mountPoint{On: dir, Type: "hfs", From: "/dev/disk5"}, nil, named},
		// The device number is reused by a RAM disk of another size.
		{"other size", mountPoint{On: dir, Type: "hfs", From: "/dev/disk5"}, &other, named},
		// The volume name is not the name that pit gives.
		{"other name", mountPoint{On: dir, Type: "hfs", From: "/dev/disk5"}, nil, strings.Replace(named, "<string>pitcrew</string>", "<string>cache</string>", 1)},
		// An HFS+ volume of a disk image file with partitions.
		{"disk image", mountPoint{On: dir, Type: "hfs", From: "/dev/disk4"}, nil, named},
		{"apfs", mountPoint{On: dir, Type: "apfs", From: "/dev/disk3s5"}, nil, named},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mf := filepath.Join(t.TempDir(), ManifestName)
			e := c.entry
			if c.name == "other name" || c.name == "disk image" {
				pe := pitEntry(dir)
				pe.Device = c.mount.From
				e = &pe
			}
			if e != nil {
				if err := addChange(mf, *e); err != nil {
					t.Fatal(err)
				}
			}
			before := readChanges(t, mf)
			fakeMount(t, c.mount)
			x := ramExec("/dev/disk9\n")
			x.outputs["diskutil info -plist /dev/disk5"] = c.plist
			r := applyRamdisk(context.Background(), x, TmpfsSpec{dir, 256}, mf)
			if r != (Result{"ramdisk", "skipped", dir + " is already a mount point; pit does not mount on it"}) {
				t.Fatalf("result %+v", r)
			}
			if got := readChanges(t, mf); !reflect.DeepEqual(got, before) {
				t.Fatalf("manifest changed: %+v", got)
			}
			for _, call := range x.calls {
				if strings.HasPrefix(call, "hdiutil attach") || strings.HasPrefix(call, "sudo") {
					t.Fatalf("calls %v", x.calls)
				}
			}
		})
	}
}

func TestRamdiskPersistentRunner(t *testing.T) {
	setup(t, false)
	x := ramExec("/dev/disk4\n")
	o := Options{Profile: "fast", Nosync: "off", OS: "macos", Tmpfs: []TmpfsSpec{{"/x", 256}}}
	res, _ := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if len(res) != 1 || res[0].Action != "ramdisk" || res[0].Result != "skipped" || len(x.calls) != 0 {
		t.Fatalf("results %+v, calls %v", res, x.calls)
	}
}

func TestRamImages(t *testing.T) {
	got := ramImages(hdiutilInfo)
	if !reflect.DeepEqual(got, map[string]ramImage{"/dev/disk5": {Sectors: 524288}}) {
		t.Fatalf("%v", got)
	}
	// A ram:// image with a partition map is not a RAM disk of pit.
	parted := strings.Replace(hdiutilInfo, "/dev/disk5\t\t/private/tmp/pit-ram",
		"/dev/disk5\tGUID_partition_scheme\t\n/dev/disk5s1\tApple_HFS\t/Volumes/x", 1)
	if got := ramImages(parted); !got["/dev/disk5"].Partitioned {
		t.Fatalf("%v", got)
	}
}

func TestPlistString(t *testing.T) {
	if got := plistString(diskutilPlist, "VolumeName"); got != "pitcrew" {
		t.Fatalf("%q", got)
	}
	if got := plistString(diskutilPlist, "MountPoint"); got != "" {
		t.Fatalf("%q", got)
	}
}

func TestMountedOn(t *testing.T) {
	text := "/dev/disk3s1s1 on / (apfs, sealed, local, read-only, journaled)\n" +
		"/dev/disk4 on /private/tmp/pit ram (hfs, local, nodev, nosuid, noatime, nobrowse, mounted by runner)\n"
	if got := mountedOn(text, "/dev/disk4"); got != "/private/tmp/pit ram" {
		t.Fatalf("%q", got)
	}
	if got := mountedOn(text, "/dev/disk3"); got != "" {
		t.Fatalf("%q", got)
	}
}

// mountText is a line of mount on macos-15 (CI run 47240301052).
const mountText = "/dev/disk5 on /private/tmp/pit-ram (hfs, local, noatime, nobrowse)\n"

func revertExec(info, mount string) *fakeExec {
	return &fakeExec{outputs: map[string]string{"hdiutil info": info, "mount": mount, "diskutil info -plist /dev/disk5": diskutilPlist}}
}

func TestRevertRamdisk(t *testing.T) {
	entry := `{"version":1,"changes":[{"kind":"ramdisk","target":"/private/tmp/pit-ram","device":"/dev/disk5","sectors":524288,"volume":"pitcrew"}]}`
	parted := strings.Replace(hdiutilInfo, "/dev/disk5\t\t/private/tmp/pit-ram",
		"/dev/disk5\tGUID_partition_scheme\t\n/dev/disk5s1\tApple_HFS\t", 1)
	read := []string{"hdiutil info", "mount", "diskutil info -plist /dev/disk5"}
	cases := []struct {
		name   string
		entry  string
		x      *fakeExec
		result string
		calls  []string
		kept   bool
	}{
		{"mounted", entry, revertExec(hdiutilInfo, mountText), "applied",
			append(read[:3:3], "sudo -n umount /private/tmp/pit-ram", "hdiutil detach /dev/disk5"), false},
		{"not mounted", entry, revertExec(hdiutilInfo, ""), "applied",
			append(read[:3:3], "hdiutil detach /dev/disk5"), false},
		{"not a RAM disk", entry, revertExec("", mountText), "skipped", []string{"hdiutil info"}, false},
		{"mounted elsewhere", entry, revertExec(hdiutilInfo, "/dev/disk5 on /Volumes/other (hfs, local)\n"), "skipped",
			[]string{"hdiutil info", "mount"}, false},
		{"reused number", strings.Replace(entry, "524288", "2048", 1), revertExec(hdiutilInfo, ""), "skipped",
			[]string{"hdiutil info"}, false},
		{"partitions in hdiutil info", entry, revertExec(parted, ""), "skipped", []string{"hdiutil info"}, false},
		{"partition mounted", entry, revertExec(hdiutilInfo, "/dev/disk5s1 on /Volumes/x (hfs, local)\n"), "skipped",
			[]string{"hdiutil info", "mount"}, false},
		{"other volume name", entry, func() *fakeExec {
			x := revertExec(hdiutilInfo, "")
			x.outputs["diskutil info -plist /dev/disk5"] = strings.Replace(diskutilPlist, "pitcrew", "cache", 1)
			return x
		}(), "skipped", read, false},
		{"diskutil fails", entry, func() *fakeExec {
			x := revertExec(hdiutilInfo, "")
			delete(x.outputs, "diskutil info -plist /dev/disk5")
			return x
		}(), "skipped", read, false},
		{"old entry", `{"version":1,"changes":[{"kind":"ramdisk","target":"/private/tmp/pit-ram","device":"/dev/disk5"}]}`,
			revertExec(hdiutilInfo, mountText), "skipped", nil, false},
		{"bad device", strings.Replace(entry, "/dev/disk5", "/dev/../disk5", 1), revertExec(hdiutilInfo, mountText), "skipped", nil, false},
		{"relative folder", strings.Replace(entry, "/private/tmp/pit-ram", "tmp/x", 1), revertExec(hdiutilInfo, mountText), "skipped", nil, false},
		{"detach fails", entry, func() *fakeExec {
			x := revertExec(hdiutilInfo, mountText)
			x.failOn = "hdiutil detach"
			return x
		}(), "failed", append(read[:3:3], "sudo -n umount /private/tmp/pit-ram", "hdiutil detach /dev/disk5"), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setup(t, false)
			writeManifestFile(t, stateManifest(), c.entry, 0o600)
			res, _ := Revert(context.Background(), ci.Context{}, "test", c.x)
			if len(res) != 1 || res[0].Action != "revert_ramdisk" || res[0].Result != c.result {
				t.Fatalf("results %+v", res)
			}
			if !reflect.DeepEqual(c.x.calls, c.calls) {
				t.Fatalf("calls %v", c.x.calls)
			}
			if kept := len(readChanges(t, stateManifest())) == 1; kept != c.kept {
				t.Fatalf("entry kept = %v", kept)
			}
		})
	}
}
