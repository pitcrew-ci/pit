// SPDX-License-Identifier: Apache-2.0

package fetch

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrChecksum indicates that a downloaded file did not match SHA256SUMS.
var ErrChecksum = errors.New("checksum mismatch")

// Tool identifies a release artifact to fetch and verify.
type Tool struct {
	Repo string
	Tag  string
	File string
}

// CacheDir returns the folder path where pit caches downloaded tools.
func CacheDir(getenv func(string) string) string {
	if getenv == nil {
		getenv = os.Getenv
	}
	if getenv("GITHUB_ACTIONS") == "true" {
		if dir := getenv("RUNNER_TOOL_CACHE"); dir != "" {
			return filepath.Join(dir, "pitcrew")
		}
	}
	if xdg := getenv("XDG_CACHE_HOME"); xdg != "" {
		return filepath.Join(xdg, "pitcrew")
	}
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".cache", "pitcrew")
}

// Get downloads and verifies a release artifact, caching it under cacheDir.
func Get(ctx context.Context, t Tool, cacheDir string) (string, error) {
	if err := validateTool(t); err != nil {
		return "", err
	}
	if cacheDir == "" {
		cacheDir = CacheDir(os.Getenv)
	}

	destDir := filepath.Join(cacheDir, t.Repo, t.Tag)
	destPath := filepath.Join(destDir, t.File)
	sumsPath := filepath.Join(destDir, sumsName)

	// Offline path: the cache holds the SHA256SUMS that verified the file
	// at download time. When the cached file still matches it, pit needs no network.
	if stored, err := os.ReadFile(sumsPath); err == nil {
		if want, ok := lookupChecksum(stored, t.File); ok {
			if match, err := fileMatchesSum(destPath, want); err == nil && match {
				return destPath, nil
			}
		}
	}

	client := &http.Client{Timeout: 30 * time.Second}
	base := releaseBaseURL(t)

	sumsData, err := fetchBytes(ctx, client, base+sumsName)
	if err != nil {
		return "", fmt.Errorf("download SHA256SUMS: %w", err)
	}

	wantSum, ok := lookupChecksum(sumsData, t.File)
	if !ok {
		return "", fmt.Errorf("file %q not found in SHA256SUMS", t.File)
	}

	if match, err := fileMatchesSum(destPath, wantSum); err == nil && match {
		storeSums(destDir, sumsPath, sumsData)
		return destPath, nil
	} else if err == nil && !match {
		_ = os.Remove(destPath)
	}

	if err := os.MkdirAll(destDir, 0o750); err != nil {
		return "", err
	}

	tmpPath, gotSum, err := downloadToTemp(ctx, client, base+t.File, destDir)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", t.File, err)
	}

	if !strings.EqualFold(gotSum, wantSum) {
		_ = os.Remove(tmpPath)
		_ = os.Remove(destPath)
		return "", fmt.Errorf("%w: %s (got %s, want %s)", ErrChecksum, t.File, gotSum, wantSum)
	}

	if err := os.Chmod(tmpPath, 0o755); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	storeSums(destDir, sumsPath, sumsData)
	return destPath, nil
}

// sumsName is the name of the checksum file in the release and in the cache.
const sumsName = "SHA256SUMS"

// storeSums saves the SHA256SUMS that verified a file, for later offline runs.
// It is best effort: a write failure only means that the next run asks the network.
func storeSums(dir, path string, data []byte) {
	tmp, err := os.CreateTemp(dir, ".pit-sums-*")
	if err != nil {
		return
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(name, path) != nil {
		_ = os.Remove(name)
	}
}

func validateTool(t Tool) error {
	for _, pair := range [][2]string{
		{"repo", t.Repo},
		{"tag", t.Tag},
		{"file", t.File},
	} {
		name, val := pair[0], pair[1]
		if val == "" || val == "." || val == ".." || strings.ContainsAny(val, `/\`) {
			return fmt.Errorf("invalid tool %s %q", name, val)
		}
	}
	return nil
}

func releaseBaseURL(t Tool) string {
	if base := strings.TrimSpace(os.Getenv("PIT_RELEASE_BASE")); base != "" {
		return strings.TrimRight(base, "/") + "/"
	}
	return fmt.Sprintf("https://github.com/pitcrew-ci/%s/releases/download/%s/", t.Repo, t.Tag)
}

func lookupChecksum(data []byte, filename string) (string, bool) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		if len(sum) != 64 {
			continue
		}
		if _, err := hex.DecodeString(sum); err != nil {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = strings.TrimPrefix(name, "./")
		if name == filename {
			return sum, true
		}
	}
	return "", false
}

func fileMatchesSum(path string, wantSum string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	got := hex.EncodeToString(h.Sum(nil))
	return strings.EqualFold(got, wantSum), nil
}

func fetchBytes(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		data, retryable, err := fetchBytesOnce(ctx, client, url)
		if err == nil {
			return data, nil
		}
		lastErr = err
		if !retryable || ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

func fetchBytesOnce(ctx context.Context, client *http.Client, url string) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("HTTP %d for %s", resp.StatusCode, url)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, true, err
	}
	return data, false, nil
}

func downloadToTemp(ctx context.Context, client *http.Client, url string, dir string) (string, string, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		tmpPath, sum, retryable, err := downloadToTempOnce(ctx, client, url, dir)
		if err == nil {
			return tmpPath, sum, nil
		}
		lastErr = err
		if !retryable || ctx.Err() != nil {
			break
		}
	}
	return "", "", lastErr
}

func downloadToTempOnce(ctx context.Context, client *http.Client, url string, dir string) (string, string, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", "", false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", true, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", "", false, fmt.Errorf("HTTP %d for %s", resp.StatusCode, url)
	}

	tmpFile, err := os.CreateTemp(dir, ".pit-download-*")
	if err != nil {
		return "", "", false, err
	}
	tmpPath := tmpFile.Name()

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmpFile, h), resp.Body); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", "", true, err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", "", false, err
	}
	return tmpPath, hex.EncodeToString(h.Sum(nil)), false, nil
}
