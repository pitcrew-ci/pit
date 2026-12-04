// SPDX-License-Identifier: Apache-2.0

package seccomp

import (
	"encoding/json"
	"fmt"
)

// Transform returns a copy of a seccomp profile in which the sync calls
// return 0. It removes the names of SyncCalls from all rules, drops the
// rules that have no name left, and puts one rule with errnoRet 0 first.
// All other keys keep their values.
func Transform(def []byte) ([]byte, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(def, &top); err != nil {
		return nil, fmt.Errorf("seccomp profile: %w", err)
	}
	rawRules, ok := top["syscalls"]
	if !ok {
		return nil, fmt.Errorf("seccomp profile: no syscalls key")
	}
	var rules []map[string]json.RawMessage
	if err := json.Unmarshal(rawRules, &rules); err != nil {
		return nil, fmt.Errorf("seccomp profile: syscalls: %w", err)
	}
	sync := map[string]bool{}
	for _, n := range SyncCalls {
		sync[n] = true
	}
	first := map[string]any{"names": SyncCalls, "action": "SCMP_ACT_ERRNO", "errnoRet": 0}
	out := []any{first}
	for i, rule := range rules {
		rawNames, ok := rule["names"]
		if !ok {
			return nil, fmt.Errorf("seccomp profile: rule %d has no names", i)
		}
		var names []string
		if err := json.Unmarshal(rawNames, &names); err != nil {
			return nil, fmt.Errorf("seccomp profile: rule %d names: %w", i, err)
		}
		kept := []string{}
		for _, n := range names {
			if !sync[n] {
				kept = append(kept, n)
			}
		}
		if len(kept) == 0 {
			continue
		}
		enc, err := json.Marshal(kept)
		if err != nil {
			return nil, fmt.Errorf("seccomp profile: %w", err)
		}
		rule["names"] = enc
		out = append(out, rule)
	}
	enc, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("seccomp profile: %w", err)
	}
	top["syscalls"] = enc
	res, err := json.MarshalIndent(top, "", "\t")
	if err != nil {
		return nil, fmt.Errorf("seccomp profile: %w", err)
	}
	return append(res, '\n'), nil
}
