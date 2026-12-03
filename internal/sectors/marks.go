// SPDX-License-Identifier: Apache-2.0

package sectors

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// MaxMarkName is the longest name of a mark, in characters.
const MaxMarkName = 64

// Mark is a point in time that starts a phase.
type Mark struct {
	Time time.Time
	Name string
}

// Phase is a part of a step.
type Phase struct {
	Name       string
	Start, End time.Time
}

// CleanName cuts a mark or step name and removes private paths and line breaks.
func CleanName(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = ci.Scrub(s, os.Getenv)
	if r := []rune(s); len(r) > MaxMarkName {
		s = string(r[:MaxMarkName])
	}
	return s
}

// Limits of the marks. A script that marks in a loop must not make an
// unbounded results file.
const (
	MaxMarks    = 1000
	MaxMarkFile = 1 << 20
)

// ReadMarks reads a marks file. It skips bad lines. A missing file gives no marks.
func ReadMarks(path string) []Mark {
	m, _ := ReadMarksCapped(path)
	return m
}

// ReadMarksCapped is ReadMarks with the limits MaxMarks and MaxMarkFile.
// capped is true when it dropped data because of a limit.
func ReadMarksCapped(path string) (out []Mark, capped bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	lr := &io.LimitedReader{R: f, N: MaxMarkFile + 1}
	sc := bufio.NewScanner(lr)
	for sc.Scan() {
		if len(out) >= MaxMarks {
			return out, true
		}
		ns, name, ok := strings.Cut(sc.Text(), " ")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(ns, 10, 64)
		name = CleanName(name)
		if err != nil || name == "" {
			continue
		}
		out = append(out, Mark{Time: time.Unix(0, n), Name: name})
	}
	return out, lr.N <= 0
}

// AppendMark adds one mark line to the file at path.
func AppendMark(path, name string, now time.Time) error {
	name = CleanName(name)
	if name == "" {
		return fmt.Errorf("empty mark name")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := fmt.Fprintf(f, "%d %s\n", now.UnixNano(), name)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// Phases turns marks into phases. Each mark starts a phase that ends at the
// next mark or at end. Marks outside [start, end] are ignored.
func Phases(start, end time.Time, marks []Mark) []Phase {
	var in []Mark
	for _, m := range marks {
		if m.Time.Before(start) || m.Time.After(end) {
			continue
		}
		in = append(in, m)
	}
	if len(in) == 0 {
		return nil
	}
	sort.SliceStable(in, func(i, j int) bool { return in[i].Time.Before(in[j].Time) })
	var out []Phase
	if in[0].Time.After(start) {
		out = append(out, Phase{Name: "start", Start: start, End: in[0].Time})
	}
	for i, m := range in {
		e := end
		if i+1 < len(in) {
			e = in[i+1].Time
		}
		out = append(out, Phase{Name: m.Name, Start: m.Time, End: e})
	}
	return out
}
