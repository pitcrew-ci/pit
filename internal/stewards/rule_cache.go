// SPDX-License-Identifier: Apache-2.0

package stewards

var ruleSharedCache = Rule{
	ID: "PIT003", Name: "shared-cache", Level: LevelWarning,
	Short: "A cache that a pull request can write is read by a release workflow.",
	Help:  "A pull request can fill the cache with bad data. The release workflow then reads that data.",
}

func checkSharedCache(ws []Workflow, _ Config) []Finding { return nil }
