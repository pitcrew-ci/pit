// SPDX-License-Identifier: Apache-2.0

package laps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Limits of the GitHub source.
const (
	RequestTimeout     = 30 * time.Second
	MaxRuns            = 100
	MaxDownloadBytes   = 100 << 20
	MaxUnpackedBytes   = 32 << 20
	defaultAPIBase     = "https://api.github.com"
	apiVersion         = "2022-11-28"
	maxErrorMessageLen = 200
)

// ErrExpired means that an artifact has expired and cannot be downloaded.
var ErrExpired = errors.New("artifact has expired")

var (
	repoRE     = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	workflowRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// CheckRepo checks an OWNER/NAME repository name.
func CheckRepo(repo string) error {
	if !repoRE.MatchString(repo) || dotSegment(repo) {
		return fmt.Errorf("invalid repository %q: use OWNER/NAME", repo)
	}
	return nil
}

// CheckWorkflow checks a workflow file name.
func CheckWorkflow(w string) error {
	if !workflowRE.MatchString(w) || dotSegment(w) {
		return fmt.Errorf("invalid workflow %q: use a file name such as ci.yml", w)
	}
	return nil
}

func dotSegment(s string) bool {
	for _, p := range strings.Split(s, "/") {
		if p == "." || p == ".." {
			return true
		}
	}
	return false
}

// GitHub is a client of the GitHub Actions REST API.
type GitHub struct {
	BaseURL, Token, Version string
	HTTP                    *http.Client
	CacheDir                string
	// Event filters the runs by trigger event. Empty means all events.
	Event string
}

// RunRef is a workflow run.
type RunRef struct {
	ID                 int64
	Branch, Conclusion string
	Created            time.Time
}

// ArtifactRef is an artifact of a run.
type ArtifactRef struct {
	ID      int64
	Name    string
	Size    int64
	Expired bool
}

// APIError is an error answer of the API.
type APIError struct {
	Status      int
	RateLimited bool
	Message     string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("GitHub API status %d: %s", e.Status, e.Message)
}

func (g GitHub) base() string {
	if g.BaseURL == "" {
		return defaultAPIBase
	}
	return strings.TrimRight(g.BaseURL, "/")
}

// client returns an HTTP client that never sends the token to another origin.
func (g GitHub) client() *http.Client {
	var c http.Client
	if g.HTTP != nil {
		c = *g.HTTP
	}
	if c.Timeout == 0 {
		c.Timeout = RequestTimeout
	}
	base, _ := url.Parse(g.base())
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if base == nil || req.URL.Scheme != base.Scheme || req.URL.Host != base.Host {
			req.Header.Del("Authorization")
		}
		return nil
	}
	return &c
}

func (g GitHub) get(ctx context.Context, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "pit/"+g.Version)
	if g.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.Token)
	}
	resp, err := g.client().Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // The URL is not needed. The text may not hold the token.
		}
		return nil, fmt.Errorf("GitHub request failed: %s", g.redact(err.Error()))
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close()
	return nil, g.apiError(resp)
}

func (g GitHub) redact(s string) string {
	if g.Token != "" {
		s = strings.ReplaceAll(s, g.Token, "***")
	}
	return s
}

func (g GitHub) apiError(resp *http.Response) *APIError {
	e := &APIError{Status: resp.StatusCode}
	e.RateLimited = resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && resp.Header.Get("x-ratelimit-remaining") == "0")
	var body struct {
		Message string `json:"message"`
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = json.Unmarshal(data, &body)
	msg := g.redact(strings.TrimSpace(strings.ReplaceAll(body.Message, "\n", " ")))
	if len(msg) > maxErrorMessageLen {
		msg = msg[:maxErrorMessageLen]
	}
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	switch {
	case e.RateLimited:
		msg += " (rate limit reached)"
	case resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404:
		msg += " (the token needs the permission actions: read, and the repository must exist)"
	}
	e.Message = msg
	return e
}

func (g GitHub) getJSON(ctx context.Context, rawURL string, v any) error {
	resp, err := g.get(ctx, rawURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("GitHub response: %s", g.redact(err.Error()))
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("GitHub response is not valid JSON: %w", err)
	}
	return nil
}

