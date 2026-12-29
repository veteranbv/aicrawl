---- MODULE WebSyncCursorLifecycle ----
\* @covers: internal/sync/websync/answer.go
\* @covers: internal/app/app.go
\* @covers: internal/archive/write.go
\* @covers: internal/sync/chatgptweb/live.go
\* @covers: internal/sync/claudeweb/live.go
\*
\* Models bounded live web sync pagination, provider_updated_at cursor
\* monotonicity, runs that stop at their limit, and single-transaction SQLite
\* archive commits across consecutive sync cycles. Fetched details stay in memory
\* until they are committed.
\* WebSyncBackfillLifecycle follows the individual conversations.
\* How a source is hashed, and so when an import is skipped, is not modeled.
\* A run that is refused because of its options or a missing config file ends before the model starts.
\* Commands that only read the archive, and what they print, are not modeled.
\* Neither is which copy of a conversation the archive keeps, how its text gets into the search
\* index in the same transaction, nor what a command prints,
\* such as the warning of a run that stops at its limit.
EXTENDS Naturals

CONSTANTS
    PageSize,
    MaxConversations,
    FeedLen,
    MaxRuns

VARIABLES
    phase,               \* {"idle", "paginating", "seeded_fetch", "fetched_batch", "no_changes", "source_import", "aborted"}
    offset,              \* 0..FeedLen (current pagination offset)
    nextExpectedOffset,  \* 0..FeedLen (ghost tracker for contiguous pagination)
    fetched,             \* 0..MaxConversations (accessible details fetched in current run)
    skippedInacc,        \* 0..FeedLen (details that the provider's API refused with 403/404/410 in current run)
    capped,              \* TRUE when the current run left an item, past MaxConversations or past an error
    maxObservedAt,       \* 0..2 (candidate provider_updated_at cursor in current run)
    maxProcessedTs,      \* 0..2 (max timestamp among actually processed items in current run)
    cursorAfter,         \* 0..2 (watermark loaded from sync_state at start of run)
    dbCursorKind,        \* {"none", "source_hash", "provider_updated_at"}
    dbCursorAt,          \* 0..2 (persisted provider_updated_at watermark)
    highWatermark,       \* 0..2 (ghost max persisted provider_updated_at across all runs)
    dbSyncEpoch,         \* 0..MaxRuns (persisted conversation/cursor commit epoch)
    dbStatusEpoch,       \* 0..MaxRuns (persisted conversation_sync_status commit epoch)
    runsLeft             \* 0..MaxRuns

vars == <<
    phase, offset, nextExpectedOffset, fetched, skippedInacc, capped,
    maxObservedAt, maxProcessedTs, cursorAfter,
    dbCursorKind, dbCursorAt, highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft
>>

Min(a, b) == IF a < b THEN a ELSE b
Max(a, b) == IF a > b THEN a ELSE b

TypeOK ==
    /\ phase \in {"idle", "paginating", "seeded_fetch", "fetched_batch", "no_changes", "source_import", "aborted"}
    /\ offset \in 0..FeedLen
    /\ nextExpectedOffset \in 0..FeedLen
    /\ fetched \in 0..MaxConversations
    /\ skippedInacc \in 0..FeedLen
    /\ capped \in BOOLEAN
    /\ maxObservedAt \in 0..2
    /\ maxProcessedTs \in 0..2
    /\ cursorAfter \in 0..2
    /\ dbCursorKind \in {"none", "source_hash", "provider_updated_at"}
    /\ dbCursorAt \in 0..2
    /\ highWatermark \in 0..2
    /\ dbSyncEpoch \in 0..MaxRuns
    /\ dbStatusEpoch \in 0..MaxRuns
    /\ runsLeft \in 0..MaxRuns

Init ==
    /\ phase = "idle"
    /\ offset = 0
    /\ nextExpectedOffset = 0
    /\ fetched = 0
    /\ skippedInacc = 0
    /\ capped = FALSE
    /\ maxObservedAt = 0
    /\ maxProcessedTs = 0
    /\ cursorAfter = 0
    /\ dbCursorKind = "none"
    /\ dbCursorAt = 0
    /\ highWatermark = 0
    /\ dbSyncEpoch = 0
    /\ dbStatusEpoch = 0
    /\ runsLeft = MaxRuns

\* Load existing provider_updated_at cursor and begin paginated live sync.
StartPaginatedSync == \* internal/app/app.go:955
    /\ phase = "idle"
    /\ runsLeft > 0
    /\ LET loaded == IF dbCursorKind = "provider_updated_at" THEN dbCursorAt ELSE 0
       IN /\ cursorAfter' = loaded
          /\ maxObservedAt' = loaded
          /\ maxProcessedTs' = 0
    /\ phase' = "paginating"
    /\ offset' = 0
    /\ nextExpectedOffset' = 0
    /\ fetched' = 0
    /\ skippedInacc' = 0
    /\ capped' = FALSE
    /\ runsLeft' = runsLeft - 1
    /\ UNCHANGED <<dbCursorKind, dbCursorAt, highWatermark, dbSyncEpoch, dbStatusEpoch>>

\* Load existing provider_updated_at cursor and begin seeded app-cache detail sync.
StartSeededSync == \* internal/sync/chatgptweb/live.go:162
    /\ phase = "idle"
    /\ runsLeft > 0
    /\ LET loaded == IF dbCursorKind = "provider_updated_at" THEN dbCursorAt ELSE 0
       IN /\ cursorAfter' = loaded
          /\ maxObservedAt' = loaded
          /\ maxProcessedTs' = 0
    /\ phase' = "seeded_fetch"
    /\ offset' = 0
    /\ nextExpectedOffset' = 0
    /\ fetched' = 0
    /\ skippedInacc' = 0
    /\ capped' = FALSE
    /\ runsLeft' = runsLeft - 1
    /\ UNCHANGED <<dbCursorKind, dbCursorAt, highWatermark, dbSyncEpoch, dbStatusEpoch>>

\* Captured --source import sharing the same web source_kind.
StartCapturedSourceImport == \* internal/app/app.go:929
    /\ phase = "idle"
    /\ runsLeft > 0
    /\ phase' = "source_import"
    /\ offset' = 0
    /\ nextExpectedOffset' = 0
    /\ fetched' = 0
    /\ skippedInacc' = 0
    /\ capped' = FALSE
    /\ maxObservedAt' = 0
    /\ maxProcessedTs' = 0
    /\ cursorAfter' = 0
    /\ runsLeft' = runsLeft - 1
    /\ UNCHANGED <<dbCursorKind, dbCursorAt, highWatermark, dbSyncEpoch, dbStatusEpoch>>

\* Missing IDs use server slots. A nonempty page without any IDs fails validation.
\* Process one whole list page. Details are fetched until MaxConversations, or until an
\* error after at least one of them; an item past that is left for the next run and never
\* read for its timestamp, so an unfetched item cannot move the cursor.
FetchListPage == \* internal/sync/chatgptweb/live.go:178
    /\ phase = "paginating"
    /\ ~capped
    /\ offset < FeedLen
    /\ LET pageAvail == Min(PageSize, FeedLen - offset)
       IN \E valid \in 1..pageAvail :
          \E okCount \in 0..Min(valid, MaxConversations - fetched) :
          \E inaccCount \in 0..(valid - okCount) :
          \E ts \in 0..2 :
            LET left == valid - okCount - inaccCount
            IN /\ left > 0 => fetched + okCount > 0
               /\ skippedInacc + inaccCount <= FeedLen
               /\ fetched' = fetched + okCount
               /\ skippedInacc' = skippedInacc + inaccCount
               /\ capped' = (left > 0)
               /\ maxObservedAt' = Max(maxObservedAt, ts)
               /\ maxProcessedTs' = Max(maxProcessedTs, ts)
               /\ nextExpectedOffset' = offset + pageAvail
               /\ offset' = offset + pageAvail
               /\ UNCHANGED <<phase, cursorAfter, dbCursorKind, dbCursorAt,
                              highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* Stop pagination because an item timestamp is <= cursorAfter (older or equal).
StopAtCursorWatermark == \* internal/sync/claudeweb/live.go:206
    /\ phase = "paginating"
    /\ cursorAfter > 0
    /\ fetched = 0
    /\ \E olderTs \in 1..cursorAfter :
        /\ maxObservedAt' = Max(maxObservedAt, olderTs)
        /\ maxProcessedTs' = Max(maxProcessedTs, olderTs)
        /\ phase' = "no_changes"
        /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, capped, cursorAfter,
                       dbCursorKind, dbCursorAt, highWatermark,
                       dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* Complete seeded detail fetch (or all inaccessible). The IDs come from the app
\* cache, not from the list, so their timestamps never reach the cursor.
FinishSeededFetch == \* internal/sync/chatgptweb/live.go:269
    /\ phase = "seeded_fetch"
    /\ \E okCount \in 0..1 :
        /\ fetched' = okCount
        /\ skippedInacc' = 1 - okCount
        /\ phase' = IF okCount = 1 THEN "fetched_batch" ELSE "no_changes"
    /\ UNCHANGED <<offset, nextExpectedOffset, capped, maxObservedAt, maxProcessedTs, cursorAfter,
                   dbCursorKind, dbCursorAt, highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* A paginated sync fetched >= 1 conversation and stopped at its limit, at the end
\* of the list, or at the cursor.
FinishPaginatedFetch == \* internal/app/app.go:1030
    /\ phase = "paginating"
    /\ fetched > 0
    /\ (capped \/ offset = FeedLen \/ cursorAfter > 0)
    /\ phase' = "fetched_batch"
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, capped, maxObservedAt,
                   maxProcessedTs, cursorAfter, dbCursorKind, dbCursorAt,
                   highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* All paginated items were inaccessible (403/404/410) or filtered -> enter no_changes.
EnterNoChanges == \* internal/sync/chatgptweb/live.go:257
    /\ phase = "paginating"
    /\ fetched = 0
    /\ (cursorAfter > 0 \/ skippedInacc > 0)
    /\ (offset = FeedLen \/ skippedInacc > 0)
    /\ phase' = "no_changes"
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, capped, maxObservedAt,
                   maxProcessedTs, cursorAfter, dbCursorKind, dbCursorAt,
                   highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* Atomic single-transaction commit of conversations, monotonic provider_updated_at
\* cursor, and inaccessible statuses.
\* A run that stopped at its limit or at an error stores where to resume and keeps the cursor.
CommitLiveSyncAtomic == \* internal/archive/write.go:148
    /\ phase = "fetched_batch"
    /\ LET nextKind ==
               IF capped \/ maxObservedAt > 0 THEN "provider_updated_at"
               ELSE IF dbCursorKind = "provider_updated_at" THEN "provider_updated_at"
               ELSE "source_hash"
           nextAt ==
               IF nextKind /= "provider_updated_at" THEN 0
               ELSE IF capped THEN dbCursorAt
               ELSE Max(dbCursorAt, maxObservedAt)
       IN /\ dbCursorKind' = nextKind
          /\ dbCursorAt' = nextAt
          /\ highWatermark' = Max(highWatermark, nextAt)
    /\ dbSyncEpoch' = dbSyncEpoch + 1
    /\ dbStatusEpoch' = dbSyncEpoch + 1
    /\ phase' = "idle"
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, capped,
                   maxObservedAt, maxProcessedTs, cursorAfter, runsLeft>>

\* Handled transaction rollback (parse error, invalid status, or SQLite error):
\* database stays completely unchanged.
RollbackLiveSyncAtomic == \* internal/archive/write.go:192
    /\ phase = "fetched_batch"
    /\ phase' = "aborted"
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, capped, maxObservedAt,
                   maxProcessedTs, cursorAfter, dbCursorKind, dbCursorAt,
                   highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* Atomic single-transaction commit of no-change check (inaccessible statuses + monotonic cursor).
CommitNoChangesAtomic == \* internal/archive/write.go:239
    /\ phase = "no_changes"
    /\ LET nextKind ==
               IF maxObservedAt > 0 THEN "provider_updated_at"
               ELSE IF dbCursorKind = "provider_updated_at" THEN "provider_updated_at"
               ELSE dbCursorKind
           nextAt ==
               IF nextKind = "provider_updated_at" THEN Max(dbCursorAt, maxObservedAt)
               ELSE 0
       IN /\ dbCursorKind' = nextKind
          /\ dbCursorAt' = nextAt
          /\ highWatermark' = Max(highWatermark, nextAt)
    /\ dbSyncEpoch' = dbSyncEpoch + 1
    /\ dbStatusEpoch' = dbSyncEpoch + 1
    /\ phase' = "idle"
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, capped, maxObservedAt,
                   maxProcessedTs, cursorAfter, runsLeft>>

\* Captured --source import preserves an existing provider_updated_at cursor rather than clobbering it.
CommitCapturedSourceAtomic == \* internal/archive/write.go:371
    /\ phase = "source_import"
    /\ dbCursorKind' = IF dbCursorKind = "provider_updated_at" THEN "provider_updated_at" ELSE "source_hash"
    /\ dbCursorAt' = IF dbCursorKind = "provider_updated_at" THEN dbCursorAt ELSE 0
    /\ dbSyncEpoch' = dbSyncEpoch + 1
    /\ dbStatusEpoch' = dbSyncEpoch + 1
    /\ phase' = "idle"
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, capped, maxObservedAt,
                   maxProcessedTs, cursorAfter, highWatermark, runsLeft>>

\* Explicit terminal stutter so TLC keeps deadlock checking enabled everywhere else.
Terminated ==
    /\ (phase = "aborted" \/ (phase = "idle" /\ runsLeft = 0))
    /\ UNCHANGED vars

Next ==
    \/ StartPaginatedSync
    \/ StartSeededSync
    \/ StartCapturedSourceImport
    \/ FetchListPage
    \/ StopAtCursorWatermark
    \/ FinishSeededFetch
    \/ FinishPaginatedFetch
    \/ EnterNoChanges
    \/ CommitLiveSyncAtomic
    \/ RollbackLiveSyncAtomic
    \/ CommitNoChangesAtomic
    \/ CommitCapturedSourceAtomic
    \/ Terminated

\* Safety invariants
NoSkippedPageItem ==
    (phase = "paginating") => (offset = nextExpectedOffset)

CursorMonotonic ==
    /\ (highWatermark > 0) => (dbCursorKind = "provider_updated_at" /\ dbCursorAt >= highWatermark)
    /\ (dbCursorKind = "provider_updated_at") => (dbCursorAt >= highWatermark)

NoCursorPastUnfetched ==
    maxObservedAt <= Max(cursorAfter, maxProcessedTs)

CappedRunKeepsCursor ==
    (capped /\ phase \in {"idle", "aborted"}) => (dbCursorAt = cursorAfter)

AtomicSyncConsistency ==
    (phase \in {"idle", "aborted"}) => (dbSyncEpoch = dbStatusEpoch)
====
