// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
)

func setupResults(t *testing.T) (ci.Context, func(string) string, string) {
	t.Helper()
	dir := t.TempDir()
	getenv := func(k string) string {
		if k == "PIT_DIR" {
			return dir
		}
		return ""
	}
	nd := filepath.Join(dir, "nosync")
	if err := os.MkdirAll(nd, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"dpkg-1.rec", "dpkg-2.rec"} {
		b, err := os.ReadFile(filepath.Join("..", "nosyncrec", "testdata", n))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(nd, n), b, 0o600)
	}
	return ci.Context{}, getenv, dir
}

func TestSummaryConvertsOnce(t *testing.T) {
	c, getenv, dir := setupResults(t)
	var out bytes.Buffer
	if err := runSummary(c, "test", getenv, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "## Sync calls") {
		t.Fatal(out.String())
	}
	count := func() int {
		bs, _, _ := otlpout.ReadFile(filepath.Join(dir, "results.otlp.jsonl"))
		n := 0
		for _, b := range bs {
			n += len(b.Metrics)
		}
		return n
	}
	first := count()
	out.Reset()
	if err := runSummary(c, "test", getenv, &out); err != nil {
		t.Fatal(err)
	}
	if first != 2 || count() != first {
		t.Fatalf("metrics after one call %d, after two %d", first, count())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "nosync", "*.rec")); len(left) != 0 {
		t.Fatalf("rec files left: %v", left)
	}
	if !strings.Contains(out.String(), "## Sync calls") {
		t.Fatal("second summary lost the data")
	}
}

func TestSummaryToFileInActions(t *testing.T) {
	c, getenv, _ := setupResults(t)
	c.InActions = true
	c.SummaryFile = filepath.Join(t.TempDir(), "summary.md")
	var out bytes.Buffer
	if err := runSummary(c, "test", getenv, &out); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(c.SummaryFile)
	if out.Len() != 0 || !strings.Contains(string(data), "## Sync calls") {
		t.Fatal("summary not in file")
	}
}

func TestExportEndpoint(t *testing.T) {
	c, getenv, _ := setupResults(t)
	if err := runSummary(c, "test", getenv, io.Discard); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var paths []string
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		auth = r.Header.Get("Authorization")
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer srv.Close()
	env := func(k string) string {
		if k == "OTEL_EXPORTER_OTLP_HEADERS" {
			return "Authorization=Bearer x"
		}
		return getenv(k)
	}
	err := runExport(context.Background(), c, env, exportOpts{endpoint: srv.URL, protocol: "http/json"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || paths[0] != "/v1/metrics" || auth != "Bearer x" {
		t.Fatalf("%v %q", paths, auth)
	}
	// A server error is an export error.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer bad.Close()
	if err := runExport(context.Background(), c, env, exportOpts{endpoint: bad.URL}, io.Discard); err == nil {
		t.Fatal("want error")
	}
}

func TestExportFormats(t *testing.T) {
	c, getenv, _ := setupResults(t)
	runSummary(c, "test", getenv, io.Discard)
	var out bytes.Buffer
	if err := runExport(context.Background(), c, getenv, exportOpts{format: "json"}, &out); err != nil || !strings.Contains(out.String(), `"metrics"`) {
		t.Fatal(err, out.String())
	}
	out.Reset()
	if err := runExport(context.Background(), c, getenv, exportOpts{format: "otlp-json"}, &out); err != nil || !strings.Contains(out.String(), "resourceMetrics") {
		t.Fatal(err, out.String())
	}
}
