// SPDX-License-Identifier: Apache-2.0

package telemetry

import "encoding/json"

// normalize turns json.Number into float64, as a plain json.Unmarshal gives.
func normalize(v any) map[string]any {
	return norm(v).(map[string]any)
}

func norm(v any) any {
	switch t := v.(type) {
	case json.Number:
		f, _ := t.Float64()
		return f
	case map[string]any:
		for k, e := range t {
			t[k] = norm(e)
		}
		return t
	case []any:
		for i, e := range t {
			t[i] = norm(e)
		}
		return t
	}
	return v
}
