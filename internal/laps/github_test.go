// SPDX-License-Identifier: Apache-2.0

package laps

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGitHubRuns(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/actions/workflows/ci.yml/runs" {
			t.Errorf("path = %s", r.URL.Path)
		}
		for h, want := range map[string]string{
			"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28",
			"User-Agent": "pit/1.2.3", "Authorization": "Bearer tok",
		} {
			if got := r.Header.Get(h); got != want {
				t.Errorf("header %s = %q, want %q", h, got, want)
			}
		}
		queries = append(queries, r.URL.RawQuery)
		var sb strings.Builder
		sb.WriteString(`{"workflow_runs":[`)
		count := 100
		if r.URL.Query().Get("page") == "2" {
			count = 50
		}
		for i := 0; i < count; i++ {
			if i > 0 {
				sb.WriteString(",")
			}
			fmt.Fprintf(&sb, `{"id":%d,"head_branch":"main","conclusion":"success","created_at":"2026-12-01T10:00:00Z"}`, i+1)
		}
		sb.WriteString("]}")
		_, _ = w.Write([]byte(sb.String()))
	}))
	defer srv.Close()
	g := GitHub{BaseURL: srv.URL, Token: "tok", Version: "1.2.3", HTTP: srv.Client(), Event: "push"}
	runs, err := g.Runs(context.Background(), "o/r", "ci.yml", "main", 120)
	if err != nil || len(runs) != 120 {
		t.Fatalf("runs = %d, err %v", len(runs), err)
	}
	if len(queries) != 2 || queries[0] != "branch=main&event=push&per_page=100&status=completed" ||
		queries[1] != "branch=main&event=push&page=2&per_page=100&status=completed" {
		t.Errorf("queries = %v", queries)
	}
	if runs[0].Branch != "main" || runs[0].Conclusion != "success" || runs[0].Created.IsZero() {
		t.Errorf("run = %+v", runs[0])
	}
}

func TestGitHubRunsNoWorkflow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/actions/runs" || r.URL.RawQuery != "per_page=100&status=completed" {
			t.Errorf("url = %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"workflow_runs":[{"id":7}]}`))
	}))
	defer srv.Close()
	g := GitHub{BaseURL: srv.URL, HTTP: srv.Client()}
	runs, err := g.Runs(context.Background(), "o/r", "", "", 5)
	if err != nil || len(runs) != 1 || runs[0].ID != 7 {
		t.Fatalf("runs = %v, err %v", runs, err)
	}
}

func TestGitHubArtifacts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/actions/runs/9/artifacts" || r.URL.RawQuery != "per_page=100" {
			t.Errorf("url = %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"total_count":2,"artifacts":[{"id":1,"name":"a","size_in_bytes":10,"expired":false},{"id":2,"name":"b","size_in_bytes":20,"expired":true}]}`))
	}))
	defer srv.Close()
	g := GitHub{BaseURL: srv.URL, HTTP: srv.Client()}
	arts, err := g.Artifacts(context.Background(), "o/r", 9)
	if err != nil || len(arts) != 2 || arts[1] != (ArtifactRef{ID: 2, Name: "b", Size: 20, Expired: true}) {
		t.Fatalf("arts = %+v, err %v", arts, err)
	}
}

func TestDownloadFollowsRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("zipbytes")) }))
	defer other.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/actions/artifacts/5/zip" {
			t.Errorf("path = %s", r.URL.Path)
		}
		http.Redirect(w, r, other.URL+"/blob", http.StatusFound)
	}))
	defer api.Close()
	g := GitHub{BaseURL: api.URL, Token: "tok", HTTP: api.Client()}
	data, err := g.Download(context.Background(), "o/r", ArtifactRef{ID: 5})
	if err != nil || string(data) != "zipbytes" {
		t.Fatalf("data = %q, err %v", data, err)
	}
}

func TestDownloadNoTokenOnRedirect(t *testing.T) {
	var otherAuth, apiAuth atomic.Value
	otherAuth.Store("unset")
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherAuth.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte("z"))
	}))
	defer other.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiAuth.Store(r.Header.Get("Authorization"))
		http.Redirect(w, r, other.URL+"/blob", http.StatusFound)
	}))
	defer api.Close()
	g := GitHub{BaseURL: api.URL, Token: "secret-token", HTTP: api.Client()}
	if _, err := g.Download(context.Background(), "o/r", ArtifactRef{ID: 5}); err != nil {
		t.Fatal(err)
	}
	if apiAuth.Load() != "Bearer secret-token" {
		t.Errorf("API got %q", apiAuth.Load())
	}
	if otherAuth.Load() != "" {
		t.Errorf("the redirect host got %q", otherAuth.Load())
	}
}

