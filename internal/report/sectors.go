// SPDX-License-Identifier: Apache-2.0

package report

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

const sectorsScope = "pit.sectors"
const mib = 1024 * 1024

type stepInfo struct {
	span *tracepb.Span
	name string
}

func attrOf(kvs []*commonpb.KeyValue, key string) *commonpb.AnyValue {
	for _, kv := range kvs {
		if kv.Key == key {
			return kv.Value
		}
	}
	return nil
}

func numValue(p *metricspb.NumberDataPoint) float64 {
	if _, ok := p.GetValue().(*metricspb.NumberDataPoint_AsInt); ok {
		return float64(p.GetAsInt())
	}
	return p.GetAsDouble()
}

// sectorsSection writes the Sectors section. It returns an empty string when
// there is no step span.
func sectorsSection(bs []otlpout.Batch) string {
	var steps []stepInfo
	var metrics []*metricspb.Metric
	var phases []*tracepb.Span
	for _, b := range bs {
		if b.Scope != sectorsScope {
			continue
		}
		metrics = append(metrics, b.Metrics...)
		for _, sp := range b.Spans {
			if v := attrOf(sp.Attributes, semconv.PitcrewSectorsStep); v != nil && len(sp.ParentSpanId) == 0 {
				steps = append(steps, stepInfo{span: sp, name: v.GetStringValue()})
			} else if attrOf(sp.Attributes, semconv.PitcrewSectorsPhase) != nil {
				phases = append(phases, sp)
			}
		}
	}
	if len(steps) == 0 {
		return ""
	}

	// last returns the last point value of a counter for one step and one
	// attribute match. ok is false when the metric has no such point.
	last := func(st stepInfo, metric string, match map[string]string) (float64, bool) {
		var best float64
		var bestT uint64
		found := false
		for _, m := range metrics {
			if m.Name != metric {
				continue
			}
			for _, p := range points(m) {
				if strAttr(p.Attributes, semconv.PitcrewSectorsStep) != st.name || p.StartTimeUnixNano != st.span.StartTimeUnixNano {
					continue
				}
				ok := true
				for k, v := range match {
					if strAttr(p.Attributes, k) != v {
						ok = false
					}
				}
				if ok && (!found || p.TimeUnixNano >= bestT) {
					best, bestT, found = numValue(p), p.TimeUnixNano, true
				}
			}
		}
		return best, found
	}
	minGauge := func(st stepInfo, metric string) (float64, bool) {
		var best float64
		found := false
		for _, m := range metrics {
			if m.Name != metric {
				continue
			}
			for _, p := range points(m) {
				if strAttr(p.Attributes, semconv.PitcrewSectorsStep) != st.name ||
					p.TimeUnixNano < st.span.StartTimeUnixNano || p.TimeUnixNano > st.span.EndTimeUnixNano {
					continue
				}
				if v := numValue(p); !found || v < best {
					best, found = v, true
				}
			}
		}
		return best, found
	}
	fmtv := func(v float64, ok bool, div float64, prec int) string {
		if !ok {
			return "n/a"
		}
		return fmt.Sprintf("%.*f", prec, v/div)
	}

	var sb strings.Builder
	sb.WriteString("## Sectors\n\n")
	sb.WriteString("| Step | Wall s | CPU user s | CPU system s | I/O wait s | I/O stall s | Memory stall s | Read MiB | Written MiB | Min available MiB | Exit |\n")
	sb.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, st := range steps {
		wall := float64(st.span.EndTimeUnixNano-st.span.StartTimeUnixNano) / 1e9
		cpu := func(mode string) string {
			v, ok := last(st, semconv.PitcrewSectorsCpuTime, map[string]string{semconv.PitcrewSectorsCpuMode: mode})
			return fmtv(v, ok, 1, 2)
		}
		psi := func(res string) string {
			v, ok := last(st, semconv.PitcrewSectorsPsiStallTime, map[string]string{semconv.PitcrewSectorsResource: res, semconv.PitcrewSectorsPsiKind: "some"})
			return fmtv(v, ok, 1, 2)
		}
		disk := func(dir string) string {
			v, ok := last(st, semconv.PitcrewSectorsDiskIo, map[string]string{semconv.PitcrewSectorsDiskDirection: dir})
			return fmtv(v, ok, mib, 1)
		}
		av, aok := minGauge(st, semconv.PitcrewSectorsMemoryAvailable)
		exit := "n/a"
		if v := attrOf(st.span.Attributes, semconv.PitcrewSectorsExitCode); v != nil {
			exit = fmt.Sprint(v.GetIntValue())
		}
		fmt.Fprintf(&sb, "| %s | %.2f | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n", esc(st.name), wall,
			cpu("user"), cpu("system"), cpu("iowait"), psi("io"), psi("memory"),
			disk("read"), disk("write"), fmtv(av, aok, mib, 1), exit)
	}
	sb.WriteString("\n")

	var rows []string
	for _, ph := range phases {
		for _, st := range steps {
			if bytes.Equal(ph.ParentSpanId, st.span.SpanId) {
				rows = append(rows, fmt.Sprintf("| %s | %s | %.2f |", esc(st.name), esc(ph.Name),
					float64(ph.EndTimeUnixNano-ph.StartTimeUnixNano)/1e9))
				break
			}
		}
	}
	if len(rows) > 0 {
		sb.WriteString("| Step | Phase | Seconds |\n| --- | --- | ---: |\n")
		sb.WriteString(strings.Join(rows, "\n") + "\n\n")
	}
	return sb.String()
}
