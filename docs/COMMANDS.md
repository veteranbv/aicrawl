# Commands

This reference matches the `aicrawl --help` command surface for v0.1.

```text
aicrawl archives AI conversation sources locally.

Usage:
  aicrawl version
  aicrawl init [--json]
  aicrawl doctor [--json]
  aicrawl metadata [--json]
  aicrawl status [--json]
  aicrawl import <zip-json-jsonl-db-or-dir> [--provider claude|chatgpt|openclaw|codex|gemini|claude-code|cursor|hermes|auto] [--dry-run] [--json]
  aicrawl reconcile <official-export-zip-or-json> [--provider claude|chatgpt|auto] [--json]
  aicrawl sync web --provider chatgpt|claude [--source <json-or-zip>] [--profile <dir> | --cdp-url <url>] [--browser <path>] [--remote-debugging-port 0] [--capture <network.json>] [--chatgpt-app-cache <dir>] [--max-conversations 50] [--dry-run] [--json]
  aicrawl schedule launchd --provider chatgpt|claude [--cdp-url <url> | --profile <dir>] [--browser <path>] [--remote-debugging-port 0] [--chatgpt-app-cache <dir>] [--interval-minutes 15] [--max-conversations 50] [--label <name>] [--out <plist>] [--force] [--json]
  aicrawl schedule launchd --provider openclaw|codex|gemini|claude-code|cursor|hermes --import-path <path> [--interval-minutes 15] [--label <name>] [--out <plist>] [--force] [--json]
  aicrawl schedule launchd --local-defaults [--interval-minutes 15] [--force] [--json]
  aicrawl conversations [--provider claude|chatgpt|openclaw|codex|gemini|claude-code|cursor|hermes|all] [--since YYYY-MM-DD] [--until YYYY-MM-DD] [--limit 50]
  aicrawl messages --conversation <id> [--path current|all] [--around <message-id>] [--context 5 | --before N --after N]
  aicrawl search <query> [--group messages|conversations] [--provider claude|chatgpt|openclaw|codex|gemini|claude-code|cursor|hermes|all] [--scope visible|transcript|attachments|internal|all] [--role user|assistant|system|developer|tool|attachment|unknown|all] [--path current|all] [--sort relevance|recent] [--since YYYY-MM-DD] [--until YYYY-MM-DD] [--limit 25]
  aicrawl sql <readonly-sql> [--json]
  aicrawl export markdown --out <dir> [--provider claude|chatgpt|openclaw|codex|gemini|claude-code|cursor|hermes|all] [--conversation <id>] [--query <query>] [--scope visible|transcript|attachments|internal|all] [--role user|assistant|system|developer|tool|attachment|unknown|all] [--path current|all] [--sort relevance|recent] [--since YYYY-MM-DD] [--until YYYY-MM-DD]
  aicrawl crawlbar manifest [--out ~/.crawlbar/apps/aicrawl.json]

Global options:
  --config <path>   config path, default from AICRAWL_CONFIG or platform config dir
  --json            JSON output where supported
  --help            show this help
```

## Global Options

- `--config <path>`: read or write a specific config file. If omitted, `AICRAWL_CONFIG` or platform defaults are used. If a file that you name does not exist, commands that use the archive stop with an error instead of using the default archive. `aicrawl --config <path> init` creates the file.
- `--json`: request JSON output where the command supports it. A list without entries is `[]`.
- `--help`: print help and exit.

An option with an empty or blank value is an error, for example `--query "$TEXT"` when `TEXT` is not set.

## `version`

Prints the CLI version.

```bash
aicrawl version
```

## `init`

Creates the config file when missing, creates private runtime directories, opens the SQLite archive, and applies schema migrations.

```bash
aicrawl init
aicrawl init --json
```

## `metadata`

Prints local app metadata and CrawlBar-compatible manifest details. This command is read-only and can run before `init`.

```bash
aicrawl metadata --json
```

## `status`

Reports archive state and counts. This command is read-only and can run before `init`.

