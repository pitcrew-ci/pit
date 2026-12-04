# pit v0.4.0: stable-mtime and prepull Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship `pit undercut stable-mtime` and `pit garage prepull` in pit 0.4.0, then the action inputs `stable-mtime` and `prepull`.

**Architecture:** Each feature is one pure package file (`internal/undercut`, `internal/garage`) with injected side effects, and one thin cobra command in `internal/cli`. `stable-mtime` walks the folder and sets file times from one `git ls-files -s -z` call. `prepull` starts `pit` again as a detached worker process that runs `docker pull` for each image and writes state files to the results folder. The action only adds two inputs and two command lines.

**Tech Stack:** Go 1.27 (cobra, `golang.org/x/sys/unix`), Bash for the end-to-end script, TypeScript with vitest for the action.

**Spec:** `docs/superpowers/specs/2026-12-04-x3-keep-integration-design.md`, sections 3.1 (item 1), 4.2 (item 8), 8, 10 and "Coordinator rulings". The measured prototypes are in the bench repository: `experiments/keep-checks/mtime-blob.py`, `k1-stable-mtime.sh`, `k8-prepull.sh`, `k8-prepull-check.sh` (local copy: `/srv/work/pitcrew-bench-x4`).

## Global Constraints

- Scope: items 1 and 8 only. igzip (K2), preinit (K7) and the npm quiet variables (K5) are not in 0.4.0. Do not change the spec file.
- Repositories: tasks 1 to 6 are in `pitcrew-ci/pit`. Tasks 7 and 8 are in `pitcrew-ci/action`. Tasks 7 and 8 come last. Task 8 starts only after the release of pit 0.4.0 and a green `release-smoke` run.
- Commits: `git config user.name "Yurii Serhiichuk"`, `git config user.email "yurii@serhiichuk.dev"`. No attribution lines. Do not push unless the coordinator says so.
- Language: all prose (README, CHANGELOG, help text, comments, commit messages) is ASD-STE100 Simplified Technical English. Use the docs text of this plan word for word.
- Heavy jobs on p1 (`go test`, `go build`, `npm ci`, `npm test`, `npm run build`, `docker`, `scripts/semconv.sh`) run through `p1-slot run -- <command>`.
- Each Go file starts with `// SPDX-License-Identifier: Apache-2.0`. Each TypeScript file has the same line.
- Output pattern of the present commands: result lines go to stderr as `pit undercut: ACTION RESULT: REASON` and `pit garage: SETTING RESULT: REASON`. RESULT is `applied`, `skipped` or `failed`. Exit codes: 0 success, 1 failure, 2 usage error (`usageErr`).
- `--time blob` is the default mode (K1 passed). `blob` time = 946684800 (2000-01-01T00:00:00Z) plus the first 7 hex digits of the git blob id as seconds. Folders get 946684800 in the two modes.
- The two features are opt-in. A failed pull never fails the job.
- Docs state only these measured numbers: `go test ./...` of cli/cli -87 %, of gotify/server -61 %; the step takes 35 to 45 ms; `git status` shows no change; prepull total time -24 % and -13 %. The install step alone can be slower (12 % in X3).
- `pit` does not go into a `.git` folder.

## Review Focus

1. `--time blob` in a folder where git refuses to read the index (not a work tree, or "dubious ownership" in a container job): the user expects a skip line with the git message and exit 0, not a crash and not a silent fall back to `fixed`. Test in Task 1 (`TestStableMtimeNotGit`) and Task 2.
2. A step that ends while the pulls run: the user expects the pulls to continue in the next step. The worker must be in its own session with no open pipe to the caller. Test in Task 5 (the script reads the result in a later command) and Task 8 (the action e2e reads it in a later step).
3. A second `pit garage prepull` call while the first one runs (the action input plus a command of the user): the user expects the two sets of images, and `--wait` must report all of them. Test in Task 3 (`TestPrepullTwoCalls`).
4. A file that the runner user cannot change (owned by root after a container step): the user expects the other files to get their times and one count of the files that did not change. Test in Task 1 (`TestStableMtimeCountsErrors`).
5. The action inputs with an old `version` input (pit before 0.4.0 has no such command): the user expects a clear input error before any download. Test in Task 7.

---

## File map

pit repository:

| File | Change | Responsibility |
| --- | --- | --- |
| `internal/undercut/stablemtime.go` | Create | Parse `git ls-files -s -z`, walk the folder, set the times |
| `internal/undercut/mtime_unix.go`, `mtime_other.go` | Create | `setMtime` without following a link |
| `internal/undercut/stablemtime_test.go` | Create | Unit tests |
| `internal/cli/undercut_stablemtime.go` | Create | The cobra command, result lines, record |
| `internal/cli/undercut.go` | Modify | `AddCommand` |
| `model/registry/pitcrew.yaml`, `internal/semconv/attributes.go`, `docs/attributes.md` | Modify | The action name `stable_mtime` |
| `internal/garage/prepull.go` | Create | Start, worker, wait, state files |
| `internal/garage/prepull_unix.go`, `prepull_other.go` | Create | Detached start and the process check |
| `internal/garage/prepull_test.go` | Create | Unit tests |
| `internal/cli/garage_prepull.go` | Create | The cobra commands `prepull` and the hidden `prepull-worker` |
| `internal/cli/garage.go` | Modify | `AddCommand` |
| `scripts/v040-e2e.sh` | Create | End-to-end check of the two commands with a `pit` binary |
| `.github/workflows/ci.yml`, `release-smoke.yml` | Modify | Run the script |
| `README.md`, `CHANGELOG.md` | Modify | Docs |

action repository: `action.yml`, `src/inputs.ts`, `src/run.ts`, `test/inputs.test.ts`, `test/run.test.ts`, `README.md`, `dist/`, then `src/version.ts`, `package.json`, `.github/workflows/ci.yml`.

---

### Task 1: `undercut.StableMtime` (pit)

**Files:**
- Create: `internal/undercut/stablemtime.go`, `internal/undercut/mtime_unix.go`, `internal/undercut/mtime_other.go`
- Test: `internal/undercut/stablemtime_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces:

```go
const StableMtimeBase int64 = 946684800 // 2000-01-01T00:00:00Z

var (
	ErrEmptyDir = errors.New("the folder has no file")
	ErrNotGit   = errors.New("git cannot read the index") // wrapped with the first line of the git message
)

type MtimeStats struct {
	Files, Dirs int // entries that got a time
	Errors      int // entries that pit could not change
	FirstError  string
	Elapsed     time.Duration
}

// LsFiles returns the output of `git -C dir ls-files -s -z` (stdout only).
type LsFiles func(ctx context.Context, dir string) ([]byte, error)

