// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"regexp"
	"strings"
)

var ruleSharedCache = Rule{
	ID: "PIT003", Name: "shared-cache", Level: LevelWarning,
	Short: "A cache that a pull request can write is read by a release workflow.",
	Help: "A pull request can fill a cache with bad data, and a release workflow can read it later. " +
		"Use a cache key or a cache reference that has the event name or the branch, or let the release workflow not read the cache.",
}

// CacheUse is one place where a workflow writes or reads a cache.
type CacheUse struct {
	Identity string
	Kind     string // actions, registry, s3
	Write    bool
	Read     bool
	Scoped   bool
	// ScopedStrict is Scoped with the words of a pull_request_target run only.
	ScopedStrict bool
	Path         string
	Job          string
	Pos          Pos
}

var (
	exprRe     = regexp.MustCompile(`\$\{\{.*?\}\}`)
	scopeWords = []string{"github.event_name", "github.ref", "github.ref_name", "github.head_ref", "github.event.pull_request.number"}
	// In a pull_request_target run, github.ref and github.ref_name are the
	// base branch. They do not separate a pull request from a release.
	prTargetScopeWords = []string{"github.event_name", "github.head_ref", "github.event.pull_request.number"}
	buildxRe           = regexp.MustCompile(`\bdocker\s+buildx\s+build\b`)
	cacheArgRe         = regexp.MustCompile(`--cache-(to|from)(?:=|\s+)(\S+)`)
)

// normalizeKey replaces each ${{ ... }} expression by "*". It reports
// whether an expression names the event or the ref. Such a key does not
// cross from a pull request to a release.
func normalizeKey(s string) (identity string, scoped bool) { return normalizeKeyIn(s, false) }

// normalizeKeyIn is normalizeKey for a workflow that has, or has not, the
// trigger pull_request_target.
func normalizeKeyIn(s string, prTarget bool) (identity string, scoped bool) {
	words := scopeWords
	if prTarget {
		words = prTargetScopeWords
	}
	for _, e := range exprRe.FindAllString(s, -1) {
		for _, w := range words {
			if strings.Contains(e, w) {
				scoped = true
			}
		}
	}
	return strings.TrimSpace(exprRe.ReplaceAllString(s, "*")), scoped
}

// zones tells in which trust zones a workflow is.
func zones(w Workflow) (pr, prTarget, release bool) {
	prTarget = w.has("pull_request_target")
	pr = prTarget || w.has("pull_request")
	if w.has("release") {
		release = true
	}
	if n, ok := w.Triggers["push"]; ok {
		if filterKeys(n, "tags") {
			release = true
		}
		if _, b := get(n, "branches"); b != nil {
			for _, e := range b.Content {
				if strings.HasPrefix(e.Value, "release") {
					release = true
				}
			}
		}
	}
	return pr, prTarget, release
}

// buildxEntry turns one cache entry (type=registry,ref=...) into an identity.
func buildxEntry(entry string) (identity, kind string, ok bool) {
	kv := map[string]string{}
	for _, p := range strings.Split(strings.TrimSpace(entry), ",") {
		if k, v, found := strings.Cut(strings.TrimSpace(p), "="); found {
			kv[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	switch kv["type"] {
	case "registry":
		if kv["ref"] != "" {
			return kv["ref"], "registry", true
		}
	case "s3":
		if kv["bucket"] != "" {
			return kv["bucket"] + "/" + kv["name"], "s3", true
		}
	}
	return "", "", false
}

func cacheUses(w Workflow) []CacheUse {
	var out []CacheUse
	for _, j := range w.Jobs {
		add := func(raw, kind string, write, read bool, p Pos) {
			id, scoped := normalizeKeyIn(raw, w.has("pull_request_target"))
			_, strict := normalizeKeyIn(raw, true)
			if id == "" {
				return
			}
			out = append(out, CacheUse{Identity: id, Kind: kind, Write: write, Read: read, Scoped: scoped, ScopedStrict: strict, Path: w.Path, Job: j.ID, Pos: p})
		}
		buildx := func(entries string, write bool, p Pos) {
			for _, e := range strings.FieldsFunc(entries, func(r rune) bool { return r == '\n' }) {
				if id, k, ok := buildxEntry(e); ok {
					add(id, k, write, !write, p)
				}
			}
		}
		for _, s := range j.Steps {
			if s.Uses != nil {
				o, r, sub, _, kind := SplitUses(s.Uses.Value)
				if kind != "action" {
					continue
				}
				switch {
				case strings.EqualFold(o, "actions") && strings.EqualFold(r, "cache"):
					key, ok := s.With["key"]
					if !ok {
						continue
					}
					switch sub {
					case "":
						add(key.Value, "actions", true, true, s.Uses.Pos)
					case "save":
						add(key.Value, "actions", true, false, s.Uses.Pos)
					case "restore":
						add(key.Value, "actions", false, true, s.Uses.Pos)
					}
				case strings.EqualFold(o, "docker") && strings.EqualFold(r, "build-push-action"):
					buildx(s.With["cache-to"].Value, true, s.Uses.Pos)
					buildx(s.With["cache-from"].Value, false, s.Uses.Pos)
				}
			}
			if s.Run != nil {
				for _, l := range runLines(*s.Run) {
					if !buildxRe.MatchString(l.Text) {
						continue
					}
					for _, m := range cacheArgRe.FindAllStringSubmatch(l.Text, -1) {
						for _, e := range strings.Split(m[2], "\n") {
							if id, k, ok := buildxEntry(e); ok {
								add(id, k, m[1] == "to", m[1] == "from", l.Pos)
							}
						}
					}
				}
			}
		}
	}
	return out
}

type cacheReader struct {
	path string
	uses []CacheUse
}

// reads tells if the workflow reads the cache of the write u. When the write
// is in a pull_request_target run, github.ref is the base branch, so only the
// strict scope words protect the reader.
func (r cacheReader) reads(u CacheUse, prTarget bool) bool {
	for _, ru := range r.uses {
		if prTarget && ru.ScopedStrict || !prTarget && ru.Scoped {
			continue
		}
		if ru.Kind == u.Kind && ru.Identity == u.Identity {
			return true
		}
	}
	return false
}

func checkSharedCache(ws []Workflow, _ Config) []Finding {
	var readers []cacheReader
	for _, w := range ws {
		if _, _, rel := zones(w); !rel {
			continue
		}
		var rs []CacheUse
		for _, u := range cacheUses(w) {
			if u.Read {
				rs = append(rs, u)
			}
		}
		readers = append(readers, cacheReader{w.Path, rs})
	}
	var out []Finding
	for _, w := range ws {
		pr, prTarget, _ := zones(w)
		if !pr {
			continue
		}
		for _, u := range cacheUses(w) {
			if !u.Write || u.Scoped {
				continue
			}
			if u.Kind == "actions" && !prTarget {
				continue // GitHub separates the caches of pull_request runs.
			}
			for _, r := range readers {
				if !r.reads(u, prTarget) {
					continue
				}
				out = append(out, mk(ruleSharedCache, "", w, u.Job, u.Pos,
					"A cache that a pull request can write is read by a release workflow. The cache kind is "+u.Kind+
						". The write is in "+w.Path+" and the read is in "+r.path+"."))
			}
		}
	}
	return out
}
