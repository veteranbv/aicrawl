package chatgptweb

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand"
	"net/url"
	"path"
	"reflect"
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

func TestFetchLiveBuildsChatGPTDetailArray(t *testing.T) {
	payload, err := FetchLive(context.Background(), fakeFetcher{
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=2&order=updated": []byte(`{"items":[{"id":"chatgpt-live-1"},{"id":"chatgpt-live-2"}]}`),
		"https://chatgpt.com/backend-api/conversations?offset=2&limit=2&order=updated": []byte(`{"items":[]}`),
		"https://chatgpt.com/backend-api/conversation/chatgpt-live-1":                  []byte(chatGPTDetail("chatgpt-live-1", "one")),
		"https://chatgpt.com/backend-api/conversation/chatgpt-live-2":                  []byte(chatGPTDetail("chatgpt-live-2", "two")),
	}, LiveOptions{MaxConversations: 2, PageSize: 2})
	if err != nil {
		t.Fatalf("FetchLive: %v", err)
	}
	var conversations []map[string]any
	if err := json.Unmarshal(payload, &conversations); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if len(conversations) != 2 || conversations[0]["id"] != "chatgpt-live-1" || conversations[1]["id"] != "chatgpt-live-2" {
		t.Fatalf("conversations = %+v", conversations)
	}
}

func TestFetchLiveWithCursorSkipsOlderChatGPTDetails(t *testing.T) {
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=2&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[{"id":"chatgpt-live-old","update_time":1760000000}]}`),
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

func TestFetchLiveWithCursorRecordsChatGPTProviderWatermark(t *testing.T) {
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=1&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[{"id":"chatgpt-live-1","update_time":1760000060}]}`),
		},
		"https://chatgpt.com/backend-api/conversations?offset=1&limit=1&order=updated": {Status: 200, Body: []byte(`{"items":[]}`)},
		"https://chatgpt.com/backend-api/conversation/chatgpt-live-1": {
			Status: 200,
			Body:   []byte(chatGPTDetail("chatgpt-live-1", "one")),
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

func TestFetchLiveWithSeedConversationIDsFetchesDetailsWithoutList(t *testing.T) {
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversation/chatgpt-seed-new": {
			Status: 200,
			Body:   []byte(chatGPTDetail("chatgpt-seed-new", "seeded detail assistant phrase")),
		},
		"https://chatgpt.com/backend-api/conversation/chatgpt-seed-missing": {
			Status: 404,
			Body:   []byte(`{"error":"missing"}`),
		},
	}, LiveOptions{
		MaxConversations:    3,
		SeedConversationIDs: []string{"chatgpt-seed-new", "chatgpt-seed-new", "chatgpt-seed-missing"},
	})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor seeded: %v", err)
	}
	var conversations []map[string]any
	if err := json.Unmarshal(result.Payload, &conversations); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if len(conversations) != 1 || conversations[0]["id"] != "chatgpt-seed-new" {
		t.Fatalf("conversations = %+v, want only accessible seeded detail", conversations)
	}
	if result.CandidateConversations != 2 || result.FetchedConversations != 1 {
		t.Fatalf("result counts = %+v, want two unique candidates and one fetched conversation", result)
	}
	if len(result.SkippedDetails) != 1 || result.SkippedDetails[0].ID != "chatgpt-seed-missing" || result.SkippedDetails[0].Status != 404 {
		t.Fatalf("skipped details = %+v, want inaccessible seeded detail", result.SkippedDetails)
	}
}

func TestFetchLiveSeededRunKeepsWhatItFetchedBeforeAnError(t *testing.T) {
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversation/c1": {Status: 200, Body: []byte(chatGPTDetail("c1", "one"))},
		"https://chatgpt.com/backend-api/conversation/c2": {Status: 429, Body: []byte(`{}`)},
	}, LiveOptions{SeedConversationIDs: []string{"c1", "c2", "c3"}})
	if err != nil || result.Stopped == nil || result.FetchedConversations != 1 || !strings.Contains(string(result.Payload), `"c1"`) {
		t.Fatalf("result = %+v, err %v, want c1 and the error that stopped the run", result, err)
	}
}