func GitLsFiles(ctx context.Context, dir string) ([]byte, error)
func BlobSeconds(id string) (int64, error)          // first 7 hex digits
func ParseLsFiles(out []byte) (map[string]int64, error) // path relative to dir -> seconds
func StableMtime(ctx context.Context, dir, mode string, ls LsFiles) (MtimeStats, error)
```

Behavior that the signature does not show (it is the behavior of `mtime-blob.py`):

- `mode` is `blob` or `fixed`. Another value is an error.
- First check: `dir` does not exist, or has no entry other than `.git` -> `ErrEmptyDir`.
- The walk does not go into a folder with the name `.git`, at each depth. The walk does not follow a link.
- Each folder, `dir` too, gets `StableMtimeBase` in the two modes.
- `fixed`: each file and each link gets `StableMtimeBase`.
- `blob`: `ls` runs one time. A file or a link that is in the map gets `StableMtimeBase + seconds`. All other files keep their time and are not counted. When `ls` fails -> `ErrNotGit`, and no time changes. When the map is empty -> `ErrNotGit` with the text "no tracked file".
- Access time and modification time get the same value.
- `setMtime(path string, sec int64) error`: on unix `unix.UtimesNanoAt(unix.AT_FDCWD, path, ts, unix.AT_SYMLINK_NOFOLLOW)`. On other systems `os.Chtimes`, and a link is not changed and not counted.
- A failed `setMtime` adds 1 to `Errors`, keeps the first message in `FirstError`, and the walk goes on.
- `GitLsFiles` uses `exec.CommandContext(ctx, "git", "-C", dir, "ls-files", "-s", "-z")` and reads stdout only. On a failure the error holds the first line of stderr. It does not set `safe.directory`.
- A record of `ls-files -s -z` is `MODE ID STAGE<TAB>PATH<NUL>`. When a path has more than one stage, the last record applies.

- [ ] **Step 1: Write the failing tests** in `internal/undercut/stablemtime_test.go`. Helper: `tree(t, map[string]string) string` makes files in `t.TempDir()`; `fakeLs(records ...string) LsFiles` joins `"100644 <id> 0\t<path>"` records with NUL.

```go
func TestBlobSeconds(t *testing.T) {
	// 0x0000001 = 1, 0xfffffff = 268435455; the rest of the id has no effect.
	for id, want := range map[string]int64{"0000001aaaaaaaaa": 1, "fffffff000": 268435455, "8ab686eafeb1f44702738c8b0f24f2567c36da6d": 0x8ab686e} { ... }
	// "xyz" and "12345" (shorter than 7) are errors.
}

func TestParseLsFiles(t *testing.T) {
	// "100644 0000002... 0\ta b.txt\x00120000 0000003... 0\tlink\x00100644 0000004... 1\tu\x00100644 0000005... 3\tu\x00"
	// -> {"a b.txt": 2, "link": 3, "u": 5}; a record without a tab is an error.
}

func TestStableMtimeBlob(t *testing.T) {
	// tree: go.mod, pkg/data.txt, untracked.txt, .git/HEAD, sub/.git/HEAD, link -> go.mod
	// ls: go.mod id 0000010..., pkg/data.txt id 0000020..., link id 0000030...
	// want: mtime(go.mod) == Base+0x10, mtime(pkg/data.txt) == Base+0x20,
	//       Lstat(link).ModTime == Base+0x30 and mtime(go.mod) is still Base+0x10,
	//       mtime(pkg) == Base, mtime(dir) == Base,
	//       untracked.txt, .git/HEAD and sub/.git/HEAD keep their old time,
	//       stats.Files == 3, stats.Dirs == 3 (dir, pkg, sub), stats.Errors == 0.
}

func TestStableMtimeBlobChangedFileGetsNewTime(t *testing.T) {
	// The K1 must-be-true case: same path, same size, another blob id -> another mtime.
}

func TestStableMtimeFixed(t *testing.T) {
	// Each file and link (untracked.txt too) == Base; .git/HEAD keeps its time; ls is never called.
}

func TestStableMtimeEmpty(t *testing.T) {
	// An empty folder, a folder with only .git, and a path that does not exist: errors.Is(err, ErrEmptyDir).
}

func TestStableMtimeNotGit(t *testing.T) {
	// ls returns errors.New("fatal: detected dubious ownership in repository"):
	// errors.Is(err, ErrNotGit), the message holds "dubious ownership", and no mtime changed (also not a folder).
	// ls returns no record: errors.Is(err, ErrNotGit).
}

func TestStableMtimeCountsErrors(t *testing.T) {
	// Skip when os.Getuid() == 0 or on windows. A tracked file in a folder with mode 0o500 that
	// another user owns cannot be made in a test, so inject: package variable `setMtimeFn = setMtime`;
	// the test replaces it with a function that fails for "pkg/data.txt".
	// want: err == nil, stats.Errors == 1, stats.Files == 2, FirstError != "".
}

func TestStableMtimeBadMode(t *testing.T) { /* mode "commit" -> error */ }

func TestGitLsFilesRealRepo(t *testing.T) {
	// Skip when exec.LookPath("git") fails. git init, add one file, then
	// StableMtime(ctx, dir, "blob", GitLsFiles); `git status --porcelain` prints nothing after it.
	// In a sub-folder of the repo, the paths are relative to that folder and the file there gets its time.
}
```

- [ ] **Step 2: Run the tests and see them fail**

Run: `p1-slot run -- go test ./internal/undercut/ -run 'BlobSeconds|ParseLsFiles|StableMtime|GitLsFiles' -count=1`
Expected: a build failure, "undefined: StableMtime".

- [ ] **Step 3: Write the three files** with the signatures and the behavior list above. Use `filepath.WalkDir`. Run `go mod tidy` so that `golang.org/x/sys` is a direct requirement.

- [ ] **Step 4: Run the tests and see them pass**

Run: `p1-slot run -- go test ./internal/undercut/ -count=1` and `p1-slot run -- bash -c 'GOOS=windows go build ./... && GOOS=darwin go build ./...'`
Expected: `ok`, and the two builds print nothing.

- [ ] **Step 5: Commit**

```bash
git add internal/undercut/stablemtime.go internal/undercut/mtime_unix.go internal/undercut/mtime_other.go internal/undercut/stablemtime_test.go go.mod go.sum
git commit -m "feat(undercut): set stable file times from the git blob ids"
```

---

### Task 2: `pit undercut stable-mtime` command, record and docs (pit)

**Files:**
- Create: `internal/cli/undercut_stablemtime.go`
- Modify: `internal/cli/undercut.go` (the `cmd.AddCommand(...)` line), `model/registry/pitcrew.yaml` (members of `pitcrew.undercut.action`), `internal/semconv/attributes.go` and `docs/attributes.md` (generated), `README.md`, `CHANGELOG.md`
- Test: `internal/cli/undercut_test.go`

**Interfaces:**
- Consumes: `undercut.StableMtime`, `undercut.GitLsFiles`, `undercut.ErrEmptyDir`, `undercut.ErrNotGit`, `undercut.MtimeStats` (Task 1); `undercut.Record(c, undercut.Options{Version: version}, results)`; `ci.Detect`, `ci.Scrub`.
- Produces: the command `pit undercut stable-mtime [DIR] [--time blob|fixed] [--strict]`. Task 5 and Task 7 call it.

Command contract:

- `Use: "stable-mtime [DIR]"`. At most one argument, else exit 2. `--time` default `blob`; a value other than `blob` or `fixed` is exit 2 with `--time must be blob or fixed`.
- DIR default: `GITHUB_WORKSPACE`; the current folder when that variable is empty.
- The action name in each result is `stable_mtime`. Each result line goes to stderr as `pit undercut: stable_mtime RESULT: REASON`. The command writes one record with `undercut.Record` (no profile, so no run id).

| Case | RESULT | REASON | Exit (with `--strict`) |
| --- | --- | --- | --- |
| Success, `Errors == 0` | `applied` | `blob: 5312 files and 811 folders in 38 ms` (mode, counts, `Elapsed` in ms) | 0 (0) |
| Success, `Errors > 0` | `applied` | the text above plus `; 3 not changed (FIRSTERROR)` | 0 (0) |
| `ErrEmptyDir` | `skipped` | `DIR is empty; run this step after the checkout` (DIR is the path) | 0 (1) |
| `ErrNotGit` | `skipped` | `blob mode needs a git work tree: GITMESSAGE` | 0 (1) |
| Other error | `failed` | the error text | 1 (1) |

- With `--time fixed`, before the work, print one line to stderr:
  `pit undercut: stable_mtime warning: --time fixed can give an old go test result when a test data file changes and keeps its size; use --time blob`
- Help text (`Long`), word for word:

```text
Set a stable modification time on each file of a checkout.

