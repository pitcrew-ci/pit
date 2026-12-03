// SPDX-License-Identifier: Apache-2.0

package otlpout

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestEndpointFromEnv(t *testing.T) {
	getenv := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	if _, ok := EndpointFromEnv(getenv(nil)); ok {
		t.Fatalf("expected ok=false when endpoint is unset")
	}

	ep, ok := EndpointFromEnv(getenv(map[string]string{
		"OTEL_EXPORTER_OTLP_ENDPOINT": "https://otlp.example.com/",
		"OTEL_EXPORTER_OTLP_HEADERS":  "a=1,b=2",
	}))
	if !ok {
		t.Fatalf("expected ok=true")
	}
	if ep.URL != "https://otlp.example.com/" {
		t.Fatalf("URL = %q", ep.URL)
	}
	if ep.Protocol != "http/protobuf" {
		t.Fatalf("Protocol = %q, want http/protobuf", ep.Protocol)
	}
	if ep.Headers["a"] != "1" || ep.Headers["b"] != "2" {
		t.Fatalf("Headers = %v, want a=1,b=2", ep.Headers)
	}

	epJSON, ok := EndpointFromEnv(getenv(map[string]string{
		"OTEL_EXPORTER_OTLP_ENDPOINT": "https://otlp.example.com",
		"OTEL_EXPORTER_OTLP_PROTOCOL": "http/json",
	}))
	if !ok || epJSON.Protocol != "http/json" {
		t.Fatalf("expected http/json protocol, got %+v (ok=%v)", epJSON, ok)
	}
}

func TestPost(t *testing.T) {
	batch := Batch{
		Resource: NewResource(ci.Context{}, "0.1.0"),
		Scope:    "pit.test",
		Logs: []*logspb.LogRecord{
			{
				Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "hello"}},
			},
		},
	}

	t.Run("http/protobuf", func(t *testing.T) {
		var gotPath, gotCT, gotAuth string
		var gotBody []byte
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotCT = r.Header.Get("Content-Type")
			gotAuth = r.Header.Get("Authorization")
			gotBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		ep := Endpoint{
			URL:      srv.URL,
			Headers:  map[string]string{"Authorization": "Bearer tok"},
			Protocol: "http/protobuf",
		}
		if err := Post(context.Background(), ep, batch); err != nil {
			t.Fatalf("Post() error = %v", err)
		}
		if gotPath != "/v1/logs" {
			t.Fatalf("path = %q, want /v1/logs", gotPath)
		}
		if gotCT != "application/x-protobuf" {
			t.Fatalf("Content-Type = %q, want application/x-protobuf", gotCT)
		}
		if gotAuth != "Bearer tok" {
			t.Fatalf("Authorization = %q, want Bearer tok", gotAuth)
		}
		var req collogspb.ExportLogsServiceRequest
		if err := proto.Unmarshal(gotBody, &req); err != nil {
			t.Fatalf("proto.Unmarshal() error = %v", err)
		}
		if len(req.GetResourceLogs()) != 1 || req.GetResourceLogs()[0].GetSchemaUrl() != SchemaURL {
			t.Fatalf("unexpected protobuf payload: %+v", &req)
		}
	})

	t.Run("http/json", func(t *testing.T) {
		var gotPath, gotCT string
		var gotBody []byte
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotCT = r.Header.Get("Content-Type")
			gotBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		ep := Endpoint{
			URL:      srv.URL,
			Protocol: "http/json",
		}
		if err := Post(context.Background(), ep, batch); err != nil {
			t.Fatalf("Post() error = %v", err)
		}
		if gotPath != "/v1/logs" {
			t.Fatalf("path = %q, want /v1/logs", gotPath)
		}
		if gotCT != "application/json" {
			t.Fatalf("Content-Type = %q, want application/json", gotCT)
		}
		var req collogspb.ExportLogsServiceRequest
		if err := protojson.Unmarshal(gotBody, &req); err != nil {
			t.Fatalf("protojson.Unmarshal() error = %v", err)
		}
		if len(req.GetResourceLogs()) != 1 {
			t.Fatalf("unexpected json payload: %+v", &req)
		}
	})

	t.Run("server 500 returns error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		ep := Endpoint{
			URL:      srv.URL,
			Protocol: "http/protobuf",
		}
		if err := Post(context.Background(), ep, batch); err == nil {
			t.Fatalf("expected error on 500 response")
		}
	})
}
