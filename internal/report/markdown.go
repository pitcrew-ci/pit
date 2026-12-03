// SPDX-License-Identifier: Apache-2.0

package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/pitcrew-ci/pit/internal/nosyncrec"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
)

func esc(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	return strings.ReplaceAll(s, "\n", " ")
}

func strAttr(kvs []*commonpb.KeyValue, key string) string {
	for _, kv := range kvs {
		if kv.Key == key {
			return kv.Value.GetStringValue()
		}
	}
	return ""
}

type prog struct {
	name  string
	calls int64
	secs  float64
}

// latestUndercutRun finds the latest undercut call that has a run id. Only
// calls outside GitHub Actions have one. It returns the time of that call
// and its id. Without a run id it returns 0 and an empty string, so nothing
// is cut. The sync data from before the latest call belongs to older calls.
func latestUndercutRun(bs []otlpout.Batch) (uint64, string) {
	var cutoff uint64
	var run string
	for _, b := range bs {
		for _, l := range b.Logs {
			if l.EventName != semconv.PitcrewUndercutEvent {
				continue
			}
			if id := strAttr(l.Attributes, semconv.PitcrewUndercutRun); id != "" {
				cutoff, run = l.TimeUnixNano, id
			}
		}
	}
	return cutoff, run
}

// Markdown writes the job summary. It leaves out empty sections.
func Markdown(bs []otlpout.Batch) string {
	var undercut, doctor, garage []string
	progs := map[string]*prog{}
	var snapshot map[string]any
	var saving float64
	var openSync int64
	var hasVerdict bool

	cutoff, latestRun := latestUndercutRun(bs)

	for _, b := range bs {
		for _, l := range b.Logs {
			switch l.EventName {
			case semconv.PitcrewUndercutEvent:
				if run := strAttr(l.Attributes, semconv.PitcrewUndercutRun); run != "" && run != latestRun {
					continue
				}
				a := strAttr(l.Attributes, semconv.PitcrewUndercutAction)
				if a == "" {
					continue
				}
				undercut = append(undercut, fmt.Sprintf("| %s | %s | %s |", esc(a),
					esc(strAttr(l.Attributes, semconv.PitcrewUndercutResult)),
					esc(strAttr(l.Attributes, semconv.PitcrewUndercutReason))))
			case semconv.PitcrewGarageApply:
				garage = append(garage, fmt.Sprintf("| %s | %s | %s | %s |",
					esc(strAttr(l.Attributes, semconv.PitcrewGarageService)),
					esc(strAttr(l.Attributes, semconv.PitcrewGarageSetting)),
					esc(strAttr(l.Attributes, semconv.PitcrewGarageResult)),
					esc(strAttr(l.Attributes, semconv.PitcrewGarageReason))))
			case semconv.PitcrewDoctorFinding:
				doctor = append(doctor, fmt.Sprintf("- %s `%s`: %s", l.SeverityText,
					strAttr(l.Attributes, semconv.PitcrewDoctorCheck), esc(l.Body.GetStringValue())))
			case semconv.PitcrewNosyncVerdict:
				if l.TimeUnixNano < cutoff {
					continue
				}
				for _, kv := range l.Attributes {
					if kv.Key == semconv.PitcrewNosyncSavingMax {
						saving += kv.Value.GetDoubleValue()
						hasVerdict = true
					}
					if kv.Key == semconv.PitcrewNosyncOpenSyncFiles {
						openSync += kv.Value.GetIntValue()
					}
				}
			case semconv.PitcrewTelemetrySnapshot:
				if kv := l.Body.GetKvlistValue(); kv != nil {
					snapshot = attrMap(kv.GetValues())
				}
			}
		}
		for _, m := range b.Metrics {
			if m.Name != semconv.PitcrewNosyncCalls && m.Name != semconv.PitcrewNosyncDuration {
				continue
			}
			for _, p := range points(m) {
				if p.GetTimeUnixNano() < cutoff {
					continue
				}
				name := strAttr(p.Attributes, "process.executable.name")
				if progs[name] == nil {
					progs[name] = &prog{name: name}
				}
				if m.Name == semconv.PitcrewNosyncCalls {
					progs[name].calls += p.GetAsInt()
				} else {
					progs[name].secs += p.GetAsDouble()
				}
			}
		}
	}

	var sb strings.Builder
	section := func(title string) { sb.WriteString("## " + title + "\n\n") }

	if len(undercut) > 0 {
		section("Undercut")
		sb.WriteString("| Action | Result | Reason |\n| --- | --- | --- |\n")
		sb.WriteString(strings.Join(undercut, "\n") + "\n\n")
	}
	if len(garage) > 0 {
		section("Garage")
		sb.WriteString("| Service | Setting | Result | Reason |\n| --- | --- | --- | --- |\n")
		sb.WriteString(strings.Join(garage, "\n") + "\n\n")
	}
	if len(progs) > 0 || hasVerdict {
		var list []*prog
		for _, p := range progs {
			list = append(list, p)
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].secs != list[j].secs {
				return list[i].secs > list[j].secs
			}
			return list[i].name < list[j].name
		})
		if len(list) > 25 {
			list = list[:25]
		}
		section("Sync calls")
		if len(list) > 0 {
			sb.WriteString("| Program | Calls | Seconds |\n| --- | ---: | ---: |\n")
			for _, p := range list {
				fmt.Fprintf(&sb, "| %s | %d | %.3f |\n", esc(p.name), p.calls, p.secs)
			}
			sb.WriteString("\n")
		}
		if hasVerdict {
			sb.WriteString("**" + nosyncrec.VerdictText(saving, uint64(openSync)) + "**\n\n")
		}
	}
	sb.WriteString(sectorsSection(bs))
	if len(doctor) > 0 {
		section("Doctor")
		sb.WriteString(strings.Join(doctor, "\n") + "\n\n")
	}
	sb.WriteString(stewardsSection(bs))
	if snapshot != nil {
		section("Runner")
		get := func(sec, key string) string {
			m, _ := snapshot[sec].(map[string]any)
			if v, ok := m[key]; ok && v != nil {
				return fmt.Sprint(v)
			}
			return "unknown"
		}
		sb.WriteString("| Item | Value |\n| --- | --- |\n")
		fmt.Fprintf(&sb, "| CPU | %s, %s cores |\n", esc(get("cpu", "model")), get("cpu", "nproc"))
		fmt.Fprintf(&sb, "| Memory | %s MiB |\n", get("memory", "total_mb"))
		fmt.Fprintf(&sb, "| OS | %s |\n\n", esc(get("os", "pretty_name")))
	}
	if sb.Len() == 0 {
		return "No PitCrew results.\n"
	}
	return "# PitCrew results\n\n" + strings.TrimRight(sb.String(), "\n") + "\n"
}
