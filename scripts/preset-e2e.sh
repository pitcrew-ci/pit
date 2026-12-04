#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Start one preset of pit garage from the docker-args format (with --health)
# and from the compose format. Wait until Docker reports healthy. Each
# container is removed before the next format starts.
#
# Usage: scripts/preset-e2e.sh PIT PRESET [VERSION]
# The host needs Docker 25 or later and Docker Compose v2. The search
# engines need vm.max_map_count>=262144.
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

cleanup() {
	docker rm -f "$name" >/dev/null 2>&1 || true
	if [ -f "$work/compose.yml" ]; then
		docker compose -f "$work/compose.yml" -p "$name" down -v >/dev/null 2>&1 || true
	fi
	rm -rf "$work"
}
trap cleanup EXIT

show() {
	echo "Health log of $1:"
	docker inspect -f '{{json .State.Health}}' "$1" || true
	docker logs --tail 80 "$1" 2>&1 || true
}

# docker-args: the output holds a health command in quotes, so it needs eval.
"$pit" "${args[@]}" --format docker-args --health > "$work/args.txt"
echo "+ docker run -d --name $name $(cat "$work/args.txt")"
eval "docker run -d --name $name $(cat "$work/args.txt")" > /dev/null
start=$SECONDS
status=""
while [ $((SECONDS - start)) -lt "$limit" ]; do
	status="$(docker inspect -f '{{.State.Status}}/{{.State.Health.Status}}' "$name")"
	case "$status" in
	running/healthy)
		echo "docker-args: healthy after $((SECONDS - start)) s"
		break
		;;
	running/starting) sleep 1 ;;
	*) break ;;
	esac
done
if [ "$status" != "running/healthy" ]; then
	echo "docker-args: NOT healthy ($status)" >&2
	show "$name"
	exit 1
fi
docker rm -f "$name" > /dev/null

# compose: up --wait waits for the healthcheck key of the output.
"$pit" "${args[@]}" --format compose > "$work/compose.yml"
cat "$work/compose.yml"
start=$SECONDS
if ! docker compose -f "$work/compose.yml" -p "$name" up -d --wait --wait-timeout "$limit"; then
	echo "compose: NOT healthy" >&2
	show "$(docker compose -f "$work/compose.yml" -p "$name" ps -aq | head -n 1)"
	exit 1
fi
echo "compose: healthy after $((SECONDS - start)) s"
