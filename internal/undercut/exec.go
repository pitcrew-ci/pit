// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// ErrNoCommand is the error of PrepareExec for an empty command.
var ErrNoCommand = errors.New("no command: use pit undercut exec -- COMMAND [ARGUMENT...]")

// ErrNotFound is the error of PrepareExec when the command is not found.
var ErrNotFound = errors.New("command not found")

// ErrNotExecutable is the error of PrepareExec when the command is found
// but is not a program that pit can start.
var ErrNotExecutable = errors.New("command is not executable")

// ExecPlan is the program that pit undercut exec starts, with its
// environment and the results to record.
type ExecPlan struct {
	Path    string
	Argv    []string
	Env     []string
	Results []Result
}

// PrepareExec makes the plan for pit undercut exec. It inserts the library
// of PIT_NOSYNC_LIB into the one program argv[0], with LD_PRELOAD on Linux
// and DYLD_INSERT_LIBRARIES on macOS. On macOS, the program must pass the
// inject check (inspect). When the library is not inserted, the command
// starts with the environment of the caller, and pit removes the library
// from DYLD_INSERT_LIBRARIES. NOSYNC_INHERIT=1 is set only when inherit is
// true, on macOS, and the library is inserted. PrepareExec starts no
// program and needs no network.
func PrepareExec(osName string, argv, env []string, resultsDir string, inherit bool,
	lookPath func(string) (string, error), inspect func(path string) (Verdict, string)) (ExecPlan, error) {
	if len(argv) == 0 {
		return ExecPlan{}, ErrNoCommand
	}
	path, err := lookPath(argv[0])
	if errors.Is(err, exec.ErrDot) {
		return ExecPlan{}, fmt.Errorf("%w: %s: found only in the current folder through PATH; give a path, for example ./%s", ErrNotFound, argv[0], argv[0])
	}
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EISDIR) {
		return ExecPlan{}, fmt.Errorf("%w: %s: %w", ErrNotExecutable, argv[0], err)
	}
	if err != nil {
		return ExecPlan{}, fmt.Errorf("%w: %s: %w", ErrNotFound, argv[0], err)
	}
	plan := ExecPlan{Path: path, Argv: argv, Env: append([]string(nil), env...)}
	name := filepath.Base(path)
	skip := func(reason string) {
		plan.Results = append(plan.Results, Result{"exec", "skipped", reason})
	}

	lib := envValue(env, "PIT_NOSYNC_LIB")
	inject := false
	verdict := VerdictOK
	switch {
	case lib == "":
		skip("no library is set; run pit undercut first")
	case !regularFile(lib):
		skip("the file of PIT_NOSYNC_LIB does not exist; run pit undercut first")
	case osName != "linux" && osName != "macos":
		skip("no library for " + osName)
	case osName == "macos":
		var reason string
		verdict, reason = inspect(path)
		if verdict != VerdictOK && verdict != VerdictLauncher {
			// This prevents the stop with exit code 134 of the command.
			skip(name + ": " + reason)
		} else {
			inject = true
		}
	default:
		inject = true
	}

	if !inject {
		// A user can have set the variable by hand. A system program can
		// stop with it, so remove the entry of the library.
		if lib != "" {
			if old, ok := lookupEnv(plan.Env, "DYLD_INSERT_LIBRARIES"); ok {
				var keep []string
				for _, f := range strings.Split(old, ":") {
					if f != lib && f != "" {
						keep = append(keep, f)
					}
				}
				if len(keep) == 0 {
					plan.Env = unsetEnv(plan.Env, "DYLD_INSERT_LIBRARIES")
				} else {
					plan.Env = setEnv(plan.Env, "DYLD_INSERT_LIBRARIES", strings.Join(keep, ":"))
				}
			}
		}
		return plan, nil
	}

	pv, sep := PreloadVar(osName), " "
	if osName == "macos" {
		sep = ":"
	}
	value := lib
	if old := envValue(plan.Env, pv); old != "" {
		value = old
		if !hasEntry(old, lib, osName) {
			value = lib + sep + old
		}
	}
	plan.Env = setEnv(plan.Env, pv, value)
	if envValue(plan.Env, "NOSYNC_MODE") == "" {
		plan.Env = setEnv(plan.Env, "NOSYNC_MODE", "skip")
	}
	if envValue(plan.Env, "NOSYNC_DIR") == "" {
		plan.Env = setEnv(plan.Env, "NOSYNC_DIR", filepath.Join(resultsDir, "nosync"))
	}
	if inherit && osName == "macos" {
		// One level only: the launcher keeps the library, the real
		// program removes it.
		plan.Env = setEnv(plan.Env, "NOSYNC_INHERIT", "1")
	}
	plan.Results = append(plan.Results, Result{"exec", "applied", name})
	if verdict == VerdictLauncher && !inherit {
		skip(name + " is a launcher: the real program starts without the library; add --inherit")
	}
	return plan, nil
}

func regularFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func lookupEnv(env []string, key string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env[i], "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

func envValue(env []string, key string) string {
	v, _ := lookupEnv(env, key)
	return v
}

// setEnv sets key to value. It removes each old entry of key.
func setEnv(env []string, key, value string) []string {
	return append(unsetEnv(env, key), key+"="+value)
}

func unsetEnv(env []string, key string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k != key {
			out = append(out, kv)
		}
	}
	return out
}