go test records the size and the modification time of each file that a test
opens. A new checkout gives each file a new time, so go test runs the
packages again. With stable times, go test uses its cache. Run this command
after the checkout and before go test.

--time blob (default): each file that git tracks gets 2000-01-01 plus a
number of seconds from its git blob id. A file with new content gets a new
time. A file that git does not track keeps its time. pit reads the ids with
one "git ls-files -s -z" call. It reads no file content.

--time fixed: each file gets 2000-01-01. WARNING: go test can report an old
result when a test data file changes and keeps its size.

Each folder gets 2000-01-01. pit does not go into a .git folder. DIR is
GITHUB_WORKSPACE by default, and the current folder when that variable is
empty. There is no revert: a new checkout gives new times.

Exit codes: 0 for success and for a skip; 1 for a failure, and for a skip
with --strict; 2 for a usage error.
```

- [ ] **Step 1: Write the failing tests** in `internal/cli/undercut_test.go` (use `runRoot`; each test sets `PIT_DIR` to `t.TempDir()`).

```go
func TestStableMtimeFixedDir(t *testing.T) {
	// dir with a.txt; runRoot("undercut","stable-mtime","--time","fixed",dir): err == nil,
	// out has "stable_mtime warning: --time fixed" and "stable_mtime applied: fixed: 1 files and 1 folders in ",
	// mtime(a.txt).Unix() == 946684800,
	// the results file in PIT_DIR has one log with EventName semconv.PitcrewUndercutEvent and action "stable_mtime".
}
func TestStableMtimeDefaultsToWorkspace(t *testing.T) { /* GITHUB_WORKSPACE=dir, no argument, --time fixed -> a.txt changed */ }
func TestStableMtimeEmptyDir(t *testing.T) {
	// out has "stable_mtime skipped: "+dir+" is empty; run this step after the checkout"; err == nil.
	// With --strict: ExitCode(err) == 1.
}
func TestStableMtimeBlobNotGit(t *testing.T) {
	// A folder with one file and no repository, default mode. Set GIT_CEILING_DIRECTORIES to the parent.
	// out has "stable_mtime skipped: blob mode needs a git work tree"; err == nil; the file keeps its time.
	// Skip when git is not in PATH.
}
func TestStableMtimeUsage(t *testing.T) { /* "--time","commit" and two arguments: ExitCode(err) == 2 */ }
```

- [ ] **Step 2: Run and see them fail**

Run: `p1-slot run -- go test ./internal/cli/ -run StableMtime -count=1`
Expected: FAIL, `unknown command "stable-mtime" for "pit undercut"` or exit code 2 where 0 is expected.

- [ ] **Step 3: Add the member to `model/registry/pitcrew.yaml`**, after `revert_spotlight`:

```yaml
            - id: stable_mtime
              value: stable_mtime
              brief: Stable file times for the Go test cache.
              stability: development
```

Run: `p1-slot run -- bash scripts/semconv.sh generate`
Expected: `git status --short` shows `docs/attributes.md` changed (and `internal/semconv/attributes.go` only if the template lists members).

- [ ] **Step 4: Write `newUndercutStableMtimeCmd(version string) *cobra.Command`** in `internal/cli/undercut_stablemtime.go` from the contract above, and add it to `cmd.AddCommand(...)` in `undercut.go`. Pass each REASON through `ci.Scrub(reason, os.Getenv)` before the record, as `undercut_exec.go` does.

- [ ] **Step 5: Run the tests and see them pass**

Run: `p1-slot run -- go test ./internal/cli/ ./internal/undercut/ ./internal/report/ -count=1`
Expected: `ok` for the three packages.

- [ ] **Step 6: Add the README section** after the section `#### pit undercut exec` and before `#### Persistent runners`:

````markdown
#### pit undercut stable-mtime

Sets a stable modification time on each file of a checkout. `go test` then
uses its cache after a new checkout.

```sh
pit undercut stable-mtime            # the folder GITHUB_WORKSPACE, mode blob
pit undercut stable-mtime --time fixed ./src
```

`go test` records the size and the modification time of each file that a
test opens. A new checkout gives each file a new time, so `go test` runs the
packages again. Run this command after the checkout and before `go test`.
The job must also restore the Go build cache (`GOCACHE`).

- `--time blob` (default). Each file that git tracks gets 2000-01-01 plus a
  number of seconds from its git blob id. A file with new content gets a new
  time. A file that git does not track keeps its time. pit reads the ids
  with one `git ls-files -s -z` call. It reads no file content.
- `--time fixed`. Each file gets 2000-01-01. `go test` can report an old
  result when a test data file changes and keeps its size. pit prints a
  warning line in this mode.
- Each folder gets 2000-01-01. pit does not go into a `.git` folder.
- `DIR` is `GITHUB_WORKSPACE` by default, and the current folder when that
  variable is empty.
- When `DIR` is empty, or when git cannot read the index in the mode `blob`,
  pit prints a skip line and exits with 0. `--strict` makes that exit 1.
- The command makes no host change and needs no root. It works on a
  persistent runner. There is no revert: a new checkout gives new times.

Measured with a warm `GOCACHE` and a new checkout on `ubuntu-24.04`:
`go test ./...` of cli/cli took 87 % less time, and of gotify/server 61 %
less. The command took 35 to 45 ms. `git status` showed no change after it.
The gain depends on the project. A project with no test that reads a file
gets no gain.

Limits: a tool that compares file times (`make`, for example) sees the new
times. Files in a git submodule keep their times in the mode `blob`. The
command is not measured on macOS and on Windows. On Windows, pit does not
change a link.
````

- [ ] **Step 7: Add one line to the README section `## Safety`**, after the "CI only" line:

