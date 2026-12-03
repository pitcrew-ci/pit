// SPDX-License-Identifier: Apache-2.0

package ci

import (
	"os"
	"path/filepath"
	"strings"
)

// Context holds CI runner metadata read from environment variables.
type Context struct {
	InActions   bool
	EnvFile     string
	PathFile    string
	SummaryFile string
	EventName   string
	EventPath   string
	Repository  string
	RunID       string
	RunAttempt  string
	Job         string
	Workflow    string
	SHA         string
	RunnerTemp  string
	OS          string
	Arch        string
	// RunnerEnvironment is RUNNER_ENVIRONMENT: github-hosted or self-hosted.
	RunnerEnvironment string
}

// Detect reads CI context from the given environment lookup function.
func Detect(getenv func(string) string) Context {
	if getenv == nil {
		getenv = os.Getenv
	}
	return Context{
		InActions:         getenv("GITHUB_ACTIONS") == "true",
		EnvFile:           getenv("GITHUB_ENV"),
		PathFile:          getenv("GITHUB_PATH"),
		SummaryFile:       getenv("GITHUB_STEP_SUMMARY"),
		EventName:         getenv("GITHUB_EVENT_NAME"),
		EventPath:         getenv("GITHUB_EVENT_PATH"),
		Repository:        getenv("GITHUB_REPOSITORY"),
		RunID:             getenv("GITHUB_RUN_ID"),
		RunAttempt:        getenv("GITHUB_RUN_ATTEMPT"),
		Job:               getenv("GITHUB_JOB"),
		Workflow:          getenv("GITHUB_WORKFLOW"),
		SHA:               getenv("GITHUB_SHA"),
		RunnerTemp:        getenv("RUNNER_TEMP"),
		OS:                getenv("RUNNER_OS"),
		Arch:              getenv("RUNNER_ARCH"),
		RunnerEnvironment: getenv("RUNNER_ENVIRONMENT"),
	}
}

// Persistent reports whether the runner can live after the job. It is false
// only in GitHub Actions on a runner with RUNNER_ENVIRONMENT=github-hosted.
// Outside GitHub Actions, and when the variable is unset, it is true (the
// safe answer): pit cannot know that the machine ends with the job.
func (c Context) Persistent() bool {
	return !c.InActions || c.RunnerEnvironment != "github-hosted"
}

// ResultsDir returns the folder path where pit stores OTLP results.
func ResultsDir(c Context, getenv func(string) string) string {
	if getenv == nil {
		getenv = os.Getenv
	}
	if dir := getenv("PIT_DIR"); dir != "" {
		return AbsPath(dir, getenv)
	}
	rt := c.RunnerTemp
	if rt == "" {
		rt = getenv("RUNNER_TEMP")
	}
	if rt != "" {
		return filepath.Join(AbsPath(rt, getenv), "pitcrew")
	}
	return StateDir(getenv)
}

// AbsPath makes a folder path absolute. It expands a leading "~" with HOME,
// because a shell does not expand "~" inside quotes or inside a variable value.
// The form ~user and an empty path stay as they are. A path that stays relative becomes relative to the current folder at this
// time. A relative path is not safe for NOSYNC_DIR, because each child process
// can run in another folder.
func AbsPath(p string, getenv func(string) string) string {
	if getenv == nil {
		getenv = os.Getenv
	}
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home := getenv("HOME")
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home == "" {
			return p
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	if strings.HasPrefix(p, "~") {
		return p // the form ~user is not expanded
	}
	if !filepath.IsAbs(p) {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return p
}

// StateDir returns the folder for state that must live after the job, for
// example the undercut revert manifest. The runner empties RUNNER_TEMP after
// each job, so this folder is never under it.
func StateDir(getenv func(string) string) string {
	if getenv == nil {
		getenv = os.Getenv
	}
	// The XDG rule: ignore a value that is not an absolute path. A value that
	// starts with "~" is a common mistake, so pit expands it with HOME.
	xdg := getenv("XDG_STATE_HOME")
	if xdg == "~" || strings.HasPrefix(xdg, "~/") {
		xdg = AbsPath(xdg, getenv)
	}
	if filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "pitcrew")
	}
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".local", "state", "pitcrew")
}

// NosyncDir returns the folder of the libnosync record files. NOSYNC_DIR
// has priority, because it is the folder that pit undercut exported to the
// job. Without it, the folder is "nosync" in the results folder, which is the
// value that pit undercut exports.
func NosyncDir(c Context, getenv func(string) string) string {
	if getenv == nil {
		getenv = os.Getenv
	}
	if dir := getenv("NOSYNC_DIR"); dir != "" {
		return AbsPath(dir, getenv)
	}
	return filepath.Join(ResultsDir(c, getenv), "nosync")
}

// ResultsFileName is the name of the results file in the results folder.
const ResultsFileName = "results.otlp.jsonl"

// ResultsFile returns the path of the results file.
func ResultsFile(c Context, getenv func(string) string) string {
	return filepath.Join(ResultsDir(c, getenv), ResultsFileName)
}
