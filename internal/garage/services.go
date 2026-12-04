// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// LabelKey is the container label that pit garage sets in a services entry.
// The apply command uses it to find the container.
const LabelKey = "pit.garage"

// DefaultTmpfsSize is the tmpfs size in a services entry when no flag is set.
const DefaultTmpfsSize = "1g"

var tmpfsSizeRe = regexp.MustCompile(`^[1-9][0-9]*[kKmMgG]?$`)

// ServicesOptions are the settings for the services format.
type ServicesOptions struct {
	TmpfsSize string // for example 1g; empty means DefaultTmpfsSize
	NoTmpfs   bool   // do not add --tmpfs
	HostPort  int    // host port; 0 means the port of the container
	NoPorts   bool   // leave out ports
	DBUser    string // PostgreSQL user; empty means postgres
	// NoCommand leaves out the command key. GitHub Enterprise Server has
	// no command key (to check). Then the server flags need pit garage apply.
	NoCommand bool
}

var dbUserRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

// serviceSpec holds the facts that a services entry needs and that the
// preset file does not hold.
type serviceSpec struct {
	Port   int
	Health string            // docker health command
	Env    map[string]string // extra env that the image needs to start
	// Apply is true when pit garage apply supports the service.
	Apply bool
}

var serviceSpecs = map[string]serviceSpec{
	"postgres": {Port: 5432, Health: "pg_isready -U postgres",
		Env: map[string]string{"POSTGRES_PASSWORD": "postgres"}, Apply: true},
	"mysql": {Port: 3306, Health: "mysqladmin ping -h 127.0.0.1 --silent",
		Env: map[string]string{"MYSQL_ALLOW_EMPTY_PASSWORD": "yes"}, Apply: true},
	"mariadb": {Port: 3306, Health: "healthcheck.sh --connect --innodb_initialized",
		Env: map[string]string{"MARIADB_ALLOW_EMPTY_ROOT_PASSWORD": "1"}, Apply: true},
	"redis":   {Port: 6379, Health: "redis-cli ping", Apply: true},
	"valkey":  {Port: 6379, Health: "valkey-cli ping", Apply: true},
	"mongodb": {Port: 27017, Health: "mongosh --quiet --eval 'db.hello().ok'"},
	"elasticsearch": {Port: 9200, Health: "curl -fs http://localhost:9200/_cluster/health",
		Env: map[string]string{"xpack.security.enabled": "false"}},
	"opensearch": {Port: 9200, Health: "curl -fs http://localhost:9200/_cluster/health",
		Env: map[string]string{"DISABLE_SECURITY_PLUGIN": "true", "DISABLE_INSTALL_DEMO_CONFIG": "true"}},
}

// SupportsApply reports whether pit garage apply handles the preset.
func SupportsApply(name string) bool { return serviceSpecs[name].Apply }

func imageTag(image string) string {
	i := strings.LastIndex(image, ":")
	if i < 0 || strings.Contains(image[i:], "/") {
		return ""
	}
	return image[i+1:]
}

// TmpfsDirs returns the tmpfs folders of a preset. Every format uses it.
// The PostgreSQL images declare a VOLUME at the data path. Up to 17 it is
// /var/lib/postgresql/data. A tmpfs on the parent folder would be hidden
// by that volume. From 18 on the data is in a versioned folder below
// /var/lib/postgresql, and that folder is the volume. A tag with no
// leading number (none, latest, alpine) means the latest image, which is 18.
func TmpfsDirs(p Preset) []string {
	if p.Name != "postgres" {
		return p.Tmpfs
	}
	digits := imageTag(p.Image)
	n := 0
	for n < len(digits) && digits[n] >= '0' && digits[n] <= '9' {
		n++
	}
	if n > 0 {
		if major, err := strconv.Atoi(digits[:n]); err == nil && major < 18 {
			return p.Tmpfs
		}
	}
	return []string{"/var/lib/postgresql"}
}

func scalar(s string) (string, error) {
	b, err := yaml.Marshal(s)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\n"), nil
}

func optArg(s string) string {
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}

