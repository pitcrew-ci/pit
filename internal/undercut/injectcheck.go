// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"bytes"
	"context"
	"debug/macho"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Verdict is the answer of the inject check: does pit insert the macOS
// library into a program?
type Verdict string

// The verdicts of the inject check. Only VerdictOK and VerdictLauncher let
// pit insert the library.
const (
	VerdictOK       Verdict = "ok"
	VerdictSystem   Verdict = "system_path"
	VerdictScript   Verdict = "script"
	VerdictHardened Verdict = "hardened"
	VerdictArch     Verdict = "arch"
	VerdictLauncher Verdict = "launcher"
)

// The reason texts of the verdicts.
const (
	reasonSystem   = "a system program: pit does not insert the library"
	reasonScript   = "a script with a system interpreter: pit does not insert the library"
	reasonHardened = "the hardened runtime ignores the library"
	reasonArch     = "arm64e program: the library has no arm64e part"
	reasonLauncher = "a launcher: the real program starts without the library; use pit undercut exec --inherit"
)

// hostArch is the Go architecture of pit. Tests change it.
var hostArch = runtime.GOARCH

// allowDyldEnv is the entitlement that lets a hardened program use the
// DYLD_ variables.
const allowDyldEnv = "com.apple.security.cs.allow-dyld-environment-variables"

// disableLibVal is the entitlement that lets a hardened program load a
// library that another team signed. The library of pit is ad-hoc signed,
// so a hardened program needs this entitlement too.
const disableLibVal = "com.apple.security.cs.disable-library-validation"

// IsLauncher reports whether the resolved path is a Python framework
// launcher, for example the python3 of Homebrew. A launcher starts the real
// program with exec, so the real program does not get the library.
func IsLauncher(resolved string) bool {
	const fw = "/Python.framework/Versions/"
	i := strings.Index(resolved, fw)
	return i >= 0 && strings.Contains(resolved[i+len(fw):], "/bin/")
}

// ClassifyPath returns VerdictSystem for a path in a system folder, else
// VerdictOK. The rule does not read the SIP state.
func ClassifyPath(resolved string) Verdict {
	for _, p := range []string{"/System/", "/bin/", "/sbin/", "/var/"} {
		if strings.HasPrefix(resolved, p) {
			return VerdictSystem
		}
	}
	if strings.HasPrefix(resolved, "/usr/") && !strings.HasPrefix(resolved, "/usr/local/") {
		return VerdictSystem
	}
	return VerdictOK
}

// ScriptInterpreter returns the interpreter of a file that starts with #!.
// It is the first word after #!. Spaces after #! are allowed.
func ScriptInterpreter(head []byte) (string, bool) {
	if !bytes.HasPrefix(head, []byte("#!")) {
		return "", false
	}
	line := head[2:]
	if i := bytes.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	f := strings.Fields(string(line))
	if len(f) == 0 {
		return "", false
	}
	return f[0], true
}

// ParseCodesign returns VerdictHardened when the code signature details
// (codesign -d --verbose=4) show the flag runtime on the CodeDirectory line,
// and the entitlements (codesign -d --entitlements - --xml) do not have both
// allow-dyld-environment-variables and disable-library-validation with the
// value true. Else it returns VerdictOK. Other lines can hold "flags=" (for
// example "Executable Segment flags=0x1"); the function ignores them.
func ParseCodesign(details, entitlements string) Verdict {
	runtimeFlag := false
	for _, line := range strings.Split(details, "\n") {
		if !strings.HasPrefix(line, "CodeDirectory ") {
			continue
		}
		i := strings.Index(line, "flags=")
		if i < 0 {
			continue
		}
		rest := line[i:]
		open, end := strings.Index(rest, "("), strings.Index(rest, ")")
		if open < 0 || end < open {
			continue
		}
		for _, f := range strings.Split(rest[open+1:end], ",") {
			if strings.TrimSpace(f) == "runtime" {
				runtimeFlag = true
			}
		}
	}
	if !runtimeFlag {
		return VerdictOK
	}
	if entitlementTrue(entitlements, allowDyldEnv) && entitlementTrue(entitlements, disableLibVal) {
		return VerdictOK
	}
	return VerdictHardened
}

