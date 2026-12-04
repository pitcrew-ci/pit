// SPDX-License-Identifier: Apache-2.0

package seccomp

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

func decodeTop(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return m
}

func rulesOf(t *testing.T, m map[string]any) []map[string]any {
	t.Helper()
	list, ok := m["syscalls"].([]any)
	if !ok {
		t.Fatalf("syscalls is not a list")
	}
	out := make([]map[string]any, len(list))
	for i, r := range list {
		out[i], ok = r.(map[string]any)
		if !ok {
			t.Fatalf("rule %d is not an object", i)
		}
	}
	return out
}

func namesOf(t *testing.T, rule map[string]any) []string {
	t.Helper()
	raw, ok := rule["names"].([]any)
	if !ok {
		t.Fatalf("names is not a list")
	}
	out := make([]string, len(raw))
	for i, n := range raw {
		out[i] = n.(string)
	}
	return out
}

func isSync(name string) bool {
	for _, s := range SyncCalls {
		if s == name {
			return true
		}
	}
	return false
}

func TestTransformEachEmbeddedFile(t *testing.T) {
	for _, file := range ProfileFiles() {
		t.Run(file, func(t *testing.T) {
			in, err := profileFS.ReadFile("profiles/" + file)
			if err != nil {
				t.Fatal(err)
			}
			out, err := Transform(in)
			if err != nil {
				t.Fatal(err)
			}
			inTop, outTop := decodeTop(t, in), decodeTop(t, out)
			outRules := rulesOf(t, outTop)
			if len(outRules) == 0 {
				t.Fatal("no rules")
			}
			want := map[string]any{"action": "SCMP_ACT_ERRNO", "errnoRet": float64(0)}
			first := outRules[0]
			if !reflect.DeepEqual(namesOf(t, first), SyncCalls) || first["action"] != want["action"] || first["errnoRet"] != want["errnoRet"] || len(first) != 3 {
				t.Errorf("first rule is wrong: %v", first)
			}
			var expected []map[string]any
			for _, r := range rulesOf(t, inTop) {
				var kept []any
				for _, n := range namesOf(t, r) {
					if !isSync(n) {
						kept = append(kept, n)
					}
				}
				if len(kept) == 0 {
					continue
				}
				c := map[string]any{}
				for k, v := range r {
					c[k] = v
				}
				c["names"] = kept
				expected = append(expected, c)
			}
			rest := outRules[1:]
			if len(rest) != len(expected) {
				t.Fatalf("got %d rules after the first, want %d", len(rest), len(expected))
			}
			for i, r := range rest {
				names := namesOf(t, r)
				if len(names) == 0 {
					t.Errorf("rule %d has no names", i+1)
				}
				for _, n := range names {
					if isSync(n) {
						t.Errorf("rule %d holds %s", i+1, n)
					}
				}
				if !reflect.DeepEqual(r, expected[i]) {
					t.Errorf("rule %d differs from the expected rule", i+1)
				}
			}
			for k, v := range inTop {
				if k == "syscalls" {
					continue
				}
				if !reflect.DeepEqual(v, outTop[k]) {
					t.Errorf("key %s changed", k)
				}
			}
			for k := range outTop {
				if _, ok := inTop[k]; !ok {
					t.Errorf("key %s is new", k)
				}
			}
		})
	}
}

func TestTransformKeepsConditionalRules(t *testing.T) {
	in := `{"defaultAction":"SCMP_ACT_ERRNO","syscalls":[
{"names":["fsync","read"],"action":"SCMP_ACT_ALLOW","includes":{"caps":["CAP_X"]},"args":[]},
{"names":["sync_file_range2","arm_sync_file_range","sync"],"action":"SCMP_ACT_ALLOW"}]}`
	out, err := Transform([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	rules := rulesOf(t, decodeTop(t, out))
	if len(rules) != 3 {
		t.Fatalf("got %d rules, want 3", len(rules))
	}
	r := rules[1]
	if !reflect.DeepEqual(namesOf(t, r), []string{"read"}) {
		t.Errorf("names: %v", r["names"])
	}
	if !reflect.DeepEqual(r["includes"], map[string]any{"caps": []any{"CAP_X"}}) {
		t.Errorf("includes: %v", r["includes"])
	}
	if !reflect.DeepEqual(r["args"], []any{}) {
		t.Errorf("args: %v", r["args"])
	}
	if !reflect.DeepEqual(namesOf(t, rules[2]), []string{"sync_file_range2", "arm_sync_file_range"}) {
		t.Errorf("third rule names: %v", rules[2]["names"])
	}
}

func TestTransformIdempotent(t *testing.T) {
	data, _, ok := DefaultProfile("28.0.0")
	if !ok {
		t.Fatal("no 28.0 profile")
	}
	one, err := Transform(data)
	if err != nil {
		t.Fatal(err)
	}
	two, err := Transform(one)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(one, two) {
		t.Error("second transform changed the bytes")
	}
}

func TestTransformRejects(t *testing.T) {
	for _, in := range []string{"", "not json", "[]", `{"defaultAction":"SCMP_ACT_ERRNO"}`, `{"syscalls":"x"}`, `{"syscalls":[{"names":"fsync"}]}`} {
		if out, err := Transform([]byte(in)); err == nil {
			t.Errorf("input %q: no error, output %q", in, out)
		}
	}
}