func TestInspectLiveWithSeedConversationIDsDoesNotFetch(t *testing.T) {
	inspection, err := InspectLive(context.Background(), fakeStatusFetcher{}, LiveOptions{
		MaxConversations:    1,
		SeedConversationIDs: []string{"chatgpt-seed-one", "chatgpt-seed-two"},
	})
	if err != nil {
		t.Fatalf("InspectLive seeded: %v", err)
	}
	if inspection.CandidateConversations != 1 {
		t.Fatalf("inspection = %+v, want limited seeded candidate count", inspection)
	}
}

func TestInspectLiveCountsChatGPTListCandidatesWithoutDetails(t *testing.T) {
	inspection, err := InspectLive(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=2&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[{"id":"chatgpt-live-1"},{"id":"chatgpt-live-2"}]}`),
		},
	}, LiveOptions{MaxConversations: 2, PageSize: 2})
	if err != nil {
		t.Fatalf("InspectLive: %v", err)
	}
	if inspection.CandidateConversations != 2 || len(inspection.Warnings) != 0 {
		t.Fatalf("inspection = %+v, want two clean candidates", inspection)
	}
}

func TestInspectLiveStopsOnRepeatedChatGPTPage(t *testing.T) {
	inspection, err := InspectLive(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=2&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[{"id":"chatgpt-live-1"},{"id":"chatgpt-live-2"}]}`),
		},
		"https://chatgpt.com/backend-api/conversations?offset=2&limit=1&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[{"id":"chatgpt-live-1"},{"id":"chatgpt-live-2"}]}`),
		},
	}, LiveOptions{MaxConversations: 3, PageSize: 2})
	if err != nil {
		t.Fatalf("InspectLive: %v", err)
	}
	if inspection.CandidateConversations != 2 || len(inspection.Warnings) != 0 {
		t.Fatalf("inspection = %+v, want repeated page to stop at two candidates", inspection)
	}
}

func TestFetchLiveSkipsInaccessibleChatGPTDetails(t *testing.T) {
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=2&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[{"id":"chatgpt-live-1"},{"id":"chatgpt-live-2"}]}`),
		},
		"https://chatgpt.com/backend-api/conversation/chatgpt-live-1": {
			Status: 200,
			Body:   []byte(chatGPTDetail("chatgpt-live-1", "one")),
		},
		"https://chatgpt.com/backend-api/conversation/chatgpt-live-2": {
			Status: 404,
			Body:   []byte(`{"error":"not found"}`),
		},
		"https://chatgpt.com/backend-api/conversations?offset=2&limit=2&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[]}`),
		},
	}, LiveOptions{MaxConversations: 2, PageSize: 2})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor: %v", err)
	}
	var conversations []map[string]any
	if err := json.Unmarshal(result.Payload, &conversations); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if len(conversations) != 1 || conversations[0]["id"] != "chatgpt-live-1" {
		t.Fatalf("conversations = %+v, want only accessible detail", conversations)
	}
	if len(result.SkippedDetails) != 1 || result.SkippedDetails[0].ID != "chatgpt-live-2" || result.SkippedDetails[0].Status != 404 {
		t.Fatalf("skipped details = %+v, want inaccessible second detail", result.SkippedDetails)
	}
	if len(result.Warnings) != 1 {
		t.Fatalf("warnings = %+v, want aggregate skipped warning", result.Warnings)
	}
}