```markdown
- `pit undercut stable-mtime --time fixed` can make `go test` report an old
  result when a test data file changes and keeps its size. The default mode
  `blob` does not have this risk for files that git tracks.
```

- [ ] **Step 8: Start the CHANGELOG section** at the top of `CHANGELOG.md`, above `## 0.3.2`:

```markdown
## 0.4.0 (not released)

### Features

- `pit undercut stable-mtime [DIR]` sets a stable modification time on each
  file of a checkout, so that `go test` uses its cache after a new checkout.
  The default mode `--time blob` makes the time from the git blob id of the
  file. The mode `--time fixed` gives each file the same time and can make
  `go test` report an old result when a test data file changes and keeps its
  size. The command is opt-in. Measured on `ubuntu-24.04` with a warm
  `GOCACHE`: `go test ./...` of cli/cli -87 %, of gotify/server -61 %. The
  command took 35 to 45 ms, and `git status` showed no change.
```

- [ ] **Step 9: Commit**

```bash
git add internal/cli/undercut_stablemtime.go internal/cli/undercut.go internal/cli/undercut_test.go model/registry/pitcrew.yaml internal/semconv docs/attributes.md README.md CHANGELOG.md
git commit -m "feat(undercut): add the stable-mtime command"
```

---

### Task 3: `garage` prepull core (pit)

**Files:**
- Create: `internal/garage/prepull.go`, `internal/garage/prepull_unix.go` (`//go:build unix`), `internal/garage/prepull_other.go` (`//go:build !unix`)
- Test: `internal/garage/prepull_test.go`

**Interfaces:**
- Consumes: `Runner`, `Result`, `Applied`, `Skipped`, `Failed`, `ErrNoDocker` (`internal/garage/apply.go`); the test helper `fakeDocker` (`apply_test.go`).
- Produces:

```go
// PrepullDirName is the folder of the state files in the results folder.
const PrepullDirName = "prepull"

var ErrPrepullUnsupported = errors.New("pit garage prepull is not supported on this system")

// Spawn starts the worker for one call and returns its process id.
type Spawn func(dir, id string, images []string) (pid int, err error)

func ComposeImages(ctx context.Context, r Runner, file string) ([]string, error)
func PrepullStart(dir string, images []string, now time.Time, alive func(pid int) bool, spawn Spawn) (id string, n int, err error)
func PrepullWorker(ctx context.Context, r Runner, dir, id string, images []string) error
func PrepullWait(dir string, timeout time.Duration, alive func(pid int) bool, sleep func(time.Duration)) []Result

func SpawnDetached(exe string) Spawn // unix: starts `exe garage prepull-worker --dir DIR --id ID -- IMAGE...`
func PidAlive(pid int) bool          // unix: syscall.Kill(pid, 0) == nil
```

State files of one call in `dir` (the ID is `now.UnixNano()` as decimal text):

| File | Writer | Content |
| --- | --- | --- |
| `ID.images` | `PrepullStart` | One image in each line, in pull order |
| `ID.pid` | `PrepullStart` | The process id of the worker |
| `ID.N.log` | worker | Output and error text of `docker pull` for image N (0-based) |
| `ID.status` | worker | One line for each finished image; the implementer selects the line format. One `O_APPEND` write for each line |
| `ID.done` | worker | Empty. The worker writes it last |

Behavior:

- `ComposeImages` runs `docker compose -f FILE config --images` and returns the lines that are not empty.
- `PrepullStart` removes duplicate images and empty names and keeps the order. With no image it returns an error and starts nothing. It makes `dir` (mode 0o750). It first deletes the files of each earlier call that is finished: `ID.done` exists, or the process in `ID.pid` is not alive. It does not touch the files of a call that still runs. `n` is the count of images.
- `PrepullWorker` runs `r.Docker(ctx, "pull", "-q", "--", image)` for all images at the same time. A failed pull is a status line, not an error. The worker returns an error only when it cannot write its state files.
- `PrepullWait` reads each `ID.images` in `dir`, sorted by ID. For each call it waits until `ID.done` exists or the worker is not alive, at most `timeout` in total, with `sleep(200 * time.Millisecond)` between checks. It returns one `Result` for each image, `Setting` = the image:
  - pull ok: `Applied`, reason `pulled in 4.2 s`.
  - pull failed: `Failed`, reason `ERRORTEXT; the later start pulls the image again`.
  - no status line and the worker is not alive: `Failed`, reason `the pull process stopped early; the later start pulls the image again`.
  - no status line after the timeout: `Skipped`, reason `the pull did not end in TIMEOUT`.
  - When `dir` has no call it returns nil.
- `SpawnDetached` (unix): `exec.Command` with `SysProcAttr{Setsid: true}`, no stdin, stdout or stderr, `Start`, then `Process.Release`. The worker gets the environment of the caller (Docker reads its login data from it). On other systems `SpawnDetached` returns a `Spawn` that returns `ErrPrepullUnsupported`, and `PidAlive` returns false.

- [ ] **Step 1: Write the failing tests** in `internal/garage/prepull_test.go`. Helpers: `fakeSpawn` records its arguments and returns a given pid; `aliveSet(pids ...int) func(int) bool`.

```go
func TestComposeImages(t *testing.T) {
	// fakeDocker replies "postgres:17\n\nredis:8\n" -> ["postgres:17","redis:8"];
	// the call is "compose | -f | stack.yaml | config | --images". A docker error is returned.
}
func TestPrepullStart(t *testing.T) {
	// images ["a:1","b:2","a:1",""] -> spawn gets ["a:1","b:2"], n == 2, id == "1700000000000000000" for that time;
	// ID.images holds "a:1\nb:2\n"; ID.pid holds the pid of the spawn.
	// No image: an error, and spawn is not called. A spawn error is returned.
}
func TestPrepullWorker(t *testing.T) {
	// fakeDocker: pull of "bad.invalid/x:1" returns errors.New("docker pull: no such host"), pull of "ok:1" returns "sha256:abc\n".
	// err == nil; the calls hold "pull | -q | -- | ok:1"; ID.0.log and ID.1.log exist; ID.done exists;
	// then PrepullWait(dir, time.Second, aliveSet(), noSleep) ==
	//   [{"bad.invalid/x:1", Failed, "...no such host; the later start pulls the image again"}, {"ok:1", Applied, "pulled in ..."}]
	// (order of ID.images).
}
func TestPrepullWaitStoppedEarly(t *testing.T) {
	// ID.images and ID.pid by PrepullStart, no worker run, alive == false:
	// each image is Failed with "the pull process stopped early".
}
func TestPrepullWaitTimeout(t *testing.T) {
	// alive == true, never done, timeout 1 s, a sleep function that counts:
	// each image is Skipped with "the pull did not end in 1s"; the sleep count is 5 or 6.
}
func TestPrepullWaitNothing(t *testing.T) { /* an empty dir and a missing dir -> nil */ }
func TestPrepullTwoCalls(t *testing.T) {
	// Call 1 (pid 11, alive) with ["a:1"], call 2 one nanosecond later (pid 12) with ["b:2"]:
	// the files of call 1 are still there. Run the worker for the two calls.
	// PrepullWait returns results for "a:1" and "b:2", in this order.
	// Call 3 after that (all done): the files of call 1 and call 2 are gone.
}
func TestPrepullStartKeepsDashNames(t *testing.T) {
	// image "-x" stays an image name: the worker call is "pull | -q | -- | -x".
}
```

