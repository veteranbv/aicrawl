---- MODULE BrowserLaunchCDPLifecycle ----
\* @covers: cmd/aicrawl/main.go
\* @covers: internal/app/app.go
\* @covers: internal/sync/browser/launch.go
\* @covers: internal/sync/browser/session.go
\* @covers: internal/sync/cdp/fetch.go
\*
\* Models dedicated browser profile launch/reuse, early-exit vs timeout reaping,
\* first-run login_required boundary, CDP target origin allowlist enforcement,
\* page-context fetch origin checks, and WebSocket close on terminal exit. What a
\* command prints, warnings and archived messages included, is not modeled. A run that is refused because of its options
\* or a missing config file ends before the model starts.
EXTENDS Naturals

VARIABLES
    profileState,      \* {"missing", "present"}
    portFile,          \* {"none", "stale", "live"}
    browserProc,       \* {"none", "starting", "ready", "exited", "reaped"}
    exitNotified,      \* BOOLEAN (whether cmd.Wait goroutine delivered to exited chan)
    killAfterReap,     \* BOOLEAN (TRUE if Process.Kill was ever called after cmd.Wait reaped)
    firstRun,          \* BOOLEAN (TRUE when profile was missing at BuildSessionPlan)
    reusedExisting,    \* BOOLEAN (TRUE when existingEndpoint probed live)
    syncPhase,         \* {"plan", "probe_existing", "polling", "login_return", "cdp_resolve", "cdp_open", "done", "failed"}
    targetOrigin,      \* {"none", "allowed", "foreign"}
    requestOrigin,     \* {"none", "allowed", "foreign_or_userinfo"}
    cdpConn,           \* {"closed", "open"}
    fetchedCount,      \* 0..1
    archiveWritten     \* BOOLEAN

vars == <<
    profileState, portFile, browserProc, exitNotified, killAfterReap,
    firstRun, reusedExisting, syncPhase, targetOrigin, requestOrigin,
    cdpConn, fetchedCount, archiveWritten
>>

TypeOK ==
    /\ profileState \in {"missing", "present"}
    /\ portFile \in {"none", "stale", "live"}
    /\ browserProc \in {"none", "starting", "ready", "exited", "reaped"}
    /\ exitNotified \in BOOLEAN
    /\ killAfterReap \in BOOLEAN
    /\ firstRun \in BOOLEAN
    /\ reusedExisting \in BOOLEAN
    /\ syncPhase \in {"plan", "probe_existing", "polling", "login_return", "cdp_resolve", "cdp_open", "done", "failed"}
    /\ targetOrigin \in {"none", "allowed", "foreign"}
    /\ requestOrigin \in {"none", "allowed", "foreign_or_userinfo"}
    /\ cdpConn \in {"closed", "open"}
    /\ fetchedCount \in 0..1
    /\ archiveWritten \in BOOLEAN

Init ==
    /\ profileState \in {"missing", "present"}
    /\ portFile \in (IF profileState = "missing" THEN {"none"} ELSE {"none", "stale", "live"})
    /\ browserProc = "none"
    /\ exitNotified = FALSE
    /\ killAfterReap = FALSE
    /\ firstRun = FALSE
    /\ reusedExisting = FALSE
    /\ syncPhase = "plan"
    /\ targetOrigin = "none"
    /\ requestOrigin = "none"
    /\ cdpConn = "closed"
    /\ fetchedCount = 0
    /\ archiveWritten = FALSE

\* BuildSessionPlan classifies missing profile as login_required (firstRun = TRUE).
PlanMissingProfile == \* internal/sync/browser/session.go:101
    /\ syncPhase = "plan"
    /\ profileState = "missing"
    /\ firstRun' = TRUE
    /\ syncPhase' = "probe_existing"
    /\ UNCHANGED <<profileState, portFile, browserProc, exitNotified, killAfterReap,
                   reusedExisting, targetOrigin, requestOrigin, cdpConn, fetchedCount, archiveWritten>>

\* BuildSessionPlan classifies existing profile directory as profile_available.
PlanExistingProfile == \* internal/sync/browser/session.go:97
    /\ syncPhase = "plan"
    /\ profileState = "present"
    /\ firstRun' = FALSE
    /\ syncPhase' = "probe_existing"
    /\ UNCHANGED <<profileState, portFile, browserProc, exitNotified, killAfterReap,
                   reusedExisting, targetOrigin, requestOrigin, cdpConn, fetchedCount, archiveWritten>>

