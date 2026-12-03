// SPDX-License-Identifier: Apache-2.0

package laps

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pitcrew-ci/pit/internal/otlpout"
)

const resultsSuffix = ".otlp.jsonl"

// MaxLineBytes is the longest line of a results file that pit laps reads.
const MaxLineBytes = 1 << 20

// ReadResults reads one results file with the line limit.
func ReadResults(path string) ([]otlpout.Batch, error) {
	bs, _, err := otlpout.ReadFileMax(path, MaxLineBytes)
	if errors.Is(err, otlpout.ErrLineTooLong) {
		return nil, fmt.Errorf("a line is longer than %d bytes", MaxLineBytes)
	}
	return bs, err
}

// ReadLocal reads OTLP results files. Each path is a file, or a folder.
// For a folder, it reads all *.otlp.jsonl files in it, recursively, in sorted order.
// The map key is the file path. A path that cannot be read gives a warning.
func ReadLocal(paths []string) (map[string][]otlpout.Batch, []string) {
	out := map[string][]otlpout.Batch{}
	var warnings []string
	var files []string
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("cannot read %s: %v", p, pathErr(err)))
			continue
		}
		if !info.IsDir() {
			files = append(files, p)
			continue
		}
		var found []string
		err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("cannot read %s: %v", path, pathErr(err)))
				return nil
			}
			if !d.IsDir() && strings.HasSuffix(d.Name(), resultsSuffix) {
				found = append(found, path)
			}
			return nil
		})
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("cannot read %s: %v", p, pathErr(err)))
		}
		sort.Strings(found)
		files = append(files, found...)
	}
	for _, f := range files {
		if _, done := out[f]; done {
			continue
		}
		bs, err := ReadResults(f)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("cannot read %s: %v", f, pathErr(err)))
			continue
		}
		out[f] = bs
	}
	return out, warnings
}

// pathErr gives the error text without the path, because the caller names the path.
func pathErr(err error) error {
	if pe, ok := err.(*fs.PathError); ok {
		return pe.Err
	}
	return err
}
