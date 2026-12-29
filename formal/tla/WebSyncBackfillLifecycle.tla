---- MODULE WebSyncBackfillLifecycle ----
\* @covers: internal/sync/websync/progress.go
\* @covers: internal/sync/chatgptweb/live.go
\* @covers: internal/sync/claudeweb/live.go
\*
\* Follows each conversation through list syncs that stop at a limit or at an error. The list
\* is newest first, so a run that stops leaves older conversations behind. The
\* saved progress must never count one of those as fetched, and repeated runs
\* must reach all of them, also when the limit falls between conversations that
\* share one update time. The model reads the list in one step.
EXTENDS Naturals, FiniteSets

CONSTANTS
    Conversations,
    Limit,              \* --max-conversations
    MaxTime             \* number of provider changes to explore

VARIABLES
    updated,            \* provider update time per conversation, 0 before it exists
    stored,             \* update time of the archived version, 0 for none
    running,            \* a list sync has read the list and not yet committed
    listed,             \* the update times that sync read
    cursor,             \* cursor_at
    newest,             \* backfill_newest_at
    resume,             \* backfill_resume_at
    undated,            \* fixed subset with no list time, stable once created
    undatedIds,         \* fetched without a time during this backfill
    resumeIds           \* backfill_resume_ids

progress == <<cursor, newest, resume, resumeIds, undated, undatedIds>>
vars == <<updated, stored, running, listed, cursor, newest, resume, resumeIds, undated, undatedIds>>

Max(a, b) == IF a > b THEN a ELSE b
MaxOf(S) == IF S = {} THEN 0 ELSE CHOOSE x \in S : \A y \in S : y <= x
Nothing == [c \in Conversations |-> 0]
Now == MaxOf({updated[c] : c \in Conversations})

Reached(c, at) == c \notin undated /\ at <= cursor
Fetched(c, at) ==
    IF c \in undated THEN c \in undatedIds
    ELSE resume > 0 /\ (IF at = resume THEN c \in resumeIds ELSE at > resume /\ at <= newest)

\* What the running sync still has to fetch, and the ways to take some of the newest of those
\* and leave the rest. The list may show conversations with the same time in any order.
Wanted == {c \in Conversations : listed[c] > 0 /\ ~Reached(c, listed[c]) /\ ~Fetched(c, listed[c])}
Batches == {B \in SUBSET Wanted :
    /\ Cardinality(B) \in 1..Limit
    /\ B /= Wanted
    /\ \A c \in B, d \in Wanted \ B : c \in undated \/ d \in undated \/ listed[c] >= listed[d]}
NewestIn(S) == MaxOf({listed[c] : c \in S \ undated})
OldestIn(S) == CHOOSE x \in {listed[c] : c \in S} : \A c \in S : x <= listed[c]

TypeOK ==
    /\ updated \in [Conversations -> 0..MaxTime]
    /\ stored \in [Conversations -> 0..MaxTime]
    /\ running \in BOOLEAN
    /\ listed \in [Conversations -> 0..MaxTime]
    /\ cursor \in 0..MaxTime
    /\ newest \in 0..MaxTime
    /\ resume \in 0..MaxTime
    /\ undated \in SUBSET Conversations
    /\ undatedIds \in SUBSET undated
    /\ resumeIds \in SUBSET Conversations

Init ==
    /\ updated = Nothing
    /\ stored = Nothing
    /\ running = FALSE
    /\ listed = Nothing
    /\ cursor = 0
    /\ newest = 0
    /\ resume = 0
    /\ resumeIds = {}
    /\ undated \in SUBSET Conversations
    /\ undatedIds = {}

\* Conversations are started or changed, also while a sync runs. Those changed
\* together share one update time.
ConversationChanges ==
    /\ Now < MaxTime
    /\ \E S \in (SUBSET Conversations) \ {{}} :
        /\ \A c \in S \cap undated : updated[c] = 0
        /\ updated' = [c \in Conversations |-> IF c \in S THEN Now + 1 ELSE updated[c]]
    /\ UNCHANGED <<stored, running, listed, progress>>

StartListSync == \* internal/sync/chatgptweb/live.go:178
    /\ ~running
    /\ Now > 0
    /\ running' = TRUE
    /\ listed' = updated
    /\ UNCHANGED <<updated, stored, progress>>

\* The archived version is at least as new as the list said.
Commit(batch) ==
    /\ stored' = [c \in Conversations |-> IF c \in batch THEN Max(stored[c], listed[c]) ELSE stored[c]]
    /\ running' = FALSE
    /\ listed' = Nothing
    /\ UNCHANGED <<updated, undated>>

FinishListSync == \* internal/sync/websync/progress.go:51
    /\ running
    /\ Cardinality(Wanted) <= Limit
    /\ Commit(Wanted)
    /\ cursor' = Max(cursor, Max(newest, NewestIn(Wanted)))
    /\ newest' = 0
    /\ resume' = 0
    /\ resumeIds' = {}
    /\ undatedIds' = {}

\* A run stops at its limit, or earlier when the provider or the page fails. It archives what it
\* has. The next run continues at the newest conversation that is left or, if a later page of the
\* list failed, at the last one that was listed.
StopEarly == \* internal/sync/websync/progress.go:56
    /\ running
    /\ \E batch \in Batches :
        /\ Commit(batch)
        /\ newest' = Max(newest, NewestIn(batch))
        /\ LET dated == batch \ undated
               fallback == IF dated = {} THEN resume ELSE OldestIn(dated)
               left == NewestIn(Wanted \ batch)
           IN resume' \in {IF left = 0 THEN fallback ELSE left, fallback}
        /\ undatedIds' = undatedIds \cup (batch \cap undated)
        /\ resumeIds' = {c \in batch \ undated : listed[c] = resume'}
                         \union (IF resume' = resume THEN resumeIds ELSE {})
    /\ UNCHANGED cursor

\* A run that fails before it has fetched anything commits nothing. An answer that is not from the
\* provider's API, such as a bot check page or a list in another shape, is a failure.
ListSyncFails == \* internal/sync/claudeweb/live.go:244
    /\ running
    /\ running' = FALSE
    /\ listed' = Nothing
    /\ UNCHANGED <<updated, stored, progress>>

\* IDs from the ChatGPT app cache say nothing about the rest of the list.
SyncFromAppCache == \* internal/sync/chatgptweb/live.go:269
    /\ ~running
    /\ \E c \in Conversations :
        /\ updated[c] > stored[c]
        /\ stored' = [stored EXCEPT ![c] = updated[c]]
    /\ UNCHANGED <<updated, running, listed, progress>>

Next ==
    \/ ConversationChanges
    \/ StartListSync
    \/ FinishListSync
    \/ StopEarly
    \/ ListSyncFails
    \/ SyncFromAppCache

\* Syncs keep being started, and they do not all fail.
Spec ==
    /\ Init
    /\ [][Next]_vars
    /\ WF_vars(StartListSync)
    /\ SF_vars(FinishListSync)
    /\ SF_vars(StopEarly)

\* Safety invariant
NothingCoveredIsUnfetched ==
    \A c \in Conversations :
        (updated[c] > 0 /\ (Reached(c, updated[c]) \/ Fetched(c, updated[c]))) => stored[c] >= updated[c]

\* A completed run stores undated entries and covers all dated entries.
FinishedRunCoversTheList ==
    [][FinishListSync => \A c \in Conversations : IF c \in undated THEN listed[c] <= stored'[c] ELSE listed[c] <= cursor']_vars

\* Liveness: once changes stop, repeated runs fetch everything.
EverythingIsFetchedInTheEnd == <>[](stored = updated)
====
