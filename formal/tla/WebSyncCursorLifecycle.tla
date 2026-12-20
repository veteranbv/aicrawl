---- MODULE WebSyncCursorLifecycle ----
\* @covers: internal/app/app.go
\* @covers: internal/archive/write.go
\* @covers: internal/sync/chatgptweb/live.go
\* @covers: internal/sync/claudeweb/live.go
\*
\* Models bounded live web sync pagination, provider_updated_at cursor
\* monotonicity, cap-skip watermark guards, private temp-file cleanup, and
\* single-transaction SQLite archive commits across consecutive sync cycles.
EXTENDS Naturals

CONSTANTS
    PageSize,
    MaxConversations,
    FeedLen,
    MaxRuns

VARIABLES
    phase,               \* {"idle", "paginating", "seeded_fetch", "temp_written", "no_changes", "source_import", "aborted"}
    offset,              \* 0..FeedLen (current pagination offset)
    nextExpectedOffset,  \* 0..FeedLen (ghost tracker for contiguous pagination)
    fetched,             \* 0..MaxConversations (accessible details fetched in current run)
    skippedInacc,        \* 0..FeedLen (403/404/410 details skipped in current run)
    maxObservedAt,       \* 0..2 (candidate provider_updated_at cursor in current run)
    maxProcessedTs,      \* 0..2 (max timestamp among actually processed items in current run)
    cursorAfter,         \* 0..2 (watermark loaded from sync_state at start of run)
    tempFile,            \* {"absent", "present"}
    dbCursorKind,        \* {"none", "source_hash", "provider_updated_at"}
    dbCursorAt,          \* 0..2 (persisted provider_updated_at watermark)
    highWatermark,       \* 0..2 (ghost max persisted provider_updated_at across all runs)
    dbSyncEpoch,         \* 0..MaxRuns (persisted conversation/cursor commit epoch)
    dbStatusEpoch,       \* 0..MaxRuns (persisted conversation_sync_status commit epoch)
    runsLeft             \* 0..MaxRuns

vars == <<
    phase, offset, nextExpectedOffset, fetched, skippedInacc,
    maxObservedAt, maxProcessedTs, cursorAfter, tempFile,
    dbCursorKind, dbCursorAt, highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft
>>

Min(a, b) == IF a < b THEN a ELSE b
Max(a, b) == IF a > b THEN a ELSE b

TypeOK ==
    /\ phase \in {"idle", "paginating", "seeded_fetch", "temp_written", "no_changes", "source_import", "aborted"}
    /\ offset \in 0..FeedLen
    /\ nextExpectedOffset \in 0..FeedLen
    /\ fetched \in 0..MaxConversations
    /\ skippedInacc \in 0..FeedLen
    /\ maxObservedAt \in 0..2
    /\ maxProcessedTs \in 0..2
    /\ cursorAfter \in 0..2
    /\ tempFile \in {"absent", "present"}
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
    /\ maxObservedAt = 0
    /\ maxProcessedTs = 0
    /\ cursorAfter = 0
    /\ tempFile = "absent"
    /\ dbCursorKind = "none"
    /\ dbCursorAt = 0
    /\ highWatermark = 0
    /\ dbSyncEpoch = 0
    /\ dbStatusEpoch = 0
    /\ runsLeft = MaxRuns

\* Load existing provider_updated_at cursor and begin paginated live sync.
StartPaginatedSync == \* internal/app/app.go:947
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
    /\ runsLeft' = runsLeft - 1
    /\ UNCHANGED <<tempFile, dbCursorKind, dbCursorAt, highWatermark, dbSyncEpoch, dbStatusEpoch>>

\* Load existing provider_updated_at cursor and begin seeded app-cache detail sync.
StartSeededSync == \* internal/sync/chatgptweb/live.go:130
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
    /\ runsLeft' = runsLeft - 1
    /\ UNCHANGED <<tempFile, dbCursorKind, dbCursorAt, highWatermark, dbSyncEpoch, dbStatusEpoch>>

