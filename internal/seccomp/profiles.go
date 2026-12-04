// SPDX-License-Identifier: Apache-2.0

// Package seccomp holds the default seccomp profiles of Docker. The files
// are copies of the Moby default profile (see NOTICE).
package seccomp

import (
	"embed"
	"regexp"
	"sort"
	"strings"
)

//go:embed profiles/*.json
var profileFS embed.FS

// SyncCalls are the names of the system calls that make data durable.
var SyncCalls = []string{"fsync", "fdatasync", "syncfs", "sync", "sync_file_range", "msync"}

type entry struct{ Version, File, SHA256 string }

var versionStart = regexp.MustCompile(`^([0-9]+)\.([0-9]+)\.([0-9]+)`)

// DefaultProfile returns the embedded default profile for a Docker version
// text. The text has one line and starts with major.minor.patch. line is
// major.minor. An exact major.minor.patch entry wins over the line entry.
func DefaultProfile(dockerVersion string) (data []byte, line string, ok bool) {
	v := strings.TrimSpace(dockerVersion)
	if strings.ContainsAny(v, "\r\n") {
		return nil, "", false
	}
	m := versionStart.FindStringSubmatch(v)
	if m == nil {
		return nil, "", false
	}
	line = m[1] + "." + m[2]
	file := ""
	for _, key := range []string{line + "." + m[3], line} {
		for _, e := range table {
			if e.Version == key {
				file = e.File
				break
			}
		}
		if file != "" {
			break
		}
	}
	if file == "" {
		return nil, "", false
	}
	data, err := profileFS.ReadFile("profiles/" + file)
	if err != nil {
		return nil, "", false
	}
	return data, line, true
}

// ProfileFiles returns the names of the embedded files, sorted.
func ProfileFiles() []string {
	entries, err := profileFS.ReadDir("profiles")
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}
