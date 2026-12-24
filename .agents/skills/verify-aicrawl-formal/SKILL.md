---
name: verify-aicrawl-formal
description: >-
  Verify aicrawl formal TLA+ models and source-code sync whenever changing live
  web sync pagination, cursor persistence, archive sync transactions, browser
  profile launch, or CDP session/origin allowlist code, or when editing specs
  under formal/tla/. Runs strict drift checks and TLC with zero dead actions.
---

# Verify aicrawl Formal Models

Use this skill before finishing any change that touches a file covered by the
TLA+ specifications under `formal/tla/`, or any edit to the specs themselves.

## Why TLA+ and TLC

The models guard stateful multi-step boundaries where unit tests rarely explore
every interleaving: paginated offset advancement across inaccessible details,
monotonic `provider_updated_at` cursor carryover across normal, seeded, and
captured-source runs, runs that stop at `--max-conversations` and continue
later, single-transaction SQLite commit atomicity, temp-file
cleanup on rollback, child browser process reaping vs. kill races, first-run
login boundaries, and CDP origin allowlist enforcement.

TLC exhaustively checks every reachable state inside explicit finite bounds in
under a second, both locally via `formal/tla/run_tlc.py` and in
`.github/workflows/ci.yml` against SHA-256-pinned `tla2tools.jar` `v1.7.4`
(`936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`).

## Sync Policy

The specs declare explicit `\* @covers: <repo-relative-path>` headers and
inline `\* <repo-relative-path>:<line>` action anchors. They omit
`\* @sync-commit:` so `formal/tla/check_spec_drift.py` tracks each spec's git
last-modified commit automatically on `main` (and uses `--pr-base` on pull
requests).

## Coverage Map

### Web Sync Cursor and Archive Commit Lifecycle

- **Promise:** Bounded live web sync advances pagination offsets contiguously
  without skipping items, keeps `provider_updated_at` cursors monotonic across
  normal, seeded, and captured-source runs, never counts a conversation left by
  `--max-conversations` as fetched and reaches all of them in later runs, commits conversations,
  cursor, and inaccessible status rows in one atomic SQLite transaction, and
  deletes private temp batch files on every handled exit.
- **Harm if broken:** Silently skipped conversations, rewound or clobbered sync
  cursors, split-brain SQLite state after interrupted syncs, or leaked private
  temp JSON files on disk.

| Spec | Covered Files | Invariants | Explicit Bounds |
| :--- | :--- | :--- | :--- |
| `WebSyncCursorLifecycle.tla` / `.cfg` | `internal/app/app.go`, `internal/archive/write.go`, `internal/sync/chatgptweb/live.go`, `internal/sync/claudeweb/live.go` | `TypeOK`, `NoSkippedPageItem`, `CursorMonotonic`, `NoCursorPastUnfetched`, `CappedRunKeepsCursor`, `AtomicSyncConsistency`, `NoLeakedTempFileOnHandledExit` | `PageSize = 2`, `MaxConversations = 3`, `FeedLen = 4`, `MaxRuns = 2`, timestamps in `0..2` |
| `WebSyncBackfillLifecycle.tla` / `.cfg` | `internal/sync/websync/progress.go`, `internal/sync/chatgptweb/live.go`, `internal/sync/claudeweb/live.go` | `TypeOK`, `NothingCoveredIsUnfetched`, `FinishedRunCoversTheList`, `EverythingIsFetchedInTheEnd` | 3 conversations, `Limit = 1`, `MaxTime = 2` |

### Browser Profile Launch and CDP Session Lifecycle

- **Promise:** Dedicated browser profile launch reuses live CDP endpoints
  without spawning a second browser, detects early child exit without calling
  `Process.Kill()` on an already-reaped PID, kills and reaps timed-out launches,
  stops before CDP fetch or archive writes on first-run `login_required`,
  enforces the provider origin allowlist on both CDP targets and fetch URLs, and
  closes the CDP WebSocket at every terminal state.
- **Harm if broken:** PID-reuse kill races, orphaned browser processes on failed
  launches, unintended archive writes before login, cross-origin or
  userinfo-bearing CDP fetches, or leaked WebSocket sessions.

| Spec | Covered Files | Invariants | Explicit Bounds |
| :--- | :--- | :--- | :--- |
| `BrowserLaunchCDPLifecycle.tla` / `.cfg` | `internal/app/app.go`, `internal/sync/browser/launch.go`, `internal/sync/browser/session.go`, `internal/sync/cdp/fetch.go` | `TypeOK`, `NoKillAfterReap`, `NoOrphanProcessOnFailedLaunch`, `ReuseNeverSpawnsBrowser`, `FirstRunNeverWritesArchive`, `FetchRequiresAllowedOrigin`, `CDPClosedAtTerminal` | Single launch/attach and fetch cycle across `missing`/`present` profiles and `none`/`stale`/`live` port files |

