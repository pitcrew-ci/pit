// SPDX-License-Identifier: Apache-2.0

package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
)

const stewardsMaxRows = 50

type stewardsRow struct {
	level, rule, file, line, msg string
}

func levelRank(l string) int {
	switch l {
	case "error":
		return 3
	case "warning":
		return 2
	case "note":
		return 1
	}
	return 0
}

func intAttr(b otlpout.Batch, key string, i int) string {
	for _, kv := range b.Logs[i].Attributes {
		if kv.Key == key {
			return fmt.Sprint(kv.Value.GetIntValue())
		}
	}
	return ""
}

// stewardsSection writes the "Stewards" section. It returns an empty string
// when no stewards record is in the batches.
func stewardsSection(bs []otlpout.Batch) string {
	var rows []stewardsRow
	clean := false
	for _, b := range bs {
		for i, l := range b.Logs {
			switch {
			case l.EventName == semconv.PitcrewStewardsFinding:
				rows = append(rows, stewardsRow{
					level: strAttr(l.Attributes, semconv.PitcrewStewardsLevel),
					rule:  strAttr(l.Attributes, semconv.PitcrewStewardsRuleId) + " " + strAttr(l.Attributes, semconv.PitcrewStewardsRuleName),
					file:  strAttr(l.Attributes, "code.file.path"),
					line:  intAttr(b, "code.line.number", i),
					msg:   l.Body.GetStringValue(),
				})
			case b.Scope == "pit.stewards" && l.Body.GetStringValue() == "no findings":
				clean = true
			}
		}
	}
	if len(rows) == 0 {
		if clean {
			return "## Stewards\n\nNo findings.\n\n"
		}
		return ""
	}
	sort.SliceStable(rows, func(i, j int) bool { return levelRank(rows[i].level) > levelRank(rows[j].level) })
	var sb strings.Builder
	sb.WriteString("## Stewards\n\n| Level | Rule | File | Line | Message |\n| --- | --- | --- | ---: | --- |\n")
	for i, r := range rows {
		if i == stewardsMaxRows {
			break
		}
		fmt.Fprintf(&sb, "| %s | %s | %s | %s | %s |\n", esc(r.level), esc(r.rule), esc(r.file), r.line, esc(r.msg))
	}
	if len(rows) > stewardsMaxRows {
		fmt.Fprintf(&sb, "\n... and %d more\n", len(rows)-stewardsMaxRows)
	}
	sb.WriteString("\n")
	return sb.String()
}