```bash
aicrawl status
aicrawl status --json
```

JSON output includes a `web_sync` array for `chatgpt_web` and `claude_web` with freshness state, last import timestamp, last checked timestamp, synced conversation/message counts, candidate count, and cursor metadata. It also includes `local_sources` for OpenClaw, Codex, Gemini, Claude Code/Claude desktop local-agent, Cursor, and Hermes imports, with `seen` or `never_imported` state plus last import counts and source-hash cursor metadata when available. This lets operators see stale or never-run sync/import sources from the normal status surface without running provider-specific dry-runs.

## `doctor`

Checks config presence, CrawlBar manifest presence, database readability, schema version, and FTS availability. This command is read-only.

```bash
aicrawl doctor
aicrawl doctor --json
```

## `import`

Imports one local source ZIP, JSON, JSONL, Cursor `store.db` or `state.vscdb` file, Hermes `state.db` file, or local transcript directory.

```bash
aicrawl import ./chatgpt-export.zip --dry-run --json
aicrawl import ./claude-export.zip --provider claude
aicrawl import ./chatgpt-export.zip --provider chatgpt
aicrawl import ./openclaw-session.jsonl --provider openclaw
aicrawl import ./codex-session.jsonl --provider codex
aicrawl import ./gemini-session.json --provider gemini
aicrawl import ./claude-code-session.jsonl --provider claude-code
aicrawl import ./store.db --provider cursor
aicrawl import "$HOME/Library/Application Support/Cursor" --provider cursor --dry-run --json
aicrawl import ~/.hermes/state.db --provider hermes
aicrawl import ~/.hermes --provider hermes --dry-run --json
aicrawl import ~/.codex/sessions --provider codex --dry-run --json
aicrawl import ~/.claude/projects --provider claude-code --json
aicrawl import "$HOME/Library/Application Support/Claude" --provider claude-code --dry-run --json
aicrawl import ./export.zip --provider auto
```

Provider defaults to official Claude/ChatGPT export auto-detection when omitted or set to `auto`. Local agent transcript providers must be selected explicitly. OpenClaw imports preserve visible message text and, when present, Discord/Telegram-style `sourceChannel` and sender metadata in conversation titles and message sender columns. Claude Code imports keep visible user/assistant text and skip control events, thinking blocks, tool calls, and tool results. The same importer can scan `~/.claude/projects` for CLI sessions or `~/Library/Application Support/Claude` for Claude desktop/local-agent sessions that embed Claude Code-style transcript JSONL files. Gemini imports read the `.jsonl` sessions that Gemini CLI writes since v0.39.0 and the older `.json` ones, and skip thoughts, tool calls, and tool results; see `docs/research/gemini-cli-session-contract.md`. Cursor imports open `store.db` or installed `state.vscdb` read-only, use available meta identity/title or the workspace-state directory name, order visible message blobs by SQLite `rowid`, and skip non-message blobs, tool calls, and tool results. Hermes imports open `state.db` read-only when present, preserve session source/title/model metadata in raw payloads, and index visible `user`, `assistant`, `system`, `developer`, and `tool` content while skipping `session_meta` and empty/internal records. Imports are idempotent by source kind, provider, and source hash. Text output includes a reminder that source files still contain private data.

When `<path>` is a directory, `--provider` must be one of `openclaw`, `codex`, `gemini`, `claude-code`, `cursor`, or `hermes`. Directory import recursively discovers provider-shaped sources: OpenClaw/Codex/Claude Code `*.jsonl`, for Codex also `*.jsonl.zst`, Gemini session-shaped `*.json` and `*.jsonl`, Cursor `store.db` or `state.vscdb`, and Hermes `state.db`, `*.jsonl`, or `session_*.json`. For a Hermes root directory containing `state.db`, directory import uses that store as the canonical source and does not also import sidecar session files beneath it. JSON output is an aggregate report with source counts, imported/already-imported source counts, conversation/message/attachment totals, and parser warnings. It does not include full source paths or message text.

