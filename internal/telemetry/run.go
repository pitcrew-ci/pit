// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// ErrNoBash is the error when bash is not in PATH. Alpine has no bash by default.
var ErrNoBash = errors.New("the probe needs bash. Install it, for example: apk add bash")

// lookPath is a variable so that a test can simulate a missing bash.
var lookPath = exec.LookPath

// Run runs bash probe.sh and returns the path of the sanitized JSON file.
// The probe writes its raw output to a private temporary folder. Run passes
// the raw JSON through Sanitize and writes only the result to the results
// folder. The raw file and the raw summary never enter the results folder.
func Run(ctx context.Context, c ci.Context, probePath string, args []string) (string, error) {
	if _, err := lookPath("bash"); err != nil {
		return "", ErrNoBash
	}
	dir := filepath.Join(ci.ResultsDir(c, os.Getenv), "probe")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	raw, err := os.MkdirTemp("", "pit-probe-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(raw)
	platform := os.Getenv("RUNNER_ENVIRONMENT")
	if platform == "" {
		platform = "local"
	}
	full := append([]string{probePath, "--out", raw, "--label", "pit", "--platform", platform}, args...)
	cmd := exec.CommandContext(ctx, "bash", full...)
	// The probe must not write its raw summary to the job summary or its
	// raw paths to the step outputs.
	cmd.Env = append(os.Environ(), "GITHUB_STEP_SUMMARY=", "GITHUB_OUTPUT=")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("probe failed: %w", err)
	}
	found := listJSON(raw)
	if len(found) == 0 {
		return "", fmt.Errorf("probe wrote no JSON file")
	}
	var names []string
	for p := range found {
		names = append(names, p)
	}
	sort.Strings(names)
	src := names[len(names)-1]
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	probe, err := ParseProbe(data)
	if err != nil {
		return "", fmt.Errorf("probe JSON: %w", err)
	}
	clean, err := json.Marshal(Sanitize(probe))
	if err != nil {
		return "", err
	}
	dst := filepath.Join(dir, filepath.Base(src))
	if err := os.WriteFile(dst, append(clean, '\n'), 0o640); err != nil {
		return "", err
	}
	return dst, nil
}

func listJSON(dir string) map[string]time.Time {
	out := map[string]time.Time{}
	m, _ := filepath.Glob(filepath.Join(dir, "runner-probe-*.json"))
	for _, p := range m {
		if st, err := os.Stat(p); err == nil {
			out[p] = st.ModTime()
		}
	}
	return out
}
