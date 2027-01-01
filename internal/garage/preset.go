// SPDX-License-Identifier: Apache-2.0

// Package garage holds CI-only settings for databases and services.
package garage

import (
	"embed"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"
)

//go:embed presets.yaml
var presetsYAML []byte

//go:embed brew/*.tmpl
var brewFS embed.FS

// brewNote is added to each script of the brew format.
const brewNote = "A RAM disk for the data folder: pit undercut --tmpfs DIR:SIZE. Keep SIZE at or below 2 GB on the standard runner."

// CINote is added to every preset.
const CINote = "For CI only. Never use these settings in production."

// Preset is one set of CI settings for a service.
type Preset struct {
	Name  string `yaml:"-"`
	Image string `yaml:"image"`
	// Tag is the default image tag. It is empty for an image with a
	// usable latest tag. --version replaces it.
	Tag   string            `yaml:"tag"`
	Args  []string          `yaml:"args"`
	Env   map[string]string `yaml:"env"`
	Tmpfs []string          `yaml:"tmpfs"`
	Notes []string          `yaml:"notes"`
	// Conf holds the lines for the config file of the service.
	Conf []string `yaml:"conf"`
	// Brew is the Homebrew form of the service (macOS). It is nil when the
	// preset has no brew format.
	Brew *Brew `yaml:"brew"`
	// Health is the Docker health check of the preset.
	Health Health `yaml:"health"`
	// Version is the version that Get got. It selects the formula version.
	Version string `yaml:"-"`
}

// Health is the Docker health check of a preset. The interval, the timeout
// and the retries are the same for each preset.
type Health struct {
	Cmd string `yaml:"cmd"` // runs in a shell in the container
	// StartPeriod and StartInterval are empty for a preset with no
	// measured gain. In the start period Docker runs the command each
	// start interval, and a failure does not count as a retry.
	StartPeriod   string `yaml:"start_period"`
	StartInterval string `yaml:"start_interval"`
}

// StartIntervalNote is the comment line of an output with a start interval.
const StartIntervalNote = "--health-start-interval needs Docker 25 or later (API 1.44). On an older Docker use --no-start-interval."

// startValues returns the start period and the start interval, or two
// empty strings when the output gets none.
func startValues(p Preset, noStartInterval bool) (string, string) {
	if noStartInterval || p.Health.StartPeriod == "" || p.Health.StartInterval == "" {
		return "", ""
	}
	return p.Health.StartPeriod, p.Health.StartInterval
}

// healthOptions returns the docker run health options of a preset.
func healthOptions(p Preset, user string, noStartInterval bool) []string {
	opts := []string{"--health-cmd", HealthCmd(p, user),
		"--health-interval", HealthInterval, "--health-timeout", HealthTimeout,
		"--health-retries", strconv.Itoa(HealthRetries)}
	if period, interval := startValues(p, noStartInterval); period != "" {
		opts = append(opts, "--health-start-period", period, "--health-start-interval", interval)
	}
	return opts
}

// The health values of every preset.
const (
	HealthInterval = "2s"
	HealthTimeout  = "5s"
	HealthRetries  = 30
)

// FormatOptions are the settings for the formats that start a container.
type FormatOptions struct {
	// Health adds the health options to the docker-args format. The
	// output then holds a shell command in quotes and needs eval.
	Health bool
	// DBUser is the PostgreSQL user; empty means postgres.
	DBUser string
	// NoStartInterval leaves out the start period and the start interval
	// (for Docker before 25).
	NoStartInterval bool
	// Password is the value of POSTGRES_PASSWORD; empty means postgres.
	// A preset with no password variable refuses a password.
	Password string
}

// HealthCmd returns the health command of a preset. For postgres, a
// non-empty user replaces the default user postgres.
func HealthCmd(p Preset, user string) string {
	if p.Name == "postgres" && user != "" && user != "postgres" {
		return strings.Replace(p.Health.Cmd, "-U postgres", "-U "+user, 1)
	}
	return p.Health.Cmd
}

// checkUser returns the PostgreSQL user, or an error for an invalid name.
func checkUser(u string) (string, error) {
	if u == "" {
		return "postgres", nil
	}
	if !dbUserRe.MatchString(u) {
		return "", fmt.Errorf("invalid db user %q", u)
	}
	return u, nil
}

// checkPassword returns an error when the preset has no password variable
// or when the password has a control character. Only postgres sets a
// password (POSTGRES_PASSWORD). An empty password is the default.
func checkPassword(p Preset, pw string) error {
	if pw == "" {
		return nil
	}
	if p.Name != "postgres" {
		return fmt.Errorf("preset %q has no password variable; --password applies to postgres only", p.Name)
	}
	for _, r := range pw {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("invalid password: a control character or a line break is not allowed")
		}
	}
	return nil
}

// startEnv returns the env of the container. A postgres user other than
// postgres adds POSTGRES_USER. A non-empty password replaces
// POSTGRES_PASSWORD.
func startEnv(p Preset, user, password string) map[string]string {
	env := map[string]string{}
	for k, v := range p.Env {
		env[k] = v
	}
	if p.Name == "postgres" && password != "" {
		env["POSTGRES_PASSWORD"] = password
	}
	if p.Name == "postgres" && user != "postgres" {
		env["POSTGRES_USER"] = user
	}
	return env
}