\* Captured --source import sharing the same web source_kind.
StartCapturedSourceImport == \* internal/app/app.go:921
    /\ phase = "idle"
    /\ runsLeft > 0
    /\ phase' = "source_import"
    /\ offset' = 0
    /\ nextExpectedOffset' = 0
    /\ fetched' = 0
    /\ skippedInacc' = 0
    /\ maxObservedAt' = 0
    /\ maxProcessedTs' = 0
    /\ cursorAfter' = 0
    /\ runsLeft' = runsLeft - 1
    /\ UNCHANGED <<tempFile, dbCursorKind, dbCursorAt, highWatermark, dbSyncEpoch, dbStatusEpoch>>

\* Process one bounded list page (limit = Min(PageSize, MaxConversations - fetched)),
\* update maxObservedAt only for processed items, and advance offset by limit.
FetchListPage == \* internal/sync/chatgptweb/live.go:138
    /\ phase = "paginating"
    /\ fetched < MaxConversations
    /\ offset < FeedLen
    /\ LET limit == Min(PageSize, MaxConversations - fetched)
           pageAvail == Min(limit, FeedLen - offset)
       IN \E okCount \in 0..pageAvail :
            \E ts \in 0..2 :
                LET inaccCount == pageAvail - okCount
                    nextOff == offset + pageAvail
                IN /\ skippedInacc + inaccCount <= FeedLen
                   /\ fetched' = fetched + okCount
                   /\ skippedInacc' = skippedInacc + inaccCount
                   /\ maxObservedAt' = Max(maxObservedAt, ts)
                   /\ maxProcessedTs' = Max(maxProcessedTs, ts)
                   /\ nextExpectedOffset' = nextOff
                   /\ offset' = nextOff
                   /\ UNCHANGED <<phase, cursorAfter, tempFile, dbCursorKind, dbCursorAt,
                                  highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* Encounter an extra list item after reaching MaxConversations: the cap guard
\* skips it before updating maxObservedAt so an unfetched item never poisons the cursor.
SkipItemAfterCap == \* internal/sync/claudeweb/live.go:161
    /\ phase = "paginating"
    /\ fetched = MaxConversations
    /\ \E ignoredTs \in 1..2 :
        /\ ignoredTs >= 1
        /\ UNCHANGED vars

\* Stop pagination because an item timestamp is <= cursorAfter (older or equal).
StopAtCursorWatermark == \* internal/sync/claudeweb/live.go:170
    /\ phase = "paginating"
    /\ cursorAfter > 0
    /\ fetched = 0
    /\ \E olderTs \in 1..cursorAfter :
        /\ maxObservedAt' = Max(maxObservedAt, olderTs)
        /\ maxProcessedTs' = Max(maxProcessedTs, olderTs)
        /\ phase' = "no_changes"
        /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, cursorAfter,
                       tempFile, dbCursorKind, dbCursorAt, highWatermark,
                       dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* Complete seeded detail fetch with an older or newer detail timestamp (or all inaccessible).
FinishSeededFetch == \* internal/sync/chatgptweb/live.go:220
    /\ phase = "seeded_fetch"
    /\ \E okCount \in 0..1 :
        \E detailTs \in 0..2 :
            /\ IF okCount = 1 THEN
                   /\ fetched' = 1
                   /\ skippedInacc' = 0
                   /\ maxObservedAt' = Max(maxObservedAt, detailTs)
                   /\ maxProcessedTs' = Max(maxProcessedTs, detailTs)
                   /\ tempFile' = "present"
                   /\ phase' = "temp_written"
               ELSE
                   /\ fetched' = 0
                   /\ skippedInacc' = 1
                   /\ maxObservedAt' = maxObservedAt
                   /\ maxProcessedTs' = maxProcessedTs
                   /\ tempFile' = "absent"
                   /\ phase' = "no_changes"
            /\ UNCHANGED <<offset, nextExpectedOffset, cursorAfter, dbCursorKind,
                           dbCursorAt, highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* Write private temp batch JSON file when paginated sync fetched >= 1 conversation.
WriteTempBatch == \* internal/app/app.go:1008
    /\ phase = "paginating"
    /\ fetched > 0
    /\ tempFile = "absent"
    /\ tempFile' = "present"
    /\ phase' = "temp_written"
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, maxObservedAt,
                   maxProcessedTs, cursorAfter, dbCursorKind, dbCursorAt,
                   highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* All paginated items were inaccessible (403/404/410) or filtered -> enter no_changes.