// entitlementTrue reports whether the entitlements XML has key with the
// value <true/>.
func entitlementTrue(xml, key string) bool {
	_, after, ok := strings.Cut(xml, "<key>"+key+"</key>")
	if !ok {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(after), "<true/>")
}

// MachoArch reads the slices of a Mach-O file, thin or fat. cpus holds the
// CPU type of each slice that is not arm64e. arm64e is true when a slice is
// arm64e (CPU type arm64, subtype 2). The error is not nil when the file is
// not a Mach-O file.
func MachoArch(path string) (cpus []macho.Cpu, arm64e bool, err error) {
	add := func(cpu macho.Cpu, sub uint32) {
		if cpu == macho.CpuArm64 && sub&0x00ffffff == 2 {
			arm64e = true
			return
		}
		cpus = append(cpus, cpu)
	}
	ff, err := macho.OpenFat(path)
	if err == nil {
		defer ff.Close()
		for _, a := range ff.Arches {
			add(a.Cpu, a.SubCpu)
		}
		return cpus, arm64e, nil
	}
	if !errors.Is(err, macho.ErrNotFat) {
		return nil, false, err
	}
	f, err := macho.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	add(f.Cpu, f.SubCpu)
	return cpus, arm64e, nil
}

// Inspect returns the verdict of the inject check for a program and the
// reason text. It reads files and runs codesign -d. It never starts the
// program that it inspects.
func Inspect(ctx context.Context, x Exec, path string) (Verdict, string) {
	return inspect(ctx, x, path, true)
}

func inspect(ctx context.Context, x Exec, path string, followScript bool) (Verdict, string) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		resolved = path
	}
	if ClassifyPath(resolved) == VerdictSystem {
		return VerdictSystem, reasonSystem
	}
	head := make([]byte, 256)
	n := 0
	if f, err := os.Open(resolved); err == nil {
		n, _ = io.ReadFull(f, head)
		f.Close()
	}
	if interp, ok := ScriptInterpreter(head[:n]); ok {
		r, err := filepath.EvalSymlinks(interp)
		if err != nil {
			r = interp
		}
		if ClassifyPath(r) == VerdictSystem {
			return VerdictScript, reasonScript
		}
		// A script has the verdict of its interpreter. The kernel does
		// not start a script as an interpreter, so check one level only.
		if followScript {
			return inspect(ctx, x, interp, false)
		}
		return VerdictOK, ""
	}
	cpus, arm64e, err := MachoArch(resolved)
	if err != nil {
		return VerdictOK, "" // not a Mach-O file
	}
	// An amd64 pit under Rosetta starts the command as a native program.
	arch := hostArch
	if arch == "amd64" {
		if out, err := x.Output(ctx, "sysctl", "-n", "sysctl.proc_translated"); err == nil && strings.TrimSpace(string(out)) == "1" {
			arch = "arm64"
		}
	}
	if arch == "arm64" && arm64e && !hasCPU(cpus, macho.CpuArm64) {
		return VerdictArch, reasonArch
	}
	details, err1 := x.Output(ctx, "codesign", "-d", "--verbose=4", resolved)
	ents, err2 := x.Output(ctx, "codesign", "-d", "--entitlements", "-", "--xml", resolved)
	if err1 == nil && err2 == nil && ParseCodesign(string(details), string(ents)) == VerdictHardened {
		return VerdictHardened, reasonHardened
	}
	if IsLauncher(resolved) {
		return VerdictLauncher, reasonLauncher
	}
	return VerdictOK, ""
}

func hasCPU(cpus []macho.Cpu, c macho.Cpu) bool {
	for _, x := range cpus {
		if x == c {
			return true
		}
	}
	return false
}

// injectCheck returns one skipped result for each program in names that
// does not get the library, or that is a launcher.
func injectCheck(ctx context.Context, x Exec, names []string) []Result {
	var out []Result
	for _, n := range names {
		p, err := exec.LookPath(n)
		if err != nil {
			continue
		}
		if v, reason := Inspect(ctx, x, p); v != VerdictOK {
			out = append(out, Result{"inject_check", "skipped", n + ": " + reason})
		}
	}
	return out
}
