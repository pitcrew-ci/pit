// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
)

func sample() []Finding {
	return []Finding{
		{RuleID: "PIT001", RuleName: "privileged-container", Level: LevelError, Message: "m1", Path: ".github/workflows/a.yml", Job: "build", Pos: Pos{Line: 7, Col: 15}, Source: "options: --privileged"},
		{RuleID: "PIT006", RuleName: "missing-timeout", Level: LevelNote, Message: "m2", Path: ".github/workflows/b.yml", Pos: Pos{Line: 3, Col: 3}, Source: "build:"},
		{RuleID: "PIT005", RuleName: "unpinned-action", Level: LevelWarning, Message: "m3", Path: ".github/workflows/b.yml", Job: "build", Pos: Pos{Line: 9, Col: 15}},
	}
}

func TestTextLines(t *testing.T) {
	got := Text(sample())
	want := ".github/workflows/a.yml:7:15: error PIT001 privileged-container: m1\n" +
		".github/workflows/b.yml:3:3: note PIT006 missing-timeout: m2\n" +
		".github/workflows/b.yml:9:15: warning PIT005 unpinned-action: m3\n" +
		"3 findings (1 errors, 1 warnings, 1 notes)\n"
	if got != want {
		t.Fatalf("got:\n%s", got)
	}
}

func TestTextEmpty(t *testing.T) {
	if got := Text(nil); got != "No findings.\n" {
		t.Fatalf("got %q", got)
	}
}