func TestDownloadTooLarge(t *testing.T) {
	g := GitHub{BaseURL: "http://127.0.0.1:1"}
	if _, err := g.Download(context.Background(), "o/r", ArtifactRef{ID: 1, Size: MaxDownloadBytes + 1}); err == nil {
		t.Error("want an error for the declared size")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// No Content-Length: a chunked body above the limit.
		chunk := make([]byte, 1<<20)
		for i := 0; i < 101; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()
	g = GitHub{BaseURL: srv.URL, HTTP: srv.Client()}
	if _, err := g.Download(context.Background(), "o/r", ArtifactRef{ID: 1}); err == nil {
		t.Error("want an error for the body size")
	}
}

func TestExpiredArtifactSkipped(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { n.Add(1) }))
	defer srv.Close()
	g := GitHub{BaseURL: srv.URL, HTTP: srv.Client(), CacheDir: t.TempDir()}
	_, err := g.Results(context.Background(), "o/r", ArtifactRef{ID: 3, Expired: true})
	if !errors.Is(err, ErrExpired) || n.Load() != 0 {
		t.Fatalf("err %v, requests %d", err, n.Load())
	}
}

func TestResultsCacheHit(t *testing.T) {
	var n atomic.Int32
	z := makeZip(t, map[string][]byte{"a.otlp.jsonl": []byte("one"), "b.otlp.jsonl": []byte("two\n")})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		_, _ = w.Write(z)
	}))
	defer srv.Close()
	dir := t.TempDir()
	g := GitHub{BaseURL: srv.URL, HTTP: srv.Client(), CacheDir: dir}
	p1, err := g.Results(context.Background(), "o/r", ArtifactRef{ID: 8})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := g.Results(context.Background(), "o/r", ArtifactRef{ID: 8})
	if err != nil || p1 != p2 || n.Load() != 1 {
		t.Fatalf("paths %q %q, requests %d, err %v", p1, p2, n.Load(), err)
	}
	if want := filepath.Join(dir, "laps", "o_r", "8.otlp.jsonl"); p1 != want {
		t.Errorf("path = %s, want %s", p1, want)
	}
	data, _ := os.ReadFile(p1)
	if !strings.Contains(string(data), "one\n") || !strings.Contains(string(data), "two\n") {
		t.Errorf("content = %q", data)
	}
}

func TestRateLimitError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/o/r/actions/runs" {
			w.Header().Set("x-ratelimit-remaining", "0")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	g := GitHub{BaseURL: srv.URL, HTTP: srv.Client()}
	for _, run := range []func() error{
		func() error { _, err := g.Runs(context.Background(), "o/r", "", "", 1); return err },
		func() error { _, err := g.Artifacts(context.Background(), "o/r", 1); return err },
	} {
		var ae *APIError
		if err := run(); !errors.As(err, &ae) || !ae.RateLimited {
			t.Errorf("err = %v", err)
		}
	}
}

func TestForbiddenNamesPermission(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"Resource not accessible by integration"}`))
	}))
	defer srv.Close()
	g := GitHub{BaseURL: srv.URL, HTTP: srv.Client()}
	_, err := g.Runs(context.Background(), "o/r", "", "", 1)
	var ae *APIError
	if !errors.As(err, &ae) || ae.RateLimited || !strings.Contains(ae.Message, "actions: read") || ae.Status != 403 {
		t.Fatalf("err = %v", err)
	}
}

func TestErrorHidesToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"` + r.Header.Get("Authorization") + `"}`))
	}))
	defer srv.Close()
	g := GitHub{BaseURL: srv.URL, Token: "secret-token", HTTP: srv.Client()}
	_, err := g.Runs(context.Background(), "o/r", "", "", 1)
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("err = %v", err)
	}
}

func TestRepoNameCheck(t *testing.T) {
	g := GitHub{BaseURL: "http://127.0.0.1:1"}
	for _, repo := range []string{"a/b/c", "a b/c", "../x", "a/..", "ab", ""} {
		if _, err := g.Runs(context.Background(), repo, "", "", 1); err == nil || !strings.Contains(err.Error(), "invalid repository") {
			t.Errorf("repo %q: err = %v", repo, err)
		}
	}
	if err := CheckRepo("pitcrew-ci/pit.v2"); err != nil {
		t.Error(err)
	}
	for _, w := range []string{"a/b", "a b", "..", ""} {
		if CheckWorkflow(w) == nil {
			t.Errorf("workflow %q must fail", w)
		}
	}
}
