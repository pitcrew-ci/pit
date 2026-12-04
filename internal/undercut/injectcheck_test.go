// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"bytes"
	"context"
	"debug/macho"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// mdutilAll is a text of mdutil -s -a. The first three volumes are the
// text on macos-15 (CI run 47240301052), with the space after "enabled.".
// The last two volumes are not from a macOS run.
const mdutilAll = "/:\n\tIndexing enabled. \n/System/Volumes/Data:\n\tIndexing enabled. \n/System/Volumes/Preboot:\n\tIndexing enabled. \n/Volumes/USB:\n\tIndexing disabled.\n/Volumes/Odd:\n\tError: unknown state.\n"

func TestSpotlightStates(t *testing.T) {
	want := map[string]bool{"/": true, "/System/Volumes/Data": true, "/System/Volumes/Preboot": true, "/Volumes/USB": false}
	if got := spotlightStates(mdutilAll); !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
}

func TestHygieneMacOS(t *testing.T) {
	mf := filepath.Join(t.TempDir(), ManifestName)
	x := &fakeExec{outputs: map[string]string{"mdutil -s -a": mdutilAll}}
	r := applyHygiene(context.Background(), x, "macos", mf)
	// Preboot has indexing on, but pit leaves it as it is.
	if r != (Result{"hygiene", "applied", "stopped Spotlight indexing on /, /System/Volumes/Data; left indexing on for /System/Volumes/Preboot (no project files)"}) {
		t.Fatalf("enabled: %+v", r)
	}
	want := []string{"mdutil -s -a", "sudo -n true", "sudo -n mdutil -i off /", "sudo -n mdutil -i off /System/Volumes/Data"}
	if !reflect.DeepEqual(x.calls, want) {
		t.Fatalf("enabled: calls %v", x.calls)
	}
	wantCh := []Change{{Kind: "spotlight", Target: "/"}, {Kind: "spotlight", Target: "/System/Volumes/Data"}}
	if got := readChanges(t, mf); !reflect.DeepEqual(got, wantCh) {
		t.Fatalf("manifest %+v", got)
	}

	x = &fakeExec{outputs: map[string]string{"mdutil -s -a": "/:\n\tIndexing disabled.\n"}}
	r = applyHygiene(context.Background(), x, "macos", filepath.Join(t.TempDir(), "m"))
	if r != (Result{"hygiene", "applied", "Spotlight indexing is off on / and /System/Volumes/Data"}) || len(x.calls) != 1 {
		t.Fatalf("disabled: %+v, calls %v", r, x.calls)
	}

	// Only other volumes have indexing on: no sudo call, no entry.
	mf = filepath.Join(t.TempDir(), ManifestName)
	x = &fakeExec{outputs: map[string]string{"mdutil -s -a": "/:\n\tIndexing disabled.\n/System/Volumes/Data:\n\tIndexing disabled.\n/System/Volumes/Preboot:\n\tIndexing enabled. \n/System/Volumes/VM:\n\tIndexing enabled. \n"}}
	r = applyHygiene(context.Background(), x, "macos", mf)
	if r != (Result{"hygiene", "applied", "Spotlight indexing is off on / and /System/Volumes/Data; left indexing on for /System/Volumes/Preboot, /System/Volumes/VM (no project files)"}) || len(x.calls) != 1 || len(readChanges(t, mf)) != 0 {
		t.Fatalf("others only: %+v, calls %v", r, x.calls)
	}

	mf = filepath.Join(t.TempDir(), ManifestName)
	x = &fakeExec{outputs: map[string]string{"mdutil -s -a": mdutilAll}, failSudo: true}
	r = applyHygiene(context.Background(), x, "macos", mf)
	if r != (Result{"hygiene", "skipped", "no root access: sudo -n failed"}) || len(readChanges(t, mf)) != 0 {
		t.Fatalf("no sudo: %+v", r)
	}

	mf = filepath.Join(t.TempDir(), ManifestName)
	x = &fakeExec{outputs: map[string]string{"mdutil -s -a": mdutilAll}, failOn: "sudo -n mdutil -i off /System/Volumes/Data"}
	r = applyHygiene(context.Background(), x, "macos", mf)
	if r.Result != "failed" || !reflect.DeepEqual(readChanges(t, mf), wantCh[:1]) {
		t.Fatalf("second volume fails: %+v, manifest %+v", r, readChanges(t, mf))
	}

	x = &fakeExec{}
	r = applyHygiene(context.Background(), x, "macos", mf)
	if r != (Result{"hygiene", "skipped", "cannot read the Spotlight state"}) {
		t.Fatalf("no mdutil: %+v", r)
	}
}

