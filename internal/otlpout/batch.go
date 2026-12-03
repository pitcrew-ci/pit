// SPDX-License-Identifier: Apache-2.0

package otlpout

import (
	"runtime"
	"strings"

	"github.com/pitcrew-ci/pit/internal/ci"
	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// SchemaURL is the pinned OpenTelemetry semantic convention schema URL.
const SchemaURL = "https://opentelemetry.io/schemas/1.45.0"

// Batch groups OTLP signals under one resource and instrumentation scope.
type Batch struct {
	Resource *resourcepb.Resource
	Scope    string
	Logs     []*logspb.LogRecord
	Metrics  []*metricspb.Metric
	Spans    []*tracepb.Span
}

// NewResource builds an OTLP resource from CI context and the pit version.
func NewResource(c ci.Context, pitVersion string, extra ...*commonpb.KeyValue) *resourcepb.Resource {
	attrs := []*commonpb.KeyValue{
		stringKV("service.name", "pit"),
		stringKV("service.version", pitVersion),
	}

	if c.Workflow != "" {
		attrs = append(attrs, stringKV("cicd.pipeline.name", c.Workflow))
	}
	if c.RunID != "" {
		attrs = append(attrs, stringKV("cicd.pipeline.run.id", c.RunID))
	}
	if c.Job != "" {
		attrs = append(attrs, stringKV("cicd.pipeline.task.name", c.Job))
	}
	if c.Repository != "" {
		attrs = append(attrs, stringKV("vcs.repository.url.full", "https://github.com/"+c.Repository))
	}
	if c.SHA != "" {
		attrs = append(attrs, stringKV("vcs.ref.head.revision", c.SHA))
	}

	attrs = append(attrs,
		stringKV("host.arch", normalizeArch(c.Arch)),
		stringKV("os.type", normalizeOS(c.OS)),
	)

	for _, kv := range extra {
		if kv != nil {
			attrs = append(attrs, kv)
		}
	}

	return &resourcepb.Resource{Attributes: attrs}
}

func stringKV(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{
		Key:   k,
		Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}},
	}
}

func normalizeOS(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "":
		return runtime.GOOS
	case "linux":
		return "linux"
	case "macos", "darwin":
		return "darwin"
	case "windows":
		return "windows"
	default:
		return strings.ToLower(strings.TrimSpace(v))
	}
}

func normalizeArch(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "":
		return runtime.GOARCH
	case "x64", "x86_64", "amd64":
		return "amd64"
	case "arm64", "aarch64":
		return "arm64"
	case "x86", "386":
		return "x86"
	case "arm":
		return "arm32"
	default:
		return strings.ToLower(strings.TrimSpace(v))
	}
}

func (b Batch) toLogsRequest() *collogspb.ExportLogsServiceRequest {
	return &collogspb.ExportLogsServiceRequest{
		ResourceLogs: []*logspb.ResourceLogs{
			{
				Resource:  b.Resource,
				SchemaUrl: SchemaURL,
				ScopeLogs: []*logspb.ScopeLogs{
					{
						Scope:      &commonpb.InstrumentationScope{Name: b.Scope},
						SchemaUrl:  SchemaURL,
						LogRecords: b.Logs,
					},
				},
			},
		},
	}
}

func (b Batch) toMetricsRequest() *colmetricspb.ExportMetricsServiceRequest {
	return &colmetricspb.ExportMetricsServiceRequest{
		ResourceMetrics: []*metricspb.ResourceMetrics{
			{
				Resource:  b.Resource,
				SchemaUrl: SchemaURL,
				ScopeMetrics: []*metricspb.ScopeMetrics{
					{
						Scope:     &commonpb.InstrumentationScope{Name: b.Scope},
						SchemaUrl: SchemaURL,
						Metrics:   b.Metrics,
					},
				},
			},
		},
	}
}

func (b Batch) toTraceRequest() *coltracepb.ExportTraceServiceRequest {
	return &coltracepb.ExportTraceServiceRequest{
		ResourceSpans: []*tracepb.ResourceSpans{
			{
				Resource:  b.Resource,
				SchemaUrl: SchemaURL,
				ScopeSpans: []*tracepb.ScopeSpans{
					{
						Scope:     &commonpb.InstrumentationScope{Name: b.Scope},
						SchemaUrl: SchemaURL,
						Spans:     b.Spans,
					},
				},
			},
		},
	}
}
