// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"regexp"
	"strings"
)

var (
	privilegedRe  = regexp.MustCompile(`(^|\s)--privileged(\s|=|$)`)
	dockerRunRe   = regexp.MustCompile(`\bdocker\s+(container\s+)?(run|create)\b`)
	dockerRunOnly = regexp.MustCompile(`\bdocker\s+(container\s+)?run\b`)
)

var dindRe = regexp.MustCompile(`(^|[/:._-])dind($|[:._-])`)

const dockerSock = "/var/run/docker.sock"

var rulePrivileged = Rule{
	ID: "PIT001", Name: "privileged-container", Level: LevelWarning,
	Short: "A privileged container gives the job root access to the runner.",
	Help: "The level is error for a public repository when the runner is self-hosted or not known. It is warning in other cases. " +
		"Remove --privileged, or use a rootless tool.",
}

var ruleDockerSocket = Rule{
	ID: "PIT002", Name: "docker-socket", Level: LevelWarning,
	Short: "The Docker socket gives the job root access to the runner.",
	Help: "The level is error for a public repository when the runner is self-hosted or not known. It is warning in other cases. " +
		"Do not mount /var/run/docker.sock. Use a service container or a rootless build.",
}

var hostedLabelRe = regexp.MustCompile(`^(ubuntu|windows|macos)-[a-z0-9._-]+$`)

// hostedOnly tells if all runner labels of the job are GitHub-hosted labels.
// A self-hosted label, a group, an expression and a missing runs-on are not.
func hostedOnly(j Job) bool {
	if len(j.RunsOn) == 0 {
		return false
	}
	for _, l := range j.RunsOn {
		if !hostedLabelRe.MatchString(strings.ToLower(l)) {
			return false
		}
	}
	return true
}

// jobLevel gives error for a public repository when the runner is
// self-hosted or not known. A GitHub-hosted runner gives root to the job
// already, so the level is warning there. A private repository gives warning.
func jobLevel(cfg Config, j Job) string {
	if cfg.Public && !hostedOnly(j) {
		return LevelError
	}
	return LevelWarning
}

func hostedNote(j Job) string {
	if hostedOnly(j) {
		return " The runner is GitHub-hosted, so the job has root on the runner already."
	}
	return ""
}

// containers returns the job container and the service containers with the
// key path that names each one.
func containers(j Job) (cs []Container, keys []string) {
	if j.Container != nil {
		cs = append(cs, *j.Container)
		keys = append(keys, "container")
	}
	for _, s := range j.Services {
		cs = append(cs, s)
		keys = append(keys, "services."+s.Name)
	}
	return cs, keys
}

func checkPrivileged(ws []Workflow, cfg Config) []Finding {
	const msg = "A privileged container gives the job root access to the runner."
	var out []Finding
	for _, w := range ws {
		for _, j := range w.Jobs {
			lvl := jobLevel(cfg, j)
			note := hostedNote(j)
			cs, keys := containers(j)
			for i, c := range cs {
				if privilegedRe.MatchString(c.Options.Value) {
					out = append(out, mk(rulePrivileged, lvl, w, j.ID, c.Options.Pos, msg+" The key "+keys[i]+".options has --privileged."+note))
				}
				if dindRe.MatchString(strings.ToLower(c.Image.Value)) {
					out = append(out, mk(rulePrivileged, lvl, w, j.ID, c.Image.Pos, msg+" The key "+keys[i]+".image is a Docker-in-Docker image."+note))
				}
			}
			for _, s := range j.Steps {
				if s.Run == nil {
					continue
				}
				for _, l := range runLines(*s.Run) {
					if strings.HasPrefix(strings.TrimSpace(l.Text), "#") {
						continue
					}
					if dockerRunRe.MatchString(l.Text) && privilegedRe.MatchString(l.Text) {
						out = append(out, mk(rulePrivileged, lvl, w, j.ID, l.Pos, msg+" A run line starts a container with --privileged."+note))
					}
				}
			}
		}
	}
	return out
}

func checkDockerSocket(ws []Workflow, cfg Config) []Finding {
	const msg = "The Docker socket gives the job root access to the runner."
	var out []Finding
	for _, w := range ws {
		for _, j := range w.Jobs {
			lvl := jobLevel(cfg, j)
			note := hostedNote(j)
			cs, keys := containers(j)
			for i, c := range cs {
				for _, v := range c.Volumes {
					if containsFold(v.Value, dockerSock) {
						out = append(out, mk(ruleDockerSocket, lvl, w, j.ID, v.Pos, msg+" The key "+keys[i]+".volumes mounts it."+note))
					}
				}
				if containsFold(c.Options.Value, dockerSock) {
					out = append(out, mk(ruleDockerSocket, lvl, w, j.ID, c.Options.Pos, msg+" The key "+keys[i]+".options mounts it."+note))
				}
			}
			for _, s := range j.Steps {
				if s.Run == nil {
					continue
				}
				for _, l := range runLines(*s.Run) {
					if strings.HasPrefix(strings.TrimSpace(l.Text), "#") {
						continue
					}
					if dockerRunOnly.MatchString(l.Text) && containsFold(l.Text, dockerSock) {
						out = append(out, mk(ruleDockerSocket, lvl, w, j.ID, l.Pos, msg+" A run line mounts it in a container."+note))
					}
				}
			}
		}
	}
	return out
}