- [ ] **Step 2: Run and see them fail**

Run: `p1-slot run -- go test ./internal/garage/ -run 'Prepull|ComposeImages' -count=1`
Expected: a build failure, "undefined: PrepullStart".

- [ ] **Step 3: Write the three files** from the interface and the behavior list.

- [ ] **Step 4: Run the tests and see them pass**

Run: `p1-slot run -- go test ./internal/garage/ -count=1` and `p1-slot run -- bash -c 'GOOS=windows go build ./... && GOOS=darwin go build ./...'`
Expected: `ok`, and the two builds print nothing.

- [ ] **Step 5: Commit**

```bash
git add internal/garage/prepull.go internal/garage/prepull_unix.go internal/garage/prepull_other.go internal/garage/prepull_test.go
git commit -m "feat(garage): pull service images in a background process"
```

---

### Task 4: `pit garage prepull` command and docs (pit)

**Files:**
- Create: `internal/cli/garage_prepull.go`
- Modify: `internal/cli/garage.go` (two `g.AddCommand` lines), `README.md`, `CHANGELOG.md`
- Test: `internal/cli/garage_prepull_test.go`

**Interfaces:**
- Consumes: Task 3 (all names of its Produces block); `ci.Detect`, `ci.ResultsDir(c, os.Getenv)`; `garage.OSRunner{}`.
- Produces: the commands below. Task 5 and Task 7 call `pit garage prepull`.

Command contract:

- `pit garage prepull [--compose FILE] [--wait] [--timeout DURATION] [IMAGE...]`. State folder: `filepath.Join(ci.ResultsDir(c, os.Getenv), garage.PrepullDirName)`.
- Usage errors (exit 2): no image, no `--compose` and no `--wait`; `--compose` together with an image; `--wait` together with an image or with `--compose`; `--timeout` without `--wait`.
- Start form. Order of the checks:
  1. `exec.LookPath("docker")` fails -> return `garage.ErrNoDocker` (exit 1), as `pit garage apply` does.
  2. `--compose FILE`: `garage.ComposeImages`. On an error, or with no image in the file, print `pit garage: prepull skipped: cannot read the images of FILE: ERRORTEXT` and exit 0.
  3. `garage.PrepullStart(dir, images, time.Now(), garage.PidAlive, garage.SpawnDetached(exe))`, `exe` from `os.Executable()`. On `ErrPrepullUnsupported` or another start error, print `pit garage: prepull skipped: ERRORTEXT` and exit 0.
  4. Print `pit garage: prepull applied: started the pull of N images` and exit 0. The command does not wait for a pull.
- `--wait` form: `garage.PrepullWait(dir, timeout, garage.PidAlive, time.Sleep)`; `--timeout` default `10m`. Print each result as `pit garage: IMAGE RESULT: REASON`. With no call in the folder print `pit garage: prepull skipped: no pull was started`. Exit 0 in each case.
- `pit garage prepull-worker --dir DIR --id ID -- IMAGE...`: `Hidden: true`; runs `garage.PrepullWorker(cmd.Context(), garage.OSRunner{}, dir, id, args)`.
- The package variables `lookDocker = exec.LookPath` and `spawnFor = garage.SpawnDetached` let a test replace the two side effects.
- Help text (`Long`) of `prepull`, word for word:

```text
Pull container images in the background, before the step that starts them.

pit garage prepull IMAGE... starts the pulls in a separate process and
returns at once. --compose FILE takes the images from a Compose file
("docker compose -f FILE config --images"). The job goes on, for example
with the install step. A later "docker compose up" or "docker run" waits
for the same layers and pulls nothing a second time.

pit garage prepull --wait waits for the pulls and prints one result line
for each image. This call is not necessary.

A failed pull does not fail the job. The later start pulls the image again
and reports the error. The log of each pull is in the folder "prepull" of
the results folder.

A "services:" entry gets no gain: the runner pulls those images before the
first step.

Exit codes: 0 for success, also when a pull fails; 1 when there is no
docker program; 2 for a usage error.
```

- [ ] **Step 1: Write the failing tests** in `internal/cli/garage_prepull_test.go` (use `runRoot`; `PIT_DIR` = `t.TempDir()`; replace `lookDocker` and `spawnFor` and restore them with `t.Cleanup`).

```go
func TestGaragePrepullUsage(t *testing.T) {
	// {"garage","prepull"}, {"garage","prepull","--compose","f.yml","a:1"}, {"garage","prepull","--wait","a:1"},
	// {"garage","prepull","--wait","--compose","f.yml"}, {"garage","prepull","--timeout","1s","a:1"}: ExitCode(err) == 2.
}
func TestGaragePrepullNoDocker(t *testing.T) {
	// lookDocker fails: errors.Is(err, garage.ErrNoDocker), ExitCode(err) == 1, the spawn is not called.
}
func TestGaragePrepullStart(t *testing.T) {
	// fake spawn (pid 4242): runRoot("garage","prepull","a:1","registry.invalid/x:1") -> err == nil,
	// out has "pit garage: prepull applied: started the pull of 2 images",
	// the spawn got the dir PIT_DIR/prepull and the two images.
}
func TestGaragePrepullSpawnFails(t *testing.T) {
	// spawn returns garage.ErrPrepullUnsupported: err == nil, out has "prepull skipped: ".
}
func TestGaragePrepullWaitNothing(t *testing.T) {
	// runRoot("garage","prepull","--wait"): err == nil, out has "prepull skipped: no pull was started".
}
func TestGaragePrepullWorkerHidden(t *testing.T) {
	// "garage --help" does not hold "prepull-worker" and holds "prepull".
}
```

- [ ] **Step 2: Run and see them fail**

Run: `p1-slot run -- go test ./internal/cli/ -run GaragePrepull -count=1`
Expected: FAIL (the command does not exist).

- [ ] **Step 3: Write `newGaragePrepullCmd()` and `newGaragePrepullWorkerCmd()`** from the contract, and add the two to `newGarageCmd` in `garage.go`. Set `SetInterspersed(false)` on the worker command only.

- [ ] **Step 4: Run the tests and see them pass**

Run: `p1-slot run -- go test ./internal/cli/ ./internal/garage/ -count=1` and `p1-slot run -- go vet ./...`
Expected: `ok`; vet prints nothing.

- [ ] **Step 5: Add the README section** after the section `### pit garage pg-template` and before `### pit summary`:

````markdown
### pit garage prepull

Pulls container images in the background, before the step that starts them.

```sh
pit garage prepull postgres:17 redis:8    # returns at once
pit garage prepull --compose compose.yaml # the images of a Compose file
npm ci                                    # the pulls run during this step
docker compose up -d --wait               # waits for the same layers
pit garage prepull --wait                 # optional: one result line for each image
```