Codex can compress a session that has not changed for a week, from `<name>.jsonl` to `<name>.jsonl.zst`. Both files hold the same session, so importing it again after that adds nothing. If both exist, a directory import reads the `.jsonl` file, as Codex does.

A source that cannot be read or parsed does not stop a directory import. The other sources are imported, `failed_sources` counts the failures, and the command exits with status 1 after the report. A folder that cannot be read counts as one failed source. The reason is reported as `source 2 of 5: ...`, where the number is the position in path order, because names are never logged. Nothing from a failed source is stored, and the next run tries it again. A problem with the archive itself, such as a full disk, stops the import at once.

A damaged line in a JSONL transcript costs only that line. A crash in the middle of a write leaves one, and so does an import while the last line is being written. The other messages are imported, with a warning. The next import adds the line if it is complete by then. If the first line of a Codex, OpenClaw, or Hermes session is damaged, or a file has nothing but damaged lines, the source counts as failed.

With `--dry-run`, import parses the source and reports candidate counts without opening, creating, or writing the archive. JSON output includes provider, source kind, conversation count, message count, attachment count, skipped and failed source counts for directory imports, and parser warnings capped at 100 entries plus a truncation summary. It does not include message bodies or full source paths.

## `reconcile`

Compares an official Claude or ChatGPT export against an existing local archive without writing to the archive.

```bash
aicrawl reconcile ./chatgpt-export.zip --provider chatgpt --json
aicrawl reconcile ./claude-export.zip --provider claude
aicrawl reconcile ./export.zip --provider auto --json
```

The report includes source conversation/message counts, archived conversation/message counts, missing counts, divergent message projection counts, parser warnings, and a next step when backfill or refresh is needed. `older_conversations` counts conversations of which the archive has a newer copy. Their messages are not reported as divergent, because an import does not change them. If rows are missing or divergent, run `aicrawl import` with the same official export to backfill or refresh through the normal idempotent import path. Reconciliation compares normalized stored message text and never emits message bodies.

## `sync web`

Runs browser-profile preflight, optional redacted endpoint-contract discovery, captured payload import, or live CDP page-context fetch for ChatGPT or Claude web data.

```bash
aicrawl sync web --provider chatgpt --dry-run --json
aicrawl sync web --provider chatgpt --source ./chatgpt-web-conversation.json
aicrawl sync web --provider claude --source ./claude-web-conversation.json --json
aicrawl sync web --provider chatgpt --cdp-url http://127.0.0.1:9222 --max-conversations 50 --json
aicrawl sync web --provider chatgpt --cdp-url http://127.0.0.1:9222 --chatgpt-app-cache "$HOME/Library/Application Support/com.openai.chat" --max-conversations 50 --json
aicrawl sync web --provider chatgpt --profile ~/.cache/aicrawl/browser-profiles/chatgpt --max-conversations 50 --json
aicrawl sync web --provider claude --profile ~/.cache/aicrawl/browser-profiles/claude --dry-run
aicrawl sync web --provider chatgpt --cdp-url http://127.0.0.1:9222 --capture ./chatgpt-network.json --dry-run --json
```

With `--source`, the command imports captured provider conversation detail payloads into the local archive using source kinds `chatgpt_web` or `claude_web`. Imports are idempotent by source kind, provider, and source hash.

With `--cdp-url` and no `--source`, non-dry-run mode attaches to an already running browser's Chrome DevTools endpoint, finds or opens a provider page target, and runs same-origin `fetch()` calls from that page context. Authentication stays inside the browser profile. The fetched detail batch is imported from memory and never written to a file outside the archive. Live sync also deletes batch files that earlier versions left in the `live-sync` cache folder. When the provider list payloads expose update timestamps, live sync records a `provider_updated_at` cursor and later runs skip older list candidates. A no-change live sync updates `last_checked_at` and exits successfully without fetching detail payloads or writing archive rows.