// Brew is the Homebrew form of a preset.
type Brew struct {
	Formula  string   `yaml:"formula"`
	Version  string   `yaml:"version"`  // the default formula version
	Template string   `yaml:"template"` // the name of the file brew/<name>.sh.tmpl
	Server   string   `yaml:"server"`   // the server program
	Notes    []string `yaml:"notes"`    // notes for macOS only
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
// With no version, the default tag of the preset (if any) is added.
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
	} else if p.Tag != "" {
		p.Image += ":" + p.Tag
	}
	p.Version = version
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

// Format renders a preset as docker-args, compose, env, services, args,
// conf or brew, with the default options.
func Format(p Preset, format string) (string, error) {
	return FormatWith(p, format, FormatOptions{})
}

// FormatWith renders a preset in a format with options. The options apply
// to the docker-args and compose formats.
func FormatWith(p Preset, format string, o FormatOptions) (string, error) {
	user, err := checkUser(o.DBUser)
	if err != nil {
		return "", err
	}
	if err := checkPassword(p, o.Password); err != nil {
		return "", err
	}
	env := startEnv(p, user, o.Password)
	switch format {
	case "args":
		parts := make([]string, 0, len(p.Args))
		for _, a := range p.Args {
			parts = append(parts, quote(a))
		}
		return strings.Join(parts, " ") + "\n", nil
	case "conf":
		if len(p.Conf) == 0 {
			return "", fmt.Errorf("preset %q has no conf format; use --format args", p.Name)
		}
		var sb strings.Builder
		for _, n := range p.Notes {
			sb.WriteString("# " + n + "\n")
		}
		for _, l := range p.Conf {
			sb.WriteString(l + "\n")
		}
		return sb.String(), nil
	case "brew":
		return formatBrew(p)
	case "docker-args":
		parts := dockerWords(p, user, env, o)
		for i, w := range parts {
			parts[i] = quote(w)
		}
		return strings.Join(parts, " ") + "\n", nil
	case "env":
		var sb strings.Builder
		for _, k := range sortedKeys(env) {
			sb.WriteString(k + "=" + env[k] + "\n")
		}
		return sb.String(), nil
	case "compose":
		svc := map[string]any{"image": p.Image}
		if len(p.Args) > 0 {
			svc["command"] = p.Args
		}
		if len(env) > 0 {
			svc["environment"] = env
		}
		if d := TmpfsDirs(p); len(d) > 0 {
			svc["tmpfs"] = d
		}
		period, interval := startValues(p, o.NoStartInterval)
		if p.Health.Cmd != "" {
			hc := map[string]any{
				"test":     []string{"CMD-SHELL", HealthCmd(p, user)},
				"interval": HealthInterval,
				"timeout":  HealthTimeout,
				"retries":  HealthRetries,
			}
			if period != "" {
				hc["start_period"] = period
				hc["start_interval"] = interval
			}
			svc["healthcheck"] = hc
		}
		data, err := yaml.Marshal(map[string]any{"services": map[string]any{p.Name: svc}})
		if err != nil {
			return "", err
		}
		var sb strings.Builder
		for _, n := range p.Notes {
			sb.WriteString("# " + n + "\n")
		}
		if period != "" {
			sb.WriteString("# " + StartIntervalNote + "\n")
		}
		sb.Write(data)
		return sb.String(), nil
	case "services":
		return Services(p, ServicesOptions{DBUser: o.DBUser, NoStartInterval: o.NoStartInterval, Password: o.Password})
	}
	return "", fmt.Errorf("unknown format %q (use docker-args, compose, env, services, args, conf or brew)", format)
}

// dockerWords returns the words after "docker run" of a preset: the options,
// the image and the server flags. The words have no shell quotes.
func dockerWords(p Preset, user string, env map[string]string, o FormatOptions) []string {
	var words []string
	for _, t := range TmpfsDirs(p) {
		words = append(words, "--tmpfs", t)
	}
	for _, k := range sortedKeys(env) {
		words = append(words, "-e", k+"="+env[k])
	}
	if o.Health && p.Health.Cmd != "" {
		words = append(words, healthOptions(p, user, o.NoStartInterval)...)
	}
	words = append(words, p.Image)
	return append(words, p.Args...)
}

// formatBrew renders the shell script of the brew format. The script
// installs the formula, writes the config lines and starts the service. It
// does not insert the no-sync library.
func formatBrew(p Preset) (string, error) {
	if p.Brew == nil {
		return "", fmt.Errorf("preset %q has no brew format; use --format args or --format conf", p.Name)
	}
	tmpl, err := template.ParseFS(brewFS, "brew/*.tmpl")
	if err != nil {
		return "", err
	}
	formula := p.Brew.Formula
	version := p.Brew.Version
	if p.Version != "" {
		version = p.Version
	}
	if version != "" {
		formula += "@" + version
	}
	notes := append(append(append([]string(nil), p.Brew.Notes...), brewNote), p.Notes...)
	data := map[string]any{
		"Name":      p.Name,
		"Formula":   formula,
		"Server":    p.Brew.Server,
		"Cli":       strings.TrimSuffix(p.Brew.Server, "-server") + "-cli",
		"ConfLines": p.Conf,
		"Notes":     notes,
	}
	var sb strings.Builder
	if err := tmpl.ExecuteTemplate(&sb, p.Brew.Template+".sh.tmpl", data); err != nil {
		return "", err
	}
	return sb.String(), nil
}
