// SPDX-License-Identifier: Apache-2.0

package otlpout

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const (
	// ProtocolHTTPProtobuf encodes OTLP HTTP payloads as binary protobuf.
	ProtocolHTTPProtobuf = "http/protobuf"
	// ProtocolHTTPJSON encodes OTLP HTTP payloads as protojson.
	ProtocolHTTPJSON = "http/json"
)

// Endpoint describes an OTLP HTTP collector target.
type Endpoint struct {
	URL      string
	Headers  map[string]string
	Protocol string
}

// EndpointFromEnv reads OTLP HTTP endpoint settings from environment variables.
func EndpointFromEnv(getenv func(string) string) (Endpoint, bool) {
	if getenv == nil {
		getenv = os.Getenv
	}
	rawURL := strings.TrimSpace(getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	if rawURL == "" {
		return Endpoint{}, false
	}

	protocol := strings.TrimSpace(getenv("OTEL_EXPORTER_OTLP_PROTOCOL"))
	if protocol == "" {
		protocol = ProtocolHTTPProtobuf
	}

	headers := parseHeaders(getenv("OTEL_EXPORTER_OTLP_HEADERS"))
	return Endpoint{
		URL:      rawURL,
		Headers:  headers,
		Protocol: protocol,
	}, true
}

func parseHeaders(raw string) map[string]string {
	out := make(map[string]string)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" {
			continue
		}
		if decoded, err := url.PathUnescape(v); err == nil {
			v = decoded
		}
		out[k] = v
	}
	return out
}

// Post sends each non-empty signal in b to the OTLP HTTP endpoint.
func Post(ctx context.Context, e Endpoint, b Batch) error {
	base := strings.TrimRight(strings.TrimSpace(e.URL), "/")
	if base == "" {
		return fmt.Errorf("otlp endpoint URL is empty")
	}

	protocol := strings.TrimSpace(e.Protocol)
	if protocol == "" {
		protocol = ProtocolHTTPProtobuf
	}

	client := &http.Client{Timeout: 30 * time.Second}

	if len(b.Logs) > 0 {
		if err := postSignal(ctx, client, base+"/v1/logs", e.Headers, protocol, b.toLogsRequest()); err != nil {
			return err
		}
	}
	if len(b.Metrics) > 0 {
		if err := postSignal(ctx, client, base+"/v1/metrics", e.Headers, protocol, b.toMetricsRequest()); err != nil {
			return err
		}
	}
	if len(b.Spans) > 0 {
		if err := postSignal(ctx, client, base+"/v1/traces", e.Headers, protocol, b.toTraceRequest()); err != nil {
			return err
		}
	}
	return nil
}

func postSignal(
	ctx context.Context,
	client *http.Client,
	targetURL string,
	headers map[string]string,
	protocol string,
	msg proto.Message,
) error {
	var (
		body        []byte
		contentType string
		err         error
	)

	switch protocol {
	case ProtocolHTTPProtobuf:
		body, err = proto.Marshal(msg)
		contentType = "application/x-protobuf"
	case ProtocolHTTPJSON:
		body, err = (protojson.MarshalOptions{Multiline: false}).Marshal(msg)
		contentType = "application/json"
	default:
		return fmt.Errorf("unsupported OTLP protocol %q", protocol)
	}
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", contentType)

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("OTLP POST %s failed with status %d: %s", targetURL, resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}
