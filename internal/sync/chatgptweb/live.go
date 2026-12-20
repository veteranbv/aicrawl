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
	SeedConversationIDs []string
}

type LiveInspection struct {
	CandidateConversations int
	Warnings               []string
}

type LiveCursor struct {
	Kind           string
	Value          string
	At             string
	CandidateCount int64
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
		return fetchSeededDetails(ctx, fetcher, limitedUniqueIDs(opts.SeedConversationIDs, maxConversations), opts.CursorAfter)
	}
	pageSize := bounded(opts.PageSize, defaultPageSize, 1, 100)
	var conversations []json.RawMessage
	seen := map[string]bool{}
	result := LiveResult{}
	maxObservedAt := opts.CursorAfter
	for offset := 0; len(conversations) < maxConversations; {
		limit := min(pageSize, maxConversations-len(conversations))
		listURL := fmt.Sprintf("%s/backend-api/conversations?offset=%d&limit=%d&order=updated", chatGPTOrigin, offset, limit)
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
		stopAfterPage := false
		newCandidates := 0
		for _, item := range items {
			if item.ID == "" || seen[item.ID] || len(conversations) >= maxConversations {
				continue
			}
			seen[item.ID] = true
			newCandidates++
			result.CandidateConversations++
			if item.UpdatedAt != "" && item.UpdatedAt > maxObservedAt {
				maxObservedAt = item.UpdatedAt
			}
			if opts.CursorAfter != "" && item.UpdatedAt != "" && item.UpdatedAt <= opts.CursorAfter {
				stopAfterPage = true
				continue
			}
			detailURL := chatGPTOrigin + "/backend-api/conversation/" + url.PathEscape(item.ID)
			detailResp, err := fetcher.Fetch(ctx, detailURL)
			if err != nil {
				return LiveResult{}, fmt.Errorf("fetch ChatGPT conversation detail: %w", err)
			}
			if inaccessibleStatus(detailResp.Status) {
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
			if detailAt := conversationTimestamp(raw, []string{"update_time", "updated_at", "create_time", "created_at"}); detailAt != "" && detailAt > maxObservedAt {
				maxObservedAt = detailAt
			}
			conversations = append(conversations, raw)
		}
		if stopAfterPage || newCandidates == 0 || len(items) < limit {
			break
		}
		offset += limit
	}
	if maxObservedAt != "" {
		result.Cursor = LiveCursor{
			Kind:           "provider_updated_at",
			Value:          maxObservedAt,
			At:             maxObservedAt,
			CandidateCount: int64(result.CandidateConversations),
		}
	}
	if len(result.SkippedDetails) > 0 {
		result.Warnings = append(result.Warnings, fmt.Sprintf("skipped %d inaccessible ChatGPT conversation details", len(result.SkippedDetails)))
	}
	if len(conversations) == 0 {
		if opts.CursorAfter != "" || len(result.SkippedDetails) > 0 {
			result.NoChanges = true
			return result, nil
		}
		return LiveResult{}, fmt.Errorf("ChatGPT live sync found no importable conversations")
	}
	result.Payload = marshalRawArray(conversations)
	result.FetchedConversations = len(conversations)
	return result, nil
}

func fetchSeededDetails(ctx context.Context, fetcher Fetcher, ids []string, cursorAfter string) (LiveResult, error) {
	result := LiveResult{CandidateConversations: len(ids)}
	var conversations []json.RawMessage
	maxObservedAt := cursorAfter
	for _, id := range ids {
		detailURL := chatGPTOrigin + "/backend-api/conversation/" + url.PathEscape(id)
		detailResp, err := fetcher.Fetch(ctx, detailURL)
		if err != nil {
			return LiveResult{}, fmt.Errorf("fetch ChatGPT conversation detail: %w", err)
		}
		if inaccessibleStatus(detailResp.Status) {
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
		if detailAt := conversationTimestamp(raw, []string{"update_time", "updated_at", "create_time", "created_at"}); detailAt != "" && detailAt > maxObservedAt {
			maxObservedAt = detailAt
		}
		conversations = append(conversations, raw)
	}
	if maxObservedAt != "" {
		result.Cursor = LiveCursor{
			Kind:           "provider_updated_at",
			Value:          maxObservedAt,
			At:             maxObservedAt,
			CandidateCount: int64(result.CandidateConversations),
		}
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
	return ids, nil
}

type conversationListItem struct {
	ID        string
	UpdatedAt string
}

func extractConversationItems(data []byte, timestampKeys []string, arrayKeys ...string) ([]conversationListItem, error) {
	var payload any
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	rawItems := extractArray(payload, arrayKeys...)
	items := make([]conversationListItem, 0, len(rawItems))
	for _, raw := range rawItems {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(raw, &object); err != nil {
			continue
		}
		item := conversationListItem{UpdatedAt: timestampField(object, timestampKeys)}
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
	return items, nil
}

func conversationTimestamp(raw json.RawMessage, keys []string) string {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return ""
	}
	return timestampField(object, keys)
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

func inaccessibleStatus(status int) bool {
	return status == 403 || status == 404 || status == 410
}
