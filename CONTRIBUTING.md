# Contributing

## macOS checks in CI

A pull request runs one macOS job: `macos-e2e` on `macos-15`. It runs pit on a
real runner. The Linux jobs run the unit tests and the lint. A push to `main`,
a manual run (`workflow_dispatch`) and the workflow `release-smoke` run all
macOS jobs: `test` (`macos-15`, `macos-15-intel`), `macos-e2e` (`macos-15`,
`macos-26`, `macos-15-intel`) and `macos-garage` (5 presets). The Go unit tests
on macOS run after the merge. To run them on a pull request, start the
workflow by hand on the branch.

## Release chain

A change in a tool reaches the users in a fixed order. Do each step after the
step before it is done. Do not skip a step.

1. Release the tool (libnosync or runner-probe) in its own repository.
2. Run `bash scripts/bump-pin.sh libnosync vX.Y.Z` or
   `bash scripts/bump-pin.sh probe vX.Y.Z` in pit. The script sets the tag in
   `internal/fetch/versions.go`, runs `scripts/gen-sums.sh`, and checks that
   `internal/fetch/sums.go` has an entry for each asset.
3. Open the pit PR with the result. Merge it after CI passes. Then release pit.
4. Wait for the workflow `release-smoke` of the pit release. It downloads the
   released pit archive and runs it on real runners and with real services.
   You can also start it by hand with the input `version` (x.y.z). Go on only
   when it passes.
5. Open the PR in `pitcrew-ci/action`. Change these 5 files:
   - `action.yml` (the default of the input for the pit version)
   - `src/version.ts`
   - `README.md`
   - `.github/workflows/ci.yml`
   - `dist/` (rebuild it)

   Then release the action.
6. Move the tag `v0` of the action to the new release.
