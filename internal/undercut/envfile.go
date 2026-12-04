// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/pitcrew-ci/pit/internal/ci"
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// exportVars gives variables to the next steps of the job. In GitHub
// Actions it appends K=V lines to the file c.EnvFile. In other cases it
// prints export K='V' lines to out, and unset K for an empty value. printed
// is true when it printed lines to out.
func exportVars(c ci.Context, out io.Writer, vars [][2]string) (printed bool, err error) {
	if c.InActions && c.EnvFile != "" {
		f, err := os.OpenFile(c.EnvFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return false, err
		}
		defer f.Close()
		for _, v := range vars {
			if _, err := fmt.Fprintf(f, "%s=%s\n", v[0], v[1]); err != nil {
				return false, err
			}
		}
		return false, f.Close()
	}
	for _, v := range vars {
		if v[1] == "" {
			fmt.Fprintf(out, "unset %s\n", v[0])
			continue
		}
		fmt.Fprintf(out, "export %s=%s\n", v[0], shellQuote(v[1]))
	}
	return true, nil
}