// Services renders a preset as a services: entry for a GitHub workflow.
// GitHub.com documents command and entrypoint keys for a services entry.
// The command key holds the server flags of the preset. With NoCommand the
// entry holds env and options only. A comment names the flags that then
// need pit garage apply.
func Services(p Preset, o ServicesOptions) (string, error) {
	spec, ok := serviceSpecs[p.Name]
	if !ok {
		return "", fmt.Errorf("no services format for preset %q", p.Name)
	}
	size := o.TmpfsSize
	if size == "" {
		size = DefaultTmpfsSize
	}
	if !tmpfsSizeRe.MatchString(size) {
		return "", fmt.Errorf("invalid tmpfs size %q (use a number with k, m or g, for example 1g)", size)
	}
	user := o.DBUser
	if user == "" {
		user = "postgres"
	}
	if !dbUserRe.MatchString(user) {
		return "", fmt.Errorf("invalid db user %q", o.DBUser)
	}
	if o.HostPort < 0 || o.HostPort > 65535 {
		return "", fmt.Errorf("invalid host port %d", o.HostPort)
	}
	health := spec.Health
	if p.Name == "postgres" {
		health = "pg_isready -U " + user
	}
	var sb strings.Builder
	for _, n := range p.Notes {
		sb.WriteString("# " + n + "\n")
	}
	if len(p.Args) > 0 && !o.NoCommand {
		sb.WriteString("# The command key needs GitHub.com. On GitHub Enterprise Server use --no-command.\n")
	}
	if len(p.Args) > 0 && o.NoCommand {
		sb.WriteString("# This entry has no command key. These server flags are not in the entry:\n")
		sb.WriteString("#   " + strings.Join(argSettings(p.Args), " ") + "\n")
		if spec.Apply {
			sb.WriteString("# After the container starts, run: pit garage apply " + p.Name + "\n")
		} else {
			sb.WriteString("# pit garage apply does not support " + p.Name + ". Use the docker-args or compose format.\n")
		}
	}
	env := map[string]string{}
	for k, v := range p.Env {
		env[k] = v
	}
	for k, v := range spec.Env {
		env[k] = v
	}
	if p.Name == "postgres" && user != "postgres" {
		env["POSTGRES_USER"] = user
	}
	img, err := scalar(p.Image)
	if err != nil {
		return "", err
	}
	sb.WriteString("services:\n  " + p.Name + ":\n    image: " + img + "\n")
	if len(p.Args) > 0 && !o.NoCommand {
		var words []string
		for _, a := range p.Args {
			if a == "" || strings.ContainsAny(a, " \t") {
				a = `"` + a + `"`
			}
			words = append(words, a)
		}
		cs, err := scalar(strings.Join(words, " "))
		if err != nil {
			return "", err
		}
		sb.WriteString("    command: " + cs + "\n")
	}
	if len(env) > 0 {
		sb.WriteString("    env:\n")
		for _, k := range sortedKeys(env) {
			ks, err := scalar(k)
			if err != nil {
				return "", err
			}
			vs, err := scalar(env[k])
			if err != nil {
				return "", err
			}
			sb.WriteString("      " + ks + ": " + vs + "\n")
		}
	}
	if !o.NoPorts {
		host := o.HostPort
		if host == 0 {
			host = spec.Port
		}
		sb.WriteString(fmt.Sprintf("    ports:\n      - \"%d:%d\"\n", host, spec.Port))
	}
	var opts []string
	if !o.NoTmpfs {
		for _, d := range TmpfsDirs(p) {
			opts = append(opts, "--tmpfs "+d+":rw,size="+size)
		}
	}
	opts = append(opts,
		"--health-cmd "+optArg(health),
		"--health-interval 2s", "--health-timeout 5s", "--health-retries 30",
		"--label "+LabelKey+"="+p.Name)
	line, err := scalar(strings.Join(opts, " "))
	if err != nil {
		return "", err
	}
	sb.WriteString("    options: " + line + "\n")
	return sb.String(), nil
}

// argSettings turns server arguments into readable name=value words.
func argSettings(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-c" && i+1 < len(args) {
			out = append(out, args[i+1])
			i++
			continue
		}
		if strings.HasPrefix(a, "--") && !strings.Contains(a, "=") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			out = append(out, a+"="+quote(args[i+1]))
			i++
			continue
		}
		out = append(out, a)
	}
	return out
}
