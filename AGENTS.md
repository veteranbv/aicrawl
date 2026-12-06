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
| A newer SQLite `user_version` refuses to open | `TestMigrationUserVersionAndNewerFailFast` |
| `aicrawl sql` rejects writes | `TestValidateReadOnlySQL` |
| ZIP import rejects `..` and absolute paths | `TestReadJSONSourceRejectsZipTraversal`, `TestReadJSONSourceRejectsAbsoluteZipPaths` |
| Creating a runtime directory does not chmod an existing parent | `TestEnsurePrivateDirDoesNotChmodExistingParent` |
| Markdown export continues past one page of conversations | `TestExportMarkdownExportsPastIterationBatch` |
| ChatGPT CDP fetch builds a bearer header inside the page | `TestSessionFetchWithAuthSessionBuildsBearerHeaderInPage` |

Fix the code when one of these tests fails. Change a test only when the product behavior is supposed to change. Add a row when a test or a type enforces a new rule.

## Validation

Use a temporary home. Do not point a test or a smoke run at a real archive.

```bash
GOWORK=off go test -count=1 ./...
```

Name any command you could not run. Do not report success from reading the code.

## When you are blocked

Stop before guessing a provider format. Name the blocker, what you tried, and the smallest fixture or decision that would unblock the work.
