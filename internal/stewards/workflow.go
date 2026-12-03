// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Pos is a position in a file. Line and column start at 1.
type Pos struct{ Line, Col int }

// Str is a string value with its position. Block is true for a block scalar
// (a "|" or ">" value). The text of a block scalar starts on the next line.
type Str struct {
	Value string
	Pos   Pos
	Block bool
}

// Workflow is one parsed workflow file.
type Workflow struct {
	Path           string
	Triggers       map[string]*yaml.Node
	TriggerPos     map[string]Pos
	OnPos          Pos
	HasConcurrency bool
	Jobs           []Job
	Ignores        map[int][]string // line -> rule IDs that are off for it
	Lines          []string         // source lines, for the finding fingerprint
	Env            map[string]Str
}

// Job is one job of a workflow.
type Job struct {
	ID                                   string
	Pos                                  Pos
	Uses                                 *Str
	HasTimeout, HasConcurrency, HasSteps bool
	MatrixCells                          int // 0: no matrix; -1: size unknown
	RunsOn                               []string
	Env                                  map[string]Str
	Container                            *Container
	Services                             []Container
	Steps                                []Step
}

// Container is a job container or a service container.
type Container struct {
	Name           string
	Image, Options Str
	Volumes        []Str
}

// Step is one step of a job.
type Step struct {
	Pos  Pos
	Uses *Str
	Run  *Str
	With map[string]Str
	Env  map[string]Str
}

// Find returns the workflow files (*.yml and *.yaml) in dir, sorted. It does
// not search sub-folders. The dir is relative to root, or absolute. The
// result paths are relative to root when dir is relative to root.
func Find(root, dir string) ([]string, error) {
	abs := dir
	if !filepath.IsAbs(dir) {
		abs = filepath.Join(root, dir)
	}
	ents, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			continue // Load gives PIT000 for an entry that is not a regular file.
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".yml" || ext == ".yaml" {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

// Load reads and parses the files. A path is relative to root, or absolute.
// A file that cannot be read or parsed gives a PIT000 finding. The other
// files still load.
func Load(root string, paths []string) (ws []Workflow, parseFindings []Finding) {
	for _, p := range paths {
		rel := p
		abs := p
		if filepath.IsAbs(p) {
			if r, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(r, "..") {
				rel = r
			}
		} else {
			abs = filepath.Join(root, p)
		}
		rel = filepath.ToSlash(rel)
		bad := func(line int, msg string) {
			parseFindings = append(parseFindings, Finding{
				RuleID: "PIT000", RuleName: "parse-error", Level: LevelError,
				Message: msg, Path: rel, Pos: Pos{Line: max(line, 1), Col: 1},
			})
		}
		src, err := readLimited(abs)
		if errors.Is(err, errTooBig) {
			bad(1, "The file is larger than 4 MiB.")
			continue
		}
		if errors.Is(err, errNotRegular) {
			bad(1, "The entry is not a regular file.")
			continue
		}
		if err != nil {
			bad(1, "The file cannot be read.")
			continue
		}
		dec := yaml.NewDecoder(bytes.NewReader(src))
		var doc yaml.Node
		if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
			bad(yamlErrLine(err), "The file is not valid YAML.")
			continue
		}
		var second yaml.Node
		if err := dec.Decode(&second); !errors.Is(err, io.EOF) {
			bad(1, "The file has more than one YAML document.")
			continue
		}
		w, ok := buildWorkflow(rel, &doc)
		if !ok {
			bad(1, "The file has no jobs map.")
			continue
		}
		w.Ignores = parseIgnores(src)
		w.Lines = strings.Split(string(src), "\n")
		ws = append(ws, w)
	}
	return ws, parseFindings
}

const maxFileSize = 4 << 20

var (
	errTooBig     = errors.New("file too big")
	errNotRegular = errors.New("not a regular file")
)

// readLimited reads a regular file of at most maxFileSize bytes.
func readLimited(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errNotRegular
	}
	if st.Size() > maxFileSize {
		return nil, errTooBig
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileSize {
		return nil, errTooBig
	}
	return data, nil
}

var errLineRe = regexp.MustCompile(`line (\d+)`)

func yamlErrLine(err error) int {
	var n int
	if m := errLineRe.FindStringSubmatch(err.Error()); m != nil {
		fmt.Sscanf(m[1], "%d", &n)
	}
	return n
}

func deref(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// get returns the key node and the value node of a key in a mapping.
func get(m *yaml.Node, key string) (k, v *yaml.Node) {
	m = deref(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], deref(m.Content[i+1])
		}
	}
	return nil, nil
}

