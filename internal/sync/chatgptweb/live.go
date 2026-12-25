package chatgptweb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/openclaw/aicrawl/internal/sync/websync"
	"github.com/openclaw/aicrawl/internal/timefmt"
)

const (
	defaultMaxConversations = 50
	defaultPageSize         = 50
	chatGPTOrigin           = "https://chatgpt.com"
)

type Fetcher interface {
	Fetch(ctx context.Context, requestURL string) (FetchResponse, error)
}

type FetchResponse struct {
	Status int
	URL    string
	Body   []byte
}

type LiveOptions struct {
	MaxConversations    int
	PageSize            int
	CursorAfter         string
	BackfillNewestAt    string
	BackfillResumeAt    string
	BackfillResumeIDs   []string
	SeedConversationIDs []string
}

type LiveInspection struct {
	CandidateConversations int
	Warnings               []string
}

type LiveCursor struct {
	Kind              string
	Value             string
	At                string
	BackfillNewestAt  string
	BackfillResumeAt  string
	BackfillResumeIDs []string
	CandidateCount    int64
}

type SkippedDetail struct {
	ID     string
	Status int
}

type LiveResult struct {
	Payload                []byte
	Cursor                 LiveCursor
	CandidateConversations int
	FetchedConversations   int
	NoChanges              bool
	Warnings               []string
	SkippedDetails         []SkippedDetail
}

func (o LiveOptions) progress() websync.Progress {
	return websync.Progress{CursorAt: o.CursorAfter, BackfillNewestAt: o.BackfillNewestAt, BackfillResumeAt: o.BackfillResumeAt, BackfillResumeIDs: o.BackfillResumeIDs}
}

// cursor is what the archive has to store after a run. It is empty only when there is nothing to
// store and nothing to clear.
func (o LiveOptions) cursor(progress websync.Progress, candidates int) LiveCursor {
	if !progress.Started() && !o.progress().Started() {
		return LiveCursor{}
	}
	return LiveCursor{
		Kind:              "provider_updated_at",
		Value:             progress.CursorAt,
		At:                progress.CursorAt,
		BackfillNewestAt:  progress.BackfillNewestAt,
		BackfillResumeAt:  progress.BackfillResumeAt,
		BackfillResumeIDs: progress.BackfillResumeIDs,
		CandidateCount:    int64(candidates),
	}
}

func InspectLive(ctx context.Context, fetcher Fetcher, opts LiveOptions) (LiveInspection, error) {
	if fetcher == nil {
		return LiveInspection{}, fmt.Errorf("ChatGPT live fetcher is required")
	}
	maxConversations := bounded(opts.MaxConversations, defaultMaxConversations, 1, 1000)
	if len(opts.SeedConversationIDs) > 0 {
		return LiveInspection{CandidateConversations: len(limitedUniqueIDs(opts.SeedConversationIDs, maxConversations))}, nil
	}
	pageSize := bounded(opts.PageSize, defaultPageSize, 1, 100)
	seen := map[string]bool{}
	inspection := LiveInspection{}
	for offset := 0; inspection.CandidateConversations < maxConversations; {
		limit := min(pageSize, maxConversations-inspection.CandidateConversations)
		listURL := fmt.Sprintf("%s/backend-api/conversations?offset=%d&limit=%d&order=updated", chatGPTOrigin, offset, limit)
		listResp, err := fetcher.Fetch(ctx, listURL)
		if err != nil {
			return LiveInspection{}, fmt.Errorf("fetch ChatGPT conversation list: %w", err)
		}
		if !okStatus(listResp.Status) {
			inspection.Warnings = append(inspection.Warnings, fmt.Sprintf("ChatGPT conversation list returned HTTP status %d; login or endpoint shape may need attention", listResp.Status))
			return inspection, nil
		}
		ids, err := extractConversationIDs(listResp.Body, "items", "conversations")
		if err != nil {
			inspection.Warnings = append(inspection.Warnings, "ChatGPT conversation list could not be parsed for candidate IDs: "+err.Error())
			return inspection, nil
		}
		if len(ids) == 0 {
			break
		}
		newCandidates := 0
		for _, id := range ids {
			if id == "" || seen[id] || inspection.CandidateConversations >= maxConversations {
				continue
			}
			seen[id] = true
			newCandidates++
			inspection.CandidateConversations++
		}
		if newCandidates == 0 || len(ids) < limit {
			break
		}
		offset += limit
	}
	return inspection, nil
}

