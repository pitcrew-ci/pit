#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Start one preset of pit garage from each format that starts a container,
# and wait until Docker reports healthy:
#
#   docker-args  docker run with the output (with --health, through eval)
#   compose      docker compose up --wait with the output
#   services     docker run with the image, env, options and command of the
#                services output (as the GitHub runner starts a service)
#   conf, env    the compose output without its command and environment,
#                with the env output as env_file and the conf output mounted
#                as the config file of the server
#
# The args format is part of the docker-args output. The brew format is for
# macOS and is not part of this script. Each container is removed before the
# next format starts.
#
# Usage: scripts/preset-e2e.sh PIT PRESET [VERSION]
# The host needs Docker 25 or later, Docker Compose v2, yq (mikefarah) and
# python3. The search engines need vm.max_map_count>=262144.
set -euo pipefail

pit="$1"
preset="$2"
version="${3:-}"
limit="${PIT_E2E_TIMEOUT:-240}"
name="pit-e2e-$preset"
work="$(mktemp -d)"

args=(garage preset "$preset")
if [ -n "$version" ]; then
	args+=(--version "$version")
fi

down() {
	docker rm -f "$name" >/dev/null 2>&1 || true
	local f
	for f in compose.yml conf-compose.yml; do
		if [ -f "$work/$f" ]; then
			docker compose -f "$work/$f" -p "$name" down -v >/dev/null 2>&1 || true
		fi
	done
}

cleanup() {
	down
	rm -rf "$work"
}
trap cleanup EXIT

show() {
	echo "Health log of $1:"
	docker inspect -f '{{json .State.Health}}' "$1" || true
	docker logs --tail 80 "$1" 2>&1 || true
}

# wait_healthy LABEL: wait until the container $name is healthy.
wait_healthy() {
	local start=$SECONDS status=""
	while [ $((SECONDS - start)) -lt "$limit" ]; do
		status="$(docker inspect -f '{{.State.Status}}/{{.State.Health.Status}}' "$name")"
		case "$status" in
		running/healthy)
			echo "$1: healthy after $((SECONDS - start)) s"
			return 0
			;;
		running/starting) sleep 1 ;;
		*) break ;;
		esac
	done
	echo "$1: NOT healthy ($status)" >&2
	show "$name"
	exit 1
}

# compose_up LABEL FILE: start a compose file and wait for its healthcheck.
compose_up() {
	cat "$2"
	local start=$SECONDS
	if ! docker compose -f "$2" -p "$name" up -d --wait --wait-timeout "$limit"; then
		echo "$1: NOT healthy" >&2
		show "$(docker compose -f "$2" -p "$name" ps -aq | head -n 1)"
		exit 1
	fi
	echo "$1: healthy after $((SECONDS - start)) s"
	docker compose -f "$2" -p "$name" down -v >/dev/null
}

# docker-args: the output holds a health command in quotes, so it needs eval.
"$pit" "${args[@]}" --format docker-args --health > "$work/args.txt"
echo "+ docker run -d --name $name $(cat "$work/args.txt")"
eval "docker run -d --name $name $(cat "$work/args.txt")" > /dev/null
wait_healthy docker-args
down

# compose: up --wait waits for the healthcheck key of the output.
"$pit" "${args[@]}" --format compose > "$work/compose.yml"
compose_up compose "$work/compose.yml"

# services: start the entry as the runner does: docker create with the
# options, then the image and the command.
"$pit" "${args[@]}" --format services --no-ports > "$work/services.yml"
cat "$work/services.yml"
yq -o=json '.' "$work/services.yml" | NAME="$name" python3 -I -c '
import json, os, shlex, subprocess, sys

doc = json.load(sys.stdin)
((key, svc),) = doc["services"].items()
cmd = ["docker", "run", "-d", "--name", os.environ["NAME"]]
for k, v in (svc.get("env") or {}).items():
    cmd += ["-e", "%s=%s" % (k, v)]
cmd += shlex.split(svc.get("options") or "")
cmd.append(svc["image"])
cmd += shlex.split(svc.get("command") or "")
print("+", " ".join(shlex.quote(c) for c in cmd), flush=True)
subprocess.run(cmd, check=True, stdout=subprocess.DEVNULL)
'
wait_healthy services
down

# conf and env: the path of the config file in the image, and the command
# that makes the server read it (empty: the image reads the path itself).
case "$preset" in
postgres)
	path=/etc/postgresql/postgresql.conf
	command="postgres -c config_file=$path"
	;;
mysql | mariadb)
	path=/etc/mysql/conf.d/pit.cnf
	command=""
	;;
redis)
	path=/usr/local/etc/redis/redis.conf
	command="redis-server $path"
	;;
valkey)
	path=/usr/local/etc/valkey/valkey.conf
	command="valkey-server $path"
	;;
mongodb)
	path=/etc/mongo/mongod.conf
	command="--config $path"
	;;
elasticsearch)
	path=/usr/share/elasticsearch/config/elasticsearch.yml
	command=""
	;;
opensearch)
	path=/usr/share/opensearch/config/opensearch.yml
	command=""
	;;
*)
	echo "No config file path for preset $preset" >&2
	exit 1
	;;
esac
"$pit" "${args[@]}" --format conf > "$work/pit.conf"
chmod 0644 "$work/pit.conf"
echo "conf:"
cat "$work/pit.conf"
# A key with a dot is a server setting (for example discovery.type). The
# conf file must hold it, so the env file does not.
"$pit" "${args[@]}" --format env | { grep -v '^[^=]*\.[^=]*=' || true; } > "$work/env.txt"
echo "env:"
cat "$work/env.txt"
VOL="./pit.conf:$path:ro" yq '
	.services[] |= (
		del(.command) | del(.environment) |
		.env_file = ["env.txt"] |
		.volumes = [strenv(VOL)]
	)
' "$work/compose.yml" > "$work/conf-compose.yml"
if [ -n "$command" ]; then
	CMD="$command" yq -i '.services[].command = (strenv(CMD) | split(" "))' "$work/conf-compose.yml"
fi
compose_up conf "$work/conf-compose.yml"
