// SPDX-License-Identifier: Apache-2.0

package ci

import (
	"strings"
	"testing"
)

func TestScrub(t *testing.T) {
	env := func(k string) string {
		if k == "HOME" {
			return "/var/users/alice"
		}
		return ""
	}
	in := `mkdir /var/users/alice/.cache/pitcrew: not a directory; open "/home/bob/x.so": denied; mount /var/lib/data failed`
	out := Scrub(in, env)
	for _, bad := range []string{"alice", "bob", "/.cache"} {
		if strings.Contains(out, bad) {
			t.Fatalf("%q still in %q", bad, out)
		}
	}
	if !strings.Contains(out, "pitcrew") || !strings.Contains(out, "/var/lib/data") {
		t.Fatalf("lost text: %q", out)
	}
}
