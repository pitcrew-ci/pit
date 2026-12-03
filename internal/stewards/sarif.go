// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	sarifSchema = "https://json.schemastore.org/sarif-2.1.0.json"
	infoURI     = "https://pitcrew-ci.dev/commands/stewards/"
)

type sarifText struct {
	Text string `json:"text"`
}

type sarifRule struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	ShortDescription sarifText `json:"shortDescription"`
	FullDescription  sarifText `json:"fullDescription"`
	HelpURI          string    `json:"helpUri"`
	DefaultConfig    struct {
		Level string `json:"level"`
	} `json:"defaultConfiguration"`
}

type sarifRegion struct {
	StartLine   int `json:"startLine"`
	StartColumn int `json:"startColumn"`
}

type sarifLocation struct {
	PhysicalLocation struct {
		ArtifactLocation struct {
			URI string `json:"uri"`
		} `json:"artifactLocation"`
		Region sarifRegion `json:"region"`
	} `json:"physicalLocation"`
}

type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	RuleIndex           int               `json:"ruleIndex"`
	Level               string            `json:"level"`
	Message             sarifText         `json:"message"`
	Locations           []sarifLocation   `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
}

// Fingerprint is a hash of the rule ID, the path, the job ID and the trimmed
// source line. It does not change when the line moves.
func Fingerprint(f Finding) string {
	h := sha256.New()
	for _, p := range []string{f.RuleID, f.Path, f.Job, strings.TrimSpace(f.Source)} {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SARIF writes the findings as a SARIF 2.1.0 log. All rules are in the rules
// list, also when they have no result.
func SARIF(fs []Finding, rules []Rule, version string) ([]byte, error) {
	idx := map[string]int{}
	srules := make([]sarifRule, 0, len(rules))
	for i, r := range rules {
		idx[r.ID] = i
		sr := sarifRule{
			ID: r.ID, Name: r.Name,
			ShortDescription: sarifText{r.Short}, FullDescription: sarifText{r.Help},
			HelpURI: infoURI + "#" + strings.ToLower(r.ID),
		}
		sr.DefaultConfig.Level = r.Level
		srules = append(srules, sr)
	}
	results := make([]sarifResult, 0, len(fs))
	seen := map[string]int{}
	for _, f := range fs {
		var r sarifResult
		r.RuleID, r.RuleIndex, r.Level = f.RuleID, idx[f.RuleID], f.Level
		r.Message = sarifText{f.Message}
		r.Locations = make([]sarifLocation, 1)
		pl := &r.Locations[0].PhysicalLocation
		pl.ArtifactLocation.URI = strings.TrimPrefix(strings.ReplaceAll(f.Path, `\`, "/"), "/")
		pl.Region.StartLine = max(f.Pos.Line, 1)
		pl.Region.StartColumn = max(f.Pos.Col, 1)
		// Equal findings (the same line text in one job) get a count, so code
		// scanning does not merge them.
		fp := Fingerprint(f)
		n := seen[fp]
		seen[fp]++
		if n > 0 {
			f.Source += fmt.Sprintf("\x00%d", n)
			fp = Fingerprint(f)
		}
		r.PartialFingerprints = map[string]string{"pitFinding/v1": fp}
		results = append(results, r)
	}
	doc := map[string]any{
		"$schema": sarifSchema,
		"version": "2.1.0",
		"runs": []any{map[string]any{
			"tool": map[string]any{"driver": map[string]any{
				"name": "pit stewards", "version": version, "informationUri": infoURI, "rules": srules,
			}},
			"results": results,
		}},
	}
	return json.MarshalIndent(doc, "", "  ")
}