\* existingEndpoint finds a live CDP endpoint and reuses it without spawning a browser.
ProbeReuseLive == \* internal/sync/browser/launch.go:55
    /\ syncPhase = "probe_existing"
    /\ portFile = "live"
    /\ reusedExisting' = TRUE
    /\ syncPhase' = IF firstRun THEN "login_return" ELSE "cdp_resolve"
    /\ UNCHANGED <<profileState, portFile, browserProc, exitNotified, killAfterReap,
                   firstRun, targetOrigin, requestOrigin, cdpConn, fetchedCount, archiveWritten>>

\* No live endpoint found (absent or stale DevToolsActivePort): create profile dir,
\* remove stale port file, start browser child, and launch cmd.Wait reaper goroutine.
SpawnBrowser == \* internal/sync/browser/launch.go:93
    /\ syncPhase = "probe_existing"
    /\ portFile \in {"none", "stale"}
    /\ profileState' = "present"
    /\ portFile' = "none"
    /\ browserProc' = "starting"
    /\ syncPhase' = "polling"
    /\ UNCHANGED <<exitNotified, killAfterReap, firstRun, reusedExisting,
                   targetOrigin, requestOrigin, cdpConn, fetchedCount, archiveWritten>>

\* Child browser initializes DevToolsActivePort and responds 200 to /json/version.
BrowserBecomesReady == \* internal/sync/browser/launch.go:213
    /\ syncPhase = "polling"
    /\ browserProc = "starting"
    /\ portFile' = "live"
    /\ browserProc' = "ready"
    /\ UNCHANGED <<profileState, exitNotified, killAfterReap, firstRun, reusedExisting,
                   syncPhase, targetOrigin, requestOrigin, cdpConn, fetchedCount, archiveWritten>>

\* Child browser crashes before exposing CDP; cmd.Wait goroutine reaps it and sends on exited.
BrowserCrashesAndReaps == \* internal/sync/browser/launch.go:98
    /\ syncPhase = "polling"
    /\ browserProc = "starting"
    /\ browserProc' = "reaped"
    /\ exitNotified' = TRUE
    /\ UNCHANGED <<profileState, portFile, killAfterReap, firstRun, reusedExisting,
                   syncPhase, targetOrigin, requestOrigin, cdpConn, fetchedCount, archiveWritten>>

\* waitForLaunchEndpoint probes the live endpoint and returns ready.
PollReadySuccess == \* internal/sync/browser/launch.go:235
    /\ syncPhase = "polling"
    /\ browserProc = "ready"
    /\ portFile = "live"
    /\ syncPhase' = IF firstRun THEN "login_return" ELSE "cdp_resolve"
    /\ UNCHANGED <<profileState, portFile, browserProc, exitNotified, killAfterReap,
                   firstRun, reusedExisting, targetOrigin, requestOrigin, cdpConn, fetchedCount, archiveWritten>>

\* waitForLaunchEndpoint receives <-exited and returns alreadyExited=TRUE; LaunchProfile skips Kill().
PollDetectsEarlyExit == \* internal/sync/browser/launch.go:204
    /\ syncPhase = "polling"
    /\ exitNotified = TRUE
    /\ browserProc = "reaped"
    /\ syncPhase' = "failed"
    /\ UNCHANGED <<profileState, portFile, browserProc, exitNotified, killAfterReap,
                   firstRun, reusedExisting, targetOrigin, requestOrigin, cdpConn, fetchedCount, archiveWritten>>

\* waitForLaunchEndpoint times out or ctx cancels, possibly just after the child exited:
\* LaunchProfile takes a pending exit first, and only without one kills the process and
\* waits on <-exited so it is reaped cleanly.
ReapPending == \* internal/sync/browser/launch.go:106
    /\ syncPhase = "polling"
    /\ browserProc \in {"starting", "ready", "reaped"}
    /\ LET kills == ~exitNotified
       IN killAfterReap' = (kills /\ browserProc = "reaped")
    /\ browserProc' = "reaped"
    /\ exitNotified' = TRUE
    /\ syncPhase' = "failed"
    /\ UNCHANGED <<profileState, portFile, firstRun, reusedExisting,
                   targetOrigin, requestOrigin, cdpConn, fetchedCount, archiveWritten>>

PollTimeoutKillsAndReaps == \* internal/sync/browser/launch.go:238
    /\ browserProc /= "ready"
    /\ ReapPending

\* SIGINT or SIGTERM cancels the poll even if the port just opened.
SignalDuringLaunch == \* cmd/aicrawl/main.go:13
    ReapPending

\* First run returns login_required report so the user can log in, without opening CDP or writing archive.
FirstRunLoginReturn == \* internal/app/app.go:778
    /\ syncPhase = "login_return"
    /\ syncPhase' = "done"
    /\ UNCHANGED <<profileState, portFile, browserProc, exitNotified, killAfterReap,
                   firstRun, reusedExisting, targetOrigin, requestOrigin, cdpConn, fetchedCount, archiveWritten>>

