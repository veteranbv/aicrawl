package schema

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/openclaw/aicrawl/internal/ingest/claudemessage"
	"github.com/openclaw/aicrawl/internal/textnorm"
)

// migrationV5 repairs what earlier versions stored wrongly. What the archive itself can show is repaired
// here, together with rebuildClaude. For the rest, the next imports read the source files once more.
var migrationV5 = []string{
	// The output of OpenClaw tools had the role unknown, which is visible text.
	`update messages set role = 'tool' where provider = 'openclaw' and role = 'unknown'
		and case when json_valid(raw_payload) then json_extract(raw_payload, '$.message.role') end = 'toolResult'`,

	// The messages of Claude Code subagents were part of the session that started them.
	`create temp table moved_messages as
		select id as old_id, conversation_id as session_id, conversation_id || ':agent-' || agent as subagent_id, agent, raw_id, ordinal
		from (
			select id, conversation_id, raw_id, ordinal, case when json_valid(raw_payload) then json_extract(raw_payload, '$.agentId') end as agent
			from messages where provider = 'claude-code' and instr(conversation_id, ':agent-') = 0
		)
		where typeof(agent) = 'text' and agent <> ''`,
	`create index temp.moved_messages_old_idx on moved_messages(old_id)`,
	`create index temp.moved_messages_subagent_idx on moved_messages(subagent_id, ordinal)`,
	`insert or ignore into conversations (
			id, provider, raw_id, title, created_at, updated_at, raw_payload,
			first_import_id, last_import_id, first_seen_at, last_seen_at
		)
		select moved.subagent_id, session.provider, session.raw_id || ':agent-' || moved.agent,
			'Claude Code subagent ' || moved.agent || ' of session ' || session.raw_id,
			first.created_at,
			(select last.created_at from moved_messages x join messages last on last.id = x.old_id
				where x.subagent_id = moved.subagent_id order by x.ordinal desc limit 1),
			first.raw_payload, first.first_import_id, first.last_import_id, first.first_seen_at, first.last_seen_at
		from (select subagent_id, session_id, agent, old_id, min(ordinal) from moved_messages group by subagent_id) moved
		join messages first on first.id = moved.old_id
		join conversations session on session.id = moved.session_id`,
	`insert or ignore into messages (
			id, provider, conversation_id, raw_id, parent_id, role, sender, created_at, updated_at, ordinal,
			is_current_path, is_path_known, text, raw_payload, first_import_id, last_import_id, first_seen_at, last_seen_at
		)
		select moved.subagent_id || ':' || m.raw_id, m.provider, moved.subagent_id, m.raw_id,
			moved.subagent_id || substr(m.parent_id, length(moved.session_id) + 1),
			m.role, m.sender, m.created_at, m.updated_at, m.ordinal,
			m.is_current_path, m.is_path_known, m.text, m.raw_payload, m.first_import_id, m.last_import_id, m.first_seen_at, m.last_seen_at
		from moved_messages moved join messages m on m.id = moved.old_id`,
	`update or ignore message_versions
		set message_id = (select subagent_id || ':' || raw_id from moved_messages where old_id = message_id)
		where message_id in (select old_id from moved_messages)`,
	`delete from messages where id in (select old_id from moved_messages)`,
	`update conversations set
			created_at = (select created_at from messages where conversation_id = conversations.id order by ordinal limit 1),
			updated_at = (select created_at from messages where conversation_id = conversations.id order by ordinal desc limit 1)
		where id in (select session_id from moved_messages)`,
	`update conversations set message_count = (select count(*) from messages where conversation_id = conversations.id)
		where id in (select session_id from moved_messages union select subagent_id from moved_messages)`,
	`delete from conversation_sync_status where conversation_id in (
		select id from conversations where message_count = 0 and id in (select session_id from moved_messages))`,
	`delete from conversations where message_count = 0 and id in (select session_id from moved_messages)`,
	`drop table moved_messages`,

	// A forked Codex session was stored as the session it was forked from, line by line. A line of a
	// session file never changes, so a message with two versions shows where that happened. So does a
	// start time after the first message. The update time can be the one of the fork, and would keep the
	// import from putting the text back. The import of the fork takes its lines back, see archive.Misfiled.
	`update conversations set updated_at = null where id in (
		select m.conversation_id from messages m join message_versions v on v.message_id = m.id
		where m.provider = 'codex' group by m.id having count(*) > 1)
		or provider = 'codex' and created_at > (select min(created_at) from messages where conversation_id = conversations.id)`,

	// The files have the sessions that Codex forks replaced, the dates that Cursor and Hermes imports
	// dropped, and the first line of Claude Code sessions.
	`update imports set completed_at = null where provider in ('claude-code', 'codex', 'cursor', 'hermes')`,
}