func parseSARIF(t *testing.T, fs []Finding) map[string]any {
	t.Helper()
	data, err := SARIF(fs, Rules(), "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestSARIFShape(t *testing.T) {
	doc := parseSARIF(t, sample())
	if doc["version"] != "2.1.0" || doc["$schema"] != "https://json.schemastore.org/sarif-2.1.0.json" {
		t.Fatalf("header: %v", doc)
	}
	runs := doc["runs"].([]any)
	if len(runs) != 1 {
		t.Fatalf("runs: %d", len(runs))
	}
	run := runs[0].(map[string]any)
	drv := run["tool"].(map[string]any)["driver"].(map[string]any)
	if drv["name"] != "pit stewards" || drv["version"] != "1.2.3" || drv["informationUri"] != "https://pitcrew-ci.dev/commands/stewards/" {
		t.Errorf("driver: %v", drv)
	}
	rules := drv["rules"].([]any)
	for _, x := range rules {
		r := x.(map[string]any)
		for _, k := range []string{"id", "name", "shortDescription", "fullDescription", "helpUri", "defaultConfiguration"} {
			if r[k] == nil {
				t.Errorf("rule %v lacks %s", r["id"], k)
			}
		}
		if !strings.HasSuffix(r["helpUri"].(string), "#"+strings.ToLower(r["id"].(string))) {
			t.Errorf("helpUri: %v", r["helpUri"])
		}
	}
	results := run["results"].([]any)
	if len(results) != 3 {
		t.Fatalf("results: %d", len(results))
	}
	for _, x := range results {
		r := x.(map[string]any)
		idx := int(r["ruleIndex"].(float64))
		if rules[idx].(map[string]any)["id"] != r["ruleId"] {
			t.Errorf("ruleIndex %d does not match %v", idx, r["ruleId"])
		}
		loc := r["locations"].([]any)[0].(map[string]any)["physicalLocation"].(map[string]any)
		uri := loc["artifactLocation"].(map[string]any)["uri"].(string)
		if strings.HasPrefix(uri, "/") || strings.Contains(uri, `\`) {
			t.Errorf("uri: %s", uri)
		}
		reg := loc["region"].(map[string]any)
		if reg["startLine"].(float64) < 1 || reg["startColumn"].(float64) < 1 {
			t.Errorf("region: %v", reg)
		}
		if r["partialFingerprints"].(map[string]any)["pitFinding/v1"] == "" || r["message"].(map[string]any)["text"] == "" || r["level"] == "" {
			t.Errorf("result: %v", r)
		}
	}
}

func TestSARIFAllRulesListed(t *testing.T) {
	doc := parseSARIF(t, nil)
	run := doc["runs"].([]any)[0].(map[string]any)
	if n := len(run["tool"].(map[string]any)["driver"].(map[string]any)["rules"].([]any)); n != len(Rules()) {
		t.Fatalf("rules: %d", n)
	}
	if r, ok := run["results"].([]any); !ok || len(r) != 0 {
		t.Fatalf("results: %v", run["results"])
	}
}

func TestSARIFFingerprintStable(t *testing.T) {
	a := sample()[0]
	b := a
	b.Pos.Line += 1
	if Fingerprint(a) != Fingerprint(b) {
		t.Fatal("the fingerprint changed with the line")
	}
	b.Source = "options: --other"
	if Fingerprint(a) == Fingerprint(b) {
		t.Fatal("the fingerprint ignored the source")
	}
}

func TestBatchRecords(t *testing.T) {
	b := Batch(ci.Context{}, "1.2.3", sample()[:2])
	if b.Scope != "pit.stewards" || len(b.Logs) != 2 {
		t.Fatalf("batch: %+v", b)
	}
	r := b.Logs[0]
	if r.EventName != semconv.PitcrewStewardsFinding || r.SeverityText != "ERROR" || r.Body.GetStringValue() != "m1" {
		t.Errorf("record: %+v", r)
	}
	attrs := map[string]string{}
	for _, kv := range r.Attributes {
		attrs[kv.Key] = kv.Value.GetStringValue()
		if kv.Key == "code.line.number" && kv.Value.GetIntValue() != 7 {
			t.Errorf("line: %v", kv.Value)
		}
	}
	for k, v := range map[string]string{
		semconv.PitcrewStewardsRuleId: "PIT001", semconv.PitcrewStewardsRuleName: "privileged-container",
		semconv.PitcrewStewardsLevel: "error", "code.file.path": ".github/workflows/a.yml", semconv.PitcrewStewardsJob: "build",
	} {
		if attrs[k] != v {
			t.Errorf("attribute %s = %q", k, attrs[k])
		}
	}
	if b.Logs[1].SeverityText != "INFO" || len(b.Logs[1].Attributes) != 5 {
		t.Errorf("note record: %+v", b.Logs[1])
	}
	if _, err := otlpout.Lines(b); err != nil {
		t.Fatal(err)
	}
}

func TestBatchNoFindings(t *testing.T) {
	b := Batch(ci.Context{}, "1.2.3", nil)
	if len(b.Logs) != 1 || b.Logs[0].SeverityText != "INFO" || b.Logs[0].Body.GetStringValue() != "no findings" || len(b.Logs[0].Attributes) != 0 {
		t.Fatalf("%+v", b.Logs)
	}
}

func TestNoScriptTextInOutput(t *testing.T) {
	ws, pf := Load("testdata/out", []string{"secret.yml"})
	fs := Run(ws, pf, Config{Public: true})
	if len(fs) < 3 {
		t.Fatalf("expected findings, got %+v", fs)
	}
	sarif, err := SARIF(fs, Rules(), "v")
	if err != nil {
		t.Fatal(err)
	}
	lines, err := otlpout.Lines(Batch(ci.Context{}, "v", fs))
	if err != nil {
		t.Fatal(err)
	}
	var otlp strings.Builder
	for _, l := range lines {
		otlp.Write(l)
	}
	for name, out := range map[string]string{"text": Text(fs), "sarif": string(sarif), "otlp": otlp.String()} {
		for _, bad := range []string{"SECRET123", "TOKEN456", "ENVVAL789", "echo"} {
			if strings.Contains(out, bad) {
				t.Errorf("%s output has %q", name, bad)
			}
		}
	}
}