\* resolveWebSocketURL finds an existing page target whose URL satisfies originAllowed.
CDPAttachExistingAllowed == \* internal/sync/cdp/fetch.go:282
    /\ syncPhase = "cdp_resolve"
    /\ targetOrigin' = "allowed"
    /\ cdpConn' = "open"
    /\ syncPhase' = "cdp_open"
    /\ UNCHANGED <<profileState, portFile, browserProc, exitNotified, killAfterReap,
                   firstRun, reusedExisting, requestOrigin, fetchedCount, archiveWritten>>

\* resolveWebSocketURL opens a new target and verifies opened.URL satisfies originAllowed.
CDPOpenTargetAllowed == \* internal/sync/cdp/fetch.go:289
    /\ syncPhase = "cdp_resolve"
    /\ targetOrigin' = "allowed"
    /\ cdpConn' = "open"
    /\ syncPhase' = "cdp_open"
    /\ UNCHANGED <<profileState, portFile, browserProc, exitNotified, killAfterReap,
                   firstRun, reusedExisting, requestOrigin, fetchedCount, archiveWritten>>

\* resolveWebSocketURL rejects a newly opened target whose URL is outside allowedOrigins.
CDPOpenTargetForeignRejected == \* internal/sync/cdp/fetch.go:293
    /\ syncPhase = "cdp_resolve"
    /\ targetOrigin' = "foreign"
    /\ cdpConn' = "closed"
    /\ syncPhase' = "failed"
    /\ UNCHANGED <<profileState, portFile, browserProc, exitNotified, killAfterReap,
                   firstRun, reusedExisting, requestOrigin, fetchedCount, archiveWritten>>

\* FetchWithOptions allows a same-origin request without userinfo. syncWebLive writes the archive from
\* the responses in memory, also from those that came before a request that failed, and closes CDP.
CDPFetchAllowedAndClose == \* internal/sync/cdp/fetch.go:135
    /\ syncPhase = "cdp_open"
    /\ cdpConn = "open"
    /\ targetOrigin = "allowed"
    /\ requestOrigin' = "allowed"
    /\ fetchedCount' = 1
    /\ archiveWritten' = TRUE
    /\ cdpConn' = "closed"
    /\ syncPhase' = "done"
    /\ UNCHANGED <<profileState, portFile, browserProc, exitNotified, killAfterReap,
                   firstRun, reusedExisting, targetOrigin>>

\* FetchWithOptions rejects a foreign-origin or userinfo-bearing URL and closes CDP via defer.
CDPFetchRejectedAndClose == \* internal/sync/cdp/fetch.go:135
    /\ syncPhase = "cdp_open"
    /\ cdpConn = "open"
    /\ requestOrigin' = "foreign_or_userinfo"
    /\ cdpConn' = "closed"
    /\ syncPhase' = "failed"
    /\ UNCHANGED <<profileState, portFile, browserProc, exitNotified, killAfterReap,
                   firstRun, reusedExisting, targetOrigin, fetchedCount, archiveWritten>>

\* Explicit terminal stutter so TLC keeps deadlock checking enabled everywhere else.
Terminated ==
    /\ syncPhase \in {"done", "failed"}
    /\ UNCHANGED vars

Next ==
    \/ PlanMissingProfile
    \/ PlanExistingProfile
    \/ ProbeReuseLive
    \/ SpawnBrowser
    \/ BrowserBecomesReady
    \/ BrowserCrashesAndReaps
    \/ PollReadySuccess
    \/ PollDetectsEarlyExit
    \/ PollTimeoutKillsAndReaps
    \/ SignalDuringLaunch
    \/ FirstRunLoginReturn
    \/ CDPAttachExistingAllowed
    \/ CDPOpenTargetAllowed
    \/ CDPOpenTargetForeignRejected
    \/ CDPFetchAllowedAndClose
    \/ CDPFetchRejectedAndClose
    \/ Terminated

\* Safety invariants
NoKillAfterReap ==
    ~killAfterReap

NoOrphanProcessOnFailedLaunch ==
    (syncPhase = "failed" /\ ~reusedExisting /\ targetOrigin = "none") =>
        (browserProc \in {"none", "reaped"})

ReuseNeverSpawnsBrowser ==
    reusedExisting => (browserProc = "none")

FirstRunNeverWritesArchive ==
    firstRun => (~archiveWritten /\ cdpConn = "closed")

FetchRequiresAllowedOrigin ==
    (fetchedCount > 0) => (targetOrigin = "allowed" /\ requestOrigin = "allowed")

CDPClosedAtTerminal ==
    (syncPhase \in {"done", "failed"}) => (cdpConn = "closed")
====
