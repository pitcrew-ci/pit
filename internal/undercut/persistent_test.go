// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
)

func hosted() ci.Context {
	return ci.Context{InActions: true, RunnerEnvironment: "github-hosted"}
}

func find(res []Result, action string) *Result {
	for i := range res {
		if res[i].Action == action {
			return &res[i]
		}
	}
	return nil
}

func hostChange(calls []string) bool {
	for _, c := range calls {
		if strings.HasPrefix(c, "sudo") {
			return true
		}
	}
	return false
}

func TestPersistentRefusesHostChanges(t *testing.T) {
	xd := resolveDir(t.TempDir())
	setup(t, false)
	for _, c := range []ci.Context{
		{},
		{InActions: true, RunnerEnvironment: "self-hosted"},
		{InActions: true},
	} {
		x := &fakeExec{active: map[string]bool{"apt-daily.timer": true}}
		o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{xd, 64}}, Hygiene: true}
		res, err := Run(context.Background(), c, o, x, t.TempDir(), &strings.Builder{})
		if err != nil {
			t.Fatal(err)
		}
		if hostChange(x.calls) {
			t.Errorf("%+v: host change on a persistent runner: %v", c, x.calls)
		}
		for _, a := range []string{"tmpfs", "hygiene"} {
			r := find(res, a)
			if r == nil || r.Result != "skipped" || !strings.Contains(r.Reason, "--allow-persistent") {
				t.Errorf("%+v: %s = %+v, want skipped with the flag name", c, a, r)
			}
		}
	}
}

func stateManifest() string {
	return filepath.Join(os.Getenv("XDG_STATE_HOME"), "pitcrew", ManifestName)
}

// writeMountInfo points the mount table at a file with these lines.
func writeMountInfo(t *testing.T, lines ...string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "mountinfo")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := mountInfoPath
	mountInfoPath = p
	t.Cleanup(func() { mountInfoPath = old })
	// On a macOS host, isMountPoint reads statfs first. The fake table wins.
	oldStat := statMount
	statMount = func(string) (mountPoint, error) { return mountPoint{}, errors.New("the test uses the mount table") }
	t.Cleanup(func() { statMount = oldStat })
}

func mountLine(dir, fstype, source string) string {
	return "36 35 0:30 / " + dir + " rw,relatime shared:1 - " + fstype + " " + source + " rw,size=65536k"
}

func writeManifestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestPersistentAllowedWithFlag(t *testing.T) {
	xd := resolveDir(t.TempDir())
	results := setup(t, false)
	writeMountInfo(t)
	x := &fakeExec{active: map[string]bool{"apt-daily.timer": true, "snapd.service": true}}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{xd, 64}}, Hygiene: true, AllowPersistent: true}
	res, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if r := find(res, "tmpfs"); r == nil || r.Result != "applied" {
		t.Errorf("tmpfs = %+v", r)
	}
	if r := find(res, "hygiene"); r == nil || r.Result != "applied" {
		t.Errorf("hygiene = %+v", r)
	}
	// The manifest is in the state folder, not in the results folder.
	data, err := os.ReadFile(stateManifest())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(results, ManifestName)); err == nil {
		t.Error("manifest in the results folder of a persistent runner")
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	want := []Change{{Kind: "umount", Target: xd}, {Kind: "unmask", Target: "apt-daily.timer"}, {Kind: "unmask", Target: "snapd.service"}}
	if m.Version != 1 || !reflect.DeepEqual(m.Changes, want) {
		t.Errorf("manifest = %+v, want %v", m, want)
	}
	wantCalls := []string{
		"sudo -n true",
		"sudo -n mount -t tmpfs -o size=64m,uid=" + uid + ",gid=" + gid + ",mode=1777 pit-undercut " + xd,
	}
	for _, u := range HygieneUnits {
		wantCalls = append(wantCalls, "systemctl is-active --quiet "+u)
	}
	wantCalls = append(wantCalls,
		"sudo -n systemctl stop -- apt-daily.timer", "sudo -n systemctl mask --runtime -- apt-daily.timer",
		"sudo -n systemctl stop -- snapd.service", "sudo -n systemctl mask --runtime -- snapd.service")
	if !reflect.DeepEqual(x.calls, wantCalls) {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(x.calls, "\n"), strings.Join(wantCalls, "\n"))
	}
}

