// SPDX-License-Identifier: Apache-2.0

package ci

import (
	"os"
	"path/filepath"
	"testing"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string {
		return m[k]
	}
}

func TestDetectActions(t *testing.T) {
	env := envMap(map[string]string{
		"GITHUB_ACTIONS":      "true",
		"GITHUB_ENV":          "/x/env",
		"GITHUB_PATH":         "/x/path",
		"GITHUB_STEP_SUMMARY": "/x/summary",
		"GITHUB_EVENT_NAME":   "push",
		"GITHUB_EVENT_PATH":   "/x/event.json",
		"GITHUB_REPOSITORY":   "pitcrew-ci/pit",
		"GITHUB_RUN_ID":       "12345",
		"GITHUB_RUN_ATTEMPT":  "2",
		"GITHUB_JOB":          "build",
		"GITHUB_WORKFLOW":     "CI",
		"GITHUB_SHA":          "abcdef123456",
		"RUNNER_TEMP":         "/x/tmp",
		"RUNNER_OS":           "Linux",
		"RUNNER_ARCH":         "X64",
	})

	c := Detect(env)
	if !c.InActions {
		t.Fatalf("expected InActions to be true")
	}
	if c.EnvFile != "/x/env" {
		t.Fatalf("EnvFile = %q, want %q", c.EnvFile, "/x/env")
	}
	if c.PathFile != "/x/path" {
		t.Fatalf("PathFile = %q, want %q", c.PathFile, "/x/path")
	}
	if c.SummaryFile != "/x/summary" {
		t.Fatalf("SummaryFile = %q, want %q", c.SummaryFile, "/x/summary")
	}
	if c.EventName != "push" {
		t.Fatalf("EventName = %q, want %q", c.EventName, "push")
	}
	if c.EventPath != "/x/event.json" {
		t.Fatalf("EventPath = %q, want %q", c.EventPath, "/x/event.json")
	}
	if c.Repository != "pitcrew-ci/pit" {
		t.Fatalf("Repository = %q, want %q", c.Repository, "pitcrew-ci/pit")
	}
	if c.RunID != "12345" {
		t.Fatalf("RunID = %q, want %q", c.RunID, "12345")
	}
	if c.RunAttempt != "2" {
		t.Fatalf("RunAttempt = %q, want %q", c.RunAttempt, "2")
	}
	if c.Job != "build" {
		t.Fatalf("Job = %q, want %q", c.Job, "build")
	}
	if c.Workflow != "CI" {
		t.Fatalf("Workflow = %q, want %q", c.Workflow, "CI")
	}
	if c.SHA != "abcdef123456" {
		t.Fatalf("SHA = %q, want %q", c.SHA, "abcdef123456")
	}
	if c.RunnerTemp != "/x/tmp" {
		t.Fatalf("RunnerTemp = %q, want %q", c.RunnerTemp, "/x/tmp")
	}
	if c.OS != "Linux" {
		t.Fatalf("OS = %q, want %q", c.OS, "Linux")
	}
	if c.Arch != "X64" {
		t.Fatalf("Arch = %q, want %q", c.Arch, "X64")
	}
}

func TestDetectLaptop(t *testing.T) {
	c := Detect(envMap(nil))
	if c.InActions {
		t.Fatalf("expected InActions to be false")
	}
	if c.EnvFile != "" {
		t.Fatalf("EnvFile = %q, want empty", c.EnvFile)
	}
}

func TestResultsDir(t *testing.T) {
	tests := []struct {
		name string
		ctx  Context
		env  map[string]string
		want string
	}{
		{
			name: "PIT_DIR takes priority",
			ctx:  Context{RunnerTemp: "/runner/tmp"},
			env: map[string]string{
				"PIT_DIR":        "/custom/pit",
				"RUNNER_TEMP":    "/runner/tmp",
				"XDG_STATE_HOME": "/xdg/state",
				"HOME":           "/x/home",
			},
			want: "/custom/pit",
		},
		{
			name: "RUNNER_TEMP from context",
			ctx:  Context{RunnerTemp: "/runner/tmp"},
			env: map[string]string{
				"XDG_STATE_HOME": "/xdg/state",
				"HOME":           "/x/home",
			},
			want: filepath.Join("/runner/tmp", "pitcrew"),
		},
		{
			name: "XDG_STATE_HOME",
			ctx:  Context{},
			env: map[string]string{
				"XDG_STATE_HOME": "/xdg/state",
				"HOME":           "/x/home",
			},
			want: filepath.Join("/xdg/state", "pitcrew"),
		},
		{
			name: "HOME fallback",
			ctx:  Context{},
			env: map[string]string{
				"HOME": "/x/home",
			},
			want: filepath.Join("/x/home", ".local", "state", "pitcrew"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResultsDir(tc.ctx, envMap(tc.env))
			if got != tc.want {
				t.Fatalf("ResultsDir() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPersistent(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"hosted", map[string]string{"GITHUB_ACTIONS": "true", "RUNNER_ENVIRONMENT": "github-hosted"}, false},
		{"self-hosted", map[string]string{"GITHUB_ACTIONS": "true", "RUNNER_ENVIRONMENT": "self-hosted"}, true},
		{"variable unset", map[string]string{"GITHUB_ACTIONS": "true"}, true},
		{"not in actions", map[string]string{}, true},
		{"variable set, not in actions", map[string]string{"RUNNER_ENVIRONMENT": "github-hosted"}, true},
	}
	for _, tc := range cases {
		c := Detect(func(k string) string { return tc.env[k] })
		if got := c.Persistent(); got != tc.want {
			t.Errorf("%s: Persistent() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAbsPath(t *testing.T) {
	cwd, _ := os.Getwd()
	home := t.TempDir()
	cases := []struct{ name, in, home, want string }{
		{"empty", "", home, ""},
		{"tilde", "~", home, home},
		{"tilde slash", "~/a/b", home, filepath.Join(home, "a", "b")},
		{"user form", "~bob/x", home, "~bob/x"},
		{"absolute", "/x/y", home, "/x/y"},
		{"relative", "a/b", home, filepath.Join(cwd, "a", "b")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := AbsPath(c.in, envMap(map[string]string{"HOME": c.home}))
			if got != c.want {
				t.Fatalf("AbsPath(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
