package archive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/openclaw/aicrawl/internal/schema"
	"github.com/openclaw/aicrawl/internal/textnorm"
	"github.com/openclaw/aicrawl/internal/timefmt"
)

const privacyReminder = "Source files contain private conversation data. aicrawl does not delete them after import."

type ConversationEmitter func(conversation Conversation, warnings []string) error

func (a *Archive) ImportParsed(ctx context.Context, sourcePath string, parsed ParsedSource) (ImportStats, error) {
	if a == nil || a.store == nil {
		return ImportStats{}, fmt.Errorf("archive is not open")
	}
	if parsed.Provider == "" || parsed.SourceKind == "" {
		return ImportStats{}, fmt.Errorf("parsed source is missing provider or source kind")
	}
	sourceHash, err := sourceSHA256(sourcePath)
	if err != nil {
		return ImportStats{}, err
	}
	importID := deterministicID("import", parsed.SourceKind, parsed.Provider, sourceHash)
	now := timefmt.FormatUTC(time.Now())
	stats := ImportStats{
		ImportID:        importID,
		Provider:        parsed.Provider,
		SourceKind:      parsed.SourceKind,
		SourceHash:      sourceHash,
		Conversations:   len(parsed.Conversations),
		Warnings:        append([]string(nil), parsed.Warnings...),
		CompletedAt:     now,
		PrivacyReminder: privacyReminder,
	}
	for _, conversation := range parsed.Conversations {
		stats.Messages += len(conversation.Messages)
		stats.Attachments += len(conversation.Attachments)
	}
	stats.Warnings = limitImportWarnings(stats.Warnings)
	err = a.store.WithTx(ctx, func(tx *sql.Tx) error {
		existing, ok, err := completedImportStats(ctx, tx, importID)
		if err != nil {
			return err
		}
		if ok {
			stats = existing
			if err := markImportSeen(ctx, tx, importID, now); err != nil {
				return err
			}
			return upsertSyncState(ctx, tx, parsed.SourceKind, importID, now, stats.Conversations, stats.Messages, sourceHashCursor(sourceHash))
		}
		if err := upsertProvider(ctx, tx, parsed.Provider); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `insert into imports (
			id, source_kind, provider, source_hash, source_label, started_at, completed_at,
			conversation_count, message_count, attachment_count, warning_count, last_seen_at
		) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		on conflict(id) do update set
			completed_at = excluded.completed_at,
			conversation_count = excluded.conversation_count,
			message_count = excluded.message_count,
			attachment_count = excluded.attachment_count,
			warning_count = excluded.warning_count,
			last_seen_at = excluded.last_seen_at`,
			importID, parsed.SourceKind, parsed.Provider, sourceHash, sourceLabel(sourceHash), now, now,
			stats.Conversations, stats.Messages, stats.Attachments, len(stats.Warnings), now); err != nil {
			return fmt.Errorf("record import: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `delete from import_warnings where import_id = ?`, importID); err != nil {
			return err
		}
		for i, warning := range stats.Warnings {
			if _, err := tx.ExecContext(ctx, `insert into import_warnings(import_id, ordinal, warning) values(?, ?, ?)`, importID, i, warning); err != nil {
				return err
			}
		}
		for _, conversation := range parsed.Conversations {
			if err := upsertConversation(ctx, tx, parsed.SourceKind, importID, now, conversation); err != nil {
				return err
			}
		}
		if err := upsertSyncState(ctx, tx, parsed.SourceKind, importID, now, stats.Conversations, stats.Messages, sourceHashCursor(sourceHash)); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return ImportStats{}, err
	}
	return stats, nil
}

func (a *Archive) ImportStream(ctx context.Context, sourcePath, provider, sourceKind string, parse func(ConversationEmitter) error) (ImportStats, error) {
	return a.ImportStreamWithSync(ctx, sourcePath, provider, sourceKind, SyncCursor{}, nil, parse)
}

func (a *Archive) ImportStreamWithSync(ctx context.Context, sourcePath, provider, sourceKind string, cursor SyncCursor, statuses []ConversationSyncStatus, parse func(ConversationEmitter) error) (ImportStats, error) {
	if a == nil || a.store == nil {
		return ImportStats{}, fmt.Errorf("archive is not open")
	}
	if provider == "" || sourceKind == "" {
		return ImportStats{}, fmt.Errorf("stream source is missing provider or source kind")
	}
	if parse == nil {
		return ImportStats{}, fmt.Errorf("stream parser is required")
	}
	sourceHash, err := sourceSHA256(sourcePath)
	if err != nil {
		return ImportStats{}, &SourceError{Err: err}
	}
	return a.importStream(ctx, sourceHash, provider, sourceKind, cursor, statuses, parse)
}

// ImportPayloadWithSync imports a source that is in memory.
func (a *Archive) ImportPayloadWithSync(ctx context.Context, payload []byte, provider, sourceKind string, cursor SyncCursor, statuses []ConversationSyncStatus, parse func(io.Reader, ConversationEmitter) error) (ImportStats, error) {
	sum := sha256.Sum256(payload)
	return a.importStream(ctx, hex.EncodeToString(sum[:]), provider, sourceKind, cursor, statuses, func(emit ConversationEmitter) error {
		return parse(bytes.NewReader(payload), emit)
	})
}

func (a *Archive) importStream(ctx context.Context, sourceHash, provider, sourceKind string, cursor SyncCursor, statuses []ConversationSyncStatus, parse func(ConversationEmitter) error) (ImportStats, error) {
	importID := deterministicID("import", sourceKind, provider, sourceHash)
	startedAt := timefmt.FormatUTC(time.Now())
	stats := ImportStats{
		ImportID:        importID,
		Provider:        provider,
		SourceKind:      sourceKind,
		SourceHash:      sourceHash,
		PrivacyReminder: privacyReminder,
	}
	err := a.store.WithTx(ctx, func(tx *sql.Tx) error {
		existing, ok, err := completedImportStats(ctx, tx, importID)
		if err != nil {
			return err
		}
		checkedAt := startedAt
		if ok {
			stats = existing
			if err := markImportSeen(ctx, tx, importID, startedAt); err != nil {
				return err
			}
			if err := upsertSyncState(ctx, tx, sourceKind, importID, startedAt, stats.Conversations, stats.Messages, sourceHashCursor(sourceHash)); err != nil {
				return err
			}
		} else {
			if err := upsertProvider(ctx, tx, provider); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `insert into imports (
				id, source_kind, provider, source_hash, source_label, started_at, completed_at,
				conversation_count, message_count, attachment_count, warning_count, last_seen_at
			) values (?, ?, ?, ?, ?, ?, null, 0, 0, 0, 0, ?)
			on conflict(id) do update set
				started_at = excluded.started_at,
				completed_at = null,
				last_seen_at = excluded.last_seen_at`,
				importID, sourceKind, provider, sourceHash, sourceLabel(sourceHash), startedAt, startedAt); err != nil {
				return fmt.Errorf("record import start: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `delete from import_warnings where import_id = ?`, importID); err != nil {
				return err
			}
			var archiveErr error
			emit := func(conversation Conversation, warnings []string) error {
				stats.Conversations++
				stats.Messages += len(conversation.Messages)
				stats.Attachments += len(conversation.Attachments)
				stats.Warnings = append(stats.Warnings, warnings...)
				err := upsertConversation(ctx, tx, sourceKind, importID, startedAt, conversation)
				if archiveFailed(err) {
					archiveErr = err
				}
				return err
			}
			if err := parse(emit); archiveErr != nil {
				return archiveErr
			} else if err != nil {
				return &SourceError{Err: err}
			}
			stats.Warnings = limitImportWarnings(stats.Warnings)
			completedAt := timefmt.FormatUTC(time.Now())
			stats.CompletedAt = completedAt
			checkedAt = completedAt
			for i, warning := range stats.Warnings {
				if _, err := tx.ExecContext(ctx, `insert into import_warnings(import_id, ordinal, warning) values(?, ?, ?)`, importID, i, warning); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `update imports set
				completed_at = ?,
				conversation_count = ?,
				message_count = ?,
				attachment_count = ?,
				warning_count = ?,
				last_seen_at = ?
				where id = ?`,
				completedAt, stats.Conversations, stats.Messages, stats.Attachments, len(stats.Warnings), completedAt, importID); err != nil {
				return fmt.Errorf("record import completion: %w", err)
			}
			if err := upsertSyncState(ctx, tx, sourceKind, importID, completedAt, stats.Conversations, stats.Messages, sourceHashCursor(sourceHash)); err != nil {
				return err
			}
		}
		if cursor.Kind != "" {
			if err := updateSyncCursorTx(ctx, tx, sourceKind, cursor, checkedAt); err != nil {
				return err
			}
		}
		if len(statuses) > 0 {
			if err := recordConversationSyncStatusesTx(ctx, tx, statuses, checkedAt); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return ImportStats{}, err
	}
	return stats, nil
}

func (a *Archive) RecordWebSyncNoChanges(ctx context.Context, sourceKind string, cursor SyncCursor, statuses []ConversationSyncStatus) error {
	if a == nil || a.store == nil {
		return fmt.Errorf("archive is not open")
	}
	if sourceKind == "" {
		return fmt.Errorf("source kind is required")
	}
	checkedAt := timefmt.FormatUTC(time.Now())
	return a.store.WithTx(ctx, func(tx *sql.Tx) error {
		if len(statuses) > 0 {
			if err := recordConversationSyncStatusesTx(ctx, tx, statuses, checkedAt); err != nil {
				return err
			}
		}
		return updateSyncCursorTx(ctx, tx, sourceKind, cursor, checkedAt)
	})
}

func (a *Archive) UpdateSyncCursor(ctx context.Context, sourceKind string, cursor SyncCursor) error {
	if a == nil || a.store == nil {
		return fmt.Errorf("archive is not open")
	}
	if sourceKind == "" {
		return fmt.Errorf("source kind is required")
	}
	checkedAt := timefmt.FormatUTC(time.Now())
	return a.store.WithTx(ctx, func(tx *sql.Tx) error {
		return updateSyncCursorTx(ctx, tx, sourceKind, cursor, checkedAt)
	})
}

// Keep the original JSON array for dated-only runs. Mixed lists need
// separate IDs because the dated boundary can move past an undated item.
type backfillIDs struct {
	Dated   []string `json:"dated"`
	Undated []string `json:"undated"`
}

func updateSyncCursorTx(ctx context.Context, tx *sql.Tx, sourceKind string, cursor SyncCursor, checkedAt string) error {
	resumeIDs := ""
	if len(cursor.BackfillResumeIDs)+len(cursor.BackfillUndatedIDs) > 0 {
		var ids any = cursor.BackfillResumeIDs
		if len(cursor.BackfillUndatedIDs) > 0 {
			ids = backfillIDs{cursor.BackfillResumeIDs, cursor.BackfillUndatedIDs}
		}
		data, err := json.Marshal(ids)
		if err != nil {
			return fmt.Errorf("encode backfill_resume_ids: %w", err)
		}
		resumeIDs = string(data)
	}
	_, err := tx.ExecContext(ctx, `insert into sync_state (
		source_kind, last_checked_at, cursor_kind, cursor_value, cursor_at,
		backfill_newest_at, backfill_resume_at, backfill_resume_ids, last_candidate_count, updated_at
	) values (?, ?, ?, ?, nullif(?, ''), nullif(?, ''), nullif(?, ''), nullif(?, ''), ?, ?)
	on conflict(source_kind) do update set
		last_checked_at = excluded.last_checked_at,
		cursor_kind = case
			when sync_state.cursor_kind = 'provider_updated_at' and excluded.cursor_kind <> 'provider_updated_at'
				then sync_state.cursor_kind
			else excluded.cursor_kind
		end,
		cursor_value = case
			when sync_state.cursor_kind = 'provider_updated_at' and excluded.cursor_kind <> 'provider_updated_at'
				then sync_state.cursor_value
			when sync_state.cursor_kind = 'provider_updated_at' and excluded.cursor_kind = 'provider_updated_at'
			     and coalesce(sync_state.cursor_at, '') > coalesce(excluded.cursor_at, '')
				then sync_state.cursor_value
			else excluded.cursor_value
		end,
		cursor_at = case
			when sync_state.cursor_kind = 'provider_updated_at' and excluded.cursor_kind <> 'provider_updated_at'
				then sync_state.cursor_at
			when sync_state.cursor_kind = 'provider_updated_at' and excluded.cursor_kind = 'provider_updated_at'
			     and coalesce(sync_state.cursor_at, '') > coalesce(excluded.cursor_at, '')
				then sync_state.cursor_at
			else excluded.cursor_at
		end,
		backfill_newest_at = excluded.backfill_newest_at,
		backfill_resume_at = excluded.backfill_resume_at,
		backfill_resume_ids = excluded.backfill_resume_ids,
		last_candidate_count = excluded.last_candidate_count,
		updated_at = excluded.updated_at`,
		sourceKind, checkedAt, cursor.Kind, cursor.Value, cursor.At,
		cursor.BackfillNewestAt, cursor.BackfillResumeAt, resumeIDs, cursor.CandidateCount, checkedAt)
	if err != nil {
		return fmt.Errorf("update sync cursor: %w", err)
	}
	return nil
}

func (a *Archive) RecordConversationSyncStatuses(ctx context.Context, statuses []ConversationSyncStatus) error {
	if a == nil || a.store == nil {
		return fmt.Errorf("archive is not open")
	}
	if len(statuses) == 0 {
		return nil
	}
	checkedAt := timefmt.FormatUTC(time.Now())
	return a.store.WithTx(ctx, func(tx *sql.Tx) error {
		return recordConversationSyncStatusesTx(ctx, tx, statuses, checkedAt)
	})
}

func recordConversationSyncStatusesTx(ctx context.Context, tx *sql.Tx, statuses []ConversationSyncStatus, checkedAt string) error {
	for _, status := range statuses {
		if status.SourceKind == "" || status.Provider == "" || status.RawID == "" || status.Status == "" {
			return fmt.Errorf("conversation sync status is missing required identity")
		}
		if err := upsertProvider(ctx, tx, status.Provider); err != nil {
			return err
		}
		conversationID := status.ConversationID
		if conversationID == "" {
			conversationID = status.Provider + ":" + status.RawID
		}
		if _, err := tx.ExecContext(ctx, `insert into conversation_sync_status (
			source_kind, provider, raw_id, conversation_id, status, http_status, last_import_id, last_seen_at, last_checked_at
		) values (?, ?, ?, ?, ?, nullif(?, 0), null, ?, ?)
		on conflict(source_kind, provider, raw_id) do update set
			conversation_id = excluded.conversation_id,
			status = excluded.status,
			http_status = excluded.http_status,
			last_seen_at = excluded.last_seen_at,
			last_checked_at = excluded.last_checked_at`,
			status.SourceKind, status.Provider, status.RawID, conversationID, status.Status, status.HTTPStatus, checkedAt, checkedAt); err != nil {
			return fmt.Errorf("record conversation sync status: %w", err)
		}
	}
	return nil
}

func upsertSyncState(ctx context.Context, tx *sql.Tx, sourceKind, importID, seenAt string, conversations, messages int, cursor SyncCursor) error {
	_, err := tx.ExecContext(ctx, `insert into sync_state (
		source_kind, last_import_id, last_import_at, last_checked_at, conversation_count, message_count,
		cursor_kind, cursor_value, cursor_at, last_candidate_count, updated_at
	) values (?, ?, ?, ?, ?, ?, ?, ?, nullif(?, ''), ?, ?)
	on conflict(source_kind) do update set
		last_import_id = excluded.last_import_id,
		last_import_at = excluded.last_import_at,
		last_checked_at = excluded.last_checked_at,
		conversation_count = excluded.conversation_count,
		message_count = excluded.message_count,
		cursor_kind = case
			when sync_state.cursor_kind = 'provider_updated_at' and excluded.cursor_kind <> 'provider_updated_at'
				then sync_state.cursor_kind
			else excluded.cursor_kind
		end,
		cursor_value = case
			when sync_state.cursor_kind = 'provider_updated_at' and excluded.cursor_kind <> 'provider_updated_at'
				then sync_state.cursor_value
			when sync_state.cursor_kind = 'provider_updated_at' and excluded.cursor_kind = 'provider_updated_at'
			     and coalesce(sync_state.cursor_at, '') > coalesce(excluded.cursor_at, '')
				then sync_state.cursor_value
			else excluded.cursor_value
		end,
		cursor_at = case
			when sync_state.cursor_kind = 'provider_updated_at' and excluded.cursor_kind <> 'provider_updated_at'
				then sync_state.cursor_at
			when sync_state.cursor_kind = 'provider_updated_at' and excluded.cursor_kind = 'provider_updated_at'
			     and coalesce(sync_state.cursor_at, '') > coalesce(excluded.cursor_at, '')
				then sync_state.cursor_at
			else excluded.cursor_at
		end,
		last_candidate_count = case
			when sync_state.cursor_kind = 'provider_updated_at' and excluded.cursor_kind <> 'provider_updated_at'
				then sync_state.last_candidate_count
			else excluded.last_candidate_count
		end,
		updated_at = excluded.updated_at`,
		sourceKind, importID, seenAt, seenAt, conversations, messages,
		cursor.Kind, cursor.Value, cursor.At, cursor.CandidateCount, seenAt)
	if err != nil {
		return fmt.Errorf("upsert sync state: %w", err)
	}
	return nil
}

func sourceHashCursor(sourceHash string) SyncCursor {
	return SyncCursor{Kind: "source_hash", Value: sourceHash}
}

func completedImportStats(ctx context.Context, tx *sql.Tx, importID string) (ImportStats, bool, error) {
	stats := ImportStats{ImportID: importID, AlreadyImported: true, PrivacyReminder: privacyReminder}
	err := tx.QueryRowContext(ctx, `select provider, source_kind, source_hash,
		conversation_count, message_count, attachment_count, completed_at
		from imports
		where id = ? and completed_at is not null`, importID).Scan(
		&stats.Provider,
		&stats.SourceKind,
		&stats.SourceHash,
		&stats.Conversations,
		&stats.Messages,
		&stats.Attachments,
		&stats.CompletedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ImportStats{}, false, nil
	}
	if err != nil {
		return ImportStats{}, false, err
	}
	warnings, err := importWarnings(ctx, tx, importID)
	if err != nil {
		return ImportStats{}, false, err
	}
	stats.Warnings = warnings
	return stats, true, nil
}

func importWarnings(ctx context.Context, tx *sql.Tx, importID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `select warning from import_warnings where import_id = ? order by ordinal`, importID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var warnings []string
	for rows.Next() {
		var warning string
		if err := rows.Scan(&warning); err != nil {
			return nil, err
		}
		warnings = append(warnings, warning)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return warnings, nil
}

func markImportSeen(ctx context.Context, tx *sql.Tx, importID, seenAt string) error {
	_, err := tx.ExecContext(ctx, `update imports set last_seen_at = ? where id = ?`, seenAt, importID)
	if err != nil {
		return fmt.Errorf("record import seen: %w", err)
	}
	return nil
}

func upsertProvider(ctx context.Context, tx *sql.Tx, provider string) error {
	display := provider
	switch provider {
	case "claude":
		display = "Claude"
	case "chatgpt":
		display = "ChatGPT"
	}
	_, err := tx.ExecContext(ctx, `insert into providers(id, display_name) values(?, ?)
		on conflict(id) do update set display_name = excluded.display_name`, provider, display)
	return err
}

func upsertConversation(ctx context.Context, tx *sql.Tx, sourceKind, importID, now string, conversation Conversation) error {
	if conversation.ID == "" || conversation.Provider == "" || conversation.RawID == "" {
		return fmt.Errorf("conversation is missing a stable ID")
	}
	raw := string(conversation.RawPayload)
	if strings.TrimSpace(raw) == "" {
		raw = "{}"
	}
	older, err := hasNewerCopy(ctx, tx, conversation.ID, conversation.UpdatedAt)
	if err != nil {
		return err
	}
	indexed, err := searchTextHash(ctx, tx, conversation.ID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `insert into conversations (
		id, provider, account_id, raw_id, title, created_at, updated_at, current_node_id,
		raw_payload, first_import_id, last_import_id, last_seen_at, message_count
	) values (?, ?, nullif(?, ''), ?, nullif(?, ''), nullif(?, ''), nullif(?, ''), nullif(?, ''), ?, ?, ?, ?, ?)
	on conflict(id) do update set
		account_id = excluded.account_id,
		title = excluded.title,
		created_at = coalesce(excluded.created_at, conversations.created_at),
		updated_at = coalesce(excluded.updated_at, conversations.updated_at),
		current_node_id = excluded.current_node_id,
		raw_payload = excluded.raw_payload,
		last_import_id = excluded.last_import_id,
		last_seen_at = excluded.last_seen_at,
		message_count = excluded.message_count
	where not ?`,
		conversation.ID, conversation.Provider, conversation.AccountID, conversation.RawID, conversation.Title,
		conversation.CreatedAt, conversation.UpdatedAt, conversation.CurrentNodeID, raw, importID, importID, now, len(conversation.Messages), older); err != nil {
		return fmt.Errorf("upsert conversation %s: %w", conversation.ID, err)
	}
	if err := upsertConversationSyncStatus(ctx, tx, sourceKind, conversation.Provider, conversation.RawID, conversation.ID, "seen", 0, importID, now); err != nil {
		return err
	}
	// Reset the old path before applying a known replacement, even if two
	// revisions occur in the same import. Omitted messages remain in history.
	// Local session logs can be partial copies of a resumed session.
	snapshot := sourceKind == "chatgpt_export" || sourceKind == "chatgpt_web" || sourceKind == "claude_export" || sourceKind == "claude_web"
	if !older && snapshot && slices.ContainsFunc(conversation.Messages, func(m Message) bool { return m.IsCurrentPath }) {
		if _, err := tx.ExecContext(ctx, `update messages set is_current_path = 0, is_path_known = 1
			where conversation_id = ? and (is_current_path = 1 or is_path_known = 0)`, conversation.ID); err != nil {
			return fmt.Errorf("reset current message path: %w", err)
		}
	}
	for _, message := range conversation.Messages {
		if err := upsertMessage(ctx, tx, importID, now, conversation.ID, message, older); err != nil {
			return err
		}
	}
	if !older && hasUnknownPath(conversation.Messages) {
		if _, err := tx.ExecContext(ctx, schema.ForgetCurrentPath, conversation.ID); err != nil {
			return fmt.Errorf("clear the current path of conversation %s: %w", conversation.ID, err)
		}
	}
	if err := takeBack(ctx, tx, importID, now, conversation); err != nil {
		return err
	}
	if err := refreshConversationMessageCount(ctx, tx, conversation.ID); err != nil {
		return err
	}
	for _, edge := range conversation.Edges {
		if err := upsertEdge(ctx, tx, importID, now, conversation.ID, edge); err != nil {
			return err
		}
	}
	for _, attachment := range conversation.Attachments {
		if err := upsertAttachment(ctx, tx, importID, now, conversation.ID, attachment, older); err != nil {
			return err
		}
	}
	return updateSearchIndex(ctx, tx, conversation.ID, indexed)
}

// hasUnknownPath reports whether a copy says for none of its messages that it is on the current path or off it.
func hasUnknownPath(messages []Message) bool {
	for _, message := range messages {
		if message.IsCurrentPath || message.IsPathKnown {
			return false
		}
	}
	return len(messages) > 0
}

// HasNewerCopy reports whether the archive holds a newer copy of a conversation than the one that was
// updated at updatedAt. An import of the older copy adds what is missing and replaces nothing. If one
// of the two has no update time, it is not known which is newer, and the answer is false.
func (a *Archive) HasNewerCopy(ctx context.Context, conversationID, updatedAt string) (bool, error) {
	return hasNewerCopy(ctx, a.DB(), conversationID, updatedAt)
}

func hasNewerCopy(ctx context.Context, db rowQuerier, conversationID, updatedAt string) (bool, error) {
	var newer bool
	if err := db.QueryRowContext(ctx, `select exists (
		select 1 from conversations where id = ? and updated_at > nullif(?, '')
	)`, conversationID, updatedAt).Scan(&newer); err != nil {
		return false, fmt.Errorf("compare with the archived copy of conversation %s: %w", conversationID, err)
	}
	return newer, nil
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func upsertConversationSyncStatus(ctx context.Context, tx *sql.Tx, sourceKind, provider, rawID, conversationID, status string, httpStatus int, importID, now string) error {
	if sourceKind == "" || provider == "" || rawID == "" || conversationID == "" || status == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `insert into conversation_sync_status (
		source_kind, provider, raw_id, conversation_id, status, http_status, last_import_id, last_seen_at, last_checked_at
	) values (?, ?, ?, ?, ?, nullif(?, 0), nullif(?, ''), ?, ?)
	on conflict(source_kind, provider, raw_id) do update set
		conversation_id = excluded.conversation_id,
		status = excluded.status,
		http_status = excluded.http_status,
		last_import_id = excluded.last_import_id,
		last_seen_at = excluded.last_seen_at,
		last_checked_at = excluded.last_checked_at`,
		sourceKind, provider, rawID, conversationID, status, httpStatus, importID, now, now)
	if err != nil {
		return fmt.Errorf("upsert conversation sync status %s/%s: %w", provider, rawID, err)
	}
	return nil
}

func refreshConversationMessageCount(ctx context.Context, tx *sql.Tx, conversationID string) error {
	_, err := tx.ExecContext(ctx, `update conversations
		set message_count = (select count(*) from messages where conversation_id = ?)
		where id = ?`, conversationID, conversationID)
	if err != nil {
		return fmt.Errorf("refresh message count for conversation %s: %w", conversationID, err)
	}
	return nil
}

func upsertMessage(ctx context.Context, tx *sql.Tx, importID, now, conversationID string, message Message, older bool) error {
	if message.ID == "" || message.Provider == "" || message.RawID == "" {
		return fmt.Errorf("message is missing a stable ID")
	}
	text := textnorm.Normalize(message.Text)
	raw := string(message.RawPayload)
	if strings.TrimSpace(raw) == "" {
		raw = "{}"
	}
	if message.Role == "" {
		message.Role = "unknown"
	}
	if older && message.IsPathKnown {
		// Only a message that the newer copy does not have is added, so it is not on the current path.
		message.IsCurrentPath = false
	}
	if _, err := tx.ExecContext(ctx, `insert into messages (
		id, provider, conversation_id, raw_id, parent_id, role, sender, created_at, updated_at,
		ordinal, is_current_path, is_path_known, text, raw_payload, first_import_id, last_import_id, last_seen_at
	) values (?, ?, ?, ?, nullif(?, ''), ?, nullif(?, ''), nullif(?, ''), nullif(?, ''), ?, ?, ?, ?, ?, ?, ?, ?)
	on conflict(id) do update set
		parent_id = excluded.parent_id,
		role = excluded.role,
		sender = excluded.sender,
		created_at = coalesce(excluded.created_at, messages.created_at),
		updated_at = coalesce(excluded.updated_at, messages.updated_at),
		ordinal = excluded.ordinal,
		is_current_path = excluded.is_current_path,
		is_path_known = excluded.is_path_known,
		text = excluded.text,
		raw_payload = excluded.raw_payload,
		last_import_id = excluded.last_import_id,
		last_seen_at = excluded.last_seen_at
	where not ?`,
		message.ID, message.Provider, conversationID, message.RawID, message.ParentID, message.Role, message.Sender,
		message.CreatedAt, message.UpdatedAt, message.Ordinal, boolInt(message.IsCurrentPath), boolInt(message.IsPathKnown),
		text, raw, importID, importID, now, older); err != nil {
		return fmt.Errorf("upsert message %s: %w", message.ID, err)
	}
	contentHash := schema.ContentHash(text, raw)
	versionID := deterministicID("message-version", message.ID, contentHash)
	if _, err := tx.ExecContext(ctx, `insert into message_versions (
		id, message_id, content_hash, text, raw_payload, first_import_id, last_import_id, last_seen_at
	) values (?, ?, ?, ?, ?, ?, ?, ?)
	on conflict(message_id, content_hash) do update set
		last_import_id = excluded.last_import_id,
		last_seen_at = excluded.last_seen_at`,
		versionID, message.ID, contentHash, text, raw, importID, importID, now); err != nil {
		return fmt.Errorf("upsert message version %s: %w", message.ID, err)
	}
	return nil
}

// searchRows selects the rows that the search index has for one conversation. It finds attachments
// through their messages, because they have no index by conversation.
const searchRows = `select id, conversation_id, provider, role, text
		from messages
		where conversation_id = ? and text <> ''
	union all
	select a.message_id, a.conversation_id, a.provider, 'attachment', a.text
		from messages m join attachments a on a.message_id = m.id
		where m.conversation_id = ? and a.text <> ''`

// searchTextHash identifies the text of a conversation that search can find. It is empty if there is none.
func searchTextHash(ctx context.Context, tx *sql.Tx, conversationID string) (string, error) {
	rows, err := tx.QueryContext(ctx, searchRows, conversationID, conversationID)
	if err != nil {
		return "", fmt.Errorf("read the search text of conversation %s: %w", conversationID, err)
	}
	defer rows.Close()
	hasher, found := sha256.New(), false
	for rows.Next() {
		var messageID, conversation, provider, role, text string
		if err := rows.Scan(&messageID, &conversation, &provider, &role, &text); err != nil {
			return "", fmt.Errorf("read the search text of conversation %s: %w", conversationID, err)
		}
		fmt.Fprintf(hasher, "%d %d %d\n%s%s%s", len(messageID), len(role), len(text), messageID, role, text)
		found = true
	}
	if err := rows.Err(); err != nil || !found {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// updateSearchIndex indexes the text of a conversation if it is not the text that had the hash before.
// The index cannot look up a conversation, so taking one out reads all of it. An import that did that
// for each of its conversations would take a time that grows with the square of the archive.
func updateSearchIndex(ctx context.Context, tx *sql.Tx, conversationID, before string) error {
	after, err := searchTextHash(ctx, tx, conversationID)
	if err != nil || after == before {
		return err
	}
	if before != "" {
		if _, err := tx.ExecContext(ctx, `delete from messages_fts where conversation_id = ?`, conversationID); err != nil {
			return fmt.Errorf("clear FTS for conversation %s: %w", conversationID, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `insert into messages_fts(message_id, conversation_id, provider, role, body) `+searchRows, conversationID, conversationID); err != nil {
		return fmt.Errorf("index the text of conversation %s: %w", conversationID, err)
	}
	return nil
}

func upsertEdge(ctx context.Context, tx *sql.Tx, importID, now, conversationID string, edge MessageEdge) error {
	if edge.Kind == "" {
		edge.Kind = "parent_child"
	}
	_, err := tx.ExecContext(ctx, `insert into message_edges (
		provider, conversation_id, parent_message_id, child_message_id, raw_parent_id, raw_child_id,
		edge_kind, first_import_id, last_import_id, last_seen_at
	) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	on conflict(provider, conversation_id, raw_parent_id, raw_child_id, edge_kind) do update set
		parent_message_id = excluded.parent_message_id,
		child_message_id = excluded.child_message_id,
		last_import_id = excluded.last_import_id,
		last_seen_at = excluded.last_seen_at`,
		edge.Provider, conversationID, edge.ParentMessageID, edge.ChildMessageID, edge.RawParentID, edge.RawChildID,
		edge.Kind, importID, importID, now)
	if err != nil {
		return fmt.Errorf("upsert message edge %s -> %s: %w", edge.RawParentID, edge.RawChildID, err)
	}
	return nil
}

func upsertAttachment(ctx context.Context, tx *sql.Tx, importID, now, conversationID string, attachment Attachment, older bool) error {
	raw := string(attachment.RawPayload)
	if strings.TrimSpace(raw) == "" {
		raw = "{}"
	}
	text := textnorm.Normalize(attachment.Text)
	_, err := tx.ExecContext(ctx, `insert into attachments (
		id, provider, conversation_id, message_id, kind, filename, mime_type, text, raw_payload,
		first_import_id, last_import_id, last_seen_at
	) values (?, ?, ?, nullif(?, ''), ?, nullif(?, ''), nullif(?, ''), ?, ?, ?, ?, ?)
	on conflict(id) do update set
		message_id = excluded.message_id,
		kind = excluded.kind,
		filename = excluded.filename,
		mime_type = excluded.mime_type,
		text = excluded.text,
		raw_payload = excluded.raw_payload,
		last_import_id = excluded.last_import_id,
		last_seen_at = excluded.last_seen_at
	where not ?`,
		attachment.ID, attachment.Provider, conversationID, attachment.MessageID, attachment.Kind,
		attachment.Filename, attachment.MimeType, text, raw, importID, importID, now, older)
	if err != nil {
		return fmt.Errorf("upsert attachment %s: %w", attachment.ID, err)
	}
	return nil
}

// sourceSHA256 hashes a source file. New rows of a SQLite source can stay in its write-ahead log for
// a long time, so that file counts too.
func sourceSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open source for hashing: %w", err)
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", fmt.Errorf("hash source file: %w", err)
	}
	wal, err := os.Open(path + "-wal")
	if errors.Is(err, os.ErrNotExist) {
		return hex.EncodeToString(hasher.Sum(nil)), nil
	}
	if err != nil {
		return "", fmt.Errorf("open source write-ahead log for hashing: %w", err)
	}
	defer wal.Close()
	if _, err := io.Copy(hasher, wal); err != nil {
		return "", fmt.Errorf("hash source write-ahead log: %w", err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func deterministicID(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return parts[0] + ":" + hex.EncodeToString(sum[:])
}

func sourceLabel(hash string) string {
	if len(hash) > 12 {
		return "sha256:" + hash[:12]
	}
	return "sha256:" + hash
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
