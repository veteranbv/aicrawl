# Claude Web Sync Contract

Observed date: 2026-06-07

The live Claude path uses an attached Chrome DevTools target for `https://claude.ai` and runs same-origin `fetch()` calls from that page context. Authentication stays in the browser profile.

As of 2026-06-07, Claude list responses can exceed the default 32 KB websocket read limit even with small `limit` values, because each conversation item can carry substantial metadata. The shared CDP session must use an explicit larger read limit before dry-run list inspection and write sync can be considered equivalent field checks.

## Current Endpoint Assumptions

Organization endpoint:

```text
GET https://claude.ai/api/organizations
```

Accepted organization shapes:

- top-level array
- top-level `organizations` array
- top-level `data` array

Organization IDs are read from `uuid`, `id`, or `conversation_id`.

An account can have several organizations, for example one for the API that has no chats. Sync uses the first organization whose `capabilities` array contains `chat`, or the first organization if none does. If several contain `chat`, the result has a warning, because the chats of the others are not synced.

List endpoint:

```text
GET https://claude.ai/api/organizations/<organization-id>/chat_conversations?limit=<n>&offset=<n>
```

Accepted list shapes:

- top-level `chat_conversations` array
- top-level `conversations` array
- top-level array
- top-level `data` array

Conversation IDs are read from `uuid`, `id`, or `conversation_id`. Cursor timestamps are read from `updated_at` or `created_at` when present.

Detail endpoint:

```text
GET https://claude.ai/api/organizations/<organization-id>/chat_conversations/<conversation-id>
```

Accepted detail shapes:

- top-level conversation object with `chat_messages`
- wrapper object with `conversation.chat_messages`
- wrapper object with `data.chat_messages`

The fetched detail batch is imported through the existing Claude web parser, which expects Claude conversation objects and preserves raw payloads. When list payloads expose timestamps, live sync records a `provider_updated_at` cursor and later skips list candidates at or before that cursor. A run that stops at `--max-conversations` keeps the cursor and records where the next run continues. Detail timestamps are not used for the cursor. If nothing new is found, sync updates `last_checked_at` without fetching detail payloads or writing archive rows.

Conversation detail responses with 403, 404, or 410 are skipped and recorded in `conversation_sync_status` as `inaccessible` with the provider HTTP status. Successful imports record the conversation status as `seen`. Neither status path deletes existing archive rows.

## Drift Behavior

If the organization response has no ID, sync fails before fetching conversations. If a list response has no known list, or a list without IDs, sync stops with an error and without importing. If a detail response lacks `chat_messages`, sync stops with an error unless the response is one of the non-destructive inaccessible statuses above. An HTML answer with such a status also fails the sync. A sync that stops with an error archives what it has fetched before. Repeated list pages stop pagination once no new candidate IDs are observed. A live sync that stops this way keeps its cursor and asks for another run, because changes during the run can push listed conversations onto the next page. Redacted network captures can still be checked with `sync web --capture ... --dry-run`.
