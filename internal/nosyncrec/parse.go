// SPDX-License-Identifier: Apache-2.0

// Package nosyncrec reads the record files of libnosync.
package nosyncrec

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Record is the data of one process that ran with libnosync.
type Record struct {
	File  string // the path of the .rec file
	PID   int
	Mode  string
	Comm  string
	Calls map[string]uint64
	Nanos map[string]uint64
}

// ParseDir reads all .rec files in dir. It returns the records and the
// number of files that it skipped because they are not valid.
func ParseDir(dir string) ([]Record, int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}
	var recs []Record
	skipped := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rec") {
			continue
		}
		r, err := parseFile(filepath.Join(dir, e.Name()))
		if err != nil {
			skipped++
			continue
		}
		r.File = filepath.Join(dir, e.Name())
		recs = append(recs, r)
	}
	sort.SliceStable(recs, func(i, j int) bool { return recs[i].PID < recs[j].PID })
	return recs, skipped, nil
}

func parseFile(path string) (Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return Record{}, err
	}
	defer f.Close()

	r := Record{Calls: map[string]uint64{}, Nanos: map[string]uint64{}}
	sc := bufio.NewScanner(f)
	if !sc.Scan() || strings.TrimSpace(sc.Text()) != "nosync-record 1" {
		return Record{}, errors.New("bad header")
	}
	havePID := false
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "pid":
			if len(fields) != 2 {
				return Record{}, errors.New("bad pid line")
			}
			n, err := strconv.Atoi(fields[1])
			if err != nil {
				return Record{}, err
			}
			r.PID, havePID = n, true
		case "mode":
			if len(fields) != 2 {
				return Record{}, errors.New("bad mode line")
			}
			r.Mode = fields[1]
		case "comm":
			r.Comm = strings.Join(fields[1:], " ")
		default:
			if len(fields) != 3 {
				return Record{}, fmt.Errorf("bad line %q", sc.Text())
			}
			calls, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return Record{}, err
			}
			nanos, err := strconv.ParseUint(fields[2], 10, 64)
			if err != nil {
				return Record{}, err
			}
			r.Calls[fields[0]] = calls
			r.Nanos[fields[0]] = nanos
		}
	}
	if err := sc.Err(); err != nil {
		return Record{}, err
	}
	if !havePID || r.Comm == "" {
		return Record{}, errors.New("missing pid or comm")
	}
	return r, nil
}
