// SPDX-License-Identifier: Apache-2.0

// Package laps compares the step durations of many runs.
package laps

import (
	"time"

	"github.com/pitcrew-ci/pit/internal/otlpout"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// Key identifies one step on one kind of runner.
type Key struct {
	Pipeline, Task, Step, Arch, OS string
}

// String returns a text form of the key. It is used to sort rows.
func (k Key) String() string {
	return k.Pipeline + "\x00" + k.Task + "\x00" + k.Step + "\x00" + k.Arch + "\x00" + k.OS
}

// Sample is the duration of one span.
type Sample struct {
	Key     Key
	RunID   string
	Start   time.Time
	Seconds float64
	Failed  bool
}

// Collect turns the spans of the batches into samples.
// A span with an end time that is not after its start time is skipped.
func Collect(bs []otlpout.Batch, fallbackRunID string) []Sample {
	var out []Sample
	for _, b := range bs {
		if len(b.Spans) == 0 {
			continue
		}
		res := b.Resource.GetAttributes()
		runID := attr(res, "cicd.pipeline.run.id")
		if runID == "" {
			runID = fallbackRunID
		}
		base := Key{
			Pipeline: attr(res, "cicd.pipeline.name"),
			Task:     attr(res, "cicd.pipeline.task.name"),
			Arch:     attr(res, "host.arch"),
			OS:       attr(res, "os.type"),
		}
		names := make(map[string]string, len(b.Spans))
		for _, s := range b.Spans {
			if s != nil && len(s.SpanId) > 0 {
				names[string(s.SpanId)] = s.Name
			}
		}
		for _, s := range b.Spans {
			if s == nil || s.EndTimeUnixNano <= s.StartTimeUnixNano {
				continue
			}
			k := base
			k.Step = s.Name
			if len(s.ParentSpanId) > 0 {
				if p, ok := names[string(s.ParentSpanId)]; ok {
					k.Step = p + " / " + s.Name
				}
			}
			out = append(out, Sample{
				Key:     k,
				RunID:   runID,
				Start:   time.Unix(0, int64(s.StartTimeUnixNano)).UTC(),
				Seconds: float64(s.EndTimeUnixNano-s.StartTimeUnixNano) / 1e9,
				Failed:  s.GetStatus().GetCode() == tracepb.Status_STATUS_CODE_ERROR,
			})
		}
	}
	return out
}

func attr(kvs []*commonpb.KeyValue, key string) string {
	for _, kv := range kvs {
		if kv.GetKey() == key {
			return kv.GetValue().GetStringValue()
		}
	}
	return ""
}