func TestRevertSpotlight(t *testing.T) {
	off := "/:\n\tIndexing disabled.\n/System/Volumes/Data:\n\tIndexing enabled.\n"
	cases := []struct {
		name, target, mdutil, result string
		calls                        []string
	}{
		{"off", "/", off, "applied", []string{"mdutil -s -a", "sudo -n mdutil -i on /"}},
		{"already on", "/System/Volumes/Data", off, "skipped", []string{"mdutil -s -a"}},
		{"not a volume", "/Volumes/Gone", off, "skipped", []string{"mdutil -s -a"}},
		{"relative", "Volumes/x", off, "skipped", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setup(t, false)
			writeManifestFile(t, stateManifest(), `{"version":1,"changes":[{"kind":"spotlight","target":"`+c.target+`"}]}`, 0o600)
			x := &fakeExec{outputs: map[string]string{"mdutil -s -a": c.mdutil}}
			res, _ := Revert(context.Background(), ci.Context{}, "test", x, &strings.Builder{})
			if len(res) != 1 || res[0].Action != "revert_spotlight" || res[0].Result != c.result {
				t.Fatalf("results %+v", res)
			}
			if !reflect.DeepEqual(x.calls, c.calls) {
				t.Fatalf("calls %v", x.calls)
			}
		})
	}
	// mdutil -i on exits with an error, but indexing is on: applied.
	spotlightWait = 0
	t.Cleanup(func() { spotlightWait = time.Second })
	on := "/System/Volumes/Preboot:\n\tIndexing enabled. \n"
	offPreboot := "/System/Volumes/Preboot:\n\tIndexing disabled.\n"
	for _, c := range []struct {
		name, state, result string
		reads               int
	}{
		{"error, then on", on, "applied", 1},
		{"error, stays off", offPreboot, "failed", 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			setup(t, false)
			writeManifestFile(t, stateManifest(), `{"version":1,"changes":[{"kind":"spotlight","target":"/System/Volumes/Preboot"}]}`, 0o600)
			x := &fakeExec{outputs: map[string]string{"mdutil -s -a": offPreboot, "mdutil -s /System/Volumes/Preboot": c.state},
				failOn: "sudo -n mdutil -i on"}
			res, _ := Revert(context.Background(), ci.Context{}, "test", x, &strings.Builder{})
			if len(res) != 1 || res[0].Result != c.result {
				t.Fatalf("results %+v", res)
			}
			reads := 0
			for _, call := range x.calls {
				if call == "mdutil -s /System/Volumes/Preboot" {
					reads++
				}
			}
			if reads != c.reads {
				t.Fatalf("reads %d, calls %v", reads, x.calls)
			}
			if kept := len(readChanges(t, stateManifest())) == 1; kept != (c.result == "failed") {
				t.Fatalf("entry kept = %v", kept)
			}
		})
	}

	// A failed command keeps the entry.
	setup(t, false)
	writeManifestFile(t, stateManifest(), `{"version":1,"changes":[{"kind":"spotlight","target":"/"}]}`, 0o600)
	x := &fakeExec{outputs: map[string]string{"mdutil -s -a": off}, failSudo: true}
	if _, err := Revert(context.Background(), ci.Context{}, "test", x, &strings.Builder{}); err == nil || len(readChanges(t, stateManifest())) != 1 {
		t.Fatalf("err %v", err)
	}
}

func TestClassifyPath(t *testing.T) {
	cases := map[string]Verdict{
		"/bin/bash":                  VerdictSystem,
		"/bin/zsh":                   VerdictSystem,
		"/bin/sh":                    VerdictSystem,
		"/usr/bin/env":               VerdictSystem,
		"/usr/libexec/x":             VerdictSystem,
		"/sbin/x":                    VerdictSystem,
		"/var/x":                     VerdictSystem,
		"/System/x":                  VerdictSystem,
		"/usr/local/bin/x":           VerdictOK,
		"/opt/homebrew/bin/postgres": VerdictOK,
		"/Users/a/x":                 VerdictOK,
	}
	for p, want := range cases {
		if got := ClassifyPath(p); got != want {
			t.Errorf("ClassifyPath(%q) = %s, want %s", p, got, want)
		}
	}
}

