#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Move a pinned tool release in pit.
#
#   scripts/bump-pin.sh libnosync|probe vX.Y.Z
#
# The script sets the tag in internal/fetch/versions.go, runs
# scripts/gen-sums.sh, and checks that internal/fetch/sums.go has an entry for
# each expected asset of the release. Then it prints the next steps for the
# action repository. GEN_SUMS_BASE is passed to gen-sums.sh (for tests).

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSIONS="${REPO_ROOT}/internal/fetch/versions.go"
SUMS="${REPO_ROOT}/internal/fetch/sums.go"

usage() {
  echo "usage: scripts/bump-pin.sh libnosync|probe vX.Y.Z" >&2
  exit 2
}

[ "$#" -eq 2 ] || usage
tool="$1"
tag="$2"

# The constant in versions.go, the release repository, and the assets of one release.
case "${tool}" in
  libnosync)
    const="LibnosyncTag"
    repo="libnosync"
    assets="libnosync-glibc-aarch64.so libnosync-glibc-x86_64.so libnosync-musl-aarch64.so libnosync-musl-x86_64.so"
    ;;
  probe)
    const="ProbeTag"
    repo="runner-probe"
    assets="compare.py probe.sh"
    ;;
  *) usage ;;
esac

if ! [[ "${tag}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "bump-pin: the tag must look like vX.Y.Z, got: ${tag}" >&2
  exit 2
fi

if ! grep -Eq "^[[:space:]]*${const} = \"v[^\"]*\"$" "${VERSIONS}"; then
  echo "bump-pin: no ${const} line in ${VERSIONS}" >&2
  exit 1
fi

tmp="$(mktemp)"
trap 'rm -f "${tmp}"' EXIT
sed "s/^\([[:space:]]*${const} = \)\"v[^\"]*\"$/\1\"${tag}\"/" "${VERSIONS}" > "${tmp}"
cat "${tmp}" > "${VERSIONS}"
if ! grep -Eq "^[[:space:]]*${const} = \"${tag}\"$" "${VERSIONS}"; then
  echo "bump-pin: cannot set ${const} to ${tag}" >&2
  exit 1
fi
echo "bump-pin: ${const} is ${tag}"

bash "${REPO_ROOT}/scripts/gen-sums.sh"

missing=0
for asset in ${assets}; do
  if ! grep -Eq "\"${repo}/${tag}/${asset}\": +\"[0-9a-f]{64}\"," "${SUMS}"; then
    echo "bump-pin: sums.go has no entry for ${repo}/${tag}/${asset}" >&2
    missing=1
  fi
done
if [ "${missing}" -ne 0 ]; then
  echo "bump-pin: the release ${repo} ${tag} lacks an expected asset, or the asset list in this script is old" >&2
  exit 1
fi
echo "bump-pin: sums.go has all ${repo} ${tag} assets"

cat <<NEXT

Next steps:
1. Review the change: git diff internal/fetch
2. Run the tests: go test ./...
3. Commit, open the pit PR, merge it, and release pit (a new tag vX.Y.Z).
4. Wait for the release-smoke workflow of the pit release. It must pass.
5. In the repository pitcrew-ci/action, change these 5 files to the new pit version:
   - action.yml (the default of the input version)
   - src/version.ts
   - README.md
   - .github/workflows/ci.yml
   - dist/ (rebuild it with the build command of that repository)
6. Open the action PR, merge it, and release the action.
7. Move the tag v0 of the action to the new release.
See CONTRIBUTING.md, section "Release chain".
NEXT
