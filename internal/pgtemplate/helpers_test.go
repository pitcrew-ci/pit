// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"errors"
	"strings"
	"testing"
)

func TestHelpersEmbedded(t *testing.T) {
	for _, n := range HelperNames() {
		s, err := Helper(n)
		if err != nil || s == "" {
			t.Fatalf("%s: %v", n, err)
		}
		for _, want := range []string{"PIT_PG_TEMPLATE", "TEMPLATE", "DROP DATABASE", "SPDX-License-Identifier", "For CI only", "pit-clone:", "WITH (FORCE)", "130000"} {
			if !strings.Contains(s, want) {
				t.Errorf("%s: missing %q", n, want)
			}
		}
	}
}

func TestHelperUnknown(t *testing.T) {
	_, err := Helper("rspec")
	var ue *UsageError
	if !errors.As(err, &ue) || !strings.Contains(err.Error(), "go, jest, pytest") {
		t.Errorf("%v", err)
	}
}
