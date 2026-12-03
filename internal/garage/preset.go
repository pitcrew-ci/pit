// SPDX-License-Identifier: Apache-2.0

// Package garage holds CI-only settings for databases and services.
package garage

import (
	_ "embed"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed presets.yaml
var presetsYAML []byte

// CINote is added to every preset.
const CINote = "For CI only. Never use these settings in production."

// Preset is one set of CI settings for a service.
type Preset struct {
	Name  string            `yaml:"-"`
	Image string            `yaml:"image"`
	Args  []string          `yaml:"args"`
	Env   map[string]string `yaml:"env"`
	Tmpfs []string          `yaml:"tmpfs"`
	Notes []string          `yaml:"notes"`
}

func load() (map[string]Preset, error) {
	m := map[string]Preset{}
	if err := yaml.Unmarshal(presetsYAML, &m); err != nil {
		return nil, err
	}
	for n, p := range m {
		p.Name = n
		p.Notes = append(p.Notes, CINote)
		m[n] = p
	}
	return m, nil
}

// Names returns the sorted names of all presets.
func Names() []string {
	m, err := load()
	if err != nil {
		return nil
	}
	var out []string
	for n := range m {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

var versionRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)

// Get returns a preset. A non-empty version is added to the image as a tag.
func Get(name, version string) (Preset, error) {
	m, err := load()
	if err != nil {
		return Preset{}, err
	}
	p, ok := m[name]
	if !ok {
		return Preset{}, fmt.Errorf("unknown preset %q (known: %s)", name, strings.Join(Names(), ", "))
	}
	if version != "" {
		if !versionRe.MatchString(version) {
			return Preset{}, fmt.Errorf("invalid version %q (use the characters A-Z a-z 0-9 . _ - and at most 128 of them)", version)
		}
		p.Image += ":" + version
	}
	return p, nil
}

func quote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"'$`\\!*?#&;|<>(){}[]") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func sortedKeys(m map[string]string) []string {
	var k []string
	for key := range m {
		k = append(k, key)
	}
	sort.Strings(k)
	return k
}

// Format renders a preset as docker-args, compose, env or services.
func Format(p Preset, format string) (string, error) {
	switch format {
	case "docker-args":
		var parts []string
		for _, t := range TmpfsDirs(p) {
			parts = append(parts, "--tmpfs", quote(t))
		}
		for _, k := range sortedKeys(p.Env) {
			parts = append(parts, "-e", quote(k+"="+p.Env[k]))
		}
		parts = append(parts, quote(p.Image))
		for _, a := range p.Args {
			parts = append(parts, quote(a))
		}
		return strings.Join(parts, " ") + "\n", nil
	case "env":
		var sb strings.Builder
		for _, k := range sortedKeys(p.Env) {
			sb.WriteString(k + "=" + p.Env[k] + "\n")
		}
		return sb.String(), nil
	case "compose":
		svc := map[string]any{"image": p.Image}
		if len(p.Args) > 0 {
			svc["command"] = p.Args
		}
		if len(p.Env) > 0 {
			svc["environment"] = p.Env
		}
		if d := TmpfsDirs(p); len(d) > 0 {
			svc["tmpfs"] = d
		}
		data, err := yaml.Marshal(map[string]any{"services": map[string]any{p.Name: svc}})
		if err != nil {
			return "", err
		}
		var sb strings.Builder
		for _, n := range p.Notes {
			sb.WriteString("# " + n + "\n")
		}
		sb.Write(data)
		return sb.String(), nil
	case "services":
		return Services(p, ServicesOptions{})
	}
	return "", fmt.Errorf("unknown format %q (use docker-args, compose, env or services)", format)
}
