// SPDX-License-Identifier: Apache-2.0

package laps

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

const maxMarkdownRows = 50

// RunCounts returns the count of baseline runs and recent runs for runs runs that were read.
func RunCounts(o Options, runs int) (baseline, recent int) {
	recent = o.Recent
	if recent > runs {
		recent = runs
	}
	baseline = runs - recent
	if baseline < 0 {
		baseline = 0
	}
	if o.MaxRuns > 0 && baseline > o.MaxRuns {
		baseline = o.MaxRuns
	}
	return baseline, recent
}

// Markdown writes the table for the job summary.
// The argument runs is the count of runs that were read. The baseline count in
// the header is the number of runs without the recent runs, limited by MaxRuns.
func Markdown(rows []Row, o Options, runs int) string {
	var b strings.Builder
	b.WriteString("## Laps\n\n")
	if len(rows) == 0 {
		b.WriteString("No step durations found.\n")
		return b.String()
	}
	baseline, recent := RunCounts(o, runs)
	fmt.Fprintf(&b, "Baseline: %d runs. Recent: %d runs. Threshold: %s%% on %s.\n\n", baseline, recent, trimFloat(o.ThresholdPct), o.Stat)

	regressions, fewRuns := 0, 0
	for _, r := range rows {
		switch r.Verdict {
		case VerdictRegression:
			regressions++
		case VerdictFewRuns:
			fewRuns++
		}
	}
	switch {
	case regressions == 1:
		b.WriteString("**1 step is slower than the baseline.**\n\n")
	case regressions > 1:
		fmt.Fprintf(&b, "**%d steps are slower than the baseline.**\n\n", regressions)
	}

	b.WriteString("| Step | Job | Runs | p50 s | p95 s | Recent s | Change | Verdict |\n")
	b.WriteString("| --- | --- | ---: | ---: | ---: | ---: | ---: | --- |\n")
	multi := multiPlatform(rows)
	shown := rows
	if len(shown) > maxMarkdownRows {
		shown = shown[:maxMarkdownRows]
	}
	for _, r := range shown {
		job := r.Key.Task
		if multi[jobID{r.Key.Pipeline, r.Key.Task, r.Key.Step}] {
			job += " (" + strings.Trim(r.Key.Arch+", "+r.Key.OS, ", ") + ")"
		}
		recentCell, change := "n/a", "n/a"
		if r.RecentN > 0 {
			recentCell = formatSeconds(r.Recent)
		}
		if r.Ratio > 0 {
			change = fmt.Sprintf("%+.0f%%", (r.Ratio-1)*100)
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %s | %s | %s | %s | %s |\n",
			esc(r.Key.Step), esc(job), r.BaselineN, formatSeconds(r.P50), formatSeconds(r.P95),
			recentCell, change, verdictText(r.Verdict))
	}
	if len(rows) > maxMarkdownRows {
		fmt.Fprintf(&b, "\n... and %d more steps\n", len(rows)-maxMarkdownRows)
	}
	if fewRuns == len(rows) {
		fmt.Fprintf(&b, "\nRegression checks start after %d baseline runs.\n", o.MinRuns)
	}
	return b.String()
}

type jobID struct{ pipeline, task, step string }

// multiPlatform finds the steps that have rows for more than one architecture or OS.
func multiPlatform(rows []Row) map[jobID]bool {
	count := map[jobID]int{}
	for _, r := range rows {
		count[jobID{r.Key.Pipeline, r.Key.Task, r.Key.Step}]++
	}
	out := map[jobID]bool{}
	for k, n := range count {
		out[k] = n > 1
	}
	return out
}

func verdictText(v string) string {
	switch v {
	case VerdictFewRuns:
		return "few runs"
	case VerdictNoRecent:
		return "no recent run"
	default:
		return v
	}
}

// formatSeconds writes 2 decimal places below 10 s, 1 below 100 s, else 0.
func formatSeconds(s float64) string {
	switch {
	case s < 10:
		return fmt.Sprintf("%.2f", s)
	case s < 100:
		return fmt.Sprintf("%.1f", s)
	default:
		return fmt.Sprintf("%.0f", s)
	}
}

func trimFloat(f float64) string {
	return fmt.Sprintf("%g", f)
}

const maxCellRunes = 120

// esc makes text safe for a table cell. Step names come from artifact data that
// a fork can write, so the text is untrusted. The function cuts the text to 120
// characters, changes control characters to spaces, and escapes the characters
// that Markdown or HTML can read as markup.
func esc(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= maxCellRunes {
			b.WriteString("...")
			break
		}
		n++
		switch {
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '\u2028' || r == '\u2029':
			b.WriteByte(' ')
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '&':
			b.WriteString("&amp;")
		case r == '@':
			b.WriteString("&#64;")
		case strings.ContainsRune("\\`*_[]|!~#", r):
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	// GitHub makes a link from bare URL text. Break the text so that it is not a link.
	out := strings.ReplaceAll(b.String(), "://", "&#58;//")
	return wwwRE.ReplaceAllString(out, "${1}&#46;")
}

var wwwRE = regexp.MustCompile(`(?i)(www)\.`)

type jsonOptions struct {
	Recent        int     `json:"recent"`
	MaxRuns       int     `json:"max_runs"`
	MinRuns       int     `json:"min_runs"`
	ThresholdPct  float64 `json:"threshold_pct"`
	MinDeltaSec   float64 `json:"min_delta_seconds"`
	Stat          string  `json:"stat"`
	IncludeFailed bool    `json:"include_failed"`
}

type jsonRow struct {
	Pipeline      string  `json:"pipeline"`
	Task          string  `json:"task"`
	Step          string  `json:"step"`
	Arch          string  `json:"arch"`
	OS            string  `json:"os"`
	BaselineCount int     `json:"baseline_count"`
	P50           float64 `json:"p50"`
	P95           float64 `json:"p95"`
	RecentCount   int     `json:"recent_count"`
	Recent        float64 `json:"recent"`
	Ratio         float64 `json:"ratio"`
	Verdict       string  `json:"verdict"`
}

// JSON writes the rows and the options as JSON.
func JSON(rows []Row, o Options) ([]byte, error) {
	out := struct {
		Options jsonOptions `json:"options"`
		Rows    []jsonRow   `json:"rows"`
	}{
		Options: jsonOptions{o.Recent, o.MaxRuns, o.MinRuns, o.ThresholdPct, o.MinDelta.Seconds(), o.Stat, o.IncludeFailed},
		Rows:    make([]jsonRow, 0, len(rows)),
	}
	for _, r := range rows {
		out.Rows = append(out.Rows, jsonRow{
			r.Key.Pipeline, r.Key.Task, r.Key.Step, r.Key.Arch, r.Key.OS,
			r.BaselineN, r.P50, r.P95, r.RecentN, r.Recent, r.Ratio, r.Verdict,
		})
	}
	return json.MarshalIndent(out, "", "  ")
}