- The command starts a separate process and returns at once. The job goes on.
- A later `docker compose up` or `docker run` waits for the layers of a
  running pull. It pulls no layer a second time.
- A failed pull does not fail the job. The later start pulls the image again
  and reports the error. `pit garage prepull --wait` prints the result of
  each image. The log of each pull is in the folder `prepull` of the results
  folder.
- When a Compose file cannot be read, pit prints a skip line and exits
  with 0.
- When there is no `docker` program, the command exits with 1, as
  `pit garage apply` does.

Use it for a job that starts containers in a step: `docker compose up`,
`docker run`, or a test library that starts containers. A `services:` entry
gets no gain, because the runner pulls those images before the first step.

Measured on `ubuntu-24.04` with two stacks (postgres with redis, and mysql
with elasticsearch): the total time of the install step plus
`docker compose up --wait` fell by 24 % and by 13 %. The pull uses CPU and
network during the install step, so that step alone can be slower (12 % in
one experiment). The pull counts against the rate limit of the registry, as
each pull does. The command does not work on Windows.
````

Also change the first code block of the section `### pit garage`: add the line `pit garage prepull postgres:17 redis:8` after `pit garage apply postgres`.

- [ ] **Step 6: Add the CHANGELOG entry** to `## 0.4.0 (not released)`, `### Features`, after the `stable-mtime` entry:

```markdown
- `pit garage prepull IMAGE...` and `pit garage prepull --compose FILE` pull
  container images in a background process and return at once. A later
  `docker compose up` or `docker run` waits for the same layers. A failed
  pull does not fail the job. `pit garage prepull --wait` prints one result
  line for each image. The command is opt-in. Measured on `ubuntu-24.04`
  with two stacks: the total time of the install step plus
  `docker compose up --wait` fell by 24 % and by 13 %. A `services:` entry
  gets no gain.
```

- [ ] **Step 7: Commit**

```bash
git add internal/cli/garage_prepull.go internal/cli/garage_prepull_test.go internal/cli/garage.go README.md CHANGELOG.md
git commit -m "feat(garage): add the prepull command"
```

---

### Task 5: End-to-end script, CI job and release-smoke check (pit)

**Files:**
- Create: `scripts/v040-e2e.sh`
- Modify: `.github/workflows/ci.yml` (a new job), `.github/workflows/release-smoke.yml` (job `linux`)

**Interfaces:**
- Consumes: the two commands (Tasks 2 and 4) through a `pit` binary.
- Produces: `bash scripts/v040-e2e.sh PIT REPO`. `PIT` is the absolute path of the binary. `REPO` is a git checkout of this repository. Linux only (GNU `stat`), needs `git` and `docker`.

- [ ] **Step 1: Write `scripts/v040-e2e.sh`.** Start with the SPDX line and `set -euo pipefail`. Each check prints `ok: NAME`. A failed check prints the reason to stderr and exits 1. The checks, in this order:

```text
Setup: work=$(mktemp -d); export PIT_DIR="$work/pit"; git clone -q --no-hardlinks "$REPO" "$work/src"
BASE=946684800

stable-mtime
1. "$PIT" undercut stable-mtime "$work/src"            -> exit 0; stderr has "stable_mtime applied: blob: "
2. id=$(git -C "$work/src" ls-files -s go.mod | awk '{print $2}')
   test "$(stat -c %Y "$work/src/go.mod")" = "$((BASE + 16#${id:0:7}))"
3. test "$(stat -c %Y "$work/src/internal")" = "$BASE"
4. test -z "$(git -C "$work/src" status --porcelain)"
5. A second run gives the same time for go.mod.
6. Change a tracked file and keep its size (printf into a 2-byte file made in the clone and
   committed first; then commit the other content): the time of the file is different after
   the next run.
7. "$PIT" undercut stable-mtime --time fixed "$work/src" -> stderr has "stable_mtime warning";
   stat of go.mod = BASE
8. empty=$(mktemp -d): the command exits 0 and stderr has "is empty; run this step after the checkout";
   with --strict the exit code is 1.
9. grep -q stable_mtime "$PIT_DIR/results.otlp.jsonl"

prepull
10. good=hello-world:latest; bad=registry.invalid/pit/none:1; docker rmi -f "$good" (ignore the result)
11. start=$(date +%s); "$PIT" garage prepull "$good" "$bad" -> exit 0; stderr has
    "prepull applied: started the pull of 2 images"; the call took less than 5 s.
12. "$PIT" garage prepull --wait 2>&1 | tee "$work/wait.log" -> exit 0;
    grep -q "pit garage: $good applied: " and grep -q "pit garage: $bad failed: " in wait.log
13. docker image inspect "$good" > /dev/null
14. ls "$PIT_DIR"/prepull/*.log shows 2 files.
15. "$PIT" garage prepull --compose "$work/none.yaml" -> exit 0; stderr has "prepull skipped: cannot read the images"
```

Check 12 runs as a new command after check 11 returns. It proves that the worker lives after its parent ends.

- [ ] **Step 2: Run the script on p1 against a local build**

Run: `p1-slot run -- bash -c 'go build -o /tmp/pit-v040 ./cmd/pit && bash scripts/v040-e2e.sh /tmp/pit-v040 "$PWD"'` (use the scratch folder of the session in place of `/tmp` when the session has one)
Expected: 15 lines `ok: ...`, exit 0. If the sandbox has no Docker or no network, the prepull checks fail: report that, and do not weaken the script.

- [ ] **Step 3: Add the job `v040-e2e` to `.github/workflows/ci.yml`.** Copy the head of the job that has the step "Undercut, check, revert, check" (`runs-on`, `timeout-minutes: 15`, the pinned `actions/checkout` with `persist-credentials: false`, the pinned `actions/setup-go` with `go-version-file: go.mod`). Use a matrix `os: [ubuntu-24.04, ubuntu-24.04-arm]`. Steps after the setup:

```yaml
      - name: Build
        run: go build -o "$RUNNER_TEMP/pit" ./cmd/pit
      - name: Check stable-mtime and prepull
        run: bash scripts/v040-e2e.sh "$RUNNER_TEMP/pit" "$GITHUB_WORKSPACE"
```

- [ ] **Step 4: Add the release check to `.github/workflows/release-smoke.yml`,** job `linux`, after the step `Telemetry`. Use the same pinned `actions/checkout` line as the job `services`:

```yaml
      - uses: actions/checkout@11d5960a326750d5838078e36cf38b85af677262 # v4
        with:
          persist-credentials: false
          path: src
      - name: Check stable-mtime and prepull
        run: |
          set -euo pipefail
          # Releases before 0.4.0 do not have the two commands.
          if [ "$(printf '%s\n' 0.4.0 "$VERSION" | sort -V | head -n 1)" != 0.4.0 ]; then
            echo "pit $VERSION is older than 0.4.0: skip scripts/v040-e2e.sh"
            exit 0
          fi
          bash src/scripts/v040-e2e.sh "$PWD/bin/pit" "$PWD/src"
```

