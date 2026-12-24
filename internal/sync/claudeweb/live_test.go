package claudeweb

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openclaw/aicrawl/internal/sync/websync"
	"github.com/openclaw/aicrawl/internal/timefmt"
)

type fakeFetcher map[string][]byte

func (f fakeFetcher) Fetch(ctx context.Context, requestURL string) (FetchResponse, error) {
	body, ok := f[requestURL]
	if !ok {
		return FetchResponse{}, errMissingFixture(requestURL)
	}
	return FetchResponse{Status: 200, URL: requestURL, Body: body}, nil
}

type fakeStatusFetcher map[string]FetchResponse

func (f fakeStatusFetcher) Fetch(ctx context.Context, requestURL string) (FetchResponse, error) {
	resp, ok := f[requestURL]
	if !ok {
		return FetchResponse{}, errMissingFixture(requestURL)
	}
	resp.URL = requestURL
	return resp, nil
}

type errMissingFixture string

func (e errMissingFixture) Error() string { return "missing fixture for " + string(e) }

func TestFetchLiveBuildsClaudeDetailArray(t *testing.T) {
	payload, err := FetchLive(context.Background(), fakeFetcher{
		"https://claude.ai/api/organizations":                                           []byte(`[{"uuid":"org-1"}]`),
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=2&offset=0": []byte(`{"chat_conversations":[{"uuid":"claude-live-1"},{"uuid":"claude-live-2"}]}`),
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=2&offset=2": []byte(`{"chat_conversations":[]}`),
		"https://claude.ai/api/organizations/org-1/chat_conversations/claude-live-1":    []byte(claudeDetail("claude-live-1", "one")),
		"https://claude.ai/api/organizations/org-1/chat_conversations/claude-live-2":    []byte(claudeDetail("claude-live-2", "two")),
	}, LiveOptions{MaxConversations: 2, PageSize: 2})
	if err != nil {
		t.Fatalf("FetchLive: %v", err)
	}
	var conversations []map[string]any
	if err := json.Unmarshal(payload, &conversations); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if len(conversations) != 2 || conversations[0]["uuid"] != "claude-live-1" || conversations[1]["uuid"] != "claude-live-2" {
		t.Fatalf("conversations = %+v", conversations)
	}
}

func TestFetchLiveWithCursorSkipsOlderClaudeDetails(t *testing.T) {
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://claude.ai/api/organizations": {
			Status: 200,
			Body:   []byte(`[{"uuid":"org-1"}]`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=2&offset=0": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"claude-live-old","updated_at":"2025-10-09T08:53:20.000000Z"}]}`),
		},
	}, LiveOptions{MaxConversations: 2, PageSize: 2, CursorAfter: "2025-10-09T08:53:20.000000000Z"})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor: %v", err)
	}
	if !result.NoChanges || len(result.Payload) != 0 || result.CandidateConversations != 1 {
		t.Fatalf("result = %+v, want one skipped old candidate and no payload", result)
	}
	if result.Cursor.Kind != "provider_updated_at" || result.Cursor.At == "" {
		t.Fatalf("cursor = %+v, want provider updated cursor", result.Cursor)
	}
}

func TestFetchLiveWithCursorRecordsClaudeProviderWatermark(t *testing.T) {
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://claude.ai/api/organizations": {
			Status: 200,
			Body:   []byte(`[{"uuid":"org-1"}]`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=1&offset=0": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"claude-live-1","updated_at":"2025-10-09T08:54:20.000000Z"}]}`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=1&offset=1": {Status: 200, Body: []byte(`{"chat_conversations":[]}`)},
		"https://claude.ai/api/organizations/org-1/chat_conversations/claude-live-1": {
			Status: 200,
			Body:   []byte(claudeDetail("claude-live-1", "one")),
		},
	}, LiveOptions{MaxConversations: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor: %v", err)
	}
	if result.NoChanges || result.FetchedConversations != 1 || len(result.Payload) == 0 {
		t.Fatalf("result = %+v, want one fetched conversation", result)
	}
	if result.Cursor.Kind != "provider_updated_at" || result.Cursor.At != "2025-10-09T08:54:20.000000000Z" || result.Cursor.CandidateCount != 1 {
		t.Fatalf("cursor = %+v, want normalized provider watermark", result.Cursor)
	}
}