func FetchLive(ctx context.Context, fetcher Fetcher, opts LiveOptions) ([]byte, error) {
	result, err := FetchLiveWithCursor(ctx, fetcher, opts)
	if err != nil {
		return nil, err
	}
	if result.NoChanges || len(result.Payload) == 0 {
		return nil, fmt.Errorf("ChatGPT live sync found no importable conversations")
	}
	return result.Payload, nil
}

func FetchLiveWithCursor(ctx context.Context, fetcher Fetcher, opts LiveOptions) (LiveResult, error) {
	if fetcher == nil {
		return LiveResult{}, fmt.Errorf("ChatGPT live fetcher is required")
	}
	maxConversations := bounded(opts.MaxConversations, defaultMaxConversations, 1, 1000)
	if len(opts.SeedConversationIDs) > 0 {
		return fetchSeededDetails(ctx, fetcher, limitedUniqueIDs(opts.SeedConversationIDs, maxConversations), opts)
	}
	pageSize := bounded(opts.PageSize, defaultPageSize, 1, 100)
	var conversations []json.RawMessage
	seen := map[string]bool{}
	result := LiveResult{}
	progress := opts.progress()
	var fetched, left []websync.Item
	newestAtStart, moved := "", false
	// Ask for whole pages even when the limit is smaller. The run has to see whether anything is
	// left past its limit.
	for offset := 0; len(left) == 0; offset += pageSize {
		listURL := fmt.Sprintf("%s/backend-api/conversations?offset=%d&limit=%d&order=updated", chatGPTOrigin, offset, pageSize)
		listResp, err := fetcher.Fetch(ctx, listURL)
		if err != nil {
			return LiveResult{}, fmt.Errorf("fetch ChatGPT conversation list: %w", err)
		}
		if !okStatus(listResp.Status) {
			return LiveResult{}, fmt.Errorf("fetch ChatGPT conversation list returned HTTP status %d", listResp.Status)
		}
		items, err := extractConversationItems(listResp.Body, []string{"update_time", "updated_at", "updateTime", "last_message_at", "create_time", "created_at"}, "items", "conversations")
		if err != nil {
			return LiveResult{}, fmt.Errorf("parse ChatGPT conversation list: %w", err)
		}
		if len(items) == 0 {
			break
		}
		if offset == 0 {
			newestAtStart = websync.Newest(items)
		}
		stopAfterPage := false
		newCandidates := 0
		for _, item := range items {
			if item.ID == "" || seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			newCandidates++
			reached := progress.Reached(item)
			skip := reached || progress.Fetched(item)
			if !skip && len(conversations) >= maxConversations {
				left = append(left, item)
				continue
			}
			result.CandidateConversations++
			stopAfterPage = stopAfterPage || reached
			if skip {
				continue
			}
			// Conversations can change during the run. A time from after its start, in a later page or
			// in a detail, must not count: it would cover others that changed and were not listed.
			if item.UpdatedAt <= newestAtStart {
				fetched = append(fetched, item)
			}
			detailURL := chatGPTOrigin + "/backend-api/conversation/" + url.PathEscape(item.ID)
			detailResp, err := fetcher.Fetch(ctx, detailURL)
			if err != nil {
				return LiveResult{}, fmt.Errorf("fetch ChatGPT conversation detail: %w", err)
			}
			if inaccessible(detailResp) {
				result.SkippedDetails = append(result.SkippedDetails, SkippedDetail{ID: item.ID, Status: detailResp.Status})
				continue
			}
			if !okStatus(detailResp.Status) {
				return LiveResult{}, fmt.Errorf("fetch ChatGPT conversation detail returned HTTP status %d", detailResp.Status)
			}
			raw, err := unwrapConversation(detailResp.Body, "mapping")
			if err != nil {
				return LiveResult{}, fmt.Errorf("parse ChatGPT conversation detail: %w", err)
			}
			conversations = append(conversations, raw)
		}
		if stopAfterPage || len(items) < pageSize {
			break
		}
		if newCandidates == 0 {
			// Enough changed during the run to push listed conversations onto this page. That
			// says nothing about the ones after it.
			moved = true
			break
		}
	}
	if moved {
		result.Warnings = append(result.Warnings, "the ChatGPT conversation list changed during the run; run sync again to check the rest")
	} else if len(left) > 0 {
		progress = progress.Stop(fetched, left)
		result.Warnings = append(result.Warnings, "stopped at the --max-conversations limit with more ChatGPT conversations to fetch; run sync again to continue, or raise the limit")
	} else {
		progress = progress.Finish(fetched)
	}
	result.Cursor = opts.cursor(progress, result.CandidateConversations)
	if len(result.SkippedDetails) > 0 {
		result.Warnings = append(result.Warnings, fmt.Sprintf("skipped %d inaccessible ChatGPT conversation details", len(result.SkippedDetails)))
	}
	if len(conversations) == 0 {
		if opts.progress().Started() || len(result.SkippedDetails) > 0 {
			result.NoChanges = true
			return result, nil
		}
		return LiveResult{}, fmt.Errorf("ChatGPT live sync found no importable conversations")
	}
	result.Payload = marshalRawArray(conversations)
	result.FetchedConversations = len(conversations)
	return result, nil
}

