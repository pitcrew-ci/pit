// SPDX-License-Identifier: Apache-2.0

package otlpout

import (
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
)

func TestNewResource(t *testing.T) {
	c := ci.Context{
		InActions:  true,
		Workflow:   "CI",
		RunID:      "42",
		Job:        "test",
		Repository: "pitcrew-ci/pit",
		SHA:        "deadbeef",
		OS:         "Linux",
		Arch:       "X64",
	}
	extra := &commonpb.KeyValue{
		Key:   "pitcrew.probe.schema",
		Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "v1"}},
	}

	res := NewResource(c, "0.1.0", extra)
	attrs := make(map[string]string, len(res.GetAttributes()))
	for _, kv := range res.GetAttributes() {
		attrs[kv.GetKey()] = kv.GetValue().GetStringValue()
	}

	want := map[string]string{
		"service.name":            "pit",
		"service.version":         "0.1.0",
		"cicd.pipeline.name":      "CI",
		"cicd.pipeline.run.id":    "42",
		"cicd.pipeline.task.name": "test",
		"vcs.repository.url.full": "https://github.com/pitcrew-ci/pit",
		"vcs.ref.head.revision":   "deadbeef",
		"os.type":                 "linux",
		"host.arch":               "amd64",
		"pitcrew.probe.schema":    "v1",
	}
	for k, v := range want {
		if attrs[k] != v {
			t.Errorf("attr %q = %q, want %q", k, attrs[k], v)
		}
	}
}

func TestSchemaURL(t *testing.T) {
	b := Batch{
		Resource: NewResource(ci.Context{}, "0.1.0"),
		Scope:    "pit.undercut",
		Logs: []*logspb.LogRecord{
			{
				Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "ok"}},
			},
		},
	}

	req := b.toLogsRequest()
	if len(req.GetResourceLogs()) == 0 {
		t.Fatalf("expected at least one ResourceLogs")
	}
	for i, rl := range req.GetResourceLogs() {
		if rl.GetSchemaUrl() != SchemaURL {
			t.Fatalf("ResourceLogs[%d].SchemaUrl = %q, want %q", i, rl.GetSchemaUrl(), SchemaURL)
		}
	}
}
