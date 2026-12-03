// SPDX-License-Identifier: Apache-2.0

package laps

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"path"
	"strings"
)

// MaxZipEntries is the largest count of entries in an artifact zip.
const MaxZipEntries = 1000

// ExtractResults returns the content of each zip entry whose base name ends in .otlp.jsonl.
// Entries are read into memory by name. Nothing is written to a path from the archive.
// The sum of the unpacked sizes is counted while reading. More than maxBytes is an error.
func ExtractResults(zipData []byte, maxBytes int64) ([][]byte, error) {
	if n, ok := zipEntryCount(zipData); ok && n > MaxZipEntries {
		return nil, fmt.Errorf("zip has more than %d entries", MaxZipEntries)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return nil, fmt.Errorf("read zip: %w", err)
	}
	if len(zr.File) > MaxZipEntries {
		return nil, fmt.Errorf("zip has more than %d entries", MaxZipEntries)
	}
	var out [][]byte
	var total int64
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !strings.HasSuffix(path.Base(strings.ReplaceAll(f.Name, "\\", "/")), resultsSuffix) {
			continue
		}
		// A declared size above the limit is refused before any read.
		if f.UncompressedSize64 > uint64(maxBytes) {
			return nil, fmt.Errorf("zip entries are larger than %d bytes", maxBytes)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("read zip entry: %w", err)
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxBytes-total+1))
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("read zip entry: %w", err)
		}
		total += int64(len(data))
		if total > maxBytes {
			return nil, fmt.Errorf("zip entries are larger than %d bytes", maxBytes)
		}
		out = append(out, data)
	}
	return out, nil
}

// zipEntryCount reads the entry count from the end-of-directory record. It does
// this before the parse, because the parse reads the whole central directory.
// A count of 0xFFFF (zip64) is returned as larger than any limit.
func zipEntryCount(data []byte) (int, bool) {
	const minRecord, maxComment = 22, 1 << 16
	tail := data
	if len(tail) > minRecord+maxComment {
		tail = tail[len(tail)-minRecord-maxComment:]
	}
	for i := len(tail) - minRecord; i >= 0; i-- {
		if tail[i] == 'P' && tail[i+1] == 'K' && tail[i+2] == 5 && tail[i+3] == 6 {
			return int(tail[i+10]) | int(tail[i+11])<<8, true
		}
	}
	return 0, false
}
