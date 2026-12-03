// SPDX-License-Identifier: Apache-2.0

package laps

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/semconv"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
)

const header = "| Step | Job | Runs | p50 s | p95 s | Recent s | Change | Verdict |"

func row(step, verdict string, p50, recent, ratio float64) Row {
	return Row{Key: Key{Task: "build", Step: step}, BaselineN: 10, P50: p50, P95: p50 * 1.2, RecentN: 1, Recent: recent, Ratio: ratio, Verdict: verdict}
}

func TestMarkdownTable(t *testing.T) {
	md := Markdown([]Row{row("test", VerdictRegression, 10, 13, 1.3), row("lint", VerdictImprovement, 10, 8.8, 0.88)}, DefaultOptions(), 11)
	for _, want := range []string{
		"## Laps",
		"Baseline: 10 runs. Recent: 1 runs. Threshold: 20% on p50.",
		"**1 step is slower than the baseline.**",
		header,
		"+30%", "-12%", "regression", "improvement",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in\n%s", want, md)
		}
	}
	two := Markdown([]Row{row("a", VerdictRegression, 1, 2, 2), row("b", VerdictRegression, 1, 2, 2)}, DefaultOptions(), 11)
	if !strings.Contains(two, "**2 steps are slower than the baseline.**") {
		t.Errorf("plural line missing:\n%s", two)
	}
}

func TestMarkdownNoRegressionLine(t *testing.T) {
	md := Markdown([]Row{row("test", VerdictOK, 10, 10, 1)}, DefaultOptions(), 11)
	if strings.Contains(md, "slower than the baseline") {
		t.Errorf("unexpected line:\n%s", md)
	}
}

func TestMarkdownEmpty(t *testing.T) {
	if got := Markdown(nil, DefaultOptions(), 0); got != "## Laps\n\nNo step durations found.\n" {
		t.Errorf("got %q", got)
	}
}

func TestMarkdownAllFewRuns(t *testing.T) {
	r := row("test", VerdictFewRuns, 10, 12, 1.2)
	r.BaselineN = 2
	md := Markdown([]Row{r}, DefaultOptions(), 3)
	if !strings.Contains(md, "few runs") || !strings.HasSuffix(md, "Regression checks start after 5 baseline runs.\n") {
		t.Errorf("got\n%s", md)
	}
}

func TestMarkdownNoRecentCells(t *testing.T) {
	r := Row{Key: Key{Step: "old"}, BaselineN: 8, P50: 3, P95: 4, Verdict: VerdictNoRecent}
	md := Markdown([]Row{r}, DefaultOptions(), 9)
	if !strings.Contains(md, "| n/a | n/a | no recent run |") {
		t.Errorf("got\n%s", md)
	}
}

func TestMarkdownEscapesPipe(t *testing.T) {
	md := Markdown([]Row{row("a|b", VerdictOK, 1, 1, 1)}, DefaultOptions(), 11)
	if !strings.Contains(md, `| a\|b |`) {
		t.Errorf("got\n%s", md)
	}
}

func TestMarkdownRowLimit(t *testing.T) {
	var rows []Row
	for i := 0; i < 60; i++ {
		rows = append(rows, row(fmt.Sprint("s", i), VerdictOK, 1, 1, 1))
	}
	md := Markdown(rows, DefaultOptions(), 11)
	if n := strings.Count(md, "\n| s"); n != 50 {
		t.Errorf("rows = %d, want 50", n)
	}
	if !strings.Contains(md, "... and 10 more steps") {
		t.Errorf("missing the more line:\n%s", md)
	}
}

func TestMarkdownPlatformInJob(t *testing.T) {
	a, b := row("test", VerdictOK, 1, 1, 1), row("test", VerdictOK, 1, 1, 1)
	a.Key.Arch, a.Key.OS = "amd64", "linux"
	b.Key.Arch, b.Key.OS = "arm64", "linux"
	md := Markdown([]Row{a, b}, DefaultOptions(), 11)
	if !strings.Contains(md, "build (amd64, linux)") || !strings.Contains(md, "build (arm64, linux)") {
		t.Errorf("got\n%s", md)
	}
}

