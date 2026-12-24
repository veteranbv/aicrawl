---- MODULE WebSyncBackfillLifecycle ----
\* @covers: internal/sync/websync/progress.go
\* @covers: internal/sync/chatgptweb/live.go
\* @covers: internal/sync/claudeweb/live.go
\*
\* Follows each conversation through list syncs that stop at a limit. The list
\* is newest first, so a run that stops leaves older conversations behind. The
\* saved progress must never count one of those as fetched, and repeated runs
\* must reach all of them.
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
    resume              \* backfill_resume_at

progress == <<cursor, newest, resume>>
vars == <<updated, stored, running, listed, cursor, newest, resume>>

Max(a, b) == IF a > b THEN a ELSE b
MaxOf(S) == IF S = {} THEN 0 ELSE CHOOSE x \in S : \A y \in S : y <= x
Nothing == [c \in Conversations |-> 0]
Now == MaxOf({updated[c] : c \in Conversations})

Reached(at) == at <= cursor
Fetched(at) == at > resume /\ at <= newest

\* What the running sync still has to fetch, the newest Limit of those, and the rest.
Wanted == {c \in Conversations : listed[c] > 0 /\ ~Reached(listed[c]) /\ ~Fetched(listed[c])}
Batch == {c \in Wanted : Cardinality({d \in Wanted : listed[d] > listed[c]}) < Limit}
Left == Wanted \ Batch
BatchNewest == MaxOf({listed[c] : c \in Batch})

TypeOK ==
    /\ updated \in [Conversations -> 0..MaxTime]
    /\ stored \in [Conversations -> 0..MaxTime]
    /\ running \in BOOLEAN
    /\ listed \in [Conversations -> 0..MaxTime]
    /\ cursor \in 0..MaxTime
    /\ newest \in 0..MaxTime
    /\ resume \in 0..MaxTime

Init ==
    /\ updated = Nothing
    /\ stored = Nothing
    /\ running = FALSE
    /\ listed = Nothing
    /\ cursor = 0
    /\ newest = 0
    /\ resume = 0

\* A conversation is started or continued, also while a sync runs.
ConversationChanges ==
    /\ Now < MaxTime
    /\ \E c \in Conversations : updated' = [updated EXCEPT ![c] = Now + 1]
    /\ UNCHANGED <<stored, running, listed, progress>>

StartListSync == \* internal/sync/chatgptweb/live.go:160
    /\ ~running
    /\ Now > 0
    /\ running' = TRUE
    /\ listed' = updated
    /\ UNCHANGED <<updated, stored, progress>>

\* The archived version is at least as new as the list said.
CommitBatch ==
    /\ stored' = [c \in Conversations |-> IF c \in Batch THEN Max(stored[c], listed[c]) ELSE stored[c]]
    /\ running' = FALSE
    /\ listed' = Nothing
    /\ UNCHANGED updated

FinishListSync == \* internal/sync/websync/progress.go:26
    /\ running
    /\ Left = {}
    /\ CommitBatch
    /\ cursor' = Max(cursor, Max(newest, BatchNewest))
    /\ newest' = 0
    /\ resume' = 0

StopAtLimit == \* internal/sync/websync/progress.go:32
    /\ running
    /\ Left /= {}
    /\ CommitBatch
    /\ newest' = Max(newest, BatchNewest)
    /\ resume' = MaxOf({listed[c] : c \in Left})
    /\ UNCHANGED cursor

\* A failed run commits nothing.
ListSyncFails == \* internal/sync/claudeweb/live.go:208
    /\ running
    /\ running' = FALSE
    /\ listed' = Nothing
    /\ UNCHANGED <<updated, stored, progress>>

\* IDs from the ChatGPT app cache say nothing about the rest of the list.
SyncFromAppCache == \* internal/sync/chatgptweb/live.go:248
    /\ ~running
    /\ \E c \in Conversations :
        /\ updated[c] > stored[c]
        /\ stored' = [stored EXCEPT ![c] = updated[c]]
    /\ UNCHANGED <<updated, running, listed, progress>>

Next ==
    \/ ConversationChanges
    \/ StartListSync
    \/ FinishListSync
    \/ StopAtLimit
    \/ ListSyncFails
    \/ SyncFromAppCache

\* Syncs keep being started, and they do not all fail.
Spec ==
    /\ Init
    /\ [][Next]_vars
    /\ WF_vars(StartListSync)
    /\ SF_vars(FinishListSync)
    /\ SF_vars(StopAtLimit)

\* Safety invariant
NothingCoveredIsUnfetched ==
    \A c \in Conversations :
        (updated[c] > 0 /\ (Reached(updated[c]) \/ Fetched(updated[c]))) => stored[c] >= updated[c]

\* A run that reaches the end leaves nothing it listed to fetch again.
FinishedRunCoversTheList ==
    [][FinishListSync => \A c \in Conversations : listed[c] <= cursor']_vars

\* Liveness: once changes stop, repeated runs fetch everything.
EverythingIsFetchedInTheEnd == <>[](stored = updated)
====
