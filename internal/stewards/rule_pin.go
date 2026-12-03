// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"regexp"
	"strings"
)

var digestRe = regexp.MustCompile(`^sha256:[0-9a-fA-F]{64}$`)

var shaRe = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

var ruleUnpinned = Rule{
	ID: "PIT005", Name: "unpinned-action", Level: LevelWarning,
	Short: "The action is not pinned to a full commit SHA.",
	Help: "A tag or a branch can move. Pin an action to a full 40-character commit SHA, and write the tag in a comment. " +
		"The owners actions and github are trusted. Use --trusted-owner to trust more owners.",
}

func checkUnpinned(ws []Workflow, cfg Config) []Finding {
	trusted := map[string]bool{"actions": true, "github": true}
	for _, o := range cfg.TrustedOwners {
		trusted[strings.ToLower(o)] = true
	}
	var out []Finding
	check := func(w Workflow, job string, u *Str) {
		if u == nil {
			return
		}
		o, r, _, ref, kind := SplitUses(u.Value)
		switch kind {
		case "local":
			return
		case "docker":
			if digestRe.MatchString(ref) {
				return
			}
			out = append(out, mk(ruleUnpinned, "", w, job, u.Pos,
				"The action is not pinned to a full commit SHA. The image "+r+" needs a digest (@sha256:...)."))
		default:
			if trusted[strings.ToLower(o)] || shaRe.MatchString(ref) {
				return
			}
			out = append(out, mk(ruleUnpinned, "", w, job, u.Pos,
				"The action is not pinned to a full commit SHA. Pin "+o+"/"+r+" to a commit."))
		}
	}
	for _, w := range ws {
		for _, j := range w.Jobs {
			check(w, j.ID, j.Uses)
			for _, s := range j.Steps {
				check(w, j.ID, s.Uses)
			}
		}
	}
	return out
}