func TestHostedWritesManifestToo(t *testing.T) {
	xd := resolveDir(t.TempDir())
	results := setup(t, false)
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{xd, 64}}}
	if _, err := Run(context.Background(), hosted(), o, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(results + "/" + ManifestName); err != nil {
		t.Fatal(err)
	}
}

func TestPersistentNosyncSkipBecomesCount(t *testing.T) {
	setup(t, false)
	var out strings.Builder
	res, err := Run(context.Background(), ci.Context{}, Options{Profile: "fast", Nosync: "skip"}, &fakeExec{}, t.TempDir(), &out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "NOSYNC_MODE='count'") {
		t.Errorf("export lines = %q, want mode count", out.String())
	}
	r := find(res, "nosync")
	if r == nil || r.Result != "applied" || !strings.Contains(r.Reason, "--allow-persistent") {
		t.Errorf("nosync = %+v", r)
	}
	out.Reset()
	if _, err := Run(context.Background(), ci.Context{}, Options{Profile: "fast", Nosync: "skip", AllowPersistent: true}, &fakeExec{}, t.TempDir(), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "NOSYNC_MODE='skip'") {
		t.Errorf("export lines = %q, want mode skip", out.String())
	}
}

func TestRevertOrderAndIdempotence(t *testing.T) {
	xd := resolveDir(t.TempDir())
	results := setup(t, false)
	writeMountInfo(t, mountLine(xd, "tmpfs", "pit-undercut"))
	x := &fakeExec{active: map[string]bool{"apt-daily.timer": true, "snapd.service": true}}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{xd, 64}}, Hygiene: true, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	rx := &fakeExec{}
	res, err := Revert(context.Background(), ci.Context{}, "test", rx, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	// Newest first: the units in reverse order, then the tmpfs.
	want := []string{
		"sudo -n systemctl unmask --runtime -- snapd.service", "sudo -n systemctl start -- snapd.service",
		"sudo -n systemctl unmask --runtime -- apt-daily.timer", "sudo -n systemctl start -- apt-daily.timer",
		"sudo -n umount -- " + xd,
	}
	if !reflect.DeepEqual(rx.calls, want) {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(rx.calls, "\n"), strings.Join(want, "\n"))
	}
	if len(res) != 3 {
		t.Errorf("results = %+v", res)
	}
	if _, err := os.Stat(stateManifest()); !os.IsNotExist(err) {
		t.Errorf("manifest still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(results, ManifestName)); !os.IsNotExist(err) {
		t.Errorf("manifest in the results folder: %v", err)
	}
	rx2 := &fakeExec{}
	res, err = Revert(context.Background(), ci.Context{}, "test", rx2, &strings.Builder{})
	if err != nil || len(rx2.calls) != 0 {
		t.Errorf("second revert: err=%v calls=%v", err, rx2.calls)
	}
	if len(res) != 1 || res[0].Result != "skipped" {
		t.Errorf("second revert results = %+v", res)
	}
}

func TestRevertFindsTheResultsFolderManifest(t *testing.T) {
	xd := resolveDir(t.TempDir())
	// A hosted run writes the manifest to the results folder.
	results := setup(t, false)
	writeMountInfo(t, mountLine(xd, "tmpfs", "pit-undercut"))
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{xd, 64}}}
	if _, err := Run(context.Background(), hosted(), o, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(results, ManifestName)); err != nil {
		t.Fatal(err)
	}
	rx := &fakeExec{}
	if _, err := Revert(context.Background(), hosted(), "test", rx, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rx.calls, []string{"sudo -n umount -- " + xd}) {
		t.Errorf("calls = %v", rx.calls)
	}
}

func TestRevertKeepsFailedEntriesForRetry(t *testing.T) {
	xd := resolveDir(t.TempDir())
	setup(t, false)
	writeMountInfo(t, mountLine(xd, "tmpfs", "pit-undercut"))
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{xd, 64}}, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	rx := &fakeExec{failPref: []string{"sudo -n umount"}}
	if _, err := Revert(context.Background(), ci.Context{}, "test", rx, &strings.Builder{}); err == nil {
		t.Fatal("want an error when umount fails")
	}
	if _, err := os.Stat(stateManifest()); err != nil {
		t.Fatalf("manifest must stay for a retry: %v", err)
	}
	rx = &fakeExec{}
	if _, err := Revert(context.Background(), ci.Context{}, "test", rx, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
}

