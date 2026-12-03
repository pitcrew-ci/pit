// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"os"
	"os/user"
	"regexp"
	"strings"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// Test hooks for the host name and the user name.
var (
	hostnameFn = os.Hostname
	userFn     = func() string {
		if u, err := user.Current(); err == nil {
			return u.Username
		}
		return ""
	}
)

var (
	hostKeys    = map[string]bool{"hostname": true, "host_name": true, "nodename": true, "fqdn": true}
	netKeyRegex = regexp.MustCompile(`(?i)(search|dns|nameserver|mac|addr|^ip)`)
)

// Sanitize returns a copy of the probe data without private values. It drops
// the env section, the identity keys of the runner section, the address and
// DNS data of the network section, and every host name key. Then it scrubs
// every remaining string and replaces the host name and the user name.
func Sanitize(probe map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range probe {
		if k == "env" {
			continue
		}
		out[k] = v
	}
	if r, ok := out["runner"].(map[string]any); ok {
		cp := map[string]any{}
		for k, v := range r {
			switch k {
			case "user", "uid", "groups", "home", "shell", "work_dir", "root":
				continue
			}
			if strings.Contains(strings.ToLower(k), "workspace") {
				if _, isStr := v.(string); isStr {
					continue
				}
			}
			cp[k] = v
		}
		out["runner"] = cp
	}
	if n, ok := out["network"].(map[string]any); ok {
		out["network"] = dropNetwork(n)
	}
	repl := replacer()
	return clean(out, repl).(map[string]any)
}

func dropNetwork(v any) any {
	switch t := v.(type) {
	case map[string]any:
		cp := map[string]any{}
		for k, e := range t {
			if netKeyRegex.MatchString(k) {
				if _, isBool := e.(bool); !isBool {
					continue
				}
			}
			cp[k] = dropNetwork(e)
		}
		return cp
	case []any:
		cp := make([]any, len(t))
		for i, e := range t {
			cp[i] = dropNetwork(e)
		}
		return cp
	}
	return v
}

func replacer() func(string) string {
	var res []*regexp.Regexp
	var with []string
	add := func(name, to string) {
		if name == "" {
			return
		}
		res = append(res, regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(name)+`\b`))
		with = append(with, to)
	}
	if h, err := hostnameFn(); err == nil {
		add(h, "<host>")
		if i := strings.Index(h, "."); i > 0 {
			add(h[:i], "<host>")
		}
	}
	if u := userFn(); u != "root" {
		add(u, "<user>")
	}
	return func(s string) string {
		s = ci.Scrub(s, os.Getenv)
		for i, re := range res {
			s = re.ReplaceAllString(s, with[i])
		}
		return s
	}
}

func clean(v any, f func(string) string) any {
	switch t := v.(type) {
	case map[string]any:
		cp := map[string]any{}
		for k, e := range t {
			if hostKeys[strings.ToLower(k)] {
				continue
			}
			cp[k] = clean(e, f)
		}
		return cp
	case []any:
		cp := make([]any, len(t))
		for i, e := range t {
			cp[i] = clean(e, f)
		}
		return cp
	case string:
		return f(t)
	}
	return v
}
