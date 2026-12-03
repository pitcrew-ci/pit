// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"embed"
	"fmt"
	"sort"
	"strings"
)

//go:embed helpers/jest.mjs helpers/conftest.py helpers/testmain.go.txt
var helperFS embed.FS

var helperFiles = map[string]string{
	"jest":   "helpers/jest.mjs",
	"pytest": "helpers/conftest.py",
	"go":     "helpers/testmain.go.txt",
}

// HelperNames returns the sorted names of the helpers.
func HelperNames() []string {
	var n []string
	for k := range helperFiles {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

// Helper returns the text of one helper file for a test framework.
func Helper(name string) (string, error) {
	f, ok := helperFiles[name]
	if !ok {
		return "", usagef("unknown helper %q: use %s", name, strings.Join(HelperNames(), ", "))
	}
	b, err := helperFS.ReadFile(f)
	if err != nil {
		return "", fmt.Errorf("helper %s: %w", name, err)
	}
	return string(b), nil
}
