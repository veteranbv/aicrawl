# AGENTS.md

Rules for agents changing `aicrawl`. When this file and the code disagree, follow the code and update this file.

## Product

`aicrawl` stores personal AI conversations on the local machine. It imports official Claude and ChatGPT exports, local transcript files, and browser-profile web sync. `aicrawl --help` is the command list.

Keep raw payloads next to the parsed columns. Importing the same source again must not insert duplicate rows.

## Privacy

This repository is public. Do not commit real conversation text, account identifiers, tokens, or provider exports. `.gitignore` is the list of blocked paths. Fixtures belong in `testdata/redacted/` and use a `*.fixture.*` name.

Do not log message text, attachment contents, account emails, tokens, or source export filenames.

Do not write cookies, bearer tokens, or session headers into config or the archive. ChatGPT web sync reads a bearer token inside the page. `TestSessionFetchWithAuthSessionBuildsBearerHeaderInPage` requires that request.

Do not delete source files after import.

`import`, `search`, `sql`, and `export markdown` must not open network connections. `sync web` fetches through a browser page that is already open.

## Where code goes

Use `github.com/openclaw/crawlkit` for config paths, SQLite helpers, and control payloads.

Keep provider formats and the archive schema in this repo. Export and transcript parsers live in `internal/ingest/`. Live web sync lives in `internal/sync/`.

## Checks

