# Changelog

## 0.4.6

### Features

- `pit garage start postgres:19`: starts a PostgreSQL container with the
  garage preset in the background, so the image pull and the server start run
  during the next steps. `--wait` waits until the database is healthy, and
  `--stop` removes the container. In bench run 51311157344, with a prototype
  of this command, the job time was 53 % shorter than with a default `services:` entry (medians, PostgreSQL 19,
  `ubuntu-26.04`, x64 and arm). Only `postgres` is supported, because MySQL
  showed no clear gain over a start in a later step.

## 0.4.5

### Features

- `pit garage preset --password VALUE`: sets `POSTGRES_PASSWORD` of the
  postgres preset in the formats `services`, `compose`, `env` and
  `docker-args`. The default stays `postgres`, so the output does not change
  without the option. Before, a user who layered the compose output over a
  compose file lost the password of that file. The other presets have no password
  variable: for them, `--password` is an error.

### Fixes

- Docs and help of `pit undercut exec --seccomp` in root mode: use
  `sudo --preserve-env=LIST`. On Ubuntu 26.04, `sudo` is sudo-rs, and sudo-rs
  ignores `sudo -E`, so the pit variables did not get to the command.

### Build

- CI and release use the latest actions, GoReleaser v2.20.5, and the
  runners `ubuntu-26.04` and `macos-26`.

## 0.4.4

### Features

- Homebrew: each release writes the cask `pit` to the tap
  `pitcrew-ci/homebrew-tap`. Install it with
  `brew install --cask pitcrew-ci/tap/pit` on macOS and Linux. The cask
  removes the macOS quarantine attribute from the binary. The release check
  installs the cask on `macos-15` and `ubuntu-24.04`.

## 0.4.3

### Fixes

- `pit undercut exec --seccomp`: when the kernel refuses the filter after pit
  set `NO_NEW_PRIVS`, the flag stays set. The `skipped` result now says
  `NO_NEW_PRIVS is set: set-user-ID programs fail`. Before, the result did
  not tell the state of the flag.
- `pit undercut --revert`: matrix legs of one run have the same job id. On a
  persistent runner, a later leg could clear an npm variable that it set
  itself, with the manifest entry of an earlier leg. Now
  `pit undercut --npm-env quiet` also writes a random token to
  `PIT_NPM_ENV_TOKEN` in `GITHUB_ENV`, and each manifest entry holds it.
  Revert acts only on an entry with the token of its own job. pit drops an
  entry of an older pit version, which has no token.

## 0.4.2

### Features

- `pit undercut --npm-env quiet` sets `NPM_CONFIG_AUDIT`, `NPM_CONFIG_FUND`,
  `NPM_CONFIG_UPDATE_NOTIFIER` and `NPM_CONFIG_PROGRESS` to `false` for the
  later steps. It is opt-in: the default is `off`, and then pit writes
  nothing. A variable that the job sets already keeps its value. pit ignores
  the letter case of the name, and an empty value counts as not set. The
  result for that variable is `skipped`, and `--strict` does not fail on it.
  An environment variable is stronger than the `.npmrc` file of the project.
  A project with `audit=true` in `.npmrc` loses that setting. Use
  `--npm-env off` for such a project. The bench measured it in run
  47377255656 on `ubuntu-24.04` (n = 15). The cold `npm ci` took 78 % less
  time for helmet and 28 % less time for nest. The warm `npm ci` took 13.6 %
  less time for helmet and 6.6 % less time for nest. pnpm and yarn are not
  measured. A direct `npm audit` still runs. The bench found the same content
  in the report, and the order of the entries can differ (diagnosis run
  47391874365).
- `pit undercut --revert` clears each npm variable that pit set, when the
  variable still has the value `false`. In GitHub Actions, pit writes an empty
  value to `GITHUB_ENV`, and npm ignores an empty value. Elsewhere, pit prints
  `unset` lines: use `eval "$(pit undercut --revert)"`. In GitHub Actions, revert
  acts only on entries of the same job, so a value that a later job sets itself
  stays.

## 0.4.1

### Features

- `pit undercut --seccomp file` writes the profile file
  `seccomp-nosync.json`. It is a copy of the Docker default seccomp profile.
  In it, `fsync`, `fdatasync`, `syncfs`, `sync`, `sync_file_range` and `msync`
  return 0 with no work. Use it with
  `docker run --security-opt seccomp=$PIT_SECCOMP_PROFILE`. Only containers
  that a step starts get it. `services:` containers do not. The bench
  measured containers on `ubuntu-24.04` and `ubuntu-24.04-arm` with Docker
  28.0.4 (bench runs 47286913485, 47293266165 and 47308322077). Postgres with
  pgbench gave +37 % tps on x64 and +84 % on arm. Sqlite3 on musl took 81 % and
  90 % less time. A static Go program with 2,000 `fsync` calls took 99 % less
  time. Data that a sync call would flush is not safe on a crash. Use it only
  on throwaway CI machines.
