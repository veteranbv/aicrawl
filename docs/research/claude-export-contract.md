# Claude Export Contract

Observed date: 2026-06-03, on one official export. Only field names, types, counts, and fixed notes by Claude were read from it.

## Messages

Each item of `chat_messages` has `uuid`, `sender`, `created_at`, `text`, and `content`. Most have `parent_message_uuid`.

`content` is a list of blocks with a `type`:

- `text`: visible text.
- `thinking`: the reasoning of the model.
- `tool_use` and `tool_result`: a tool call and its output.
- `voice_note`: spoken text in `text`. The `text` field of the message does not have it.
- other types without text.

The `text` field of the message repeats every text block. It also has the thinking, and a note such as "This block is not supported on your current device yet." in place of some blocks. The importer reads the blocks and uses the `text` field only if they are missing or say nothing about the message.

## Branches

`parent_message_uuid` names the message that this one answers. The first message names `00000000-0000-4000-8000-000000000000` or nothing. A parent always comes earlier in the list.

An edited prompt or a retried answer gives two messages the same parent. The export lists both and does not say which branch Claude shows. Older conversations have no links at all. In both cases the importer stores the path as unknown.

## Not Checked

Conversations from web sync go through the same code. Their blocks and links were not checked on real data. See `claude-web-sync-contract.md`.
