// SPDX-License-Identifier: Apache-2.0

package stewards

import "regexp"

var (
	privilegedRe  = regexp.MustCompile(`(^|\s)--privileged(\s|=|$)`)
	dockerRunRe   = regexp.MustCompile(`\bdocker\s+(container\s+)?(run|create)\b`)
	dockerRunOnly = regexp.MustCompile(`\bdocker\s+(container\s+)?run\b`)
)

const dockerSock = "/var/run/docker.sock"

var rulePrivileged = Rule{
	ID: "PIT001", Name: "privileged-container", Level: LevelWarning,
	Short: "A privileged container gives the job root access to the runner.",
	Help: "The level is error for a public repository and warning for a private repository. " +
		"Remove --privileged, or use a rootless tool.",
}

var ruleDockerSocket = Rule{
	ID: "PIT002", Name: "docker-socket", Level: LevelWarning,
	Short: "The Docker socket gives the job root access to the runner.",
	Help: "The level is error for a public repository and warning for a private repository. " +
		"Do not mount /var/run/docker.sock. Use a service container or a rootless build.",
}

func visLevel(cfg Config) string {
	if cfg.Public {
		return LevelError
	}
	return LevelWarning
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
	lvl := visLevel(cfg)
	var out []Finding
	for _, w := range ws {
		for _, j := range w.Jobs {
			cs, keys := containers(j)
			for i, c := range cs {
				if privilegedRe.MatchString(c.Options.Value) {
					out = append(out, mk(rulePrivileged, lvl, w, j.ID, c.Options.Pos, msg+" The key "+keys[i]+".options has --privileged."))
				}
				if containsFold(c.Image.Value, "dind") {
					out = append(out, mk(rulePrivileged, lvl, w, j.ID, c.Image.Pos, msg+" The key "+keys[i]+".image is a Docker-in-Docker image."))
				}
			}
			for _, s := range j.Steps {
				if s.Run == nil {
					continue
				}
				for _, l := range runLines(*s.Run) {
					if dockerRunRe.MatchString(l.Text) && privilegedRe.MatchString(l.Text) {
						out = append(out, mk(rulePrivileged, lvl, w, j.ID, l.Pos, msg+" A run line starts a container with --privileged."))
					}
				}
			}
		}
	}
	return out
}

func checkDockerSocket(ws []Workflow, cfg Config) []Finding {
	const msg = "The Docker socket gives the job root access to the runner."
	lvl := visLevel(cfg)
	var out []Finding
	for _, w := range ws {
		for _, j := range w.Jobs {
			cs, keys := containers(j)
			for i, c := range cs {
				for _, v := range c.Volumes {
					if containsFold(v.Value, dockerSock) {
						out = append(out, mk(ruleDockerSocket, lvl, w, j.ID, v.Pos, msg+" The key "+keys[i]+".volumes mounts it."))
					}
				}
				if containsFold(c.Options.Value, dockerSock) {
					out = append(out, mk(ruleDockerSocket, lvl, w, j.ID, c.Options.Pos, msg+" The key "+keys[i]+".options mounts it."))
				}
			}
			for _, s := range j.Steps {
				if s.Run == nil {
					continue
				}
				for _, l := range runLines(*s.Run) {
					if dockerRunOnly.MatchString(l.Text) && containsFold(l.Text, dockerSock) {
						out = append(out, mk(ruleDockerSocket, lvl, w, j.ID, l.Pos, msg+" A run line mounts it in a container."))
					}
				}
			}
		}
	}
	return out
}
