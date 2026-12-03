// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// Run runs bash probe.sh and returns the path of the JSON file that it wrote.
func Run(ctx context.Context, c ci.Context, probePath string, args []string) (string, error) {
	dir := filepath.Join(ci.ResultsDir(c, os.Getenv), "probe")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	before := listJSON(dir)
	platform := os.Getenv("RUNNER_ENVIRONMENT")
	if platform == "" {
		platform = "local"
	}
	full := append([]string{probePath, "--out", dir, "--label", "pit", "--platform", platform}, args...)
	cmd := exec.CommandContext(ctx, "bash", full...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("probe failed: %w", err)
	}
	after := listJSON(dir)
	var fresh []string
	for p, m := range after {
		if old, ok := before[p]; !ok || !old.Equal(m) {
			fresh = append(fresh, p)
		}
	}
	if len(fresh) == 0 {
		return "", fmt.Errorf("probe wrote no JSON file in %s", dir)
	}
	sort.Strings(fresh)
	return fresh[len(fresh)-1], nil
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