func TestInspectLiveCountsClaudeListCandidatesWithoutDetails(t *testing.T) {
	inspection, err := InspectLive(context.Background(), fakeStatusFetcher{
		"https://claude.ai/api/organizations": {
			Status: 200,
			Body:   []byte(`[{"uuid":"org-1"}]`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=2&offset=0": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"claude-live-1"},{"uuid":"claude-live-2"}]}`),
		},
	}, LiveOptions{MaxConversations: 2, PageSize: 2})
	if err != nil {
		t.Fatalf("InspectLive: %v", err)
	}
	if inspection.CandidateConversations != 2 || len(inspection.Warnings) != 0 {
		t.Fatalf("inspection = %+v, want two clean candidates", inspection)
	}
}

func TestInspectLiveStopsOnRepeatedClaudePage(t *testing.T) {
	inspection, err := InspectLive(context.Background(), fakeStatusFetcher{
		"https://claude.ai/api/organizations": {
			Status: 200,
			Body:   []byte(`[{"uuid":"org-1"}]`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=2&offset=0": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"claude-live-1"},{"uuid":"claude-live-2"}]}`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=1&offset=2": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"claude-live-1"},{"uuid":"claude-live-2"}]}`),
		},
	}, LiveOptions{MaxConversations: 3, PageSize: 2})
	if err != nil {
		t.Fatalf("InspectLive: %v", err)
	}
	if inspection.CandidateConversations != 2 || len(inspection.Warnings) != 0 {
		t.Fatalf("inspection = %+v, want repeated page to stop at two candidates", inspection)
	}
}

func TestFetchLiveSkipsInaccessibleClaudeDetails(t *testing.T) {
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://claude.ai/api/organizations": {
			Status: 200,
			Body:   []byte(`[{"uuid":"org-1"}]`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=2&offset=0": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"claude-live-1"},{"uuid":"claude-live-2"}]}`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations/claude-live-1": {
			Status: 200,
			Body:   []byte(claudeDetail("claude-live-1", "one")),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations/claude-live-2": {
			Status: 403,
			Body:   []byte(`{"error":"forbidden"}`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=2&offset=2": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"claude-live-1"},{"uuid":"claude-live-2"}]}`),
		},
	}, LiveOptions{MaxConversations: 2, PageSize: 2})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor: %v", err)
	}
	var conversations []map[string]any
	if err := json.Unmarshal(result.Payload, &conversations); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if len(conversations) != 1 || conversations[0]["uuid"] != "claude-live-1" {
		t.Fatalf("conversations = %+v, want only accessible detail", conversations)
	}
	if len(result.SkippedDetails) != 1 || result.SkippedDetails[0].ID != "claude-live-2" || result.SkippedDetails[0].Status != 403 {
		t.Fatalf("skipped details = %+v, want inaccessible second detail", result.SkippedDetails)
	}
	if len(result.Warnings) != 1 {
		t.Fatalf("warnings = %+v, want aggregate skipped warning", result.Warnings)
	}
}

func TestFetchLivePaginationReachesItemsPastInaccessibleDetails(t *testing.T) {
	// Inaccessible details do not count toward the limit, so the run needs all three pages.
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://claude.ai/api/organizations": {Status: 200, Body: []byte(`[{"uuid":"org-1"}]`)},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=3&offset=0": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"c0"},{"uuid":"c1"},{"uuid":"c2"}]}`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations/c0": {Status: 200, Body: []byte(claudeDetail("c0", "zero"))},
		"https://claude.ai/api/organizations/org-1/chat_conversations/c1": {Status: 200, Body: []byte(claudeDetail("c1", "one"))},
		"https://claude.ai/api/organizations/org-1/chat_conversations/c2": {Status: 403, Body: []byte(`{}`)},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=3&offset=3": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"c3"},{"uuid":"c4"},{"uuid":"c5"}]}`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations/c3": {Status: 404, Body: []byte(`{}`)},
		"https://claude.ai/api/organizations/org-1/chat_conversations/c4": {Status: 410, Body: []byte(`{}`)},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=3&offset=6": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"c6"}]}`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations/c5": {Status: 200, Body: []byte(claudeDetail("c5", "five"))},
		"https://claude.ai/api/organizations/org-1/chat_conversations/c6": {Status: 200, Body: []byte(claudeDetail("c6", "six"))},
	}, LiveOptions{MaxConversations: 4, PageSize: 3})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor pagination: %v", err)
	}
	if result.FetchedConversations != 4 {
		t.Fatalf("fetched = %d, want 4 (c0, c1, c5, c6)", result.FetchedConversations)
	}
}