func TestRevertDropsEntriesThatPitCannotHaveMade(t *testing.T) {
	setup(t, false)
	writeMountInfo(t,
		mountLine("/mnt", "ext4", "/dev/sda1"),
		mountLine("/y", "tmpfs", "tmpfs"),
		mountLine("/z", "tmpfs", "pit-undercut"),
		mountLine("/z", "ext4", "/dev/sdb1")) // a later mount hides the tmpfs
	body := `{"version":1,"changes":[
	 {"kind":"unmask","target":"poweroff.target"},
	 {"kind":"unmask","target":"--now"},
	 {"kind":"mount","target":"/mnt"},
	 {"kind":"umount","target":"/mnt"},
	 {"kind":"umount","target":"/y"},
	 {"kind":"umount","target":"/z"},
	 {"kind":"umount","target":"relative/dir"},
	 {"kind":"umount","target":"/a/../mnt"},
	 {"kind":"umount","target":"-a"}]}`
	writeManifestFile(t, stateManifest(), body, 0o600)
	rx := &fakeExec{}
	res, err := Revert(context.Background(), ci.Context{}, "test", rx, &strings.Builder{})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(rx.calls) != 0 {
		t.Errorf("commands ran for bad entries: %v", rx.calls)
	}
	if len(res) != 9 {
		t.Fatalf("results = %+v", res)
	}
	for _, r := range res {
		if r.Result != "skipped" {
			t.Errorf("result = %+v, want skipped", r)
		}
	}
	if _, err := os.Stat(stateManifest()); !os.IsNotExist(err) {
		t.Errorf("bad entries must be dropped, manifest still there: %v", err)
	}
}

func TestRevertRefusesAnUntrustedManifest(t *testing.T) {
	cases := map[string]struct {
		body string
		mode os.FileMode
	}{
		"not JSON":       {"{nope", 0o600},
		"wrong version":  {`{"version":2,"changes":[{"kind":"unmask","target":"snapd.service"}]}`, 0o600},
		"no version":     {`{"changes":[{"kind":"unmask","target":"snapd.service"}]}`, 0o600},
		"group writable": {`{"version":1,"changes":[{"kind":"unmask","target":"snapd.service"}]}`, 0o660},
		"world writable": {`{"version":1,"changes":[{"kind":"unmask","target":"snapd.service"}]}`, 0o666},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			setup(t, false)
			writeManifestFile(t, stateManifest(), tc.body, tc.mode)
			rx := &fakeExec{}
			res, err := Revert(context.Background(), ci.Context{}, "test", rx, &strings.Builder{})
			if err == nil {
				t.Fatal("want an error")
			}
			if len(rx.calls) != 0 {
				t.Errorf("commands ran: %v", rx.calls)
			}
			if len(res) != 1 || res[0].Result != "failed" || !strings.Contains(res[0].Reason, "refused") {
				t.Errorf("results = %+v", res)
			}
			if _, err := os.Stat(stateManifest()); err != nil {
				t.Errorf("pit must keep a manifest that it refuses: %v", err)
			}
		})
	}
}

func TestRevertRefusesASymlinkManifest(t *testing.T) {
	setup(t, false)
	target := filepath.Join(t.TempDir(), "real.json")
	writeManifestFile(t, target, `{"version":1,"changes":[]}`, 0o600)
	if err := os.MkdirAll(filepath.Dir(stateManifest()), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, stateManifest()); err != nil {
		t.Skip("no symlink: ", err)
	}
	if _, err := Revert(context.Background(), ci.Context{}, "test", &fakeExec{}, &strings.Builder{}); err == nil {
		t.Fatal("want an error for a symlink")
	}
}

