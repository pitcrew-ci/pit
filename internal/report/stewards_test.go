// SPDX-License-Identifier: Apache-2.0

package report

import (
	"fmt"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/stewards"
)

func TestStewardsSection(t *testing.T) {
	fs := []stewards.Finding{
		{RuleID: "PIT006", RuleName: "missing-timeout", Level: "note", Message: "n", Path: "a.yml", Pos: stewards.Pos{Line: 3, Col: 1}},
		{RuleID: "PIT001", RuleName: "privileged-container", Level: "error", Message: "e|x", Path: "b.yml", Pos: stewards.Pos{Line: 8, Col: 1}},
	}
	md := Markdown([]otlpout.Batch{stewards.Batch(ci.Context{}, "t", fs)})
	if !strings.Contains(md, "## Stewards") || !strings.Contains(md, "| Level | Rule | File | Line | Message |") {
		t.Fatalf("no section:\n%s", md)
	}
	if strings.Index(md, "| error |") > strings.Index(md, "| note |") || !strings.Contains(md, `e\|x`) || !strings.Contains(md, "| b.yml | 8 |") {
		t.Fatalf("rows:\n%s", md)
	}
}

func TestStewardsSectionLimit(t *testing.T) {
	var fs []stewards.Finding
	for i := 0; i < 53; i++ {
		fs = append(fs, stewards.Finding{RuleID: "PIT006", RuleName: "missing-timeout", Level: "note", Message: fmt.Sprint("m", i), Path: "a.yml", Pos: stewards.Pos{Line: i + 1}})
	}
	md := stewardsSection([]otlpout.Batch{stewards.Batch(ci.Context{}, "t", fs)})
	if strings.Count(md, "| note |") != 50 || !strings.Contains(md, "... and 3 more") {
		t.Fatalf("limit:\n%s", md)
	}
}

func TestStewardsSectionClean(t *testing.T) {
	md := Markdown([]otlpout.Batch{stewards.Batch(ci.Context{}, "t", nil)})
	if !strings.Contains(md, "## Stewards\n\nNo findings.") {
		t.Fatalf("clean:\n%s", md)
	}
}
