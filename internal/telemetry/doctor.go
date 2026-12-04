// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"encoding/json"
	"strings"
)

// Finding is one result of a doctor check.
type Finding struct {
	Check, Severity, Message, Hint string
}

func dig(m map[string]any, section, key string) any {
	s, ok := m[section].(map[string]any)
	if !ok {
		return nil
	}
	return s[key]
}

func num(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// Doctor checks the probe values for known slow settings.
func Doctor(probe map[string]any) []Finding {
	var out []Finding
	if s, _ := dig(probe, "memory", "thp").(string); s == "always" {
		out = append(out, Finding{"thp_always", "WARN",
			"Transparent huge pages are set to always.", "madvise"})
	}
	if l, ok := dig(probe, "packages", "apt_timers_active").([]any); ok && len(l) > 0 {
		out = append(out, Finding{"apt_timers", "INFO",
			"Background units are active on the runner.", "pit undercut --hygiene"})
	}
	if s, _ := dig(probe, "containers", "docker_log_driver").(string); s == "json-file" {
		out = append(out, Finding{"docker_json_log", "INFO",
			"The Docker log driver is json-file.", "Use the local log driver."})
	}
	if n, ok := num(dig(probe, "network", "resolv_ndots")); ok && n >= 5 {
		out = append(out, Finding{"dns_ndots", "WARN",
			"The resolver option ndots is 5 or more. Short names cause extra DNS queries.", "Use fully qualified names or set ndots to 1."})
	}
	if s, ok := dig(probe, "cgroup", "cpu_max").(string); ok && s != "" && !strings.HasPrefix(s, "max") {
		out = append(out, Finding{"cpu_quota", "INFO",
			"A CPU quota limits the job: cpu.max is " + s + ".", ""})
	}
	out = append(out, doctorMacOS(probe)...)
	return out
}

// doctorMacOS gives the checks of the macos section. A probe of another
// system has an empty macos section, so it gives no finding, except
// no_docker, which also needs meta.os_kind macos.
func doctorMacOS(probe map[string]any) []Finding {
	var out []Finding
	if s, _ := dig(probe, "macos", "spotlight_root").(string); s == "enabled" {
		out = append(out, Finding{"spotlight_on", "INFO",
			"Spotlight indexes the root volume.", "pit undercut --hygiene"})
	}
	if n, ok := num(dig(probe, "macos", "memory_pressure_level")); ok && n >= 2 {
		out = append(out, Finding{"memory_pressure", "WARN",
			"The memory pressure level is warning or critical.", "Use a smaller RAM disk or a larger runner."})
	}
	if n, ok := num(dig(probe, "macos", "rosetta_translated")); ok && n == 1 {
		out = append(out, Finding{"rosetta", "WARN",
			"The probe ran under Rosetta: the programs are x86_64 programs on an arm64 host.", "Use the arm64 build."})
	}
	if s, _ := dig(probe, "macos", "sip_status").(string); s == "disabled" {
		out = append(out, Finding{"sip_off", "INFO",
			"System Integrity Protection is off.",
			"No action. The hosted runners have SIP off. Do not set DYLD_INSERT_LIBRARIES for the job; use pit undercut exec."})
	}
	if s, _ := dig(probe, "meta", "os_kind").(string); s == "macos" {
		if d, _ := dig(probe, "containers", "docker_server").(string); d == "" {
			out = append(out, Finding{"no_docker", "INFO",
				"No Docker server runs on this macOS runner.", "pit garage preset NAME --format brew"})
		}
	}
	return out
}