func TestFailedMountLeavesNoEntry(t *testing.T) {
	xd := resolveDir(t.TempDir())
	setup(t, false)
	writeMountInfo(t, mountLine(xd, "ext4", "/dev/sda1")) // an older mount at /x
	x := &fakeExec{failPref: []string{"sudo -n mount"}}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{xd, 64}}, AllowPersistent: true}
	res, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if r := find(res, "tmpfs"); r == nil || r.Result != "failed" {
		t.Fatalf("tmpfs = %+v", r)
	}
	rx := &fakeExec{}
	if _, err := Revert(context.Background(), ci.Context{}, "test", rx, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if len(rx.calls) != 0 {
		t.Errorf("revert unmounted an older mount: %v", rx.calls)
	}
}

func TestSecondRunDoesNotStackAMount(t *testing.T) {
	xd := resolveDir(t.TempDir())
	setup(t, false)
	writeMountInfo(t, mountLine(xd, "tmpfs", "pit-undercut"))
	x := &fakeExec{}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{xd, 64}}, AllowPersistent: true}
	res, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if len(x.calls) != 0 {
		t.Errorf("commands ran for a directory that has a pit tmpfs: %v", x.calls)
	}
	if r := find(res, "tmpfs"); r == nil || r.Result != "applied" || !strings.Contains(r.Reason, "already mounted") {
		t.Errorf("tmpfs = %+v", r)
	}
}

func TestStopFailureLeavesNoEntry(t *testing.T) {
	setup(t, false)
	x := &fakeExec{active: map[string]bool{"snapd.service": true}, failPref: []string{"sudo -n systemctl stop"}}
	o := Options{Profile: "fast", Nosync: "off", Hygiene: true, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stateManifest()); !os.IsNotExist(err) {
		t.Errorf("manifest for a unit that pit did not stop: %v", err)
	}
}

func TestStrictFailsForBlockedActionsOnPersistentRunner(t *testing.T) {
	setup(t, false)
	o := Options{Profile: "fast", Nosync: "off", Hygiene: true, Strict: true}
	x := &fakeExec{}
	if _, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{}); err == nil {
		t.Fatal("--strict must fail when a requested action is refused")
	}
	if len(x.calls) != 0 {
		t.Errorf("commands ran: %v", x.calls)
	}
}

func TestMountInfoParsing(t *testing.T) {
	writeMountInfo(t,
		`40 1 0:31 / /with\040space rw - tmpfs pit-undercut rw`,
		mountLine("/a", "tmpfs", "pit-undercut"))
	if ok, err := isPitTmpfs("/with space"); err != nil || !ok {
		t.Errorf("escaped mount point: %v %v", ok, err)
	}
	if ok, _ := isPitTmpfs("/b"); ok {
		t.Error("unknown dir")
	}
}

func TestNosyncSkipsOnUnsupportedSystem(t *testing.T) {
	setup(t, false)
	var out strings.Builder
	// RUNNER_OS is empty here, as on a laptop.
	res, err := Run(context.Background(), ci.Context{}, Options{Profile: "fast", Nosync: "skip", OS: "windows"}, &fakeExec{}, t.TempDir(), &out)
	if err != nil {
		t.Fatal(err)
	}
	r := find(res, "nosync")
	if r == nil || r.Result != "skipped" || r.Reason != "libnosync has no build for windows" {
		t.Fatalf("nosync = %+v", r)
	}
	if out.Len() != 0 {
		t.Errorf("export lines on an unsupported system: %q", out.String())
	}
}

