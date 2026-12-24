# Gemini CLI Session Contract

Observed date: 2026-12-24

This contract comes from the source of Gemini CLI v0.39.0 and v0.74.1 (`packages/core/src/services/chatRecordingService.ts`), not from a real session file. The importer was compared with the loader in that source on generated logs.

## Files

Sessions are stored under `~/.gemini/tmp/<project>/chats`:

- `session-<time>-<id>.jsonl`: a session, since v0.39.0.
- `session-<time>-<id>.json`: an older session, one JSON object with `sessionId` and `messages`. When Gemini CLI resumes it, it copies the session to a `.jsonl` file with the same name and leaves the old file. A directory import skips the old file with a warning. If the copy lacks one of its messages, it imports both, the old one first.
- `<parent session>/<session>.jsonl`: a subagent session. It is archived as its own conversation.

A `.json` file counts as a session if it has a `sessionId` and `messages`. A `.jsonl` file counts if its first line has a `sessionId` and either a `projectHash` or a file name that starts with `session-`. A file named `session-*` that cannot be decoded is reported as failed.

## Records

A `.jsonl` session is a log. Every line is one JSON object:

- header: `sessionId`, `projectHash`, `startTime`, `lastUpdated`, and other metadata
- message: `id`, `type`, `timestamp`, `content`. A later line with the same `id` replaces the message.
- `$set`: changes metadata. If it has `messages`, they replace the whole session.
- `$rewindTo`: removes the message with this ID and all later ones, or every message if the ID is unknown.
- `$patch`: `updates` changes the content of messages, `removeIds` removes messages, and `orderIds` moves the listed messages to the end in this order.

Unknown records are ignored.

## What The Importer Keeps

- Messages that a rewind removed stay in the archive but are not on the current path (`--path all` shows them). A message removed by `$patch` or `$set`, for example when Gemini CLI compresses a long chat, stays on the current path.
- Text that Gemini CLI adds as the user, starting with `<session_context>` or `<hook_context>`, gets the role `system`.
- Parts marked `thought`, tool calls, and tool results are not archived as text. They stay in the raw payload.
- A damaged line is skipped with a warning, as Gemini CLI does. A session whose header is damaged is reported as failed.