func TestScriptInterpreter(t *testing.T) {
	cases := []struct {
		head string
		want string
		ok   bool
	}{
		{"#!/bin/sh\n", "/bin/sh", true},
		{"#! /usr/bin/env python3\n", "/usr/bin/env", true},
		{"#!/opt/homebrew/bin/python3 -u\nprint(1)\n", "/opt/homebrew/bin/python3", true},
		{"#!\n", "", false},
		{"\xcf\xfa\xed\xfe\x0c\x00\x00\x01", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := ScriptInterpreter([]byte(c.head))
		if got != c.want || ok != c.ok {
			t.Errorf("ScriptInterpreter(%q) = %q, %v", c.head, got, ok)
		}
	}
}

// goDetails is the text of codesign -d --verbose=4 for the Go toolchain on
// macos-15 arm64 (CI run 47240301052). It has the hardened runtime and a
// second line with "flags=".
const goDetails = `Executable=/Users/runner/hostedtoolcache/go/1.27.4/arm64/bin/go
Identifier=org.golang.go
Format=Mach-O thin (arm64)
CodeDirectory v=20500 size=125561 flags=0x10000(runtime) hashes=3918+2 location=embedded
VersionPlatform=1
VersionMin=851968
VersionSDK=1704448
Hash type=sha256 size=32
CandidateCDHash sha256=63ddb16cc4d0d9792d2f9a1b75d3833de96b2ebf
CandidateCDHashFull sha256=63ddb16cc4d0d9792d2f9a1b75d3833de96b2ebf8a46a285bc88f72e9aefe438
Hash choices=sha256
CMSDigest=63ddb16cc4d0d9792d2f9a1b75d3833de96b2ebf8a46a285bc88f72e9aefe438
CMSDigestType=2
Executable Segment base=0
Executable Segment limit=12599296
Executable Segment flags=0x1
Page size=4096
CDHash=63ddb16cc4d0d9792d2f9a1b75d3833de96b2ebf
Signature size=8991
Authority=Developer ID Application: Google LLC (EQHXZ8M8AV)
`

// synctestDetails is the text for the linker-signed test program on
// macos-15 arm64 (CI run 47240301052).
const synctestDetails = `Executable=/Users/runner/work/_temp/pit-e2e/synctest
Identifier=synctest
Format=Mach-O thin (arm64)
CodeDirectory v=20400 size=385 flags=0x20002(adhoc,linker-signed) hashes=9+0 location=embedded
Executable Segment base=0
Executable Segment limit=4216
Executable Segment flags=0x1
Page size=4096
Signature=adhoc
Info.plist=not bound
`

// entsXML makes a text of codesign -d --entitlements - --xml in the real
// form (CI run 47240301052): an Executable= line, then the XML on one line
// with the https DTD. No program on the runner images has the two
// entitlements of pit; the values here are not from a macOS run.
func entsXML(body string) string {
	return "Executable=/opt/x\n" + `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "https://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict>` + body + "</dict></plist>\n"
}

func TestParseCodesign(t *testing.T) {
	allow := "<key>" + allowDyldEnv + "</key><true/>"
	noLV := "<key>" + disableLibVal + "</key><true/>"
	both := entsXML(allow + noLV)
	cases := []struct {
		name, details, ents string
		want                Verdict
	}{
		{"hardened, no entitlements", goDetails, "Executable=/opt/x\n", VerdictHardened},
		{"hardened, both entitlements", goDetails, both, VerdictOK},
		{"hardened, no disable-library-validation", goDetails, entsXML(allow), VerdictHardened},
		{"hardened, no allow-dyld-environment-variables", goDetails, entsXML(noLV), VerdictHardened},
		{"hardened, allow false", goDetails, strings.Replace(both, "</key><true/>", "</key><false/>", 1), VerdictHardened},
		{"hardened, other entitlement", goDetails, entsXML("<key>com.apple.application-identifier</key><string>com.apple.python3</string>"), VerdictHardened},
		{"linker-signed", synctestDetails, "Executable=/opt/x\n", VerdictOK},
		{"adhoc", "CodeDirectory v=20500 size=1 flags=0x2(adhoc) hashes=1+0 location=embedded\n", "", VerdictOK},
		{"none", "CodeDirectory v=20100 size=1 flags=0x0(none) hashes=1+0 location=embedded\n", "", VerdictOK},
		// Not seen on a runner: two flags with runtime.
		{"two flags", "CodeDirectory v=20500 size=1 flags=0x10002(adhoc,runtime) hashes=1+0\n", "", VerdictHardened},
		// Only the CodeDirectory line counts.
		{"runtime on another line", "Executable Segment flags=0x1(runtime)\n", "", VerdictOK},
		{"empty", "", "", VerdictOK},
	}
	for _, c := range cases {
		if got := ParseCodesign(c.details, c.ents); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestIsLauncher(t *testing.T) {
	for _, p := range []string{
		"/opt/homebrew/Cellar/python@3.15/3.15.2/Frameworks/Python.framework/Versions/3.15/bin/python3.15",
		"/usr/local/Cellar/python@3.15/3.15.2/Frameworks/Python.framework/Versions/3.15/bin/python3.15",
	} {
		if !IsLauncher(p) {
			t.Errorf("%s: want a launcher", p)
		}
	}
	for _, p := range []string{
		"/opt/homebrew/bin/postgres",
		"/opt/homebrew/Cellar/python@3.15/3.15.2/Frameworks/Python.framework/Versions/3.15/Resources/Python.app/Contents/MacOS/Python",
	} {
		if IsLauncher(p) {
			t.Errorf("%s: not a launcher", p)
		}
	}
}

// defaultHostArch is the value of hostArch before a test changes it.
var defaultHostArch = hostArch

// Mach-O CPU subtypes for the test files.
const (
	subArm64All = 0
	subArm64E   = 2
	subX86All   = 3
)

// thinMacho returns a minimal 64-bit Mach-O header with no load commands.
func thinMacho(cpu macho.Cpu, sub uint32) []byte {
	var b bytes.Buffer
	for _, v := range []uint32{macho.Magic64, uint32(cpu), sub, uint32(macho.TypeExec), 0, 0, 0, 0} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	return b.Bytes()
}

// fatMacho returns a fat file with one thin slice for each CPU.
func fatMacho(slices ...[2]uint32) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(macho.MagicFat))
	binary.Write(&b, binary.BigEndian, uint32(len(slices)))
	const align = 12 // 4096 bytes
	off := uint32(1 << align)
	var bodies [][]byte
	for _, s := range slices {
		body := thinMacho(macho.Cpu(s[0]), s[1])
		for _, v := range []uint32{s[0], s[1], off, uint32(len(body)), align} {
			binary.Write(&b, binary.BigEndian, v)
		}
		bodies = append(bodies, body)
		off += 1 << align
	}
	for _, body := range bodies {
		b.Write(make([]byte, (1<<align)-b.Len()%(1<<align)))
		b.Write(body)
	}
	return b.Bytes()
}

func writeFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMachoArch(t *testing.T) {
	t.Cleanup(func() { hostArch = defaultHostArch })
	arm64, x86 := uint32(macho.CpuArm64), uint32(macho.CpuAmd64)
	cases := []struct {
		name     string
		data     []byte
		cpus     []macho.Cpu
		arm64e   bool
		verdict  Verdict // on an arm64 host
		verdictX Verdict // on an amd64 host
	}{
		{"thin arm64", thinMacho(macho.CpuArm64, subArm64All), []macho.Cpu{macho.CpuArm64}, false, VerdictOK, VerdictOK},
		{"thin arm64e", thinMacho(macho.CpuArm64, subArm64E), nil, true, VerdictArch, VerdictOK},
		{"fat x86_64 arm64", fatMacho([2]uint32{x86, subX86All}, [2]uint32{arm64, subArm64All}), []macho.Cpu{macho.CpuAmd64, macho.CpuArm64}, false, VerdictOK, VerdictOK},
		{"fat x86_64 arm64e", fatMacho([2]uint32{x86, subX86All}, [2]uint32{arm64, subArm64E}), []macho.Cpu{macho.CpuAmd64}, true, VerdictArch, VerdictOK},
		{"fat arm64 arm64e", fatMacho([2]uint32{arm64, subArm64All}, [2]uint32{arm64, subArm64E}), []macho.Cpu{macho.CpuArm64}, true, VerdictOK, VerdictOK},
	}
	for _, c := range cases {
		p := writeFile(t, "prog", c.data)
		cpus, e, err := MachoArch(p)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if e != c.arm64e || len(cpus) != len(c.cpus) {
			t.Fatalf("%s: cpus %v arm64e %v", c.name, cpus, e)
		}
		for i := range cpus {
			if cpus[i] != c.cpus[i] {
				t.Fatalf("%s: cpus %v", c.name, cpus)
			}
		}
		for arch, want := range map[string]Verdict{"arm64": c.verdict, "amd64": c.verdictX} {
			hostArch = arch
			// codesign is not on Linux: the fake gives an error, so the
			// codesign rule gives ok.
			got, _ := Inspect(context.Background(), &fakeExec{}, p)
			if got != want {
				t.Errorf("%s on %s: verdict %s, want %s", c.name, arch, got, want)
			}
		}
	}
	if _, _, err := MachoArch(writeFile(t, "text", []byte("plain text"))); err == nil {
		t.Error("a text file is not Mach-O")
	}
}

func TestInspectScript(t *testing.T) {
	x := &fakeExec{}
	for _, head := range []string{"#!/bin/sh\necho\n", "#!/usr/bin/env python3\nprint(1)\n"} {
		if v, r := Inspect(context.Background(), x, writeFile(t, "s", []byte(head))); v != VerdictScript || r != reasonScript {
			t.Errorf("%q: %s %q", head, v, r)
		}
	}
	interp := writeFile(t, "interp", []byte("not a program"))
	if v, _ := Inspect(context.Background(), x, writeFile(t, "s", []byte("#!"+interp+"\n"))); v != VerdictOK {
		t.Errorf("own interpreter: %s", v)
	}
	// A script has the verdict of its interpreter.
	hostArch = "arm64"
	t.Cleanup(func() { hostArch = defaultHostArch })
	e := writeFile(t, "e", thinMacho(macho.CpuArm64, subArm64E))
	if v, _ := Inspect(context.Background(), x, writeFile(t, "s", []byte("#!"+e+"\n"))); v != VerdictArch {
		t.Errorf("arm64e interpreter: %s", v)
	}
	if len(x.calls) != 0 {
		t.Errorf("commands ran: %v", x.calls)
	}
}

func TestInspectHardened(t *testing.T) {
	// Inspect gives codesign the resolved path (/private/var on macOS).
	p, _ := filepath.EvalSymlinks(writeFile(t, "prog", thinMacho(macho.CpuArm64, subArm64All)))
	x := &fakeExec{outputs: map[string]string{
		"codesign -d --verbose=4 " + p:            goDetails,
		"codesign -d --entitlements - --xml " + p: "Executable=" + p + "\n",
	}}
	if v, r := Inspect(context.Background(), x, p); v != VerdictHardened || r != reasonHardened {
		t.Fatalf("%s %q", v, r)
	}
}

func TestInspectLauncher(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Python.framework", "Versions", "3.15", "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "python3.15")
	if err := os.WriteFile(p, thinMacho(macho.CpuArm64, subArm64All), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "python3")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	if v, r := Inspect(context.Background(), &fakeExec{}, link); v != VerdictLauncher || r != reasonLauncher {
		t.Fatalf("%s %q", v, r)
	}
}

