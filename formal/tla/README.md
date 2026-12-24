# Formal TLA+ Specifications

This directory holds executable TLA+ models for `aicrawl`'s stateful web sync,
browser launch, and Chrome DevTools Protocol (CDP) boundaries. Every committed
specification models production code on `main` and is model-checked by TLC in
CI.

## Conventions

- Every `<Spec>.tla` file must have a matching `<Spec>.cfg` file with the same
  stem.
- Each `<Spec>.tla` must declare `---- MODULE <Spec> ----`, end with `====`,
  and extend only standard TLA+ modules (`Naturals`, `Integers`, `Sequences`,
  `FiniteSets`, `TLC`) so specs run identically under CI's pinned `v1.7.4` JAR
  and newer local TLC builds.
- Declare covered source files in header comments with one
  `\* @covers: <repo-relative-path>` line per file, and annotate actions with
  `\* <repo-relative-path>:<line>` anchors. Omit `\* @sync-commit:` so
  `check_spec_drift.py` tracks each spec's git commit history automatically.
- Add an explicit `Terminated` stuttering step on valid terminal states so TLC
  deadlock checking remains enabled.
- Keep `CONSTANTS` bounded so every model checks exhaustively in under a second.

## Running Locally

Both `check_spec_drift.py` and `run_tlc.py` use the Python standard library
only. `run_tlc.py` executes TLC inside an isolated temporary directory so no
`states/` or `*_TTrace_*.tla` files enter the working tree.

```bash
# Check all specs for broken anchors and git commit drift (strict mode)
python3 formal/tla/check_spec_drift.py --repo . --strict --format text

# Check PR-scoped drift against origin/main on a feature branch
python3 formal/tla/check_spec_drift.py --repo . --strict --pr-base origin/main --format text

# Run all specs with action coverage and fail closed on dead actions
python3 formal/tla/run_tlc.py --workers 1 --coverage 1 --fail-on-dead-actions

# Run a single spec with JSON summary output
python3 formal/tla/run_tlc.py --spec WebSyncCursorLifecycle --workers 1 --coverage 1 --fail-on-dead-actions --json
```

## CI Verification

`.github/workflows/ci.yml` runs the `tla` job with `fetch-depth: 0` on every
pull request, push to `main`, and `workflow_dispatch`:

1. Runs `formal/tla/check_spec_drift.py --repo . --strict` (with `--pr-base` on
   pull requests) to fail closed on stale specs, broken `path:line` anchors, or
   missing `@covers:` headers.
2. Downloads immutable `tlaplus/tlaplus` `v1.7.4` `tla2tools.jar`, verifies its
   SHA-256 digest (`936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`),
   and runs `formal/tla/run_tlc.py --workers 1 --coverage 1 --fail-on-dead-actions`.

## Specification Inventory

| Spec | Covered Files | Key Invariants |
| :--- | :--- | :--- |
| `WebSyncCursorLifecycle.tla` / `.cfg` | `internal/app/app.go`, `internal/archive/write.go`, `internal/sync/chatgptweb/live.go`, `internal/sync/claudeweb/live.go` | `NoSkippedPageItem`, `CursorMonotonic`, `NoCursorPastUnfetched`, `CappedRunKeepsCursor`, `AtomicSyncConsistency`, `NoLeakedTempFileOnHandledExit` |
| `WebSyncBackfillLifecycle.tla` / `.cfg` | `internal/sync/websync/progress.go`, `internal/sync/chatgptweb/live.go`, `internal/sync/claudeweb/live.go` | `NothingCoveredIsUnfetched`, `FinishedRunCoversTheList`, `EverythingIsFetchedInTheEnd` |
| `BrowserLaunchCDPLifecycle.tla` / `.cfg` | `internal/app/app.go`, `internal/sync/browser/launch.go`, `internal/sync/browser/session.go`, `internal/sync/cdp/fetch.go` | `NoKillAfterReap`, `NoOrphanProcessOnFailedLaunch`, `ReuseNeverSpawnsBrowser`, `FirstRunNeverWritesArchive`, `FetchRequiresAllowedOrigin`, `CDPClosedAtTerminal` |
