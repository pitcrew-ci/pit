// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
)

const privateProbe = `{"schema":"pitcrew.runner-probe/v1","probe_version":1,
"meta":{"start_ms":1796292000000,"label":"jdoe-label","hostname":"buildbox-7"},
"os":{"hostname":"buildbox-7","nodename":"buildbox-7.corp.example","pretty_name":"Ubuntu on buildbox-7","kernel_release":"6.8.0"},
"cpu":{"model":"Example CPU","vendor":"ExampleVendor","nproc":4},
"runner":{"user":"jdoe","uid":1000,"groups":"jdoe kvm","home":"/home/jdoe","shell":"/bin/bash","work_dir":"/srv/runners/jdoe/_work","other_workspaces":3,"other_workspaces_list":"/srv/jdoe/ws1","version":"2.320.0"},
"env":{"names":["HOME"],"allowed_values":{"HOME":"/home/jdoe","XDG_CACHE_HOME":"/home/jdoe/.cache","PATH":"/srv/jdoe/bin:/usr/bin"}},
"network":{"resolv_search":"corp.example","resolved_dns":"10.0.0.1","resolv_ndots":null,"ipv6_global_address":true,
 "interfaces":[{"name":"eth0","mac":"aa:bb:cc:dd:ee:ff","addresses":["10.0.0.5"],"mtu":1500}]},
"containers":{"root_dir":"/srv/jdoe/docker","docker_log_driver":"local"},
"probe":{"total_ms":9000}}`

func TestConvertRemovesPrivateValues(t *testing.T) {
	oldHost, oldUser := hostnameFn, userFn
	hostnameFn = func() (string, error) { return "buildbox-7", nil }
	userFn = func() string { return "jdoe" }
	t.Cleanup(func() {
		hostnameFn = oldHost
		userFn = oldUser
	})
	b, err := Convert([]byte(privateProbe), otlpout.NewResource(ci.Context{}, "test"))
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, bt := range []otlpout.Batch{b} {
		lines, err := otlpout.Lines(bt)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range lines {
			all.Write(l)
		}
	}
	out := all.String()
	for _, bad := range []string{"buildbox", "jdoe", "corp.example", "10.0.0.", "aa:bb", "/home/"} {
		if strings.Contains(out, bad) {
			t.Fatalf("%q is still in the output", bad)
		}
	}
	for _, keep := range []string{"Example CPU", "<host>", "kernel_release", "docker_log_driver"} {
		if !strings.Contains(out, keep) {
			t.Fatalf("%q was lost", keep)
		}
	}
	// The log body is still a kvlist and the env section is gone.
	body := b.Logs[0].Body.GetKvlistValue()
	for _, kv := range body.Values {
		if kv.Key == "env" {
			t.Fatal("env section is in the body")
		}
	}
}