// The provider's API answers with JSON lists and conversations. Anything else must not count as an
// account without news or a deleted conversation, because the cursor would move past it.
func TestFetchLiveFailsOnAnswersThatAreNotFromTheAPI(t *testing.T) {
	const listURL = "https://chatgpt.com/backend-api/conversations?offset=0&limit=50&order=updated"
	const detailURL = "https://chatgpt.com/backend-api/conversation/c1"
	list := FetchResponse{Status: 200, Body: []byte(`{"items":[{"id":"c1","update_time":1760000060}]}`)}
	blocked := FetchResponse{Status: 403, Body: []byte("\n<!DOCTYPE html><title>Just a moment...</title>")}
	for name, test := range map[string]struct {
		answers fakeStatusFetcher
		seeds   []string
	}{
		"a list under another name":      {answers: fakeStatusFetcher{listURL: {Status: 200, Body: []byte(`{"threads":[{"id":"c1"}]}`)}}},
		"a list without IDs":             {answers: fakeStatusFetcher{listURL: {Status: 200, Body: []byte(`{"items":[{"key":"c1"}]}`)}}},
		"a web page for a conversation":  {answers: fakeStatusFetcher{listURL: list, detailURL: blocked}},
		"a web page for a cached app ID": {answers: fakeStatusFetcher{detailURL: blocked}, seeds: []string{"c1"}},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := FetchLiveWithCursor(context.Background(), test.answers, LiveOptions{CursorAfter: "2025-10-09T08:00:00.000000000Z", SeedConversationIDs: test.seeds})
			if err == nil {
				t.Fatalf("result = %+v, want an error", result)
			}
		})
	}
	inspection, err := InspectLive(context.Background(), fakeStatusFetcher{listURL: {Status: 200, Body: []byte(`{"threads":[{"id":"c1"}]}`)}}, LiveOptions{})
	if err != nil || len(inspection.Warnings) != 1 {
		t.Fatalf("inspection = %+v, err %v, want a warning about the list", inspection, err)
	}
}

func TestFetchLiveRepeatedPageLeavesTheCursor(t *testing.T) {
	// Changes during the run pushed the listed conversations onto the next page.
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=2&order=updated": {Status: 200, Body: []byte(`{"items":[{"id":"c1","update_time":1760000060},{"id":"c2","update_time":1760000000}]}`)},
		"https://chatgpt.com/backend-api/conversations?offset=2&limit=2&order=updated": {Status: 200, Body: []byte(`{"items":[{"id":"c1","update_time":1760000060},{"id":"c2","update_time":1760000000}]}`)},
		"https://chatgpt.com/backend-api/conversation/c1":                              {Status: 200, Body: []byte(chatGPTDetail("c1", "text"))},
		"https://chatgpt.com/backend-api/conversation/c2":                              {Status: 200, Body: []byte(chatGPTDetail("c2", "text"))},
	}, LiveOptions{MaxConversations: 5, PageSize: 2, CursorAfter: "2025-10-09T08:00:00.000000000Z"})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor: %v", err)
	}
	if result.FetchedConversations != 2 || result.Cursor.At != "2025-10-09T08:00:00.000000000Z" || result.Cursor.BackfillNewestAt != "" {
		t.Fatalf("fetched %d with cursor %+v, want two conversations and the old cursor", result.FetchedConversations, result.Cursor)
	}
	if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "changed during the run") {
		t.Fatalf("warnings = %q, want one that asks for another run", result.Warnings)
	}
}

func TestFetchLivePaginationReachesItemsPastInaccessibleDetails(t *testing.T) {
	// Inaccessible details do not count toward the limit, so the run needs all three pages.
	result, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=3&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[{"id":"c0"},{"id":"c1"},{"id":"c2"}]}`),
		},
		"https://chatgpt.com/backend-api/conversation/c0": {Status: 200, Body: []byte(chatGPTDetail("c0", "zero"))},
		"https://chatgpt.com/backend-api/conversation/c1": {Status: 200, Body: []byte(chatGPTDetail("c1", "one"))},
		"https://chatgpt.com/backend-api/conversation/c2": {Status: 404, Body: []byte(`{}`)},
		"https://chatgpt.com/backend-api/conversations?offset=3&limit=3&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[{"id":"c3"},{"id":"c4"},{"id":"c5"}]}`),
		},
		"https://chatgpt.com/backend-api/conversation/c3": {Status: 404, Body: []byte(`{}`)},
		"https://chatgpt.com/backend-api/conversation/c4": {Status: 404, Body: []byte(`{}`)},
		"https://chatgpt.com/backend-api/conversations?offset=6&limit=3&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[{"id":"c6"}]}`),
		},
		"https://chatgpt.com/backend-api/conversation/c5": {Status: 200, Body: []byte(chatGPTDetail("c5", "five"))},
		"https://chatgpt.com/backend-api/conversation/c6": {Status: 200, Body: []byte(chatGPTDetail("c6", "six"))},
	}, LiveOptions{MaxConversations: 4, PageSize: 3})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor pagination: %v", err)
	}
	if result.FetchedConversations != 4 {
		t.Fatalf("fetched = %d, want 4 (c0, c1, c5, c6)", result.FetchedConversations)
	}
}