- [ ] **Step 5: Lint the workflow files**

Run: `p1-slot run -- go run ./cmd/pit stewards lint . --public true --fail-on warning --no-record`
Expected: exit 0, no finding for the two files.

- [ ] **Step 6: Commit**

```bash
git add scripts/v040-e2e.sh .github/workflows/ci.yml .github/workflows/release-smoke.yml
git commit -m "ci: check stable-mtime and prepull with a real checkout and real pulls"
```

---

### Task 6: Release gate for pit 0.4.0 (pit, coordinator and operator)

This task has no code. It is the stop between the pit work and the action work. An implementer agent does not push a tag.

**Interfaces:**
- Consumes: Tasks 1 to 5 on one branch.
- Produces: the release `v0.4.0` of `pitcrew-ci/pit` with a green `release-smoke` run. Task 8 needs it.

- [ ] **Step 1: Run all tests.** Run: `p1-slot run -- go test ./... -count=1` and `p1-slot run -- go vet ./...`. Expected: `ok` for each package; vet prints nothing.
- [ ] **Step 2: Check the generated files.** Run: `p1-slot run -- bash scripts/semconv.sh generate`, then `git diff --exit-code -- internal/semconv docs/attributes.md`. Expected: exit 0.
- [ ] **Step 3: Set the CHANGELOG header** to `## 0.4.0` (remove `(not released)`) in the release commit, when the coordinator gives the go-ahead. Commit: `git commit -am "release: 0.4.0"`.
- [ ] **Step 4 (coordinator):** open the pull request, wait for CI. The job `v040-e2e` must pass on the two runner types.
- [ ] **Step 5 (operator):** merge, push the tag `v0.4.0`. `release.yml` calls `release-smoke`. Go on only when `release-smoke` is green, with the step "Check stable-mtime and prepull" not skipped on `ubuntu-24.04` and `ubuntu-24.04-arm` (CONTRIBUTING.md, release chain step 4).

---

### Task 7: Action inputs `stable-mtime` and `prepull` (action)

Repository: `pitcrew-ci/action` (`/srv/work/pitcrew-action` is a read-only copy; work in a worktree that the coordinator gives). This task does not change the default pit version.

**Files:**
- Modify: `action.yml`, `src/inputs.ts`, `src/run.ts`, `README.md`, `dist/` (rebuild)
- Test: `test/inputs.test.ts`, `test/run.test.ts`

**Interfaces:**
- Consumes: the commands `pit undercut stable-mtime --time MODE [--strict]` and `pit garage prepull -- IMAGE...`.
- Produces: new fields of `Inputs`:

```ts
export type StableMtimeMode = "" | "fixed" | "blob";
// in Inputs:
stableMtime: StableMtimeMode; // input "stable-mtime", default ""
prepull: string[];            // input "prepull", multi-line, default []
```

Rules:

- `readInputs`: `stable-mtime` is trimmed; a value other than `""`, `fixed`, `blob` throws `Invalid stable-mtime mode: "X". Use "fixed", "blob", or an empty string.` `prepull` is parsed as `tmpfs` is (split lines, trim, drop empty lines).
- `readInputs`: when `stableMtime !== ""` or `prepull.length > 0`, and the major and minor numbers of `version` are lower than 0.4, throw `The inputs stable-mtime and prepull need pit 0.4.0 or later. The version is X.` A pre-release such as `0.4.0-rc.1` is accepted.
- `commands(inputs)` order: prepull, undercut, stable-mtime, telemetry. The pull starts first, so it runs during the other commands.
  - prepull: `["garage", "prepull", "--", ...inputs.prepull]`. It gets no `--strict`.
  - stable-mtime: `["undercut", "stable-mtime", "--time", inputs.stableMtime]`, plus `"--strict"` when `inputs.strict`. No DIR argument: pit uses `GITHUB_WORKSPACE`.
  - The two commands do not depend on the `undercut` input.
- `main.ts` and `post.ts` do not change. The post step does not wait for the pulls.

- [ ] **Step 1: Write the failing tests.** In `test/inputs.test.ts`: add `stableMtime: ""` and `prepull: []` to the two `toEqual` objects, and add:

```ts
it("parses stable-mtime and the multi-line prepull list", () => {
  const inputs = readInputs(makeGetter({ "stable-mtime": " blob ", prepull: "\n postgres:17 \n\nredis:8\r\n" }));
  expect(inputs.stableMtime).toBe("blob");
  expect(inputs.prepull).toEqual(["postgres:17", "redis:8"]);
});
it("throws on an invalid stable-mtime mode", () => {
  expect(() => readInputs(makeGetter({ "stable-mtime": "commit" }))).toThrow(/invalid stable-mtime/i);
});
it("refuses the new inputs with a pit version before 0.4.0", () => {
  expect(() => readInputs(makeGetter({ version: "0.3.2", "stable-mtime": "blob" }))).toThrow(/need pit 0\.4\.0/);
  expect(() => readInputs(makeGetter({ version: "0.3.2", prepull: "redis:8" }))).toThrow(/need pit 0\.4\.0/);
  expect(readInputs(makeGetter({ version: "0.4.0-rc.1", prepull: "redis:8" })).prepull).toEqual(["redis:8"]);
  expect(readInputs(makeGetter({ version: "1.0.0", "stable-mtime": "fixed" })).stableMtime).toBe("fixed");
  expect(readInputs(makeGetter({ version: "0.3.2" })).version).toBe("0.3.2");
});
```

The default version is 0.3.2 until Task 8. For the first test above, give `version: "0.4.0"` in the getter.

In `test/run.test.ts`: add `stableMtime: ""` and `prepull: []` to `baseInputs`, and add:

```ts
it("puts prepull first and stable-mtime after undercut", () => {
  expect(commands(baseInputs({ undercut: "fast", stableMtime: "blob", prepull: ["postgres:17", "redis:8"], telemetry: true, strict: true }))).toEqual([
    ["garage", "prepull", "--", "postgres:17", "redis:8"],
    ["undercut", "--profile", "fast", "--nosync", "skip", "--strict"],
    ["undercut", "stable-mtime", "--time", "blob", "--strict"],
    ["telemetry", "--strict"],
  ]);
});
it("runs stable-mtime and prepull without the undercut input", () => {
  expect(commands(baseInputs({ stableMtime: "fixed", prepull: ["redis:8"] }))).toEqual([
    ["garage", "prepull", "--", "redis:8"],
    ["undercut", "stable-mtime", "--time", "fixed"],
  ]);
});
```

- [ ] **Step 2: Run and see them fail.** Run: `p1-slot run -- npm ci` (one time), then `p1-slot run -- npm test`. Expected: the new tests fail; `npm run typecheck` reports the missing fields.

- [ ] **Step 3: Change `src/inputs.ts` and `src/run.ts`** from the rules above.

- [ ] **Step 4: Add the inputs to `action.yml`,** after `hygiene`:

