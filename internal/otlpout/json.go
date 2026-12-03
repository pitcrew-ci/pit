// SPDX-License-Identifier: Apache-2.0

package otlpout

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// idKeys are the fields that OTLP/JSON writes as hex, not as base64.
var idKeys = map[string]bool{"traceId": true, "spanId": true, "parentSpanId": true}

// marshalJSON writes the OTLP/JSON wire form: lowerCamelCase names, enums as
// integers, and trace and span IDs as lowercase hex.
func marshalJSON(msg proto.Message) ([]byte, error) {
	raw, err := protojson.MarshalOptions{UseEnumNumbers: true}.Marshal(msg)
	if err != nil {
		return nil, err
	}
	return convertIDs(raw, func(s string) (string, bool) {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return "", false
		}
		return hex.EncodeToString(b), true
	})
}

// unmarshalJSON reads the OTLP/JSON wire form. It ignores unknown fields.
func unmarshalJSON(data []byte, msg proto.Message) error {
	conv, err := convertIDs(data, func(s string) (string, bool) {
		b, err := hex.DecodeString(s)
		if err != nil {
			return "", false
		}
		return base64.StdEncoding.EncodeToString(b), true
	})
	if err != nil {
		return err
	}
	return protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(conv, msg)
}

func convertIDs(data []byte, f func(string) (string, bool)) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return nil, err
	}
	walk(tree, f)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(tree); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func walk(v any, f func(string) (string, bool)) {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			if s, ok := e.(string); ok && idKeys[k] {
				if out, ok := f(s); ok {
					t[k] = out
				}
				continue
			}
			walk(e, f)
		}
	case []any:
		for _, e := range t {
			walk(e, f)
		}
	}
}