func pos(n *yaml.Node) Pos { return Pos{Line: n.Line, Col: n.Column} }

func str(n *yaml.Node) (Str, bool) {
	n = deref(n)
	if n == nil || n.Kind != yaml.ScalarNode {
		return Str{}, false
	}
	return Str{Value: n.Value, Pos: pos(n), Block: n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0}, true
}

func buildWorkflow(path string, doc *yaml.Node) (Workflow, bool) {
	w := Workflow{Path: path, Triggers: map[string]*yaml.Node{}, TriggerPos: map[string]Pos{}}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return w, false
	}
	root := deref(doc.Content[0])
	if root.Kind != yaml.MappingNode {
		return w, false
	}
	_, jobs := get(root, "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return w, false
	}
	// YAML 1.1 reads the key "on" as the boolean true. Accept both keys.
	onKey, on := get(root, "on")
	if onKey == nil {
		onKey, on = get(root, "true")
	}
	if onKey != nil {
		w.OnPos = pos(onKey)
		switch on.Kind {
		case yaml.ScalarNode:
			w.addTrigger(on.Value, on, pos(on))
		case yaml.SequenceNode:
			for _, c := range on.Content {
				w.addTrigger(c.Value, c, pos(c))
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(on.Content); i += 2 {
				w.addTrigger(on.Content[i].Value, deref(on.Content[i+1]), pos(on.Content[i]))
			}
		}
	}
	if k, _ := get(root, "concurrency"); k != nil {
		w.HasConcurrency = true
	}
	_, envN := get(root, "env")
	w.Env = strMap(envN)
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		w.Jobs = append(w.Jobs, buildJob(jobs.Content[i], deref(jobs.Content[i+1])))
	}
	return w, true
}

func (w *Workflow) addTrigger(name string, n *yaml.Node, p Pos) {
	if name == "" {
		return
	}
	w.Triggers[name] = n
	w.TriggerPos[name] = p
}

func buildJob(key, n *yaml.Node) Job {
	j := Job{ID: key.Value, Pos: pos(key)}
	if n == nil || n.Kind != yaml.MappingNode {
		return j
	}
	if _, v := get(n, "uses"); v != nil {
		if s, ok := str(v); ok {
			j.Uses = &s
		}
	}
	if k, _ := get(n, "timeout-minutes"); k != nil {
		j.HasTimeout = true
	}
	if k, _ := get(n, "concurrency"); k != nil {
		j.HasConcurrency = true
	}
	if _, v := get(n, "container"); v != nil {
		c := buildContainer("container", v)
		j.Container = &c
	}
	if _, v := get(n, "services"); v != nil && v.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(v.Content); i += 2 {
			j.Services = append(j.Services, buildContainer(v.Content[i].Value, deref(v.Content[i+1])))
		}
	}
	if _, v := get(n, "steps"); v != nil && v.Kind == yaml.SequenceNode {
		j.HasSteps = len(v.Content) > 0
		for _, sn := range v.Content {
			j.Steps = append(j.Steps, buildStep(deref(sn)))
		}
	}
	j.MatrixCells = matrixCells(n)
	_, envN := get(n, "env")
	j.Env = strMap(envN)
	_, ro := get(n, "runs-on")
	j.RunsOn = runsOn(ro)
	return j
}

func buildContainer(name string, n *yaml.Node) Container {
	c := Container{Name: name}
	if s, ok := str(n); ok {
		c.Image = s
		return c
	}
	if n == nil {
		return c
	}
	if _, v := get(n, "image"); v != nil {
		c.Image, _ = str(v)
	}
	if _, v := get(n, "options"); v != nil {
		c.Options, _ = str(v)
	}
	if _, v := get(n, "volumes"); v != nil && v.Kind == yaml.SequenceNode {
		for _, e := range v.Content {
			if s, ok := str(e); ok {
				c.Volumes = append(c.Volumes, s)
			}
		}
	}
	return c
}

