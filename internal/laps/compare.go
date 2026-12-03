// SPDX-License-Identifier: Apache-2.0

package laps

import (
	"sort"
	"time"
)

// Verdict values.
const (
	VerdictOK          = "ok"
	VerdictRegression  = "regression"
	VerdictImprovement = "improvement"
	VerdictFewRuns     = "few_runs"
	VerdictNoRecent    = "no_recent"
)

// Options controls the comparison.
type Options struct {
	Recent, MaxRuns, MinRuns int
	ThresholdPct             float64
	MinDelta                 time.Duration
	Stat                     string // p50 or p95
	IncludeFailed            bool
}

// DefaultOptions returns the default options.
func DefaultOptions() Options {
	return Options{Recent: 1, MaxRuns: 30, MinRuns: 5, ThresholdPct: 20, MinDelta: time.Second, Stat: "p50"}
}

// Row is the result for one step.
type Row struct {
	Key       Key
	BaselineN int
	P50, P95  float64
	RecentN   int
	Recent    float64
	Ratio     float64
	Verdict   string
}

type runInfo struct {
	id    string
	start time.Time
}

// Compare splits the runs into recent and baseline sets and gives one row for each step.
func Compare(samples []Sample, o Options) []Row {
	if o.Recent < 1 {
		o.Recent = 1
	}
	if o.MaxRuns < 1 {
		o.MaxRuns = 1
	}
	pct := 50.0
	if o.Stat == "p95" {
		pct = 95
	}

	// Step 1: drop failed samples. Step 2: order the runs.
	starts := map[string]time.Time{}
	for _, s := range samples {
		if s.Failed && !o.IncludeFailed {
			continue
		}
		if st, ok := starts[s.RunID]; !ok || s.Start.Before(st) {
			starts[s.RunID] = s.Start
		}
	}
	runs := make([]runInfo, 0, len(starts))
	for id, st := range starts {
		runs = append(runs, runInfo{id, st})
	}
	sort.Slice(runs, func(i, j int) bool {
		if !runs[i].start.Equal(runs[j].start) {
			return runs[i].start.After(runs[j].start)
		}
		return runs[i].id < runs[j].id
	})
	role := map[string]int{} // 1 recent, 2 baseline
	for i, r := range runs {
		switch {
		case i < o.Recent:
			role[r.id] = 1
		case i < o.Recent+o.MaxRuns:
			role[r.id] = 2
		}
	}

	// Step 3: one value for each key and run.
	type kr struct {
		k   Key
		run string
	}
	groups := map[kr][]float64{}
	for _, s := range samples {
		if s.Failed && !o.IncludeFailed {
			continue
		}
		if role[s.RunID] == 0 {
			continue
		}
		g := kr{s.Key, s.RunID}
		groups[g] = append(groups[g], s.Seconds)
	}
	recent := map[Key][]float64{}
	base := map[Key][]float64{}
	for g, v := range groups {
		sort.Float64s(v)
		m := median(v)
		if role[g.run] == 1 {
			recent[g.k] = append(recent[g.k], m)
		} else {
			base[g.k] = append(base[g.k], m)
		}
	}
	keys := map[Key]bool{}
	for k := range recent {
		keys[k] = true
	}
	for k := range base {
		keys[k] = true
	}

	delta := o.MinDelta.Seconds()
	rows := make([]Row, 0, len(keys))
	for k := range keys {
		bv, rv := base[k], recent[k]
		sort.Float64s(bv)
		sort.Float64s(rv)
		row := Row{Key: k, BaselineN: len(bv), RecentN: len(rv)}
		row.P50, _ = Percentile(bv, 50)
		row.P95, _ = Percentile(bv, 95)
		ref, _ := Percentile(bv, pct)
		recentVal, hasRecent := Percentile(rv, pct)
		row.Recent = recentVal
		if ref > 0 && hasRecent {
			row.Ratio = recentVal / ref
		}
		switch {
		case !hasRecent:
			row.Verdict = VerdictNoRecent
		case row.BaselineN < o.MinRuns:
			row.Verdict = VerdictFewRuns
		case recentVal >= ref*(1+o.ThresholdPct/100) && recentVal-ref >= delta:
			row.Verdict = VerdictRegression
		case recentVal <= ref*(1-o.ThresholdPct/100) && ref-recentVal >= delta:
			row.Verdict = VerdictImprovement
		default:
			row.Verdict = VerdictOK
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		ar, br := a.Verdict == VerdictRegression, b.Verdict == VerdictRegression
		if ar != br {
			return ar
		}
		if a.P50 != b.P50 {
			return a.P50 > b.P50
		}
		return a.Key.String() < b.Key.String()
	})
	return rows
}
