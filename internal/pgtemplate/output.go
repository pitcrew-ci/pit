// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Clone is one clone in the output.
type Clone struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// FormatClones renders the clones for stdout. format is url, env or json.
// indexed selects DATABASE_URL_<i> in the env format (a worker pool).
func FormatClones(format, template, strategy string, clones []Clone, indexed bool) (string, error) {
	var b strings.Builder
	switch format {
	case "url":
		for _, c := range clones {
			b.WriteString(c.URL + "\n")
		}
	case "env":
		fmt.Fprintf(&b, "PIT_PG_TEMPLATE=%s\n", template)
		for i, c := range clones {
			if indexed {
				fmt.Fprintf(&b, "DATABASE_URL_%d=%s\n", i+1, c.URL)
			} else {
				fmt.Fprintf(&b, "DATABASE_URL=%s\n", c.URL)
			}
		}
	case "json":
		v := struct {
			Template  string  `json:"template"`
			Strategy  string  `json:"strategy"`
			Databases []Clone `json:"databases"`
		}{template, strategy, clones}
		bs, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		b.Write(bs)
		b.WriteString("\n")
	default:
		return "", usagef("unknown format %q: use url, env or json", format)
	}
	return b.String(), nil
}
