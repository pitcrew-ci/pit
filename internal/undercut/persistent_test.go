// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"os"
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
	setup(t, false)
	for _, c := range []ci.Context{
		{},
		{InActions: true, RunnerEnvironment: "self-hosted"},
		{InActions: true},
	} {
		x := &fakeExec{active: map[string]bool{"apt-daily.timer": true}}
		o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{"/x", 64}}, Hygiene: true}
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

func TestPersistentAllowedWithFlag(t *testing.T) {
	results := setup(t, false)
	x := &fakeExec{active: map[string]bool{"apt-daily.timer": true}}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{"/x", 64}}, Hygiene: true, AllowPersistent: true}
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
	data, err := os.ReadFile(results + "/" + ManifestName)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"umount"`, `"/x"`, `"unmask"`, `"apt-daily.timer"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("manifest lacks %s: %s", want, data)
		}
	}
}

func TestHostedWritesManifestToo(t *testing.T) {
	results := setup(t, false)
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{"/x", 64}}}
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

func TestRevertUndoesAndIsIdempotent(t *testing.T) {
	results := setup(t, false)
	x := &fakeExec{active: map[string]bool{"apt-daily.timer": true, "snapd.service": true}}
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{"/x", 64}}, Hygiene: true, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	rx := &fakeExec{mounted: map[string]bool{"/x": true}}
	res, err := Revert(context.Background(), ci.Context{}, "test", rx)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(rx.calls, "\n")
	for _, want := range []string{"sudo -n umount /x", "sudo -n systemctl unmask apt-daily.timer", "sudo -n systemctl unmask snapd.service"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing call %q in:\n%s", want, joined)
		}
	}
	if len(res) != 3 {
		t.Errorf("results = %+v", res)
	}
	if _, err := os.Stat(results + "/" + ManifestName); !os.IsNotExist(err) {
		t.Errorf("manifest still there: %v", err)
	}
	// Second call: nothing to do, no command, no error.
	rx2 := &fakeExec{}
	res, err = Revert(context.Background(), ci.Context{}, "test", rx2)
	if err != nil || len(rx2.calls) != 0 {
		t.Errorf("second revert: err=%v calls=%v", err, rx2.calls)
	}
	if len(res) != 1 || res[0].Result != "skipped" {
		t.Errorf("second revert results = %+v", res)
	}
}

func TestRevertKeepsFailedEntries(t *testing.T) {
	results := setup(t, false)
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{"/x", 64}}, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	rx := &fakeExec{mounted: map[string]bool{"/x": true}, failSudo: true}
	if _, err := Revert(context.Background(), ci.Context{}, "test", rx); err == nil {
		t.Fatal("want an error when umount fails")
	}
	if _, err := os.Stat(results + "/" + ManifestName); err != nil {
		t.Fatalf("manifest must stay for a retry: %v", err)
	}
	rx = &fakeExec{mounted: map[string]bool{"/x": true}}
	if _, err := Revert(context.Background(), ci.Context{}, "test", rx); err != nil {
		t.Fatal(err)
	}
}

func TestRevertSkipsUnmountedDir(t *testing.T) {
	setup(t, false)
	o := Options{Profile: "fast", Nosync: "off", Tmpfs: []TmpfsSpec{{"/x", 64}}, AllowPersistent: true}
	if _, err := Run(context.Background(), ci.Context{}, o, &fakeExec{}, t.TempDir(), &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	rx := &fakeExec{}
	if _, err := Revert(context.Background(), ci.Context{}, "test", rx); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(rx.calls, "\n"), "umount") {
		t.Errorf("umount of a dir that is not mounted: %v", rx.calls)
	}
}

func TestNosyncSkipsOnNonLinuxHost(t *testing.T) {
	setup(t, false)
	old := hostOS
	hostOS = "darwin"
	t.Cleanup(func() { hostOS = old })
	var out strings.Builder
	// RUNNER_OS is empty here, as on a laptop.
	res, err := Run(context.Background(), ci.Context{}, Options{Profile: "fast", Nosync: "skip", Strict: false}, &fakeExec{}, t.TempDir(), &out)
	if err != nil {
		t.Fatal(err)
	}
	r := find(res, "nosync")
	if r == nil || r.Result != "skipped" || !strings.Contains(r.Reason, "Linux") {
		t.Fatalf("nosync = %+v", r)
	}
	if out.Len() != 0 {
		t.Errorf("export lines on a non-Linux host: %q", out.String())
	}
}

func TestNosyncRunnerOSStillWins(t *testing.T) {
	setup(t, false)
	res, err := Run(context.Background(), ci.Context{OS: "macOS"}, Options{Profile: "fast", Nosync: "skip"}, &fakeExec{}, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if r := find(res, "nosync"); r == nil || r.Result != "skipped" {
		t.Fatalf("nosync = %+v", r)
	}
}
