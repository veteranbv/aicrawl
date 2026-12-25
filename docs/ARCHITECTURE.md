# Architecture

`aicrawl` is a local-first archive for AI conversation data. The v0.1 product is a CLI that imports local official export ZIP/JSON files, captured/live web conversation detail payloads, ChatGPT macOS app cache conversation IDs as live-web detail seeds, selected local agent session files, and Cursor/Hermes chat stores into SQLite, preserves the original JSON payloads, builds a normalized text index, and exposes read-only retrieval, search, SQL, Markdown export, and CrawlBar metadata.

## User Workflow

1. Collect an official export, captured web payload, local session file, Cursor `store.db`/`state.vscdb`, Hermes `state.db`, or a native ChatGPT macOS app cache root in a private local directory.
2. Run `aicrawl init` to create a private config and SQLite archive.
3. Run `aicrawl import <path> --provider claude|chatgpt|openclaw|codex|gemini|claude-code|cursor|hermes|auto`.
4. Use `aicrawl sync web --provider chatgpt|claude --cdp-url <url>` for frequent recent web conversation capture, and optionally add `--chatgpt-app-cache "$HOME/Library/Application Support/com.openai.chat"` for ChatGPT native app cache ID coverage.
5. Periodically run `aicrawl reconcile <official-export> --provider chatgpt|claude|auto` to compare official exports against the archive and identify any backfill needed.
6. Use `conversations`, `messages`, `search`, `sql`, or `export markdown` against the local archive.
7. Optionally run `aicrawl schedule launchd ...` to create recurring macOS LaunchAgents for web sync or local transcript-root imports.
8. Optionally run `aicrawl crawlbar manifest` so CrawlBar can discover the local control surface.

For web payloads, run `aicrawl sync web --provider chatgpt|claude --cdp-url <url>` against an already authenticated browser target, add `--chatgpt-app-cache <dir>` to seed ChatGPT detail fetches from native macOS app cache conversation filenames, or pass `--source <json-or-zip>` for captured detail payloads. Dry-run mode reports auth state, contract state, source counts, and freshness without writing.

The importer does not delete source files. Those files still contain private data after import. `import --dry-run` parses sources and reports counts without creating or writing the archive. `reconcile` streams official exports read-only and compares source IDs with archived rows; it never backfills by itself.

## Package Layout

```text
cmd/aicrawl/              CLI entry point
internal/app/             command parsing, runtime paths, JSON/text output, CrawlBar manifest
internal/archive/         SQLite reads/writes, import ledger, sync-state reads, search, read-only SQL, Markdown export
internal/schema/          schema migrations using PRAGMA user_version
internal/ingest/
  claudeexport/           official Claude export parser
  chatgptexport/          official ChatGPT export parser
  openclawjsonl/          OpenClaw session JSONL parser
  codexjsonl/             Codex rollout JSONL parser
  geminicli/              Gemini CLI session JSON and JSONL parser
  claudecodejsonl/        Claude Code project JSONL parser
  cursorstore/            Cursor store.db/state.vscdb SQLite parser
  hermessession/          Hermes state.db and session JSON/JSONL parser
  localtext/              shared local transcript text/timestamp helpers
  messagetext/            original message text from an archived raw payload
internal/sync/
  browser/                browser-profile and CDP preflight for web sync
  cdp/                    narrow Chrome DevTools page-context fetch client
  webdiscover/            redacted network capture contract discovery
  chatgptweb/             captured ChatGPT web payload adapter
  claudeweb/              captured Claude web payload adapter
  websync/                web sync report model, source counts, and privacy boundary
internal/security/        ZIP safety, source size guards, private file handling helpers
internal/textnorm/        searchable text normalization and safe FTS query construction
testdata/redacted/        small synthetic fixtures only
```

Provider-specific parsing stays under `internal/ingest/*`. Reusable local archive mechanics come from `github.com/openclaw/crawlkit` where they naturally fit, especially config paths, SQLite store opening, and control payload types.

## Import Flow

```mermaid
flowchart LR
  User["Export ZIP/JSON, local session file, or local chat SQLite store"] --> Source["source reader"]
  Source --> Detect["Provider selection or official export auto-detect"]
  Detect --> Parser["internal/ingest provider parser"]
  Parser --> Canonical["Canonical conversations, messages, edges, attachments"]
  Canonical --> Archive["internal/archive import transaction"]
  Archive --> SQLite["SQLite schema v5"]
  SQLite --> FTS["messages_fts"]
```

