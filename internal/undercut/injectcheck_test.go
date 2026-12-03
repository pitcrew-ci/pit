// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"bytes"
	"context"
	"debug/macho"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
)

func TestHygieneMacOS(t *testing.T) {
	enabled := map[string]string{"mdutil -s /": "/:\n\tIndexing enabled. \n"}
	x := &fakeExec{outputs: enabled}
	r := applyHygiene(context.Background(), x, "macos", "")
	if r != (Result{"hygiene", "applied", "stopped Spotlight indexing"}) {
		t.Fatalf("enabled: %+v", r)
	}
	if want := []string{"mdutil -s /", "sudo -n mdutil -a -i off"}; strings.Join(x.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("enabled: calls %v", x.calls)
	}

	x = &fakeExec{outputs: map[string]string{"mdutil -s /": "/:\n\tIndexing disabled.\n"}}
	r = applyHygiene(context.Background(), x, "macos", "")
	if r != (Result{"hygiene", "applied", "Spotlight indexing is off"}) || len(x.calls) != 1 {
		t.Fatalf("disabled: %+v, calls %v", r, x.calls)
	}

	x = &fakeExec{outputs: enabled, failSudo: true}
	r = applyHygiene(context.Background(), x, "macos", "")
	if r != (Result{"hygiene", "skipped", "no root access: sudo -n failed"}) {
		t.Fatalf("no sudo: %+v", r)
	}

	x = &fakeExec{}
	r = applyHygiene(context.Background(), x, "macos", "")
	if r != (Result{"hygiene", "skipped", "cannot read the Spotlight state"}) {
		t.Fatalf("no mdutil: %+v", r)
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

func TestParseCodesign(t *testing.T) {
	// These fixtures come from the codesign documentation and memory, not
	// from a macOS run. The CI job on macOS prints the real text.
	hardened := "Executable=/opt/x\nIdentifier=x\nFormat=Mach-O thin (arm64)\nCodeDirectory v=20500 size=1 flags=0x10000(runtime) hashes=1+0 location=embedded\n"
	allowXML := `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>com.apple.security.cs.allow-dyld-environment-variables</key><true/></dict></plist>`
	denyXML := strings.Replace(allowXML, "<true/>", "<false/>", 1)
	cases := []struct {
		name, details, ents string
		want                Verdict
	}{
		{"hardened", hardened, "", VerdictHardened},
		{"entitlement", hardened, allowXML, VerdictOK},
		{"entitlement false", hardened, denyXML, VerdictHardened},
		{"adhoc", "CodeDirectory v=20400 size=1 flags=0x20002(adhoc,linker-signed) hashes=1+0 location=embedded\n", "", VerdictOK},
		{"two flags", "CodeDirectory v=20500 size=1 flags=0x10002(adhoc,runtime) hashes=1+0\n", "", VerdictHardened},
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
	p := writeFile(t, "prog", thinMacho(macho.CpuArm64, subArm64All))
	x := &fakeExec{outputs: map[string]string{
		"codesign -d --verbose=4 " + p:            "CodeDirectory v=20500 size=1 flags=0x10000(runtime) hashes=1+0 location=embedded\n",
		"codesign -d --entitlements - --xml " + p: "",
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
