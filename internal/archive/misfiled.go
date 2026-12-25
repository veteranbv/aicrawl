package archive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Misfiled names the conversation that versions before schema 5 stored another one in. Parse reads one
// of its messages back from the raw payload.
type Misfiled struct {
	ConversationID string
	Parse          func(rawPayload []byte, ordinal int) (Message, bool)
}

// takeBack removes the messages of a conversation from the one that they were misfiled in. They have the
// same raw ID and the same raw payload there. A message with another version gets that one back.
func takeBack(ctx context.Context, tx *sql.Tx, importID, now string, conversation Conversation) error {
	from := conversation.Misfiled
	if from == nil || from.ConversationID == conversation.ID {
		return nil
	}
	type message struct {
		id, raw string
		ordinal int
	}
	rows, err := tx.QueryContext(ctx, `select distinct theirs.id, own.raw_payload, theirs.ordinal
		from messages own
		join messages theirs on theirs.provider = own.provider and theirs.conversation_id = ? and theirs.raw_id = own.raw_id
		join message_versions version on version.message_id = theirs.id and version.raw_payload = own.raw_payload
		where own.conversation_id = ?`, from.ConversationID, conversation.ID)
	if err != nil {
		return fmt.Errorf("find misfiled messages: %w", err)
	}
	defer rows.Close()
	var misfiled []message
	for rows.Next() {
		var m message
		if err := rows.Scan(&m.id, &m.raw, &m.ordinal); err != nil {
			return fmt.Errorf("find misfiled messages: %w", err)
		}
		misfiled = append(misfiled, m)
	}
	if err := rows.Err(); err != nil || len(misfiled) == 0 {
		return err
	}
	indexed, err := searchTextHash(ctx, tx, from.ConversationID)
	if err != nil {
		return err
	}
	for _, m := range misfiled {
		if _, err := tx.ExecContext(ctx, `delete from message_versions where message_id = ? and raw_payload = ?`, m.id, m.raw); err != nil {
			return fmt.Errorf("remove misfiled version of message %s: %w", m.id, err)
		}
		var raw []byte
		err := tx.QueryRowContext(ctx, `select raw_payload from message_versions where message_id = ? order by last_seen_at desc, rowid desc limit 1`, m.id).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			_, err = tx.ExecContext(ctx, `delete from messages where id = ?`, m.id)
		} else if err == nil {
			if replaced, ok := from.Parse(raw, m.ordinal); ok {
				err = upsertMessage(ctx, tx, importID, now, from.ConversationID, replaced, false)
			}
		}
		if err != nil {
			return fmt.Errorf("restore message %s: %w", m.id, err)
		}
	}
	// The times can be those of the misfiled messages. A missing update time stays missing, so that the
	// next import of the source is not taken for an older copy.
	if _, err := tx.ExecContext(ctx, `update conversations set
			created_at = coalesce(min(created_at, (select created_at from messages where conversation_id = conversations.id order by ordinal limit 1)), created_at),
			updated_at = coalesce(min(updated_at, (select created_at from messages where conversation_id = conversations.id order by ordinal desc limit 1)), updated_at)
		where id = ?`, from.ConversationID); err != nil {
		return fmt.Errorf("correct the times of conversation %s: %w", from.ConversationID, err)
	}
	if err := refreshConversationMessageCount(ctx, tx, from.ConversationID); err != nil {
		return err
	}
	if err := updateSearchIndex(ctx, tx, from.ConversationID, indexed); err != nil {
		return err
	}
	for _, stmt := range []string{
		`delete from conversation_sync_status where conversation_id in (select id from conversations where id = ? and message_count = 0)`,
		`delete from conversations where id = ? and message_count = 0`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, from.ConversationID); err != nil {
			return fmt.Errorf("remove empty conversation %s: %w", from.ConversationID, err)
		}
	}
	return nil
}
