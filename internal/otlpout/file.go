// SPDX-License-Identifier: Apache-2.0

package otlpout

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

// Lines returns one compact protojson line per non-empty signal in b.
func Lines(b Batch) ([][]byte, error) {
	var msgs []proto.Message
	if len(b.Logs) > 0 {
		msgs = append(msgs, b.toLogsRequest())
	}
	if len(b.Metrics) > 0 {
		msgs = append(msgs, b.toMetricsRequest())
	}
	if len(b.Spans) > 0 {
		msgs = append(msgs, b.toTraceRequest())
	}
	var out [][]byte
	for _, msg := range msgs {
		data, err := marshalJSON(msg)
		if err != nil {
			return nil, err
		}
		out = append(out, data)
	}
	return out, nil
}

// Append writes one compact protojson line per non-empty signal in b to path.
func Append(path string, b Batch) error {
	lines, err := Lines(b)
	if err != nil {
		return err
	}
	if len(lines) == 0 {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}

	var buf bytes.Buffer
	if needsNewline(path) {
		buf.WriteByte('\n')
	}
	for _, data := range lines {
		buf.Write(data)
		buf.WriteByte('\n')
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(buf.Bytes())
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// ReadFile parses an OTLP JSON lines file and returns batches plus the count of skipped bad lines.
func ReadFile(path string) ([]Batch, int, error) {
	return readFile(path, 0)
}

// ErrLineTooLong means that a line of the file is longer than the limit.
var ErrLineTooLong = errors.New("line is too long")

// ReadFileMax is like ReadFile, but a line longer than maxLine bytes gives the
// error ErrLineTooLong. The file is then not read further.
func ReadFileMax(path string, maxLine int) ([]Batch, int, error) {
	return readFile(path, maxLine)
}

func readFile(path string, maxLine int) ([]Batch, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()

	reader := bufio.NewReader(f)
	if maxLine > 0 {
		reader = bufio.NewReaderSize(f, maxLine+1)
	}
	var batches []Batch
	var skipped int

	for {
		var line []byte
		var readErr error
		if maxLine > 0 {
			line, readErr = reader.ReadSlice('\n')
			if errors.Is(readErr, bufio.ErrBufferFull) {
				return batches, skipped, ErrLineTooLong
			}
		} else {
			line, readErr = reader.ReadBytes('\n')
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			parsed, ok := parseJSONLine(trimmed)
			if !ok {
				skipped++
			} else {
				batches = append(batches, parsed...)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return batches, skipped, readErr
		}
	}

	return batches, skipped, nil
}

func parseJSONLine(line []byte) ([]Batch, bool) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(line, &envelope); err != nil {
		return nil, false
	}

	if _, ok := envelope["resourceLogs"]; ok {
		var req collogspb.ExportLogsServiceRequest
		if err := unmarshalJSON(line, &req); err != nil {
			return nil, false
		}
		var out []Batch
		for _, rl := range req.GetResourceLogs() {
			for _, sl := range rl.GetScopeLogs() {
				out = append(out, Batch{
					Resource: rl.GetResource(),
					Scope:    sl.GetScope().GetName(),
					Logs:     sl.GetLogRecords(),
				})
			}
		}
		return out, true
	}

	if _, ok := envelope["resourceMetrics"]; ok {
		var req colmetricspb.ExportMetricsServiceRequest
		if err := unmarshalJSON(line, &req); err != nil {
			return nil, false
		}
		var out []Batch
		for _, rm := range req.GetResourceMetrics() {
			for _, sm := range rm.GetScopeMetrics() {
				out = append(out, Batch{
					Resource: rm.GetResource(),
					Scope:    sm.GetScope().GetName(),
					Metrics:  sm.GetMetrics(),
				})
			}
		}
		return out, true
	}

	if _, ok := envelope["resourceSpans"]; ok {
		var req coltracepb.ExportTraceServiceRequest
		if err := unmarshalJSON(line, &req); err != nil {
			return nil, false
		}
		var out []Batch
		for _, rs := range req.GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				out = append(out, Batch{
					Resource: rs.GetResource(),
					Scope:    ss.GetScope().GetName(),
					Spans:    ss.GetSpans(),
				})
			}
		}
		return out, true
	}

	return nil, false
}

// needsNewline reports whether the file ends in a partial line.
func needsNewline(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return false
	}
	last := make([]byte, 1)
	if _, err := f.ReadAt(last, st.Size()-1); err != nil {
		return false
	}
	return last[0] != '\n'
}
