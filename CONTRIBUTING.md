# Contributing

Thanks for your interest in kb-engine.

## Workflow

1. Branch from `main` (`feat/...`, `fix/...`, `chore/...`).
2. Develop test-first (TDD): a failing `test(...)` commit, then a `feat(...)` /
   `fix(...)` commit that makes it pass.
3. Run the full gate before pushing: `just ci`.
4. Open a pull request. CI must be green and the PR reviewed before merge;
   history on `main` is linear (squash or rebase).

## Conventions

- **Commits**: Conventional Commits (`feat:`, `fix:`, `test:`, `refactor:`,
  `docs:`, `chore:`).
- **Architecture**: Clean Architecture + DDD — see
  [docs/adr/0001-architecture.md](docs/adr/0001-architecture.md). Business
  invariants live in `internal/domain`; handlers and the CLI carry no business
  logic; repository interfaces live with their consumer (`internal/usecase`).
- **Tooling**: `just` for tasks, `golangci-lint` for linting, `gofmt` for
  formatting.
- **Frontend bundle**: `frontend/dist` is a build artifact and is **not**
  committed — run `just web` once after cloning, and again after any change under
  `frontend/`. Everything that compiles Go reads it from disk through `go:embed`,
  so without it even `just test` fails; the pre-push gate says what to run. It
  used to be committed, and every second branch touching the UI then conflicted
  on generated files that have no correct side in a merge.

## Blocked and deferred work

An issue nobody can start, and an issue nobody has started yet, look identical
from the outside. Label the difference so the tracker keeps meaning what it says:

- **`blocked`** — the work cannot begin. Say what blocks it and what would
  unblock it.
- **`deferred`** — the work was postponed on purpose. Say why, and name the date
  or the condition that brings it back.

Both labels require a comment in this shape, so that the reason survives the
person who knew it:

```
⏸ DEFERRED — decided <date>
Why: …
What clears it: …
Revisit no earlier than: YYYY-MM-DD
```

A pull request that stalls carries the same label and the same comment. A label
without a stated reason and date rots into "someone will remember" — which is
the failure this project keeps finding in its own automation.

Work we decided **not** to do is neither of these: close it with reason
`not planned`, keep the rationale in the closing comment, and say what would
change the decision. Closed issues stay searchable; the open list stays a list
of work.

## Local checks

```sh
just web         # build the dashboard bundle (first clone / after frontend/ changes)
just test        # unit tests
just test-race   # race detector
just lint        # golangci-lint
just cover       # coverage summary
just ci          # everything CI runs
```

### Release notes at pre-push

For each destination tag `vX.Y.Z`, the hook reads `CHANGELOG.md` from the
commit sent by Git (lightweight and annotated tags both work). The first
version section below Unreleased must match `[X.Y.Z]` and contain a nonempty list item.
HTML comments and reference definitions do not count. It must be new since the highest reachable previous
version tag on the project's linear release history. If the journal lists a
preceding version, its tag must agree with that history.

A first release can have no previous tag and only its own version section.
A shallow clone, missing prior tag referenced by the journal, or unreadable
release journal blocks the check. Restore the full history and release tags
before retrying. No network access is needed by the check.

Branches in the same push are checked independently against `origin/main`
using their outgoing commits. With no ref input the branch check uses HEAD.
Run `scripts/gates/push-changelog-test.sh` for the offline regression suite.
It creates a temporary local bare remote, prints the fixture directory and
invokes the hook directly with unrelated build and scanning tools stubbed.

### Diagnosing local Go checks (#904)

Use Bash, Python 3.9+, Node 24 and Go 1.27.4 or newer (check **both**
`go.mod` files). CI currently selects the latest Go 1.27 patch and
golangci-lint v2.15.0. Check the **compiler used to build** the v2 linter.
For Go 1.27 use v2.13 or newer, built with Go 1.27 or newer. For example, 2.12.2 built with
Go 1.26.2 fails preflight, 2.16.0 built with Go 1.27.4 passes that check.
Select a compatible installation for one invocation with
`PATH="/path/to/compatible/bin:$PATH" just qa-preflight`.

```sh
just qa-preflight    # versions, paths, frontend/dist/index.html, TCP, Unix, macOS test keychain
just qa-diagnose     # uncached Go tests in both modules, continuing after failures
python3 -B scripts/gates/test_local_qa.py  # offline runner fixtures

# Independent reruns from the repository root
go test -count=1 ./...
(cd desktop && go test -count=1 ./...)
go test -count=1 ./internal/adapter/keychain  # on macOS uses temporary test stores
(cd desktop && go test -json -count=20 -run '^TestKbAuth_Copy$' .)
```

For the last command compare `Elapsed` on the individual test pass/fail
events. The shell helper in `desktop/access_test.go` simulates success, an
unexpected response and silence. The 300 ms timeout in the last case is
intentional. A passing sample does not establish why an earlier run timed out.

`just ci` checks prerequisites before the existing parity checks and jobs.
It retains automatic bundle creation when the dist directory is absent.
Diagnostics require a built bundle and do not install dependencies.
The diagnostic test processes drop LEDGER and KB_, KBENGINE_ and DVK_ settings
so live workbooks, storage and browser tests are not activated by inheritance.
Remove test-selection overrides from GOFLAGS before running the checks. The
socket probes listen locally without connecting to external hosts. On macOS
the probe creates and disposes of a uniquely located temporary keychain only.

Exit codes are 0 for completed checks, 1 for failed tests or discovery,
2 for incompatible tools or missing prerequisites, 3 for incomplete coverage
due to unavailable capabilities. A failed test always wins over skips, even
if its output mentions bind. A bad linter or Node version still allows Go
diagnostics to run. Only the full gate checks race, coverage and other CI jobs.

With all probes available, diagnostics run both unfiltered module commands.
Otherwise `go list` supplies the package inventory. Each SKIP names a module,
package and missing capability. The summary counts test commands and omitted
packages (or whole modules on discovery failure). The isolated helper is
still run when the main desktop package is omitted.

ponytail: classification is per package, so independent tests in a mixed
package may remain unchecked. Keep `needs()` and `TCP` in
`scripts/gates/local_qa.py` in sync with new listeners. Unclassified packages
run by default. Split mixed packages or add explicit test groups if finer
diagnostics become necessary.
