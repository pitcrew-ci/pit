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

// hdiutilInfo is a text of hdiutil info with one RAM disk (/dev/disk4) and
// one disk image file (/dev/disk5). The form is from the hdiutil manual
// page and memory, not from a macOS run.
const hdiutilInfo = `framework       : 685.40.1
driver          : 10.2v1
images          :
================================================
image-path      : ram://524288
image-alias     :
shadow-path     : <none>
image-type      : read/write
system-image    : TRUE
blockcount      : 524288
blocksize       : 512
writeable       : TRUE
removable       : TRUE
image-encrypted : false
mounting user   : runner
process ID      : 1234
/dev/disk4	                               	/private/tmp/pit-ram
================================================
image-path      : /Users/runner/x.dmg
/dev/disk5	GUID_partition_scheme
/dev/disk5s1	Apple_HFS	/Volumes/x
`

// ramExec returns a fake Exec for a host with 7 GiB of memory. hdiutil
// attach prints dev.
func ramExec(dev string) *fakeExec {
	return &fakeExec{outputs: map[string]string{
		"sysctl -n hw.memsize":                 "7516192768\n",
		"hdiutil attach -nomount ram://524288": dev,
		"hdiutil info":                         hdiutilInfo,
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
	x := ramExec("/dev/disk4          \t\n")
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
	wantCh := []Change{{Kind: "rmdir", Target: dir}, {Kind: "ramdisk", Target: dir, Device: "/dev/disk4"}}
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
	if len(got) != 2 || got[1] != (Change{Kind: "ramdisk", Target: dir, Device: "/dev/disk4"}) {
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
	fakeMount(t, mountPoint{On: dir, Type: "hfs", From: "/dev/disk4"})
	x := ramExec("/dev/disk9\n")
	r := applyRamdisk(context.Background(), x, TmpfsSpec{dir, 256}, mf)
	if r != (Result{"ramdisk", "applied", dir + " is already a RAM disk (device /dev/disk4)"}) {
		t.Fatalf("result %+v", r)
	}
	if want := []string{"sysctl -n hw.memsize", "hdiutil info"}; !reflect.DeepEqual(x.calls, want) {
		t.Fatalf("calls %v", x.calls)
	}
	if got := readChanges(t, mf); len(got) != 1 || got[0] != (Change{Kind: "ramdisk", Target: dir, Device: "/dev/disk4"}) {
		t.Fatalf("manifest %+v", got)
	}

	// An HFS+ mount of a disk image file is not a RAM disk of pit.
	fakeMount(t, mountPoint{On: dir, Type: "hfs", From: "/dev/disk5"})
	x = ramExec("/dev/disk9\n")
	r = applyRamdisk(context.Background(), x, TmpfsSpec{dir, 256}, filepath.Join(t.TempDir(), "m.json"))
	if r.Result != "skipped" || !strings.Contains(r.Reason, "already a mount point") {
		t.Fatalf("other hfs: %+v", r)
	}
	// Another file system: refused, no command.
	fakeMount(t, mountPoint{On: dir, Type: "apfs", From: "/dev/disk3s5"})
	x = ramExec("/dev/disk9\n")
	r = applyRamdisk(context.Background(), x, TmpfsSpec{dir, 256}, mf)
	if r.Result != "skipped" || len(x.calls) != 1 {
		t.Fatalf("apfs: %+v, calls %v", r, x.calls)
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
	if !reflect.DeepEqual(got, map[string]bool{"/dev/disk4": true}) {
		t.Fatalf("%v", got)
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

const mountText = "/dev/disk4 on /private/tmp/pit-ram (hfs, local, nodev, nosuid, noatime, nobrowse, mounted by runner)\n"

func revertExec(info, mount string) *fakeExec {
	return &fakeExec{outputs: map[string]string{"hdiutil info": info, "mount": mount}}
}

func TestRevertRamdisk(t *testing.T) {
	entry := `{"version":1,"changes":[{"kind":"ramdisk","target":"/private/tmp/pit-ram","device":"/dev/disk4"}]}`
	cases := []struct {
		name   string
		entry  string
		x      *fakeExec
		result string
		calls  []string
		kept   bool
	}{
		{"mounted", entry, revertExec(hdiutilInfo, mountText), "applied",
			[]string{"hdiutil info", "mount", "sudo -n umount /private/tmp/pit-ram", "hdiutil detach /dev/disk4"}, false},
		{"not mounted", entry, revertExec(hdiutilInfo, ""), "applied",
			[]string{"hdiutil info", "mount", "hdiutil detach /dev/disk4"}, false},
		{"not a RAM disk", entry, revertExec("", mountText), "skipped", []string{"hdiutil info"}, false},
		{"mounted elsewhere", entry, revertExec(hdiutilInfo, "/dev/disk4 on /Volumes/other (hfs, local)\n"), "skipped",
			[]string{"hdiutil info", "mount"}, false},
		{"bad device", strings.Replace(entry, "/dev/disk4", "/dev/../disk4", 1), revertExec(hdiutilInfo, mountText), "skipped", nil, false},
		{"relative folder", strings.Replace(entry, "/private/tmp/pit-ram", "tmp/x", 1), revertExec(hdiutilInfo, mountText), "skipped", nil, false},
		{"detach fails", entry, func() *fakeExec {
			x := revertExec(hdiutilInfo, mountText)
			x.failOn = "hdiutil detach"
			return x
		}(), "failed", []string{"hdiutil info", "mount", "sudo -n umount /private/tmp/pit-ram", "hdiutil detach /dev/disk4"}, true},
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