func TestTimeFormat(t *testing.T) {
	for in, want := range map[float64]string{1.234: "1.23", 12.34: "12.3", 123.4: "123", 0: "0.00"} {
		if got := formatSeconds(in); got != want {
			t.Errorf("formatSeconds(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestJSONShape(t *testing.T) {
	data, err := JSON([]Row{row("test", VerdictRegression, 10, 13, 1.3)}, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Options map[string]any   `json:"options"`
		Rows    []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if v.Options["stat"] != "p50" || len(v.Rows) != 1 {
		t.Fatalf("got %s", data)
	}
	for _, k := range []string{"pipeline", "task", "step", "arch", "os", "baseline_count", "p50", "p95", "recent_count", "recent", "ratio", "verdict"} {
		if _, ok := v.Rows[0][k]; !ok {
			t.Errorf("missing key %s", k)
		}
	}
}

func TestBatchVerdicts(t *testing.T) {
	rows := []Row{row("a", VerdictOK, 10, 10, 1), row("b", VerdictRegression, 10, 13, 1.3), row("c", VerdictImprovement, 10, 7, 0.7)}
	b := Batch(ci.Context{Workflow: "ci", Job: "build"}, "test", rows, DefaultOptions())
	if b.Scope != "pit.laps" || len(b.Logs) != 2 {
		t.Fatalf("batch = %+v", b)
	}
	if b.Logs[0].SeverityNumber != logspb.SeverityNumber_SEVERITY_NUMBER_WARN || b.Logs[0].SeverityText != "WARN" {
		t.Errorf("regression severity = %v", b.Logs[0].SeverityNumber)
	}
	if b.Logs[1].SeverityNumber != logspb.SeverityNumber_SEVERITY_NUMBER_INFO {
		t.Errorf("improvement severity = %v", b.Logs[1].SeverityNumber)
	}
	if b.Logs[0].EventName != semconv.PitcrewLapsVerdictEvent || len(b.Logs[0].Attributes) != 9 {
		t.Errorf("record = %+v", b.Logs[0])
	}
	empty := Batch(ci.Context{}, "test", rows[:1], DefaultOptions())
	if len(empty.Logs) != 0 {
		t.Error("an ok row must give no record")
	}
}

func TestMarkdownEscapesMarkup(t *testing.T) {
	names := []string{"[x](http://evil)", "<img src=x>", "a`b", "@octocat", "a\rb\x01c", "![i](u)"}
	var rows []Row
	for _, n := range names {
		rows = append(rows, row(n, VerdictOK, 1, 1, 1))
	}
	md := Markdown(rows, DefaultOptions(), 11)
	for _, bad := range []string{"<img", "[x]", "@octocat", "\r", "\x01"} {
		if strings.Contains(md, bad) {
			t.Errorf("unescaped %q in\n%s", bad, md)
		}
	}
	if !strings.Contains(md, "&lt;img") || !strings.Contains(md, `\[x\]`) || !strings.Contains(md, "&#64;octocat") || !strings.Contains(md, "a\\`b") {
		t.Errorf("escapes missing:\n%s", md)
	}
}

func TestMarkdownCellLimit(t *testing.T) {
	md := Markdown([]Row{row(strings.Repeat("é", 500), VerdictOK, 1, 1, 1)}, DefaultOptions(), 11)
	if strings.Count(md, "é") != 120 || !strings.Contains(md, "...") {
		t.Errorf("cell not cut:\n%s", md)
	}
}

func TestMarkdownBreaksAutolinks(t *testing.T) {
	md := Markdown([]Row{row("see http://evil.example/x", VerdictOK, 1, 1, 1), row("www.evil.example", VerdictOK, 1, 1, 1)}, DefaultOptions(), 11)
	if strings.Contains(md, "://") || strings.Contains(strings.ToLower(md), "www.") {
		t.Errorf("a bare URL is left:\n%s", md)
	}
}