The source reader accepts local JSON files and ZIP files with JSON entries. It rejects unsafe ZIP entries such as absolute paths, traversal, and symlinks. Official top-level conversation arrays are streamed so large exports do not have to be buffered as one JSON blob.

Every import is keyed by source kind, provider, and source hash. Re-importing the same file returns the existing ledger row and does not duplicate conversations, messages, edges, attachments, or FTS entries.

Copies of one conversation can come from an export and from web sync, in any order. An import replaces what the archive has, unless both copies have an update time and the archived one is newer. Then the import only adds what is missing. A message added that way is not on the current path if the source says which messages are. The text of every copy is kept in `message_versions`.

One command writes at a time. Each import transaction takes SQLite's write lock when it starts and holds it for one source file. Other writers wait up to 10 minutes for it. Commands that only read do not wait.

`reconcile` uses the same official export parser path as import, but opens the archive read-only and reports source, archived, and missing conversation/message coverage. Missing rows are resolved by running `aicrawl import` against the same export.

## Web Sync Preflight

```mermaid
flowchart LR
  BrowserProfile["Dedicated browser profile or CDP URL"] --> SessionPlan["browser session preflight"]
  NetworkCapture["Redacted network JSON capture"] --> ContractDiscovery["endpoint contract discovery"]
  ArchiveState["SQLite sync_state"] --> Freshness["freshness report"]
  SourcePayload["Captured detail payload JSON/ZIP"] --> WebAdapter["web payload adapter"]
  ChatGPTAppCache["ChatGPT app cache filenames"] --> CDP
  CDP["CDP page-context fetch"] --> WebAdapter
  WebAdapter --> Archive["archive import transaction"]
  SessionPlan --> Report["sync web report"]
  ContractDiscovery --> Report
  Freshness --> Report
```

`aicrawl sync web` is the browser-profile lane. It validates the intended auth boundary and reports whether a ChatGPT or Claude capture still exposes recognizable conversation list/detail calls. With `--cdp-url`, it attaches to an already running browser, finds or opens a provider page, and runs same-origin list/detail `fetch()` calls from page context. With `--profile`, it launches Chrome/Chromium/Microsoft Edge against a dedicated user-data directory, binds CDP to `127.0.0.1`, opens the provider page, and either reports `login_required` for a new profile or runs the same live fetch path for an existing profile. With `--chatgpt-app-cache`, ChatGPT sync scans native macOS app `conversations-v3-*/*.data` filenames for conversation IDs and fetches those exact details through the same attached browser page; the opaque `.data` bodies are not read. With `--source`, it imports captured conversation detail payloads under `chatgpt_web` or `claude_web`.

Live CDP fetches do not copy cookies, bearer tokens, session headers, or browser storage into config. The fetched detail batch stays in memory and is imported through the same source-hash/idempotency path as captured payload files, so a sync that is stopped leaves no chat text on disk. When provider list payloads include update timestamps, live sync stores a `provider_updated_at` cursor in `sync_state`; later runs pass that watermark into the provider adapter, skip older list candidates, and return a successful no-change result without detail fetches or archive writes. The list is newest first, so a run that stops at `--max-conversations` leaves older conversations behind. It keeps the cursor and stores which part it fetched; the next run fetches anything newer, skips that part, and continues below it. The cursor moves when a run reaches the old cursor or the end of the list.

Live list and organization calls must return successful provider responses. Individual conversation detail calls that return 403, 404, or 410 are skipped so deleted, archived, or inaccessible conversations do not block importing the rest of the batch. Those skipped detail observations are recorded in `conversation_sync_status` as `inaccessible`; successful imported conversations are recorded as `seen`. Neither path triggers destructive archive deletion.

`schedule launchd` writes a macOS LaunchAgent plist that periodically invokes bounded `sync web` with either a configured CDP URL or a dedicated profile path. It does not load the agent or automate provider login. The plist holds full paths and the config, archive and `XDG_*_HOME` folders of the shell that wrote it, and sends errors to a private log file.

For local transcript roots, `schedule launchd --import-path <path> --provider <provider>` writes a LaunchAgent that periodically runs `aicrawl import <path> --provider <provider> --json`. `schedule launchd --local-defaults` discovers standard local roots that exist, including separate Claude Code CLI and Claude desktop/local-agent roots, and writes the matching import LaunchAgents in one pass. This gives OpenClaw, Codex, Gemini, Claude Code/Claude desktop local-agent, Cursor, and Hermes roots the same keep-current operating path as browser sync while relying on archive import idempotency to avoid duplicate rows.