```yaml
  stable-mtime:
    description: Set stable file times in the workspace for the Go test cache (blob, fixed, or empty to skip). Put the action after actions/checkout.
    required: false
    default: ''
  prepull:
    description: Multi-line list of container images to pull in the background.
    required: false
    default: ''
```

- [ ] **Step 5: Change `README.md`.** Add two rows to the table `## Inputs`, after the `hygiene` row:

```markdown
| `stable-mtime` | `""` | Run `pit undercut stable-mtime --time MODE` in the workspace (`blob`, `fixed`, or empty to skip). Needs pit 0.4.0 or later. |
| `prepull` | `""` | Multi-line list of container images. The action runs `pit garage prepull` with them. Needs pit 0.4.0 or later. |
```

Add a usage section after `### Run undercut with the fast profile`:

````markdown
### Use the Go test cache and pull service images early

```yaml
steps:
  - uses: actions/checkout@v6
  - uses: actions/setup-go@v6
  - uses: pitcrew-ci/action@v0
    with:
      stable-mtime: blob
      prepull: |
        postgres:17
        redis:8
  - run: go test ./...
  - run: docker compose up -d --wait
```

- `stable-mtime` sets a stable modification time on each file in the
  workspace. `go test` then uses its cache after a new checkout. Put the
  action after `actions/checkout`. When the workspace is empty, pit prints a
  skip line. The mode `blob` makes the time from the git blob id of each
  file. The mode `fixed` gives each file the same time, and `go test` can
  report an old result when a test data file changes and keeps its size.
- `prepull` starts the pull of each image in the background. The job goes
  on. A later `docker compose up` or `docker run` waits for the same layers.
  A failed pull does not fail the job, also with `strict: true`. To see the
  result of each image, run `pit garage prepull --wait` in a later step.
- A `services:` entry gets no gain from `prepull`. The runner pulls those
  images before the first step.
- The two inputs need pit 0.4.0 or later. With an older `version`, the
  action stops with an input error.
````

Use the major tags of `actions/checkout` and `actions/setup-go` that the other examples of this README use.

Add one line to `## Safety rules`:

```markdown
- `stable-mtime` changes the modification time of the files in the workspace. It changes no file content. There is no revert.
```

- [ ] **Step 6: Build and run all checks.** Run: `p1-slot run -- bash -c 'npm run typecheck && npm test && npm run build'`. Expected: all tests pass; `git status --short dist/` shows `dist/main.js` (and `dist/post.js` if the bundle shares the code) changed.

- [ ] **Step 7: Commit**

```bash
git add action.yml src/inputs.ts src/run.ts test/inputs.test.ts test/run.test.ts README.md dist
git commit -m "feat: add the inputs stable-mtime and prepull"
```

---

### Task 8: Action release with pit 0.4.0 and the e2e check (action)

Start this task only after Task 6 is done.

**Files:**
- Modify: `action.yml` (default of `version`), `src/version.ts`, `package.json` and `package-lock.json` (version), `README.md` (each `0.3.2`), `.github/workflows/ci.yml`, `dist/` (rebuild)

**Interfaces:**
- Consumes: the release `v0.4.0` of pit; the inputs of Task 7.
- Produces: the action release `v0.4.0`.

- [ ] **Step 1: Change the pit version** from `0.3.2` to `0.4.0` in the 5 places of CONTRIBUTING.md (pit repository), release chain step 5: `action.yml`, `src/version.ts`, `README.md` (2 places), `.github/workflows/ci.yml` (3 places: `vars.PIT_E2E_VERSION || '0.4.0'`), and the `version` field of `package.json` and `package-lock.json`. Run `grep -rn '0\.3\.2' action.yml src README.md .github package.json` and expect no line.

- [ ] **Step 2: Add the e2e check to `.github/workflows/ci.yml`,** job `e2e`. In the step `Run PitCrew action`, add under `with:`:

```yaml
          stable-mtime: blob
          # Docker is on the Linux runners only.
          prepull: ${{ runner.os == 'Linux' && 'hello-world:latest' || '' }}
```

Add one step after `Verify pit binary`:

```yaml
      - name: Verify stable-mtime and prepull
        if: runner.os == 'Linux'
        shell: bash
        run: |
          set -euo pipefail
          # The file time comes from the blob id: 2000-01-01 plus 7 hex digits as seconds.
          id=$(git ls-files -s action.yml | awk '{print $2}')
          test "$(stat -c %Y action.yml)" = "$((946684800 + 16#${id:0:7}))"
          test -z "$(git status --porcelain)"
          # The pull started in the step of the action. This step reads its result.
          pit garage prepull --wait 2>&1 | tee wait.log
          grep -q 'pit garage: hello-world:latest applied: ' wait.log
          docker image inspect hello-world:latest > /dev/null
```

This step is the check for Review Focus line 2: the worker must live after the step of the action ends. If `wait.log` shows `the pull process stopped early`, stop and report it to the coordinator. Do not make the check weaker.

On macOS and Windows the job keeps `strict: false`, and `stable-mtime: blob` must give exit 0 there. `Verify results file` already requires `pitcrew.undercut.action` on each system.

- [ ] **Step 3: Build and run all checks.** Run: `p1-slot run -- bash -c 'npm run typecheck && npm test && npm run build'`. Expected: pass; `dist/` changed.

- [ ] **Step 4: Commit**

```bash
git add action.yml src/version.ts package.json package-lock.json README.md .github/workflows/ci.yml dist
git commit -m "action: pit 0.4.0"
```

- [ ] **Step 5 (coordinator and operator):** open the pull request. The job `e2e` runs when the variable `PIT_E2E` is `true`; it must pass on the 4 runner types. Then the operator pushes the tag `v0.4.0` of the action and the release workflow moves `v0` (CONTRIBUTING.md, release chain steps 5 and 6).

---

## Deviations from the spec text

- Result lines use the present pattern `pit undercut: stable_mtime skipped: ...` and not the bare `stable-mtime skipped: ...` of spec section 3.1. The words after the colon are the words of the spec.
- `pit garage prepull` writes no record to the results file. The spec asks only for the log in the results folder. `pit summary` thus shows no prepull row.
- `--time blob` is the default from the first version (the K1 result), so the spec sentence "The default mode is `fixed` until check K1 passes" has no code.

## Coordinator rulings on open questions (2026-12-04)

1. Worker life: tasks 5 and 8 test the next-step case. If the runner stops the worker, the action input changes to a two-step form; that is a new ruling, not a silent change.
2. Prepull numbers: postgres and redis -24 %; mysql and elasticsearch -13 % (bench run 47377255656, n=15).
3. Bench run id for the docs and CHANGELOG: 47377255656.
4. The line format `pit undercut: stable_mtime ...` is accepted.
5. No prepull row in `pit summary` for 0.4.0.
6. Submodule files keep their times in blob mode; the docs state this limit.
7. The release commit changes `## 0.3.2 (not released)` to the released header.
8. pit work: branch feat/v040 in worktree /srv/work/pitcrew-pit-v040. Action work: branch feat/v040 in worktree /srv/work/pitcrew-action-v040.