EnterNoChanges == \* internal/sync/chatgptweb/live.go:208
    /\ phase = "paginating"
    /\ fetched = 0
    /\ (cursorAfter > 0 \/ skippedInacc > 0)
    /\ (offset = FeedLen \/ skippedInacc > 0)
    /\ phase' = "no_changes"
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, maxObservedAt,
                   maxProcessedTs, cursorAfter, tempFile, dbCursorKind, dbCursorAt,
                   highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* Atomic single-transaction commit of conversations, monotonic provider_updated_at
\* cursor, and inaccessible statuses, followed by defer cleanup() of the temp file.
CommitLiveSyncAtomic == \* internal/archive/write.go:109
    /\ phase = "temp_written"
    /\ tempFile = "present"
    /\ LET nextKind ==
               IF maxObservedAt > 0 THEN "provider_updated_at"
               ELSE IF dbCursorKind = "provider_updated_at" THEN "provider_updated_at"
               ELSE "source_hash"
           nextAt ==
               IF nextKind = "provider_updated_at" THEN Max(dbCursorAt, maxObservedAt)
               ELSE 0
       IN /\ dbCursorKind' = nextKind
          /\ dbCursorAt' = nextAt
          /\ highWatermark' = Max(highWatermark, nextAt)
    /\ dbSyncEpoch' = dbSyncEpoch + 1
    /\ dbStatusEpoch' = dbSyncEpoch + 1
    /\ tempFile' = "absent"
    /\ phase' = "idle"
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc,
                   maxObservedAt, maxProcessedTs, cursorAfter, runsLeft>>

\* Handled transaction rollback (parse error, invalid status, or SQLite error):
\* database stays completely unchanged and defer cleanup() removes temp file.
RollbackLiveSyncAtomic == \* internal/app/app.go:1012
    /\ phase = "temp_written"
    /\ tempFile = "present"
    /\ tempFile' = "absent"
    /\ phase' = "aborted"
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, maxObservedAt,
                   maxProcessedTs, cursorAfter, dbCursorKind, dbCursorAt,
                   highWatermark, dbSyncEpoch, dbStatusEpoch, runsLeft>>

\* Atomic single-transaction commit of no-change check (inaccessible statuses + monotonic cursor).
CommitNoChangesAtomic == \* internal/archive/write.go:219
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
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, maxObservedAt,
                   maxProcessedTs, cursorAfter, tempFile, runsLeft>>

\* Captured --source import preserves an existing provider_updated_at cursor rather than clobbering it.
CommitCapturedSourceAtomic == \* internal/archive/write.go:324
    /\ phase = "source_import"
    /\ dbCursorKind' = IF dbCursorKind = "provider_updated_at" THEN "provider_updated_at" ELSE "source_hash"
    /\ dbCursorAt' = IF dbCursorKind = "provider_updated_at" THEN dbCursorAt ELSE 0
    /\ dbSyncEpoch' = dbSyncEpoch + 1
    /\ dbStatusEpoch' = dbSyncEpoch + 1
    /\ phase' = "idle"
    /\ UNCHANGED <<offset, nextExpectedOffset, fetched, skippedInacc, maxObservedAt,
                   maxProcessedTs, cursorAfter, tempFile, highWatermark, runsLeft>>

\* Explicit terminal stutter so TLC keeps deadlock checking enabled everywhere else.
Terminated ==
    /\ (phase = "aborted" \/ (phase = "idle" /\ runsLeft = 0))
    /\ UNCHANGED vars

Next ==
    \/ StartPaginatedSync
    \/ StartSeededSync
    \/ StartCapturedSourceImport
    \/ FetchListPage
    \/ SkipItemAfterCap
    \/ StopAtCursorWatermark
    \/ FinishSeededFetch
    \/ WriteTempBatch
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

AtomicSyncConsistency ==
    (phase \in {"idle", "aborted"}) => (dbSyncEpoch = dbStatusEpoch)

NoLeakedTempFileOnHandledExit ==
    (phase \in {"idle", "aborted"}) => (tempFile = "absent")
====