The network discovery parser consumes structured JSON captures, walks nested request objects, and emits only sanitized origins and paths. Query strings, fragments, headers, cookies, and authorization values are not included in the report. Non-dry-run sync with a non-matched capture fails before archive writes with a stable `contract_<state>` error such as `contract_stale`.

## Data Model

The archive stores provider-prefixed stable IDs for conversations and messages. It does not expose SQLite row IDs as stable user-facing IDs.

Raw JSON is preserved in `raw_payload` columns for conversations, messages, message versions, attachments, and accounts where available. Parsed columns are used for listing, filtering, and search. Normalized text is only the searchable projection; it does not replace raw payloads. `internal/ingest/messagetext` reads the original text back from a raw payload for `messages` and Markdown export.

ChatGPT exports are treated as a graph. The importer stores every mapping node as a message when possible and stores explicit parent/child edges in `message_edges`. The current path is marked separately so users can choose `--path current` or `--path all`.

Claude exports are parsed defensively. Unknown fields are tolerated and preserved in raw payloads. Missing or malformed optional metadata produces warnings where useful, while missing required stable IDs fail clearly.

The text of a Claude message comes from its `content` blocks, without thinking, tool calls, and tool output. The `text` field of an export repeats the text blocks and adds the thinking and notes such as "This block is not supported on your current device yet.", so it is used only when the blocks are missing or have neither text nor one of those types. A Claude conversation has a known current path if every message names the one before it in `parent_message_uuid`. If one does not, because a prompt was edited, an answer was retried, or an old export has no links, the path is unknown: the export does not say which branch is the current one. `internal/ingest/claudemessage` has both rules, for the import and for the schema upgrade.

OpenClaw sessions are parsed as local transcript JSONL. When OpenClaw records a channel such as Discord or Telegram in `sourceChannel`, that origin is reflected in the conversation title. Sender labels, names, or usernames are stored in `messages.sender` when present, while the original event JSON remains preserved in `raw_payload`.

## Search Flow

```mermaid
flowchart LR
  Query["search query"] --> Terms["internal/textnorm terms"]
  Terms --> FTS["safe FTS5 MATCH terms"]
  Terms --> Literal["literal match for terms without letters and for scripts without spaces"]
  FTS --> Filters["provider, role, scope, path, dates"]
  Literal --> Filters
  Filters --> Results["message or conversation results"]
```

`aicrawl search` defaults to visible current-path content. Visible content includes user, assistant, unknown transcript text, and attachment text. Internal roles such as system, developer, and tool are searchable only when requested with `--role`, `--scope internal`, or `--scope all`.

FTS reserved words and operators such as `AND`, `OR`, `NOT`, `NEAR`, and `*` are handled as user search terms rather than accidental FTS syntax.

## Read And Export Flow

`conversations`, `messages`, `search`, `sql`, `metadata`, `status`, and `doctor` open the archive read-only when they touch the database. `sql` accepts one statement and only allows read-only `SELECT`, `WITH`, and a small allowlist of safe `PRAGMA` statements.

`export markdown` writes private Markdown files with mode `0600` into a directory created with mode `0700` when the directory does not already exist. It can export all conversations, one conversation, date-filtered conversations, or query-filtered conversations.

## Privacy Boundary

`aicrawl` v0.1 imports official local exports, captured web payload files, bounded live CDP page-context web payloads, ChatGPT native app cache conversation IDs, and local agent transcript files. It does not use session-token scraping, browser automation to click export buttons, cloud sync, embeddings, background watches, or network search/export. Import, captured source import, ChatGPT app cache ID discovery, profile-only sync preflight, search, SQL, Markdown export, LaunchAgent generation, and CrawlBar manifest generation are local operations. Live web sync talks to the attached browser target and provider same-origin endpoints from that page. Dry-run CDP sync uses the same browser boundary against an already open provider page but limits provider calls to list-only candidate counting and does not open a provider tab, fetch conversation details, or write the archive.

Private data should stay in ignored local paths such as `imports/private/`, platform runtime directories, SQLite files, logs, and generated Markdown export directories. Public fixtures must be synthetic or redacted.

## CrawlBar And Control Surface

`metadata --json`, `status --json`, and `doctor --json` emit JSON control payloads safe for automation and CrawlBar. `status --json` exposes web-sync freshness and local transcript-source freshness from `sync_state`, including `never_imported` local sources so recurring import LaunchAgents that have not run yet are visible. `crawlbar manifest` writes a manifest containing command metadata, runtime paths, capabilities, and privacy flags.

The manifest is generated from the current runtime config, so users can override the config path with `AICRAWL_CONFIG` or `--config` before generating it.