With `--chatgpt-app-cache <dir>`, ChatGPT live sync discovers conversation IDs from native ChatGPT macOS app cache files named `conversations-v3-*/*.data` and fetches those exact details through the attached or launched authenticated ChatGPT web page. This is useful when the native app has local conversation IDs that may not fit inside a small recent-list window. The scanner reads filenames and modification times only; it does not read, decode, print, or import opaque `.data` cache bodies. It leaves the `provider_updated_at` cursor alone, because the cache does not show which other conversations changed. This option is ChatGPT-only and cannot be combined with `--source`.

Individual conversation detail responses that return 403, 404, or 410 are skipped so one deleted, archived, or inaccessible provider conversation does not block the rest of the batch. These observations are recorded in `conversation_sync_status` with `status = inaccessible` and the HTTP status; existing archived rows are not deleted. Successful imports record the conversation status as `seen`. An HTML answer with one of these statuses comes from a bot check or another page in front of the provider. It stops the sync with an error.

A Claude account can have more than one organization with chats. The sync archives only the first one and shows a warning.

When a request fails after the sync has fetched conversations, for example with HTTP 429, the sync archives those first. Then it exits with an error that says how many it archived. The next run continues with the conversation that failed.

With `--profile` and no `--cdp-url`, non-dry-run mode launches Chrome/Chromium/Microsoft Edge with a dedicated `--user-data-dir`, local remote debugging bound to `127.0.0.1`, and the provider home page. Chrome's ephemeral `--remote-debugging-port=0` behavior is the default; pass `--remote-debugging-port <port>` only when you need a stable local port. If the profile is new, the command reports `login_required`, leaves the archive untouched, and tells you to log in normally before rerunning sync. Pass `--browser <path>` or set `AICRAWL_BROWSER` when the browser executable is not in a common location.

A sync waits up to 30 seconds for the provider page to load. It stops with an error if the page does not load in that time, or does not answer a request within 2 minutes.

A ChatGPT sync needs the access token of the logged-in browser session. If the page gets none, the sync stops with an error and leaves the archive and the cursor alone.

`--max-conversations` bounds how many conversations one live web sync fetches, newest first. It defaults to `50`. When more are left, the run prints a warning and the next run continues where it stopped, after fetching anything newer.

With `--dry-run`, the command does not write the archive. It reports:

- `auth_state`: whether a dedicated browser profile exists, a CDP target is configured, or login is still required.
- `endpoint_contract_state`: `matched`, `partial`, `stale`, `missing`, `empty`, or `not_checked` for a redacted network capture.
- `source`: candidate conversation, message, attachment, and warning counts. With `--source`, `source.kind` is `captured_payload` and counts parsed detail payloads. With `--chatgpt-app-cache`, `source.kind` is `chatgpt_app_cache_ids` and counts filename-derived conversation IDs without reading cache bodies or fetching detail payloads. With `--cdp-url`, no `--source`, and an already open provider page target, `source.kind` is `live_list` and counts list-only candidate conversations without fetching detail payloads. If the CDP endpoint is reachable but candidate inspection cannot attach to a provider page, dry-run still returns a report with `source.kind` as `live_list_unavailable` and a warning.
- `freshness`: whether the archive has seen `chatgpt_web` or `claude_web` sync rows.

`--capture` accepts a JSON browser network export or similar structured event dump. Only request URLs, methods, and status codes are inspected. Query strings, fragments, headers, cookies, and bearer tokens are not emitted in the report. In non-dry-run mode, a non-matched capture blocks before archive writes with a stable error prefix such as `contract_stale`, `contract_partial`, `contract_missing`, or `contract_empty`.

Without `--source`, non-dry-run `sync web` uses `--cdp-url` when provided; otherwise it launches the dedicated provider profile and discovers the local CDP endpoint from Chrome's `DevToolsActivePort` file. It does not read browser cookies, tokens, headers, or session storage.

Dry-run with `--cdp-url` still attaches to the provider browser page, but it only fetches the list endpoints needed to count candidates. It does not open a provider tab, fetch conversation details, or create/write the archive. If an archive already exists, dry-run may open it read-only to report freshness.

