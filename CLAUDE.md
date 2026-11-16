# Sift — agent entry point

Read `docs/02-agent-instructions.md` completely before touching anything. It is the build contract and it wins over your defaults. Then, as the task needs them: `docs/04-tasks.md` (the ordered plan, two tracks), `docs/03-system-architecture.md` (the design, cited as §n everywhere), `docs/05-design-spec.md` (UI).

## Where the work is

Linear, project **Sift** (issue key `SIF-`). Every task in `docs/04-tasks.md` is an issue. Filter by the `platform` label — `android`, `ios`, `shared` — to get your queue. Within a track, issues are blocked in order: work the single unblocked one. Process rules live in the Linear project document *Working Agreement — Agents and Humans*.

The board's **Human Needed** column is where an issue goes the moment it needs a person — a decision, an input only a human has, or verification of finished work — with a comment saying exactly what. Never start an issue that sits there. Column meanings: Working Agreement §1a and `docs/02-agent-instructions.md` (Read the board).

## The rules agents break most often

- **Every piece of work is a Linear issue before it starts.** No issue, no branch. When the owner asks for something the board does not have, create the issue (Scope, Acceptance, the owner's words as Source), then start it.
- **Pull before you start.** `git checkout main && git pull`, every time, then branch from the issue's `gitBranchName`. Never branch from, or merge onto, a stale main.
- **Every change ships with its tests in the same commit.** A new function, handler, template control, rule, migration or configuration variable gets a test that fails without it. `make test` runs the coverage gate (`scripts/coverage-gate.sh`); a package under its floor fails the build, and the floors only go up.
- Do not start an issue whose blocker is not Done, and do not start one nobody assigned to you.
- The Android oracle is `testdata/android/debuglog-mock-5.24.7.40.txt`. If parser output for it changes, a test changes deliberately with it.
- Never infer the iOS grammar from the Android one. There is no iOS parser until `docs/reference/ios-debuglog-anatomy.md` and real sample logs exist.
- Dependency direction: `web → {ingest, analyze} → parse`. `parse` imports nothing else in `internal/`; nor does `retrace`, which only `ingest` imports. `ingest`, `analyze`, `web` may import `store` and `files`.
- Stop and ask on: a new dependency, diverging from a settled §, scope the docs do not name, anything about the zip layout or the iOS format.
- Every write under `DATA_DIR` is atomic. Migrations are append-only. Raw logs are never mutated. Errors reach the admin as sentences.

## Commands

`make build` · `make test` · `make lint` · `make run` · `make image` · `make size` · `make cover-gaps` — `make test` measures coverage across the module and fails under the floors in `scripts/coverage-gate.sh`; `make cover-gaps` lists the functions no test reaches.

`make e2e` drives the real UI in a headless browser and `make shot PAGE=/submissions/… OUT=shot.png` photographs one page of a running server — that is how you *see* the UI instead of guessing. Both live under the `e2e` build tag and are invisible to `make build`/`make test`. Read `e2e/README.md` before adding a test or debugging a red run.

## Line endings

`.gitattributes` pins LF everywhere and marks `testdata/` as binary. Do not change it: the sidecar-index tests depend on byte-exact fixtures, and this machine has `core.autocrlf=true`.

## Commits and pushes — owner's rules

- **Never add Claude as an author or co-author.** No `Co-Authored-By:` trailer, no `Claude-Session:` trailer, no "Generated with" line — on any commit, ever. The commit author is the person whose machine ran it.
- Commit messages are meaningful: a subject that says what changed and why, and a body that says what a reviewer needs to know (which task, what acceptance was verified, anything left open).
- One task per commit where practical; reference the Linear id (`SIF-12`) in the subject.
- **Push after every commit.** The remote branch is kept current at all times; never leave local commits unpushed.
- **Merge only on a green run.** `make build && make test && make lint` (and `make e2e` when the UI changed) chained with `&&` in the same command as the merge, so a red suite stops it; a `;` chain merged a red pull request once. Never pipe a suite through `grep` or `tail` inside that chain either — a pipeline's exit code is the last command's, and that hid a red suite twice.