func TestNosyncRunnerOSStillWins(t *testing.T) {
	setup(t, false)
	res, err := Run(context.Background(), ci.Context{OS: "Windows"}, Options{Profile: "fast", Nosync: "skip"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if r := find(res, "nosync"); r == nil || r.Result != "skipped" {
		t.Fatalf("nosync = %+v", r)
	}
}

func TestRevertKeepsAnEntryWhenTheUnitDoesNotStart(t *testing.T) {
	setup(t, false)
	writeManifestFile(t, stateManifest(), `{"version":1,"changes":[{"kind":"unmask","target":"snapd.service"}]}`, 0o600)
	rx := &fakeExec{failPref: []string{"sudo -n systemctl start"}}
	res, err := Revert(context.Background(), ci.Context{}, "test", rx, &strings.Builder{})
	if err == nil || len(res) != 1 || res[0].Result != "failed" {
		t.Fatalf("err = %v, results = %+v", err, res)
	}
	want := []string{"sudo -n systemctl unmask --runtime -- snapd.service", "sudo -n systemctl start -- snapd.service"}
	if !reflect.DeepEqual(rx.calls, want) {
		t.Errorf("calls = %v", rx.calls)
	}
	if _, err := os.Stat(stateManifest()); err != nil {
		t.Errorf("entry must stay: %v", err)
	}
}

func TestParseTmpfsCleansTheDirectory(t *testing.T) {
	s, err := ParseTmpfs("/var/lib/db//:1g")
	if err != nil || s.Dir != "/var/lib/db" {
		t.Fatalf("%+v, %v", s, err)
	}
}

func TestTmpfsThroughASymlinkUsesTheResolvedPath(t *testing.T) {
	setup(t, false)
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlink: ", err)
	}
	resolved, _ := filepath.EvalSymlinks(real)
	writeMountInfo(t)
	x := &fakeExec{}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{link + "/", 64}}, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"sudo -n true",
		"sudo -n mount -t tmpfs -o size=64m,uid=" + uid + ",gid=" + gid + ",mode=1777 pit-undercut " + resolved,
	}
	if !reflect.DeepEqual(x.calls, want) {
		t.Errorf("calls = %v", x.calls)
	}
	// The mount table has the resolved path: revert must find it, also from the link.
	writeMountInfo(t, mountLine(resolved, "tmpfs", "pit-undercut"))
	rx := &fakeExec{}
	if _, err := Revert(context.Background(), ci.Context{}, "test", rx, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rx.calls, []string{"sudo -n umount -- " + resolved}) {
		t.Errorf("revert calls = %v", rx.calls)
	}
	// A second run with the pit tmpfs in place does nothing.
	x2 := &fakeExec{}
	if _, err := Run(context.Background(), ci.Context{}, o, x2, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if len(x2.calls) != 0 {
		t.Errorf("second run stacked a mount: %v", x2.calls)
	}
}

func TestTmpfsMakesTheMissingMountPointAsTheUser(t *testing.T) {
	setup(t, false)
	dir := filepath.Join(resolveDir(t.TempDir()), "data")
	writeMountInfo(t)
	x := &fakeExec{}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{dir, 64}}, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"sudo -n true",
		"sudo -n mount -t tmpfs -o size=64m,uid=" + uid + ",gid=" + gid + ",mode=1777 pit-undercut " + dir,
	}
	if !reflect.DeepEqual(x.calls, want) {
		t.Errorf("calls = %v", x.calls)
	}
	for _, c := range x.calls {
		if strings.Contains(c, "mkdir") {
			t.Errorf("pit made the folder with sudo: %s", c)
		}
	}
	fi, err := os.Stat(dir)
	if err != nil || !ownedByMe(fi) {
		t.Fatalf("folder: %v, %v", fi, err)
	}
	data, _ := os.ReadFile(stateManifest())
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if w := []Change{{Kind: "rmdir", Target: dir}, {Kind: "umount", Target: dir}}; !reflect.DeepEqual(m.Changes, w) {
		t.Errorf("manifest = %v, want %v", m.Changes, w)
	}
	// Revert: umount first, then rmdir. The mount table holds the tmpfs at first.
	writeMountInfo(t, mountLine(dir, "tmpfs", "pit-undercut"))
	rx := &fakeExec{}
	rx.after = func(line string) {
		if strings.HasPrefix(line, "sudo -n umount") {
			writeMountInfo(t) // the umount removes the mount
		}
	}
	res, err := Revert(context.Background(), ci.Context{}, "test", rx, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rx.calls, []string{"sudo -n umount -- " + dir}) {
		t.Errorf("revert calls = %v", rx.calls)
	}
	if r := find(res, "revert_rmdir"); r == nil || r.Result != "applied" {
		t.Errorf("rmdir = %+v", r)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("folder still there: %v", err)
	}
}