## `schedule launchd`

Writes a macOS LaunchAgent plist for recurring bounded web sync. The command does not load or start the agent.

```bash
aicrawl schedule launchd --provider chatgpt --cdp-url http://127.0.0.1:9222 --interval-minutes 15
aicrawl schedule launchd --provider chatgpt --cdp-url http://127.0.0.1:9222 --chatgpt-app-cache "$HOME/Library/Application Support/com.openai.chat" --interval-minutes 15
aicrawl schedule launchd --provider chatgpt --profile ~/.cache/aicrawl/browser-profiles/chatgpt --interval-minutes 15
aicrawl schedule launchd --provider claude --cdp-url http://127.0.0.1:9222 --max-conversations 25 --out ~/Library/LaunchAgents/com.openclaw.aicrawl.sync.claude.plist --json
aicrawl schedule launchd --provider codex --import-path ~/.codex/sessions --interval-minutes 5
aicrawl schedule launchd --provider claude-code --import-path "$HOME/Library/Application Support/Claude" --label com.openclaw.aicrawl.import.claude-desktop --interval-minutes 5
aicrawl schedule launchd --local-defaults --interval-minutes 5 --json
```

The generated plist runs one of these shapes:

```bash
aicrawl sync web --provider <provider> --cdp-url <url> --max-conversations <n> --json
aicrawl sync web --provider <provider> --profile <dir> --max-conversations <n> --json
aicrawl import <path> --provider <provider> --json
```

For ChatGPT, the generated web-sync plist can include `--chatgpt-app-cache <dir>` so recurring sync discovers native macOS app cache conversation IDs before fetching details through the authenticated web page. It stores the CDP URL or profile path and normal command arguments, but no cookies, bearer tokens, session headers, or browser storage. For `--profile`, the first run may open the browser and require a normal interactive login. The browser stays open after a run, and the next run uses it again.

With `--import-path`, the generated plist runs recurring local imports for explicit providers such as `openclaw`, `codex`, `gemini`, `claude-code`, `cursor`, or `hermes`. Re-imports are idempotent by source kind, provider, and source hash, so frequent runs import new or changed local transcript files without duplicating older rows. `--import-path` cannot be combined with web-sync options such as `--cdp-url`, `--profile`, `--browser`, `--chatgpt-app-cache`, or `--max-conversations`.

The agent uses the same config and archive as the shell that scheduled it. launchd starts it in `/`, without the variables of the shell, so the plist holds full paths and the `XDG_*_HOME` folders that were set. `AICRAWL_CONFIG` and `AICRAWL_BROWSER` become `--config` and `--browser`.

Each agent has one label and reads one source: an import path, a profile, or a CDP URL. Scheduling the same source again updates the agent. If the label already belongs to an agent for another source, the command stops. Pass `--label` to add a second agent, or `--force` to replace the first. An agent that is already loaded keeps its old settings until you run `launchctl bootout gui/$(id -u)/<label>` and load it again.

Errors go to `<label>.log` in the logs folder, by default `logs` in the cache folder. The file is private and holds no chat text and no names of source files. JSON output gives its path as `log_path`.

With `--local-defaults`, the command checks standard local roots and writes import LaunchAgents only for roots that currently exist:

- `~/.openclaw/agents/main/sessions` as `openclaw`
- `~/.codex/sessions` as `codex`
- `~/.gemini` as `gemini`
- `~/.claude/projects` as `claude-code`
- `~/Library/Application Support/Claude` as `claude-code` with a distinct Claude desktop label
- `~/Library/Application Support/Cursor` as `cursor`
- `~/.hermes` as `hermes`

These jobs start at the same time and share one archive. Each waits for its turn to write, so a run can take longer while another job imports a large file.

JSON output includes generated `results` and `skipped` roots with a reason: `missing`, `not_directory`, `unreadable`, or `label_in_use` if the label belongs to an agent for another source. `--local-defaults` cannot be combined with per-provider, `--import-path`, web-sync, `--out`, or `--label` options.

