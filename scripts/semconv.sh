#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
IMAGE="otel/weaver:v0.29.0"

docker_user="$(id -u):$(id -g)"
if docker info --format '{{.SecurityOptions}}' 2>/dev/null | grep -q rootless; then
  docker_user="0:0"
fi

run_weaver() {
  docker run --rm \
    -u "${docker_user}" \
    -v "${REPO_ROOT}:/repo" \
    -w /repo \
    "${IMAGE}" \
    "$@"
}

cmd="${1:-}"
case "${cmd}" in
  check)
    run_weaver registry check -r /repo/model/registry
    ;;
  generate)
    run_weaver registry check -r /repo/model/registry
    mkdir -p "${REPO_ROOT}/internal/semconv" "${REPO_ROOT}/docs"
    run_weaver registry generate \
      -r /repo/model/registry \
      -t /repo/templates \
      go /repo/internal/semconv
    run_weaver registry generate \
      -r /repo/model/registry \
      -t /repo/templates \
      markdown /repo/docs
    ;;
  *)
    echo "usage: $0 {check|generate}" >&2
    exit 2
    ;;
esac
