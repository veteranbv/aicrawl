# ChatGPT Web Sync Contract

Observed date: 2026-06-07

The live ChatGPT path uses an attached Chrome DevTools target for `https://chatgpt.com` and runs same-origin `fetch()` calls from that page context. Authentication stays in the browser profile.

As of 2026-06-07, cookie-only page-context fetches are not enough for current ChatGPT backend detail reads: a visible conversation page can load successfully while a plain `fetch("/backend-api/conversation/<id>")` returns 404 and the history list returns no candidates. The working CDP contract hydrates the bearer token from same-origin `/api/auth/session` inside the logged-in page and adds it as an `Authorization` header on ChatGPT backend fetches. The token is not printed or persisted by aicrawl.

## Current Endpoint Assumptions

List endpoint:

```text
GET https://chatgpt.com/backend-api/conversations?offset=<n>&limit=<n>&order=updated
```

Accepted list shapes:

- top-level `items` array
- top-level `conversations` array
- top-level array

Conversation IDs are read from `id`, `uuid`, or `conversation_id`. Cursor timestamps are read from `update_time`, `updated_at`, `updateTime`, `last_message_at`, `create_time`, or `created_at` when present.

Detail endpoint:

```text
GET https://chatgpt.com/backend-api/conversation/<conversation-id>
```

Accepted detail shapes:

- top-level conversation object with `mapping`
- wrapper object with `conversation.mapping`
- wrapper object with `data.mapping`

The fetched detail batch is imported through the existing ChatGPT web parser, which expects the ChatGPT conversation graph shape and preserves raw payloads. When list payloads expose timestamps, live sync records a `provider_updated_at` cursor and later skips list candidates at or before that cursor. A run that stops at `--max-conversations` keeps the cursor and records where the next run continues. Detail timestamps are not used for the cursor. If nothing new is found, sync updates `last_checked_at` without fetching detail payloads or writing archive rows.

Conversation detail responses with 403, 404, or 410 are skipped and recorded in `conversation_sync_status` as `inaccessible` with the provider HTTP status. Successful imports record the conversation status as `seen`. Neither status path deletes existing archive rows.

## Drift Behavior

If `/api/auth/session` returns no token, sync stops with an error before it requests anything else, because the empty list or 404 that follows would look like an account without new conversations. If a list response has no known list, or a list without IDs, sync stops with an error and without importing. If a detail response lacks `mapping`, sync stops with an error unless the response is one of the non-destructive inaccessible statuses above. An HTML answer with such a status also fails the sync. A sync that stops with an error archives what it has fetched before. Repeated list pages stop pagination once no new candidate IDs are observed. A live sync that stops this way keeps its cursor and asks for another run, because changes during the run can push listed conversations onto the next page. Redacted network captures can still be checked with `sync web --capture ... --dry-run`.