Then load the plist when ready:

```bash
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.openclaw.aicrawl.sync.chatgpt.plist
```

## `conversations`

Lists conversations in newest-first order.

```bash
aicrawl conversations --limit 25
aicrawl conversations --provider chatgpt --since 2026-01-01 --until 2026-06-01
aicrawl conversations --provider codex --json
aicrawl conversations --provider claude-code --json
aicrawl conversations --provider cursor --json
aicrawl conversations --json
```

Defaults:

- provider: `all`
- limit: `50`

## `messages`

Lists messages for one conversation.

```bash
aicrawl messages --conversation <conversation-id>
aicrawl messages --conversation <conversation-id> --path all
aicrawl messages --conversation <conversation-id> --around <message-id> --context 8
aicrawl messages --conversation <conversation-id> --around <message-id> --before 3 --after 10
```

Defaults:

- path: `current`
- context around a message: `5` before and `5` after

An id that is not in the archive is an error, also for `export markdown`.

Use `--path all` to include non-current branches when they are stored. A Claude export does not say which branch is the current one, so for a Claude conversation with branches `current` lists every message too.

The attachments of a message follow it, with the text that the provider took out of a file or that was pasted. Only Claude exports and web sync have them. An attachment without text, such as an image, shows its name.

Messages keep their indentation and blank lines. `messages` and `export markdown` read the text from the raw payload. If that text does not match the text that was archived, they show the search text, which has no layout.

## `search`

Searches the FTS index for whole words: `cook` does not find `cooking`. Chinese, Japanese, Thai, Lao, Khmer, and Burmese put no space between two words, and Korean joins particles to a word. A search term with letters of these scripts is found anywhere in the text. So is a term without letters or digits, such as an emoji.

```bash
aicrawl search "known phrase"
aicrawl search "known phrase" --group conversations --sort recent
aicrawl search "known phrase" --provider claude --role user
aicrawl search "known phrase" --provider openclaw
aicrawl search "known phrase" --scope attachments
aicrawl search "known phrase" --scope internal --path all
aicrawl search "AND OR NOT NEAR *"
```

Defaults:

- group: `messages`
- provider: `all`
- scope: `visible`, or `all` with `--role`
- role: `all`
- path: `current`
- sort: `relevance`
- limit: `25`

Scope meanings:

- `visible`: user, assistant, unknown transcript text, and attachment text.
- `transcript`: user, assistant, and unknown transcript text.
- `attachments`: attachment/file text.
- `internal`: roles outside visible content, such as system, developer, and tool.
- `all`: all indexed text.

## `sql`

Runs one read-only SQL statement against the archive.

```bash
aicrawl sql "select count(*) from messages"
aicrawl sql "pragma user_version" --json
```

Allowed statement families are `SELECT`, `WITH`, and a small allowlist of safe `PRAGMA` statements. Mutating SQL is rejected before execution, and the database is opened read-only. The `replace()` function is allowed, the `REPLACE` statement is not.

## `export markdown`

Exports conversations as private Markdown files.

```bash
aicrawl export markdown --out ./exported-md
aicrawl export markdown --out ./one-md --conversation <conversation-id>
aicrawl export markdown --out ./topic-md --query "known phrase" --sort recent
aicrawl export markdown --out ./claude-md --provider claude --since 2026-01-01
```

Defaults:

- provider: `all`
- path: `all`
- query scope: `visible` when `--query` is used, or `all` with `--role`
- query sort: `recent` when `--query` is used

`--role`, `--scope`, and `--sort` require `--query` for Markdown export.

The text of an attachment is a code block under its message.

## `crawlbar manifest`

Writes a CrawlBar manifest.

```bash
aicrawl crawlbar manifest
aicrawl crawlbar manifest --out ~/.crawlbar/apps/aicrawl.json
aicrawl crawlbar manifest --out ./aicrawl.crawlbar.json --json
```

The manifest file is written with private file permissions.