| Rule | Test |
| --- | --- |
| Re-importing one file does not duplicate rows, and search treats `AND`, `OR`, `NOT`, `NEAR`, and `*` as words | `TestImportIdempotentAndReservedSearch` |
| An import of an older copy of a conversation adds what is missing and replaces nothing, and `reconcile` does not ask for such an import to refresh text | `TestOnlyAnOlderCopyLeavesTheArchivedOneAlone`, `TestOlderCopyAddsWhatIsMissing`, `TestAnOlderExportDoesNotUndoANewerSync`, `TestReconcileDoesNotAdviseGoingBackToAnOlderCopy` |
| An import reads through the search index only for a conversation whose text has changed, and search finds the text of the last import | `TestAnImportLooksThroughTheSearchIndexOnlyForChangedText`, `TestTheTextOfAConversationIsFoundWithoutReadingTheOthers`, `TestSearchFindsTheTextOfTheLastImport` |
| A SQLite source is imported again when it has new rows, also while they are only in its write-ahead log | `TestImportSeesRowsThatAreOnlyInTheWriteAheadLog` |
| A directory import goes on past a source it cannot read or parse, reports it without its name, and exits with an error. It stops when the archive fails | `TestDirectoryImportContinuesPastABadSource`, `TestDirectoryImportReportsAnUnreadableFolderAsText`, `TestDirectoryImportAlwaysReportsFailures`, `TestDirectoryImportStopsWhenTheArchiveFails`, `TestImportStreamTellsSourceFromArchiveErrors` |
| A damaged line in a transcript costs only that line and gives a warning. Without a readable first line, a Codex, OpenClaw or Hermes session fails | `TestADamagedLineCostsOnlyThatLine`, `TestATranscriptWithoutMessagesOrHeaderFails` |
| A newer SQLite `user_version` refuses to open | `TestMigrationUserVersionAndNewerFailFast` |
| A command waits while another one writes, and commands that start together can create or upgrade the archive | `TestImportWaitsForAnotherImport`, `TestOpenWaitsLongEnoughForALargeImport`, `TestOpenWaitsWhileAnotherCommandCreatesTheArchive`, `TestOpenNewArchiveFromSeveralCommands`, `TestMigrateWhenAnotherCommandUpgradesFirst` |
| The archive is the configured file, and it and its WAL files are readable by the owner only | `TestOpenUsesTheConfiguredFile`, `TestOpenKeepsTheArchivePrivate` |
| An option with a blank value is an error, and never does what the command does without it | `TestAnOptionWithoutAValueIsAnError` |
| A config file that is named and does not exist never leads to the default archive | `TestAMissingConfigFileIsNotTheDefaultOne` |
| `messages` and Markdown export fail for a conversation that is not in the archive | `TestAnUnknownConversationIsAnError` |
| A list without entries is `[]` in JSON output, not `null` | `TestAnEmptyListIsNotNullInJSON` |
| `--role` finds every role without `--scope` | `TestARoleNeedsNoScope` |
| Search finds a word inside text of a script without spaces, and marks it | `TestSearchFindsAWordInsideJoinedText` |
| `aicrawl sql` rejects writes | `TestValidateReadOnlySQL` |
| ZIP import rejects `..` and absolute paths | `TestReadJSONSourceRejectsZipTraversal`, `TestReadJSONSourceRejectsAbsoluteZipPaths` |
| Creating a runtime directory does not chmod an existing parent | `TestEnsurePrivateDirDoesNotChmodExistingParent` |
| `messages` and Markdown export show the text as the provider wrote it, for every provider, and only if it matches the archived text | `TestMessagesAndMarkdownKeepTheLayoutOfEveryProvider`, `TestDisplayText` |
| `messages` and Markdown export show the attachments of a message, in their order and layout | `TestMessagesAndMarkdownShowAttachments` |
| Markdown export continues past one page of conversations | `TestExportMarkdownExportsPastIterationBatch` |
| ChatGPT CDP fetch builds a bearer header inside the page | `TestSessionFetchWithAuthSessionBuildsBearerHeaderInPage` |
| A ChatGPT sync without an access token fails, and the next run misses nothing | `TestSessionFetchNeedsTheAccessToken`, `TestSyncWebWithoutAccessTokenFailsAndMissesNothing` |
| A web page or an unknown list instead of an answer of the provider API fails the sync | `TestFetchLiveFailsOnAnswersThatAreNotFromTheAPI` |
| A sync that stops with an error archives what it has fetched, and the next run continues there | `TestSyncWebKeepsWhatItFetchedBeforeAnError`, `TestFetchLiveCappedRunsNeverSkipAConversation`, `formal/tla/WebSyncBackfillLifecycle.tla` |
| Live web sync lists whole pages without skipping an item, keeps `provider_updated_at` cursors monotonic, and commits archive rows + cursor + statuses atomically | `TestFetchLivePaginationReachesItemsPastInaccessibleDetails`, `TestFetchLiveCursorDoesNotRegressOrAdvancePastCap`, `TestImportStreamWithSyncCommitsAtomicallyAndPreservesMonotonicCursor`, `formal/tla/WebSyncCursorLifecycle.tla` |
| Capped sync resumes across undated items and keeps their IDs separate from dated ties | `TestUndatedBoundary`, `TestMixedBackfillIDs` |
| A page with missing IDs still consumes all server slots during inspection and sync | `TestFullPageWithMissingID` |
| Claude ZIP import reads every shard and rolls back on a damaged stream | `TestClaudeZipShards` |
| Interrupting a pending browser launch kills and reaps the child | `TestSignalDuringLaunch` |
| A replacement export or web path leaves omitted messages in history only | `TestReplacementPathKeepsOmittedHistory` |
| A live web sync that stops at `--max-conversations` never marks an unfetched conversation as synced, and later runs fetch the rest | `TestFetchLiveCappedRunsNeverSkipAConversation`, `TestFetchLiveRepeatedPageLeavesTheCursor`, `TestSyncWebCappedRunsReachEveryConversation`, `TestSyncStateKeepsTheBackfillUntilARunFinishes`, `formal/tla/WebSyncBackfillLifecycle.tla` |
| A web sync shows its warnings in the text output too, for example that it stopped at its limit | `TestSyncWebTextOutputHasTheWarnings` |
| A ChatGPT app cache sync does not move the web sync cursor | `TestFetchLiveSeededRunLeavesTheCursor`, `TestSyncWebAppCacheRunDoesNotHideOtherConversations` |
| Browser launch fails fast on early exit without killing a reaped process, and CDP rejects foreign opened targets and userinfo-bearing URLs | `TestLaunchProfileFailsFastWhenBrowserExitsEarly`, `TestOpenRejectsOpenedTargetOutsideAllowedOrigins`, `TestSessionFetchRejectsUserinfoInURL`, `formal/tla/BrowserLaunchCDPLifecycle.tla` |
| A browser that never opens its debugging port is stopped | `TestLaunchProfileStopsABrowserThatNeverOpensItsPort` |
| Web sync waits until the provider page has loaded, and stops with an error when the browser or the page does not answer | `TestSessionFetchWaitsUntilThePageHasLoaded`, `TestSessionFetchGivesUp`, `TestOpenGivesUpOnABrowserThatDoesNotAnswer` |
| Live web sync attaches only to a page of the provider | `TestResolveWebSocketURLSkipsPagesOfOtherSites` |
| A scheduled agent fills the archive of the shell that scheduled it, and has no relative paths | `TestScheduledImportFillsTheArchiveOfTheShellThatScheduledIt`, `TestScheduledAgentHasNoRelativePaths` |
| The browser that a scheduled sync starts stays open when the sync ends | `TestAScheduledProfileSyncKeepsItsBrowserOpen` |
| Scheduling never replaces an agent for another source without `--force` | `TestScheduleKeepsAnAgentThatReadsAnotherSource`, `TestScheduleLocalDefaultsKeepsAnAgentThatReadsAnotherSource` |
| The error log of an agent is private and has no message text, source file names, tokens or passwords | `TestScheduledAgentHasAPrivateErrorLog`, `TestErrorsOfScheduledCommandsAreSafeToLog` |
| Live sync never writes fetched chats to a file outside the archive, and deletes the files that earlier versions left | `TestSyncWebKeepsFetchedChatsOnlyInTheArchive` |
| A sync with nothing new still records inaccessible conversations | `TestRecordWebSyncNoChangesKeepsInaccessibleStatuses` |
| A Gemini session log is replayed the way Gemini CLI does it, but a message that Gemini removed stays in the archive, and only what the user went back past leaves the current path | `TestStreamFileParsesGeminiSessionLog`, `TestSessionLogRecords`, `TestSessionLogKeepsWhatADamagedFileStillHas` |
| Gemini sessions are found by content at any size, thoughts are never archived as text, and a session file that cannot be decoded is reported | `TestIsSessionFile`, `TestGeminiTextLeavesOutThoughtsAndMarksGeneratedContext`, `TestDirectoryImportReadsGeminiSessions` |
| An OpenClaw tool result is archived with the role `tool`, outside the visible scope | `TestOpenClawToolResultsAreInternal` |
| Cursor and Hermes times are read as text or numbers, and a time that cannot be read gives a warning | `TestCursorCreationTimeIsTextOrMilliseconds`, `TestHermesTimes` |
| A Claude Code subagent is a conversation of its own and adds nothing to the session that started it | `TestClaudeCodeSubagentIsItsOwnConversation`, `TestTheFirstTranscriptRowTellsWhetherAFileIsASubagent` |
| A Codex session that Codex has compressed is imported like any other and is the same conversation as before | `TestCompressedCodexSessionsAreImported`, `TestDamagedCompressedCodexSessionFails` |
| A forked Codex session is a conversation of its own and leaves the session it was forked from alone | `TestCodexForkIsItsOwnConversation`, `TestFirstSessionMetaWithAnIDNamesTheSession` |
| The text of a Claude message appears once, without thinking or tool output, and a conversation with branches or without links has no known path | `TestTextLeavesOutThinkingAndTools`, `TestOnePathNeedsALinkToEveryPreviousMessage`, `TestClaudeExportShowsEachTextOnceAndNoToolOutput`, `TestClaudeConversationWithBranchesHasNoKnownPath`, `TestOnlyTheLatestCopyTellsWhetherThePathIsKnown` |
| A ChatGPT message comes after its parent, whatever the clocks say | `TestChatGPTMessagesComeAfterTheirParent` |
| The upgrade to schema v5 gives an archive the rows of a fresh import, loses no text, and has the files with missing data read once more | `TestUpgradeToV5RepairsTheArchive`, `TestUpgradeToV5TakesAForkOutOfItsSession`, `TestUpgradeToV5RestoresASessionWithoutTheFileOfAFork`, `TestUpgradeToV5KeepsOtherRowsAndTheLastImportTime` |
| An old Gemini `.json` file never overwrites the newer `.jsonl` copy of the session | `TestCheckNewerCopy`, `TestDirectoryImportDoesNotGoBackToAnOldGeminiCopy` |
| Messages known to be off the current path are never shown as current, even if none is on it | `TestCurrentPathIsEmptyWhenEveryMessageIsKnownToBeOffIt` |
| Security boundaries and parsers uphold fuzz invariants offline (`sqlsafe`, ZIP paths, Markdown export filenames/headings, `textnorm`, `webdiscover`, ChatGPT export graph/timestamps, Gemini session logs, CDP origin allowlist) | `FuzzValidateReadOnlySQL`, `FuzzMarkdownExportSanitization`, `FuzzValidateZipEntry`, `FuzzTextNormAndQuery`, `FuzzDiscoverRedaction`, `FuzzParseChatGPTData`, `FuzzSessionLog`, `FuzzOriginAllowed` |

Fix the code when one of these tests fails. Change a test only when the product behavior is supposed to change. Add a row when a test or a type enforces a new rule.

## Validation

Use a temporary home. Do not point a test or a smoke run at a real archive.

```bash
GOWORK=off go test -count=1 ./...
```

Name any command you could not run. Do not report success from reading the code.

## When you are blocked

Stop before guessing a provider format. Name the blocker, what you tried, and the smallest fixture or decision that would unblock the work.