## Assumptions and Exclusions

- **Unmaskable `SIGKILL` / power loss:** `WebSyncCursorLifecycle.tla` models
  handled rollback and SQLite transaction atomicity, not `SIGKILL` strictly
  between `writeLiveSyncTemp` and `defer cleanup()` (which can leave a private
  `0600` temp file in the live-sync cache directory).
- **OS PID reuse after successful launch:** `BrowserLaunchCDPLifecycle.tla`
  models process reaping during `LaunchProfile` startup and failure paths; it
  excludes manual `LaunchResult.Stop()` calls long after a successful launch.
- **Changes between list pages:** `WebSyncBackfillLifecycle.tla` reads the list
  in one step. `TestFetchLiveCappedRunsNeverSkipAConversation` changes
  conversations while the Go code reads the pages.
- **Browser internals and external provider APIs:** Cookies, TLS transport,
  page JavaScript execution, and provider-side list ordering are outside the
  model boundary.

## Verification Workflow

Run all commands from the repository (or worktree) root.

### 1. Check Source Sync and Anchors

Full-history strict drift check (matches `main` CI):

```bash
python3 formal/tla/check_spec_drift.py --repo . --strict --format text
```

PR-scoped strict drift check on a feature branch (matches pull-request CI):

```bash
python3 formal/tla/check_spec_drift.py --repo . --strict --pr-base origin/main --format text
```

### 2. Run TLC Model Checking With Coverage and Dead-Action Failure

Auto-discover `tla2tools.jar` (checks `$TLA2TOOLS_JAR`,
`/usr/local/share/tlaplus/tla2tools.jar`,
`/opt/homebrew/share/tlaplus/tla2tools.jar`,
`~/.local/share/tlaplus/tla2tools.jar`, and `~/.local/share/tla/tla2tools.jar`):

```bash
python3 formal/tla/run_tlc.py --workers 1 --coverage 1 --fail-on-dead-actions
```

To check a single spec rapidly while iterating:

```bash
python3 formal/tla/run_tlc.py --spec WebSyncCursorLifecycle --workers 1 --coverage 1 --fail-on-dead-actions
```

On CI runners using the pinned `v1.7.4` JAR, enforce its SHA-256 digest:

```bash
python3 formal/tla/run_tlc.py --jar /path/to/tla2tools.jar --expected-sha256 936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88 --workers 1 --coverage 1 --fail-on-dead-actions
```

### 3. Read the Verdict: Real Code Bug vs. Modeling Drift

- **Drift check (`check_spec_drift.py`):**
  - Exit `0`: both specs are `in_sync` with valid `@covers:` headers and
    `path:line` anchors.
  - Exit `2`: at least one spec is `stale`, has `broken_anchors`, or is
    `unanchored` under `--strict`. Re-run with `--format json` to inspect exact
    broken lines or changed covered files.
  - Exit `1`: invalid arguments or git error (ensure full git history is
    available).
- **Model check (`run_tlc.py`):**
  - Exit `0`: every spec completed without invariant violations, deadlocks, or
    dead actions (`dead=0`).
  - Exit `1`: invariant violation, deadlock, dead action (`0` executions),
    timeout, or missing completion/coverage output.
  - Exit `2`: missing `tla2tools.jar`/`java`, unpaired `.tla`/`.cfg`, or SHA-256
    mismatch.
- **Separating a real code bug from modeling drift:**
  1. Map every action in the TLC counterexample trace back to its
     `\* <path>:<line>` anchor in the `.tla` file.
  2. Read the Go implementation at each anchored line and check whether the
     real code permits that exact sequence of steps and guards.
  3. If the real code allows the counterexample, fix the Go code and add a
     regression test. Never weaken an invariant to force a pass.
  4. If the real code already prevents that step after an intentional refactor,
     update the `.tla` action and its `path:line` anchors to match the code,
     then re-run both `check_spec_drift.py --strict` and `run_tlc.py --workers 1
     --coverage 1 --fail-on-dead-actions`.

### 4. Inspect Reachable Graphs Visually

To render a spec's reachable state graph as a Mermaid diagram or review
shortest counterexamples and dead actions in plain English, invoke the
`statechart` skill by name.

### 5. Keep Specs Synced After Future Merges

Only update a `.tla` spec (which advances its git last-modified sync point)
after verifying every modeled action, guard, atomicity boundary, and
`path:line` anchor matches the changed Go code and both checks exit `0`. For
periodic post-merge reconciliation, use the `maintain-formal-verification-skill`
skill by name.