// rebuildClaude reads the archived Claude messages again. Earlier versions stored their text twice,
// with thinking and tool output in it, and took every message for a part of the current path.
// Then it fills the search index again for the providers whose messages this upgrade changes.
func rebuildClaude(ctx context.Context, tx *sql.Tx) error {
	conversations, err := queryRows(ctx, tx, `select id from conversations where provider = 'claude'`)
	if err != nil {
		return err
	}
	for _, row := range conversations {
		if err := rebuildClaudeConversation(ctx, tx, row[0]); err != nil {
			return fmt.Errorf("rebuild conversation %s: %w", row[0], err)
		}
	}
	for _, stmt := range []string{
		`delete from messages_fts where provider in ('claude', 'claude-code', 'openclaw')`,
		`insert into messages_fts(message_id, conversation_id, provider, role, body)
			select id, conversation_id, provider, role, text from messages
			where provider in ('claude', 'claude-code', 'openclaw') and text <> ''`,
		`insert into messages_fts(message_id, conversation_id, provider, role, body)
			select message_id, conversation_id, provider, 'attachment', text from attachments
			where provider in ('claude', 'claude-code', 'openclaw') and message_id is not null and text <> ''`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("rebuild the search index: %w", err)
		}
	}
	return nil
}

func rebuildClaudeConversation(ctx context.Context, tx *sql.Tx, conversationID string) error {
	var raw []byte
	if err := tx.QueryRowContext(ctx, `select raw_payload from conversations where id = ?`, conversationID).Scan(&raw); err != nil {
		return err
	}
	links := claudemessage.Links(raw)
	onePath := claudemessage.OnePath(links)
	parents := make(map[string]string, len(links))
	for _, link := range links {
		parents[link.ID] = link.Parent
	}
	messages, err := queryRows(ctx, tx, `select id, raw_id, text, raw_payload from messages where conversation_id = ?`, conversationID)
	if err != nil {
		return err
	}
	for _, message := range messages {
		id, rawID, text, payload := message[0], message[1], message[2], message[3]
		parent, inLatestCopy := parents[rawID]
		parentID := ""
		if _, known := parents[parent]; known && parent != "" {
			parentID = conversationID + ":" + parent
			if _, err := tx.ExecContext(ctx, `insert or ignore into message_edges (
					provider, conversation_id, parent_message_id, child_message_id, raw_parent_id, raw_child_id, first_import_id, last_import_id
				) select provider, conversation_id, ?, id, ?, raw_id, first_import_id, last_import_id from messages where id = ?`,
				parentID, parent, id); err != nil {
				return err
			}
		}
		// The path of a message that the latest copy does not have stays as it is.
		if _, err := tx.ExecContext(ctx, `update messages set text = ?, parent_id = nullif(?, ''),
			is_current_path = case when ? then ? else is_current_path end,
			is_path_known = case when ? then ? else is_path_known end
			where id = ?`, claudeText(text, payload), parentID, inLatestCopy, onePath, inLatestCopy, onePath, id); err != nil {
			return err
		}
	}
	if !onePath {
		if _, err := tx.ExecContext(ctx, ForgetCurrentPath, conversationID); err != nil {
			return err
		}
	}
	versions, err := queryRows(ctx, tx, `select v.id, v.text, v.raw_payload from message_versions v
		join messages m on m.id = v.message_id where m.conversation_id = ?`, conversationID)
	if err != nil {
		return err
	}
	for _, version := range versions {
		text := claudeText(version[1], version[2])
		if _, err := tx.ExecContext(ctx, `update or replace message_versions set text = ?, content_hash = ? where id = ?`,
			text, ContentHash(text, version[2]), version[0]); err != nil {
			return err
		}
	}
	return nil
}

// ForgetCurrentPath marks the current path of a conversation as unknown. It is for messages that the
// latest copy does not have. If they stayed on a current path, they would hide that copy.
const ForgetCurrentPath = `update messages set is_current_path = 0, is_path_known = 0 where conversation_id = ? and is_current_path = 1`

// claudeText returns the search text of a message, or the stored one if the payload has no text.
func claudeText(stored, payload string) string {
	var message map[string]json.RawMessage
	if json.Unmarshal([]byte(payload), &message) != nil || message["text"] == nil && message["content"] == nil {
		return stored
	}
	return textnorm.Normalize(claudemessage.Text(message))
}

// ContentHash identifies a version of a message.
func ContentHash(text, rawPayload string) string {
	sum := sha256.Sum256([]byte(text + "\x00" + rawPayload))
	return hex.EncodeToString(sum[:])
}

// queryRows reads all rows of a query with text columns, so that the next statement can write.
func queryRows(ctx context.Context, tx *sql.Tx, query string, args ...any) ([][]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out [][]string
	for rows.Next() {
		row, fields := make([]string, len(columns)), make([]any, len(columns))
		for i := range row {
			fields[i] = &row[i]
		}
		if err := rows.Scan(fields...); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