- `pit undercut exec --seccomp -- COMMAND` runs COMMAND and its children under
  a seccomp filter with the same six calls. It needs the permit from
  `pit undercut --seccomp file`. The bench measured a Go prototype of the same
  filter in run 47412630087 (n = 15). The 2,000 `fsync` calls in `go test` took 122 ms in place of
  425 ms on `ubuntu-24.04` (-71 %). They took 151 ms in place of 1081 ms on
  `ubuntu-24.04-arm` (-86 %). `go build` and `npm ci` changed by -2.9 % to
  +0.8 %, which the run cannot tell from noise. In the mode `no_new_privs`,
  `sudo` fails. Run as root to keep `sudo`.

## 0.4.0

### Features

- `pit undercut stable-mtime [DIR]` sets a stable modification time on each
  file of a checkout, so that `go test` uses its cache after a new checkout.
  The default mode `--time blob` makes the time from the git blob id of the
  file. The mode `--time fixed` gives each file the same time and can make
  `go test` report an old result when a test data file changes and keeps its
  size. The command is opt-in. Measured on `ubuntu-24.04` with a warm
  `GOCACHE`: `go test ./...` of cli/cli -87 %, of gotify/server -61 %. The
  command took 35 to 45 ms, and `git status` showed no change.
- `pit garage prepull IMAGE...` and `pit garage prepull --compose FILE` pull
  container images in a background process and return at once. A later
  `docker compose up` or `docker run` waits for the same layers. A failed
  pull does not fail the job. `pit garage prepull --wait` prints one result
  line for each image. The command is opt-in. Measured on `ubuntu-24.04`
  with two stacks: the total time of the install step plus
  `docker compose up --wait` fell by 24 % and by 13 %. A `services:` entry
  gets no gain.

## 0.3.2

### Fixes

- `pit garage preset postgres`: the health command is
  `pg_isready -U USER -h 127.0.0.1` in every format. The socket form can report
  "healthy" before the final server runs. In bench run 47308322077 on
  `ubuntu-24.04-arm` with a 200 ms probe, 56 of 60 first queries after
  "healthy" were refused with the socket form, and 0 of 60 with TCP.
- `pit garage preset elasticsearch`: the image has the default tag `8.19.26`.
  `docker.elastic.co` has no `latest` tag, so the image without a tag did not
  pull. `--version` replaces the default tag.
- The `docker-args`, `compose` and `env` formats have the variables that the
  image needs to start. Before, only the `services` format had them
  (`POSTGRES_PASSWORD`, the empty root password of mysql and mariadb,
  `xpack.security.enabled=false`, `DISABLE_SECURITY_PLUGIN`).
- The `conf` format of elasticsearch and opensearch has the security setting
  that the env has (`xpack.security.enabled: false`,
  `plugins.security.disabled: true`). The `conf` format of opensearch no
  longer has `ingest.geoip.downloader.enabled`. OpenSearch 2.19 refuses that
  setting.
- `pit garage apply postgres` waits after a restart with
  `pg_isready -h 127.0.0.1` (TCP), as the health check does.

### Features

- The `compose` format has a `healthcheck` key. The new flag `--health` adds the
  health options to the `docker-args` format (use `eval`).
- Health start period and start interval: postgres, redis and valkey 60s and
  200ms, mongodb 60s and 500ms, mysql and mariadb 120s and 500ms.
  elasticsearch and opensearch get none. The `services`, `compose` and
  `docker-args --health` formats have them. They need Docker 25 or later
  (API 1.44). `--no-start-interval` removes them.
- Measured gain in a real job with `services:` (bench run 47308322077, wait
  time of the "Initialize containers" step): mongodb -66 % to -68 %, mysql on x64
  -58 %, postgres, redis and valkey 0 %. The runner reads the health status
  after about 2 s, 6 s, 14 s and 30 s, so a service that is healthy before the
  first read gets no gain. A container that never becomes healthy fails after
  the start period plus about 60 s.
- `--db-user` applies to the `services`, `compose`, `docker-args` and `env`
  formats.
- `pit telemetry`: the doctor finding `docker_api_old` (INFO) reports a Docker
  server older than 25.0 (API 1.44). The hint is `--no-start-interval`.

### CI

- The `garage-e2e` job starts each preset from the `docker-args`, `compose`,
  `services` and `conf` formats on `ubuntu-24.04` and `ubuntu-24.04-arm` and
  waits for "healthy". The `conf` check mounts the config file and uses the
  `env` format as the env file. The `release-smoke` workflow runs the same
  check with the released binary, for releases from 0.3.2.
