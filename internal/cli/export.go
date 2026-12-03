// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/report"
	"github.com/spf13/cobra"
)

// endpointEnvSentinel marks --endpoint without a value.
const endpointEnvSentinel = "\x00env"

type exportOpts struct {
	format, out, endpoint, protocol string
}

func runExport(ctx context.Context, c ci.Context, getenv func(string) string, o exportOpts, stdout io.Writer) error {
	bs, err := readResults(c, getenv)
	if err != nil {
		return err
	}
	if o.endpoint != "" {
		env := func(k string) string {
			switch {
			case k == "OTEL_EXPORTER_OTLP_ENDPOINT" && o.endpoint != endpointEnvSentinel:
				return o.endpoint
			case k == "OTEL_EXPORTER_OTLP_PROTOCOL" && o.protocol != "":
				return o.protocol
			}
			return getenv(k)
		}
		e, ok := otlpout.EndpointFromEnv(env)
		if !ok {
			return fmt.Errorf("no endpoint: pass --endpoint URL or set OTEL_EXPORTER_OTLP_ENDPOINT")
		}
		for _, b := range bs {
			if err := otlpout.Post(ctx, e, b); err != nil {
				return err
			}
		}
		return nil
	}

	var data []byte
	switch o.format {
	case "json":
		data, err = report.Simple(bs)
		if err != nil {
			return err
		}
	case "otlp-json":
		for _, b := range bs {
			lines, err := otlpout.Lines(b)
			if err != nil {
				return err
			}
			for _, l := range lines {
				data = append(append(data, l...), '\n')
			}
		}
	default:
		return fmt.Errorf("unknown format %q (use json or otlp-json)", o.format)
	}
	if o.out != "" {
		return os.WriteFile(o.out, data, 0o600)
	}
	_, err = stdout.Write(data)
	return err
}

func newExportCmd() *cobra.Command {
	var o exportOpts
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export the results as JSON, OTLP JSON, or to an OTLP endpoint.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// "--endpoint URL" gives the URL as a positional argument.
			if len(args) == 1 {
				if o.endpoint != endpointEnvSentinel {
					return usageErr(fmt.Errorf("unexpected argument %q", args[0]))
				}
				o.endpoint = args[0]
			}
			if o.format != "json" && o.format != "otlp-json" {
				return usageErr(fmt.Errorf("--format must be json or otlp-json"))
			}
			return runExport(cmd.Context(), ci.Detect(os.Getenv), os.Getenv, o, cmd.OutOrStdout())
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.format, "format", "json", "json or otlp-json")
	f.StringVar(&o.out, "out", "", "write to this file instead of stdout")
	f.StringVar(&o.endpoint, "endpoint", "", "post to an OTLP endpoint; without a URL, read it from the environment")
	f.Lookup("endpoint").NoOptDefVal = endpointEnvSentinel
	f.StringVar(&o.protocol, "protocol", "", "http/protobuf or http/json (default: from the environment)")
	return cmd
}