func TestFetchLiveCursorDoesNotRegressOrAdvancePastCap(t *testing.T) {
	noChange, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://claude.ai/api/organizations": {Status: 200, Body: []byte(`[{"uuid":"org-1"}]`)},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=2&offset=0": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"c-old","updated_at":"2025-10-09T08:53:20.000000Z"}]}`),
		},
	}, LiveOptions{MaxConversations: 2, PageSize: 2, CursorAfter: "2025-10-09T09:00:00.000000000Z"})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor older list: %v", err)
	}
	if !noChange.NoChanges || noChange.Cursor.At != "2025-10-09T09:00:00.000000000Z" {
		t.Fatalf("cursor regressed: %+v", noChange.Cursor)
	}

	capped, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://claude.ai/api/organizations": {Status: 200, Body: []byte(`[{"uuid":"org-1"}]`)},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=2&offset=0": {
			Status: 200,
			Body:   []byte(`{"chat_conversations":[{"uuid":"c1","updated_at":"2025-10-09T08:54:20.000000Z"},{"uuid":"c2","updated_at":"2025-10-09T08:53:20.000000Z"}]}`),
		},
		"https://claude.ai/api/organizations/org-1/chat_conversations/c1": {
			Status: 200,
			Body:   []byte(claudeDetail("c1", "one")),
		},
	}, LiveOptions{MaxConversations: 1, PageSize: 2})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor capped: %v", err)
	}
	want := LiveCursor{Kind: "provider_updated_at", BackfillNewestAt: "2025-10-09T08:54:20.000000000Z", BackfillResumeAt: "2025-10-09T08:53:20.000000000Z", CandidateCount: 1}
	if capped.Cursor != want {
		t.Fatalf("cursor after a capped run = %+v, want %+v", capped.Cursor, want)
	}
	if len(capped.Warnings) != 1 || !strings.Contains(capped.Warnings[0], "--max-conversations") {
		t.Fatalf("warnings = %q, want one that names the limit", capped.Warnings)
	}
}

// feed answers list and detail requests the way Claude does, newest update first.
type feed struct {
	updated  map[string]int64 // conversation ID to update time
	stored   map[string]int64 // update time of the version last fetched
	details  int
	onDetail func(id string)
}

func (f *feed) Fetch(_ context.Context, requestURL string) (FetchResponse, error) {
	parsed, err := url.Parse(requestURL)
	if err != nil {
		return FetchResponse{}, err
	}
	if parsed.Path == "/api/organizations" {
		return FetchResponse{Status: 200, Body: []byte(`[{"uuid":"org-1"}]`)}, nil
	}
	if !strings.HasSuffix(parsed.Path, "/chat_conversations") {
		id := path.Base(parsed.Path)
		f.details++
		if f.onDetail != nil {
			f.onDetail(id)
		}
		f.stored[id] = f.updated[id]
		return FetchResponse{Status: 200, Body: fmt.Appendf(nil, `{"uuid":%q,"updated_at":%q,"chat_messages":[]}`, id, f.time(id))}, nil
	}
	ids := slices.SortedFunc(maps.Keys(f.updated), func(a, b string) int {
		return cmp.Or(cmp.Compare(f.updated[b], f.updated[a]), cmp.Compare(a, b))
	})
	offset, _ := strconv.Atoi(parsed.Query().Get("offset"))
	limit, _ := strconv.Atoi(parsed.Query().Get("limit"))
	var items []string
	for _, id := range ids[min(offset, len(ids)):min(offset+limit, len(ids))] {
		items = append(items, fmt.Sprintf(`{"uuid":%q,"updated_at":%q}`, id, f.time(id)))
	}
	return FetchResponse{Status: 200, Body: []byte(`{"chat_conversations":[` + strings.Join(items, ",") + `]}`)}, nil
}

func (f *feed) time(id string) string { return time.Unix(f.updated[id], 0).UTC().Format(time.RFC3339) }