// fetchSeededDetails fetches the given IDs and leaves the progress alone. The IDs come from the app
// cache, so other conversations of the same age may never have been listed.
func fetchSeededDetails(ctx context.Context, fetcher Fetcher, ids []string, opts LiveOptions) (LiveResult, error) {
	result := LiveResult{CandidateConversations: len(ids), Cursor: opts.cursor(opts.progress(), len(ids))}
	var conversations []json.RawMessage
	for _, id := range ids {
		detailURL := chatGPTOrigin + "/backend-api/conversation/" + url.PathEscape(id)
		detailResp, err := fetcher.Fetch(ctx, detailURL)
		if err != nil {
			return LiveResult{}, fmt.Errorf("fetch ChatGPT conversation detail: %w", err)
		}
		if inaccessible(detailResp) {
			result.SkippedDetails = append(result.SkippedDetails, SkippedDetail{ID: id, Status: detailResp.Status})
			continue
		}
		if !okStatus(detailResp.Status) {
			return LiveResult{}, fmt.Errorf("fetch ChatGPT conversation detail returned HTTP status %d", detailResp.Status)
		}
		raw, err := unwrapConversation(detailResp.Body, "mapping")
		if err != nil {
			return LiveResult{}, fmt.Errorf("parse ChatGPT conversation detail: %w", err)
		}
		conversations = append(conversations, raw)
	}
	if len(result.SkippedDetails) > 0 {
		result.Warnings = append(result.Warnings, fmt.Sprintf("skipped %d inaccessible ChatGPT conversation details", len(result.SkippedDetails)))
	}
	if len(conversations) == 0 {
		if len(result.SkippedDetails) > 0 {
			result.NoChanges = true
			return result, nil
		}
		return LiveResult{}, fmt.Errorf("ChatGPT live sync found no importable conversations")
	}
	result.Payload = marshalRawArray(conversations)
	result.FetchedConversations = len(conversations)
	return result, nil
}