func TestInjectCheckResults(t *testing.T) {
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "tool"), []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "good"), []byte("#!"+filepath.Join(bin, "interp")+"\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "interp"), []byte("data"), 0o755)
	t.Setenv("PATH", bin)
	res := injectCheck(context.Background(), &fakeExec{}, []string{"tool", "good", "missing"})
	if len(res) != 1 || res[0] != (Result{"inject_check", "skipped", "tool: " + reasonScript}) {
		t.Fatalf("%+v", res)
	}
}

func TestStrictIgnoresInjectCheck(t *testing.T) {
	setup(t, false)
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "postgres"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", bin)
	x := selfTestExec(t, 0, true, "sync ok\nchild 0\n")
	// CheckBins nil: the macOS default list holds postgres.
	o := Options{Profile: "fast", Nosync: "skip", OS: "macos", Strict: true}
	res, err := Run(context.Background(), ci.Context{}, o, x, t.TempDir(), &strings.Builder{})
	if err != nil {
		t.Fatalf("strict must pass: %v", err)
	}
	r := find(res, "inject_check")
	if r == nil || r.Reason != "postgres: "+reasonScript {
		t.Fatalf("results %+v", res)
	}
	if find(res, "static_check") != nil {
		t.Fatal("static check on macOS")
	}
}

func TestInspectRosetta(t *testing.T) {
	hostArch = "amd64"
	t.Cleanup(func() { hostArch = defaultHostArch })
	p := writeFile(t, "e", thinMacho(macho.CpuArm64, subArm64E))
	x := &fakeExec{outputs: map[string]string{"sysctl -n sysctl.proc_translated": "1\n"}}
	if v, _ := Inspect(context.Background(), x, p); v != VerdictArch {
		t.Fatalf("under Rosetta: %s", v)
	}
	x = &fakeExec{outputs: map[string]string{"sysctl -n sysctl.proc_translated": "0\n"}}
	if v, _ := Inspect(context.Background(), x, p); v != VerdictOK {
		t.Fatalf("native amd64: %s", v)
	}
}