func buildStep(n *yaml.Node) Step {
	s := Step{Pos: pos(n), With: map[string]Str{}}
	if _, v := get(n, "uses"); v != nil {
		if x, ok := str(v); ok {
			s.Uses = &x
		}
	}
	if _, v := get(n, "run"); v != nil {
		if x, ok := str(v); ok {
			s.Run = &x
		}
	}
	_, w := get(n, "with")
	s.With = strMap(w)
	_, e := get(n, "env")
	s.Env = strMap(e)
	return s
}

// strMap reads the scalar values of a mapping.
func strMap(n *yaml.Node) map[string]Str {
	out := map[string]Str{}
	n = deref(n)
	if n == nil || n.Kind != yaml.MappingNode {
		return out
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if x, ok := str(n.Content[i+1]); ok {
			out[n.Content[i].Value] = x
		}
	}
	return out
}

// runsOn returns the runner labels of a job. A group, or a value that is not
// a plain text, gives a label that is not a GitHub-hosted label.
func runsOn(n *yaml.Node) []string {
	n = deref(n)
	if n == nil {
		return nil
	}
	switch n.Kind {
	case yaml.ScalarNode:
		return []string{n.Value}
	case yaml.SequenceNode:
		var out []string
		for _, c := range n.Content {
			out = append(out, deref(c).Value)
		}
		return out
	case yaml.MappingNode:
		var out []string
		if _, g := get(n, "group"); g != nil {
			out = append(out, "group:"+g.Value)
		}
		if _, l := get(n, "labels"); l != nil {
			out = append(out, runsOn(l)...)
		}
		return out
	}
	return nil
}

// matrixCells counts the jobs that strategy.matrix makes. It returns 0 when
// there is no matrix and -1 when the size is not known from the text.
func matrixCells(job *yaml.Node) int {
	_, st := get(job, "strategy")
	_, m := get(st, "matrix")
	if m == nil {
		return 0
	}
	if m.Kind != yaml.MappingNode {
		return -1
	}
	cells, extra := 1, 0
	axes := 0
	for i := 0; i+1 < len(m.Content); i += 2 {
		v := deref(m.Content[i+1])
		switch m.Content[i].Value {
		case "include":
			if v.Kind == yaml.SequenceNode {
				extra += len(v.Content)
			} else {
				return -1
			}
		case "exclude":
		default:
			if v.Kind != yaml.SequenceNode {
				return -1
			}
			cells *= len(v.Content)
			axes++
		}
	}
	if axes == 0 {
		cells = 0
	}
	return cells + extra
}

// SplitUses splits the value of a uses key. kind is "local", "docker" or
// "action". For a docker image, repo is the image name and ref is the digest
// (for example "sha256:...") or empty.
func SplitUses(s string) (owner, repo, path, ref string, kind string) {
	s = strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../"):
		return "", "", s, "", "local"
	case strings.HasPrefix(s, "docker://"):
		rest := strings.TrimPrefix(s, "docker://")
		if i := strings.Index(rest, "@"); i >= 0 {
			return "", rest[:i], "", rest[i+1:], "docker"
		}
		return "", rest, "", "", "docker"
	}
	body := s
	if i := strings.LastIndex(s, "@"); i >= 0 {
		body, ref = s[:i], s[i+1:]
	}
	parts := strings.SplitN(body, "/", 3)
	owner = parts[0]
	if len(parts) > 1 {
		repo = parts[1]
	}
	if len(parts) > 2 {
		path = parts[2]
	}
	return owner, repo, path, ref, "action"
}

// runLine is one logical line of a run script.
type runLine struct {
	Text string
	Pos  Pos
}

// runLines splits a run value into logical lines. A backslash at the end of
// a line joins it with the next line.
func runLines(s Str) []runLine {
	var out []runLine
	base := s.Pos.Line
	if s.Block {
		base++
	}
	var cur strings.Builder
	start := -1
	for i, l := range strings.Split(s.Value, "\n") {
		if start < 0 {
			start = i
		}
		if strings.HasSuffix(strings.TrimRight(l, " \t"), "\\") {
			cur.WriteString(strings.TrimSuffix(strings.TrimRight(l, " \t"), "\\") + " ")
			continue
		}
		cur.WriteString(l)
		out = append(out, runLine{Text: cur.String(), Pos: Pos{Line: base + start, Col: s.Pos.Col}})
		cur.Reset()
		start = -1
	}
	if start >= 0 {
		out = append(out, runLine{Text: cur.String(), Pos: Pos{Line: base + start, Col: s.Pos.Col}})
	}
	return out
}