func TestFetchLiveCappedRunsNeverSkipAConversation(t *testing.T) {
	for seed := int64(1); seed <= 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		clock := int64(1760000000)
		f := &feed{updated: map[string]int64{}, stored: map[string]int64{}}
		touch := func(id string) {
			clock++
			f.updated[id] = clock
		}
		// change adds a conversation or updates one that exists.
		change := func() { touch(fmt.Sprintf("c%d", rng.Intn(len(f.updated)+3))) }
		remove := func() {
			ids := slices.Sorted(maps.Keys(f.updated))
			id := ids[rng.Intn(len(ids))]
			delete(f.updated, id)
			delete(f.stored, id)
		}
		change()
		limit := 1 + rng.Intn(4)
		var cursor LiveCursor
		run := func() LiveResult {
			f.details = 0
			result, err := FetchLiveWithCursor(context.Background(), f, LiveOptions{
				MaxConversations: limit,
				PageSize:         3 + rng.Intn(4),
				CursorAfter:      cursor.At,
				BackfillNewestAt: cursor.BackfillNewestAt,
				BackfillResumeAt: cursor.BackfillResumeAt,
			})
			if err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			if f.details > limit {
				t.Fatalf("seed %d: fetched %d details with a limit of %d", seed, f.details, limit)
			}
			cursor = result.Cursor
			progress := websync.Progress{CursorAt: cursor.At, BackfillNewestAt: cursor.BackfillNewestAt, BackfillResumeAt: cursor.BackfillResumeAt}
			for id, updated := range f.updated {
				at := timefmt.FormatUTC(time.Unix(updated, 0))
				if (progress.Reached(at) || progress.Fetched(at)) && f.stored[id] != updated {
					t.Fatalf("seed %d: %+v covers %s from %s, which was never fetched", seed, progress, id, at)
				}
			}
			return result
		}
		for range 15 {
			switch rng.Intn(6) {
			case 0, 1, 2:
				change()
				continue
			case 3:
				if len(f.updated) > 1 {
					remove()
				}
				continue
			}
			f.onDetail = nil
			if rng.Intn(2) == 0 {
				// Something else changes during the run, then the conversation being fetched does.
				f.onDetail = func(id string) {
					f.onDetail = nil
					change()
					touch(id)
				}
			}
			run()
		}
		f.onDetail = nil
		runs := 0
		for result := run(); !result.NoChanges || len(result.Warnings) > 0; result = run() {
			if runs++; runs > len(f.updated) {
				t.Fatalf("seed %d: still fetching after %d runs with a limit of %d", seed, runs, limit)
			}
		}
		if !maps.Equal(f.stored, f.updated) {
			t.Fatalf("seed %d: stored %v, want %v", seed, f.stored, f.updated)
		}
	}
}

func TestFetchLiveFinishesWhenTheRestIsGone(t *testing.T) {
	// The first run stopped at its limit after c1. What it left has been deleted since.
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://claude.ai/api/organizations":                                           {Status: 200, Body: []byte(`[{"uuid":"org-1"}]`)},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=2&offset=0": {Status: 200, Body: []byte(`{"chat_conversations":[{"uuid":"c1","updated_at":"2025-10-09T08:54:20Z"}]}`)},
	}, LiveOptions{MaxConversations: 1, PageSize: 2, BackfillNewestAt: "2025-10-09T08:54:20.000000000Z", BackfillResumeAt: "2025-10-09T08:53:20.000000000Z"})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor: %v", err)
	}
	want := LiveCursor{Kind: "provider_updated_at", Value: "2025-10-09T08:54:20.000000000Z", At: "2025-10-09T08:54:20.000000000Z", CandidateCount: 1}
	if !result.NoChanges || result.Cursor != want || len(result.Warnings) != 0 {
		t.Fatalf("result = %+v, want no changes and the cursor at c1", result)
	}
}

func TestFetchLiveCappedRunWithoutListTimesMovesNothing(t *testing.T) {
	before := LiveCursor{Kind: "provider_updated_at", Value: "2025-10-09T08:00:00.000000000Z", At: "2025-10-09T08:00:00.000000000Z", BackfillNewestAt: "2025-10-09T10:00:00.000000000Z", BackfillResumeAt: "2025-10-09T09:00:00.000000000Z", CandidateCount: 1}
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://claude.ai/api/organizations":                                           {Status: 200, Body: []byte(`[{"uuid":"org-1"}]`)},
		"https://claude.ai/api/organizations/org-1/chat_conversations?limit=2&offset=0": {Status: 200, Body: []byte(`{"chat_conversations":[{"uuid":"c1"},{"uuid":"c2"}]}`)},
		"https://claude.ai/api/organizations/org-1/chat_conversations/c1":               {Status: 200, Body: []byte(`{"uuid":"c1","updated_at":"2025-10-09T11:00:00Z","chat_messages":[]}`)},
	}, LiveOptions{MaxConversations: 1, PageSize: 2, CursorAfter: before.At, BackfillNewestAt: before.BackfillNewestAt, BackfillResumeAt: before.BackfillResumeAt})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor: %v", err)
	}
	if result.Cursor != before {
		t.Fatalf("cursor = %+v, want it unchanged: %+v", result.Cursor, before)
	}
	if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "--max-conversations") {
		t.Fatalf("warnings = %q, want one that names the limit", result.Warnings)
	}
}

func TestTimestampRawRejectsNonFiniteFloats(t *testing.T) {
	for _, raw := range []string{`"NaN"`, `"Inf"`, `"-Inf"`, `"+Infinity"`, `"1e300"`, `1e300`} {
		if got := timestampRaw(json.RawMessage(raw)); got != "" {
			t.Fatalf("timestampRaw(%s) = %q, want empty", raw, got)
		}
	}
}

func claudeDetail(id, text string) string {
	return `{
  "uuid": "` + id + `",
  "name": "Synthetic",
  "chat_messages": [
    {"uuid":"message-` + id + `","sender":"assistant","text":"` + text + `"}
  ]
}`
}