func TestFetchLiveCursorDoesNotRegressOrAdvancePastCap(t *testing.T) {
	// CursorAfter is newer than the returned item (e.g. newest conversation deleted):
	// returned cursor must preserve CursorAfter instead of regressing backwards.
	noChange, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=2&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[{"id":"c-old","update_time":1760000000}]}`),
		},
	}, LiveOptions{MaxConversations: 2, PageSize: 2, CursorAfter: "2025-10-09T09:00:00.000000000Z"})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor older list: %v", err)
	}
	if !noChange.NoChanges || noChange.Cursor.At != "2025-10-09T09:00:00.000000000Z" {
		t.Fatalf("cursor regressed: %+v", noChange.Cursor)
	}

	// A run that stops at its limit leaves the cursor alone and says where the next run resumes.
	capped, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=2&order=updated": {
			Status: 200,
			Body:   []byte(`{"items":[{"id":"c1","update_time":1760000060},{"id":"c2","update_time":1760000000}]}`),
		},
		"https://chatgpt.com/backend-api/conversation/c1": {
			Status: 200,
			Body:   []byte(chatGPTDetail("c1", "one")),
		},
	}, LiveOptions{MaxConversations: 1, PageSize: 2})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor capped: %v", err)
	}
	want := LiveCursor{Kind: "provider_updated_at", BackfillNewestAt: "2025-10-09T08:54:20.000000000Z", BackfillResumeAt: "2025-10-09T08:53:20.000000000Z", CandidateCount: 1}
	if !reflect.DeepEqual(capped.Cursor, want) {
		t.Fatalf("cursor after a capped run = %+v, want %+v", capped.Cursor, want)
	}
	if len(capped.Warnings) != 1 || !strings.Contains(capped.Warnings[0], "--max-conversations") {
		t.Fatalf("warnings = %q, want one that names the limit", capped.Warnings)
	}

	// Seeded sync with older conversation must preserve existing CursorAfter.
	seeded, err := FetchLiveWithCursor(context.Background(), fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversation/c-seed-old": {
			Status: 200,
			Body:   []byte(`{"id":"c-seed-old","update_time":1760000000,"mapping":{}}`),
		},
	}, LiveOptions{MaxConversations: 1, SeedConversationIDs: []string{"c-seed-old"}, CursorAfter: "2025-10-09T09:00:00.000000000Z"})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor seeded: %v", err)
	}
	if seeded.Cursor.At != "2025-10-09T09:00:00.000000000Z" {
		t.Fatalf("seeded sync regressed cursor: got %q", seeded.Cursor.At)
	}
}

// feed answers list and detail requests the way ChatGPT does, newest update first.
type feed struct {
	updated  map[string]int64 // conversation ID to update time
	stored   map[string]int64 // update time of the version last fetched
	details  int
	requests int
	failAt   int  // the request of a run that gets HTTP status 429, 0 for none
	reverse  bool // order of conversations with the same update time
	onDetail func(id string)
}

func (f *feed) Fetch(_ context.Context, requestURL string) (FetchResponse, error) {
	if f.requests++; f.requests == f.failAt {
		return FetchResponse{Status: 429, Body: []byte(`{}`)}, nil
	}
	parsed, err := url.Parse(requestURL)
	if err != nil {
		return FetchResponse{}, err
	}
	if !strings.HasSuffix(parsed.Path, "/conversations") {
		id := path.Base(parsed.Path)
		f.details++
		if f.onDetail != nil {
			f.onDetail(id)
		}
		f.stored[id] = f.updated[id]
		return FetchResponse{Status: 200, Body: fmt.Appendf(nil, `{"id":%q,"update_time":%s,"mapping":{}}`, id, f.time(id))}, nil
	}
	ids := slices.SortedFunc(maps.Keys(f.updated), func(a, b string) int {
		if f.reverse && f.updated[a] == f.updated[b] {
			return cmp.Compare(b, a)
		}
		return cmp.Or(cmp.Compare(f.updated[b], f.updated[a]), cmp.Compare(a, b))
	})
	offset, _ := strconv.Atoi(parsed.Query().Get("offset"))
	limit, _ := strconv.Atoi(parsed.Query().Get("limit"))
	var items []string
	for _, id := range ids[min(offset, len(ids)):min(offset+limit, len(ids))] {
		items = append(items, fmt.Sprintf(`{"id":%q,"update_time":%s}`, id, f.time(id)))
	}
	return FetchResponse{Status: 200, Body: []byte(`{"items":[` + strings.Join(items, ",") + `]}`)}, nil
}

func (f *feed) time(id string) string { return strconv.FormatInt(f.updated[id], 10) }

func TestFetchLiveCappedRunsNeverSkipAConversation(t *testing.T) {
	for seed := int64(1); seed <= 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		clock := int64(1760000000)
		f := &feed{updated: map[string]int64{}, stored: map[string]int64{}}
		touch := func(ids ...string) {
			clock++
			for _, id := range ids {
				f.updated[id] = clock
			}
		}
		// change adds or updates conversations. Those changed together share one update time.
		change := func() {
			ids := make([]string, 1+max(0, rng.Intn(12)-6))
			for i := range ids {
				ids[i] = fmt.Sprintf("c%d", rng.Intn(len(f.updated)+3))
			}
			touch(ids...)
		}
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
			f.details, f.requests, f.reverse = 0, 0, rng.Intn(2) == 0
			result, err := FetchLiveWithCursor(context.Background(), f, LiveOptions{
				MaxConversations:   limit,
				PageSize:           3 + rng.Intn(4),
				CursorAfter:        cursor.At,
				BackfillNewestAt:   cursor.BackfillNewestAt,
				BackfillResumeAt:   cursor.BackfillResumeAt,
				BackfillResumeIDs:  cursor.BackfillResumeIDs,
				BackfillUndatedIDs: cursor.BackfillUndatedIDs,
			})
			if failed := f.failAt > 0 && f.requests >= f.failAt; failed != (err != nil || result.Stopped != nil) || err != nil && f.details > 0 {
				t.Fatalf("seed %d: request %d fails, but %d details came first and the run says %v, %v", seed, f.failAt, f.details, err, result.Stopped)
			}
			if err != nil {
				return result
			}
			if f.details > limit {
				t.Fatalf("seed %d: fetched %d details with a limit of %d", seed, f.details, limit)
			}
			cursor = result.Cursor
			progress := websync.Progress{CursorAt: cursor.At, BackfillNewestAt: cursor.BackfillNewestAt, BackfillResumeAt: cursor.BackfillResumeAt, BackfillResumeIDs: cursor.BackfillResumeIDs}
			for id, updated := range f.updated {
				item := websync.Item{ID: id, UpdatedAt: timefmt.FormatUTC(time.Unix(updated, 0))}
				if (progress.Reached(item) || progress.Fetched(item)) && f.stored[id] != updated {
					t.Fatalf("seed %d: %+v covers %+v, which was never fetched", seed, progress, item)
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
			f.failAt = max(0, rng.Intn(12)-5)
			run()
		}
		f.onDetail, f.failAt = nil, 0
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
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=2&order=updated": {Status: 200, Body: []byte(`{"items":[{"id":"c1","update_time":1760000060}]}`)},
	}, LiveOptions{MaxConversations: 1, PageSize: 2, BackfillNewestAt: "2025-10-09T08:54:20.000000000Z", BackfillResumeAt: "2025-10-09T08:53:20.000000000Z"})
	if err != nil {
		t.Fatalf("FetchLiveWithCursor: %v", err)
	}
	want := LiveCursor{Kind: "provider_updated_at", Value: "2025-10-09T08:54:20.000000000Z", At: "2025-10-09T08:54:20.000000000Z", CandidateCount: 1}
	if !result.NoChanges || !reflect.DeepEqual(result.Cursor, want) || len(result.Warnings) != 0 {
		t.Fatalf("result = %+v, want no changes and the cursor at c1", result)
	}
}

func TestFetchLiveCappedRunsWithoutListTimesReachEveryConversation(t *testing.T) {
	fetcher := fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversations?offset=0&limit=5&order=updated": {Status: 200, Body: []byte(`{"items":[{"id":"c1"},{"id":"c2"},{"id":"c3"}]}`)},
		"https://chatgpt.com/backend-api/conversation/c1":                              {Status: 200, Body: []byte(`{"id":"c1","update_time":1760009999,"mapping":{}}`)},
		"https://chatgpt.com/backend-api/conversation/c2":                              {Status: 200, Body: []byte(`{"id":"c2","update_time":1760009999,"mapping":{}}`)},
		"https://chatgpt.com/backend-api/conversation/c3":                              {Status: 200, Body: []byte(`{"id":"c3","update_time":1760009999,"mapping":{}}`)},
	}
	for _, cursorAt := range []string{"", "2025-10-09T08:00:00.000000000Z"} {
		cursor := LiveCursor{At: cursorAt}
		for run, id := range []string{"c1", "c2", "c3"} {
			result, err := FetchLiveWithCursor(context.Background(), fetcher, LiveOptions{
				MaxConversations:   1,
				PageSize:           5,
				CursorAfter:        cursor.At,
				BackfillNewestAt:   cursor.BackfillNewestAt,
				BackfillResumeAt:   cursor.BackfillResumeAt,
				BackfillResumeIDs:  cursor.BackfillResumeIDs,
				BackfillUndatedIDs: cursor.BackfillUndatedIDs,
			})
			if err != nil {
				t.Fatalf("run %d: %v", run+1, err)
			}
			if result.FetchedConversations != 1 || !strings.Contains(string(result.Payload), `"`+id+`"`) {
				t.Fatalf("run %d fetched %s, want %s", run+1, result.Payload, id)
			}
			if warned := len(result.Warnings) > 0; warned != (run < 2) {
				t.Fatalf("run %d warnings = %q", run+1, result.Warnings)
			}
			if result.Cursor.Kind != "provider_updated_at" {
				t.Fatalf("run %d cursor = %+v, want one that is stored", run+1, result.Cursor)
			}
			cursor = result.Cursor
		}
		// The time in the details must not move the cursor.
		want := LiveCursor{Kind: "provider_updated_at", Value: cursorAt, At: cursorAt, CandidateCount: 3}
		if !reflect.DeepEqual(cursor, want) {
			t.Fatalf("cursor = %+v, want %+v", cursor, want)
		}
	}
}

func TestFetchLiveSeededRunLeavesTheCursor(t *testing.T) {
	details := fakeStatusFetcher{
		"https://chatgpt.com/backend-api/conversation/c-seed": {Status: 200, Body: []byte(`{"id":"c-seed","update_time":1760009999,"mapping":{}}`)},
	}
	for _, opts := range []LiveOptions{
		{},
		{CursorAfter: "2025-10-09T08:00:00.000000000Z"},
		{CursorAfter: "2025-10-09T08:00:00.000000000Z", BackfillNewestAt: "2025-10-09T10:00:00.000000000Z", BackfillResumeAt: "2025-10-09T09:00:00.000000000Z", BackfillResumeIDs: []string{"c1"}},
	} {
		opts.SeedConversationIDs = []string{"c-seed"}
		result, err := FetchLiveWithCursor(context.Background(), details, opts)
		if err != nil {
			t.Fatalf("FetchLiveWithCursor seeded: %v", err)
		}
		got := result.Cursor
		if got.At != opts.CursorAfter || got.BackfillNewestAt != opts.BackfillNewestAt || got.BackfillResumeAt != opts.BackfillResumeAt || !reflect.DeepEqual(got.BackfillResumeIDs, opts.BackfillResumeIDs) {
			t.Fatalf("cursor after a seeded run = %+v, want it as loaded: %+v", got, opts)
		}
	}
}

func TestTimestampRawRejectsNonFiniteFloats(t *testing.T) {
	for _, raw := range []string{`"NaN"`, `"Inf"`, `"-Inf"`, `"+Infinity"`, `"1e300"`, `1e300`} {
		if got := timestampRaw(json.RawMessage(raw)); got != "" {
			t.Fatalf("timestampRaw(%s) = %q, want empty", raw, got)
		}
	}
}

func chatGPTDetail(id, text string) string {
	return `{
  "id": "` + id + `",
  "title": "Synthetic",
  "mapping": {
    "node": {
      "id": "node",
      "parent": null,
      "children": [],
      "message": {"author": {"role": "assistant"}, "content": {"parts": ["` + text + `"]}}
    }
  }
}`
}

func boundaryFeed(slot string) fakeFetcher {
	f := fakeFetcher{

		"https://chatgpt.com/backend-api/conversations?offset=0&limit=2&order=updated": []byte(`{"conversations":[{"id":"c1","updated_at":"2026-01-04T00:00:00Z"},` + slot + `]}`),
		"https://chatgpt.com/backend-api/conversations?offset=2&limit=2&order=updated": []byte(`{"conversations":[{"id":"c3","updated_at":"2026-01-02T00:00:00Z"},{"id":"c4","updated_at":"2026-01-01T00:00:00Z"}]}`),
		"https://chatgpt.com/backend-api/conversations?offset=4&limit=2&order=updated": []byte(`{"conversations":[]}`),
	}
	for _, id := range []string{"c1", "c2", "c3", "c4"} {
		f["https://chatgpt.com/backend-api/conversation/"+id] = []byte(`{"id":"` + id + `","mapping":{}}`)
	}
	return f
}

func TestUndatedBoundary(t *testing.T) {
	f := boundaryFeed(`{"id":"c2"}`)
	var cursor LiveCursor
	for i, id := range []string{"c1", "c2", "c3", "c4"} {
		result, err := FetchLiveWithCursor(context.Background(), f, LiveOptions{PageSize: 2, MaxConversations: 1, CursorAfter: cursor.At, BackfillNewestAt: cursor.BackfillNewestAt, BackfillResumeAt: cursor.BackfillResumeAt, BackfillResumeIDs: cursor.BackfillResumeIDs, BackfillUndatedIDs: cursor.BackfillUndatedIDs})
		if err != nil || result.Stopped != nil || result.FetchedConversations != 1 || !strings.Contains(string(result.Payload), id) {
			t.Fatalf("run %d wanted %s, got %s, %v, %v", i, id, result.Payload, err, result.Stopped)
		}
		cursor = result.Cursor
		if (cursor.At != "") != (i == 3) {
			t.Fatalf("run %d cursor %+v", i, cursor)
		}
	}
}

func TestFullPageWithMissingID(t *testing.T) {
	for _, slot := range []string{"null", "{}"} {
		f := boundaryFeed(slot)
		opts := LiveOptions{PageSize: 2, MaxConversations: 5}
		result, err := FetchLiveWithCursor(context.Background(), f, opts)
		if err != nil || result.Stopped != nil || result.FetchedConversations != 3 || result.Cursor.At == "" {
			t.Errorf("%s fetched %d, cursor %+v, %v, %v", slot, result.FetchedConversations, result.Cursor, err, result.Stopped)
		}
		inspection, err := InspectLive(context.Background(), f, opts)
		if err != nil || inspection.CandidateConversations != 3 {
			t.Errorf("%s inspection %+v, %v", slot, inspection, err)
		}
	}
}