// Runs lists completed runs, newest first. It follows the pages until it has n runs.
// With an empty workflow it lists the runs of all workflows.
func (g GitHub) Runs(ctx context.Context, repo, workflow, branch string, n int) ([]RunRef, error) {
	if err := CheckRepo(repo); err != nil {
		return nil, err
	}
	p := "/repos/" + repo + "/actions/runs"
	if workflow != "" {
		if err := CheckWorkflow(workflow); err != nil {
			return nil, err
		}
		p = "/repos/" + repo + "/actions/workflows/" + workflow + "/runs"
	}
	var out []RunRef
	for page := 1; len(out) < n; page++ {
		q := url.Values{}
		q.Set("status", "completed")
		q.Set("per_page", "100")
		if branch != "" {
			q.Set("branch", branch)
		}
		if g.Event != "" {
			q.Set("event", g.Event)
		}
		if page > 1 {
			q.Set("page", strconv.Itoa(page))
		}
		var body struct {
			Runs []struct {
				ID         int64     `json:"id"`
				Branch     string    `json:"head_branch"`
				Conclusion string    `json:"conclusion"`
				Created    time.Time `json:"created_at"`
			} `json:"workflow_runs"`
		}
		if err := g.getJSON(ctx, g.base()+p+"?"+q.Encode(), &body); err != nil {
			return nil, err
		}
		for _, r := range body.Runs {
			out = append(out, RunRef{ID: r.ID, Branch: r.Branch, Conclusion: r.Conclusion, Created: r.Created})
		}
		if len(body.Runs) < 100 {
			break
		}
	}
	if len(out) > n {
		out = out[:n]
	}
	return out, nil
}

// Artifacts lists the artifacts of a run.
func (g GitHub) Artifacts(ctx context.Context, repo string, runID int64) ([]ArtifactRef, error) {
	if err := CheckRepo(repo); err != nil {
		return nil, err
	}
	var body struct {
		Artifacts []struct {
			ID      int64  `json:"id"`
			Name    string `json:"name"`
			Size    int64  `json:"size_in_bytes"`
			Expired bool   `json:"expired"`
		} `json:"artifacts"`
	}
	u := fmt.Sprintf("%s/repos/%s/actions/runs/%d/artifacts?per_page=100", g.base(), repo, runID)
	if err := g.getJSON(ctx, u, &body); err != nil {
		return nil, err
	}
	out := make([]ArtifactRef, 0, len(body.Artifacts))
	for _, a := range body.Artifacts {
		out = append(out, ArtifactRef{ID: a.ID, Name: a.Name, Size: a.Size, Expired: a.Expired})
	}
	return out, nil
}

// Download gets the zip of an artifact. A body larger than 100 MiB is an error.
func (g GitHub) Download(ctx context.Context, repo string, a ArtifactRef) ([]byte, error) {
	if err := CheckRepo(repo); err != nil {
		return nil, err
	}
	if a.Expired {
		return nil, ErrExpired
	}
	if a.Size > MaxDownloadBytes {
		return nil, fmt.Errorf("artifact %q is larger than %d MiB", a.Name, MaxDownloadBytes>>20)
	}
	resp, err := g.get(ctx, fmt.Sprintf("%s/repos/%s/actions/artifacts/%d/zip", g.base(), repo, a.ID))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.ContentLength > MaxDownloadBytes {
		return nil, fmt.Errorf("artifact %q is larger than %d MiB", a.Name, MaxDownloadBytes>>20)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxDownloadBytes+1))
	if err != nil {
		return nil, fmt.Errorf("download artifact: %s", g.redact(err.Error()))
	}
	if len(data) > MaxDownloadBytes {
		return nil, fmt.Errorf("artifact %q is larger than %d MiB", a.Name, MaxDownloadBytes>>20)
	}
	return data, nil
}

// Results returns the path of the cache file with the results of an artifact.
// A cache hit makes no request.
func (g GitHub) Results(ctx context.Context, repo string, a ArtifactRef) (string, error) {
	if err := CheckRepo(repo); err != nil {
		return "", err
	}
	path := filepath.Join(g.CacheDir, "laps", strings.ReplaceAll(repo, "/", "_"), fmt.Sprintf("%d%s", a.ID, resultsSuffix))
	if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
		return path, nil
	}
	data, err := g.Download(ctx, repo, a)
	if err != nil {
		return "", err
	}
	parts, err := ExtractResults(data, MaxUnpackedBytes)
	if err != nil {
		return "", fmt.Errorf("artifact %q: %w", a.Name, err)
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("artifact %q has no %s file", a.Name, resultsSuffix)
	}
	var joined bytes.Buffer
	for _, p := range parts {
		joined.Write(p)
		if len(p) > 0 && p[len(p)-1] != '\n' {
			joined.WriteByte('\n')
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return "", err
	}
	_, werr := tmp.Write(joined.Bytes())
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return "", errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return path, nil
}

// DefaultBranch returns the default branch of the repository.
func (g GitHub) DefaultBranch(ctx context.Context, repo string) (string, error) {
	if err := CheckRepo(repo); err != nil {
		return "", err
	}
	var body struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := g.getJSON(ctx, g.base()+"/repos/"+repo, &body); err != nil {
		return "", err
	}
	if body.DefaultBranch == "" {
		return "", errors.New("the repository has no default branch")
	}
	return body.DefaultBranch, nil
}