func TestTmpfsKeepsAnExistingMountPoint(t *testing.T) {
	setup(t, false)
	dir := resolveDir(t.TempDir())
	writeMountInfo(t)
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{dir, 64}}, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(stateManifest())
	if strings.Contains(string(data), "rmdir") {
		t.Fatalf("manifest has an rmdir entry for an existing folder: %s", data)
	}
	writeMountInfo(t)
	if _, err := Revert(context.Background(), ci.Context{}, "test", &fakeExec{}, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("revert removed a folder that existed before: %v", err)
	}
}

func TestRevertRmdirSafety(t *testing.T) {
	setup(t, false)
	base := resolveDir(t.TempDir())
	notEmpty := filepath.Join(base, "full")
	os.Mkdir(notEmpty, 0o755)
	os.WriteFile(filepath.Join(notEmpty, "f"), nil, 0o644)
	mounted := filepath.Join(base, "mounted")
	os.Mkdir(mounted, 0o755)
	link := filepath.Join(base, "link")
	os.Symlink(base, link)
	writeMountInfo(t, mountLine(mounted, "tmpfs", "pit-undercut"))
	for _, d := range []string{notEmpty, mounted, link, filepath.Join(base, "gone"), "relative", base + "/../x"} {
		if err := addChange(stateManifest(), Change{Kind: changeRmdir, Target: d}); err != nil {
			t.Fatal(err)
		}
	}
	Revert(context.Background(), ci.Context{}, "test", &fakeExec{}, &strings.Builder{})
	for _, d := range []string{notEmpty, mounted, base} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s was removed: %v", d, err)
		}
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("symlink was removed: %v", err)
	}
	// The mounted folder keeps its entry for a retry; the rest are dropped.
	data, _ := os.ReadFile(stateManifest())
	if !strings.Contains(string(data), mounted) || strings.Contains(string(data), "relative") {
		t.Errorf("manifest = %s", data)
	}
}

func TestTmpfsFallsBackToSudoMkdirWithNoRmdir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write into any folder")
	}
	setup(t, false)
	parent := resolveDir(t.TempDir())
	if err := os.Chmod(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(parent, 0o755) })
	dir := filepath.Join(parent, "data")
	writeMountInfo(t)
	x := &fakeExec{}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{dir, 64}}, AllowPersistent: true}
	res, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"sudo -n true",
		"sudo -n mkdir -p -- " + dir,
		"sudo -n mount -t tmpfs -o size=64m,uid=" + uid + ",gid=" + gid + ",mode=1777 pit-undercut " + dir,
	}
	if !reflect.DeepEqual(x.calls, want) {
		t.Errorf("calls:\n%s", strings.Join(x.calls, "\n"))
	}
	if r := find(res, "tmpfs"); r == nil || r.Result != "applied" || !strings.Contains(r.Reason, "made by root") {
		t.Errorf("tmpfs = %+v", r)
	}
	data, _ := os.ReadFile(stateManifest())
	if strings.Contains(string(data), "rmdir") || !strings.Contains(string(data), "umount") {
		t.Errorf("manifest = %s", data)
	}
	rx := &fakeExec{}
	writeMountInfo(t)
	if _, err := Revert(context.Background(), ci.Context{}, "test", rx, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range rx.calls {
		if strings.Contains(c, "rmdir") || strings.Contains(c, "rm ") {
			t.Errorf("revert removes with sudo: %s", c)
		}
	}
}

func TestTmpfsRecordsEachFolderThatPitMade(t *testing.T) {
	setup(t, false)
	base := resolveDir(t.TempDir())
	dir := filepath.Join(base, "a", "b")
	writeMountInfo(t)
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{dir, 64}}, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(stateManifest())
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	want := []Change{{Kind: "rmdir", Target: filepath.Join(base, "a")}, {Kind: "rmdir", Target: dir}, {Kind: "umount", Target: dir}}
	if !reflect.DeepEqual(m.Changes, want) {
		t.Errorf("manifest = %v, want %v", m.Changes, want)
	}
	writeMountInfo(t)
	if _, err := Revert(context.Background(), ci.Context{}, "test", &fakeExec{}, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "a")); !os.IsNotExist(err) {
		t.Errorf("parent folder made by pit is still there: %v", err)
	}
	if _, err := os.Stat(base); err != nil {
		t.Errorf("folder that existed is gone: %v", err)
	}
}