func limitedUniqueIDs(ids []string, limit int) []string {
	seen := map[string]bool{}
	out := make([]string, 0, min(len(ids), limit))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func extractConversationIDs(data []byte, arrayKeys ...string) ([]string, error) {
	var payload any
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	rawItems := extractArray(payload, arrayKeys...)
	ids := make([]string, 0, len(rawItems))
	for _, raw := range rawItems {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(raw, &object); err != nil {
			continue
		}
		for _, key := range []string{"id", "uuid", "conversation_id"} {
			if id := stringField(object, key); id != "" {
				ids = append(ids, id)
				break
			}
		}
	}
	return ids, websync.CheckList(rawItems, len(ids))
}

func extractConversationItems(data []byte, timestampKeys []string, arrayKeys ...string) ([]websync.Item, error) {
	var payload any
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	rawItems := extractArray(payload, arrayKeys...)
	items := make([]websync.Item, 0, len(rawItems))
	for _, raw := range rawItems {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(raw, &object); err != nil {
			continue
		}
		item := websync.Item{UpdatedAt: timestampField(object, timestampKeys)}
		for _, key := range []string{"id", "uuid", "conversation_id"} {
			if id := stringField(object, key); id != "" {
				item.ID = id
				break
			}
		}
		if item.ID != "" {
			items = append(items, item)
		}
	}
	return items, websync.CheckList(rawItems, len(items))
}

func timestampField(object map[string]json.RawMessage, keys []string) string {
	for _, key := range keys {
		raw, ok := object[key]
		if !ok {
			continue
		}
		if value := timestampRaw(raw); value != "" {
			return value
		}
	}
	return ""
}

func timestampRaw(raw json.RawMessage) string {
	var number json.Number
	if err := json.Unmarshal(raw, &number); err == nil {
		if parsed, err := strconv.ParseFloat(number.String(), 64); err == nil {
			if formatted, ok := formatUnixFloat(parsed); ok {
				return formatted
			}
		}
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil || value == "" {
		return ""
	}
	if parsedNumber, err := strconv.ParseFloat(value, 64); err == nil {
		if formatted, ok := formatUnixFloat(parsedNumber); ok {
			return formatted
		}
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000000Z"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return timefmt.FormatUTC(parsed)
		}
	}
	return ""
}

func formatUnixFloat(value float64) (string, bool) {
	const (
		minUnixSeconds = -62135596800.0 // 0001-01-01T00:00:00Z
		maxUnixSeconds = 253402300799.0 // 9999-12-31T23:59:59Z
	)
	if math.IsNaN(value) || math.IsInf(value, 0) || value < minUnixSeconds || value > maxUnixSeconds {
		return "", false
	}
	sec, frac := math.Modf(value)
	return timefmt.FormatUTC(time.Unix(int64(sec), int64(frac*1e9))), true
}

// extractArray returns nil if the payload has no list.
func extractArray(payload any, keys ...string) []json.RawMessage {
	switch value := payload.(type) {
	case []any:
		out := make([]json.RawMessage, 0, len(value))
		for _, item := range value {
			raw, err := json.Marshal(item)
			if err == nil {
				out = append(out, raw)
			}
		}
		return out
	case map[string]any:
		for _, key := range keys {
			if child, ok := value[key]; ok {
				return extractArray(child, keys...)
			}
		}
		for _, key := range []string{"data", "results"} {
			if child, ok := value[key]; ok {
				return extractArray(child, keys...)
			}
		}
	}
	return nil
}

func unwrapConversation(data []byte, requiredKey string) (json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, err
	}
	if _, ok := object[requiredKey]; ok {
		return append(json.RawMessage(nil), data...), nil
	}
	for _, key := range []string{"conversation", "data"} {
		if raw, ok := object[key]; ok {
			var child map[string]json.RawMessage
			if json.Unmarshal(raw, &child) == nil {
				if _, ok := child[requiredKey]; ok {
					return append(json.RawMessage(nil), raw...), nil
				}
			}
		}
	}
	return nil, fmt.Errorf("detail payload is missing %q", requiredKey)
}

func stringField(object map[string]json.RawMessage, key string) string {
	raw, ok := object[key]
	if !ok {
		return ""
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return ""
	}
	return value
}

func marshalRawArray(items []json.RawMessage) []byte {
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(item)
	}
	buf.WriteByte(']')
	return buf.Bytes()
}

func bounded(value, fallback, minValue, maxValue int) int {
	if value == 0 {
		value = fallback
	}
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

func okStatus(status int) bool {
	return status >= 200 && status < 300
}

// inaccessible reports whether the provider says that a conversation is not there for this account.
func inaccessible(resp FetchResponse) bool {
	return (resp.Status == 403 || resp.Status == 404 || resp.Status == 410) && !websync.IsWebPage(resp.Body)
}
