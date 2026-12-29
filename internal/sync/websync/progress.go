package websync

import "slices"

// Item is a conversation as a provider's list shows it. UpdatedAt is timefmt.FormatUTC text, which
// sorts in time order, or empty when the list has no time.
type Item struct {
	ID        string
	UpdatedAt string
}

// Progress is how far live sync has got through a provider's list, which is newest first.
//
// Every conversation updated at or before CursorAt has been fetched. A run that stops at its
// limit leaves older ones above the cursor, so it also records what it did fetch: everything
// updated after BackfillResumeAt, up to and including BackfillNewestAt, and of those updated at
// exactly BackfillResumeAt the ones in BackfillResumeIDs. The next run continues there.
type Progress struct {
	CursorAt           string
	BackfillNewestAt   string
	BackfillResumeAt   string
	BackfillResumeIDs  []string
	BackfillUndatedIDs []string
}

// Started reports whether an earlier run has recorded anything.
func (p Progress) Started() bool {
	return p.CursorAt != "" || p.BackfillNewestAt != "" || p.BackfillResumeAt != "" || len(p.BackfillResumeIDs) > 0 || len(p.BackfillUndatedIDs) > 0
}

// Reached reports whether an item is at or before the cursor, so the rest of the list is too.
func (p Progress) Reached(item Item) bool {
	return item.UpdatedAt != "" && item.UpdatedAt <= p.CursorAt
}

// Fetched reports whether an earlier run that stopped at its limit fetched this version of an item.
func (p Progress) Fetched(item Item) bool {
	if item.UpdatedAt == "" {
		return slices.Contains(p.BackfillUndatedIDs, item.ID)
	}
	if p.BackfillResumeAt == "" {
		return false
	}
	if item.UpdatedAt == p.BackfillResumeAt {
		return slices.Contains(p.BackfillResumeIDs, item.ID)
	}
	return item.UpdatedAt > p.BackfillResumeAt && item.UpdatedAt <= p.BackfillNewestAt
}

// Finish is the progress after a run that got to the cursor or to the end of the list.
func (p Progress) Finish(fetched []Item) Progress {
	return Progress{CursorAt: max(p.CursorAt, p.BackfillNewestAt, Newest(fetched))}
}

// Stop is the progress after a run that hit its limit and left items unfetched.
func (p Progress) Stop(fetched, left []Item) Progress {
	next := Progress{
		CursorAt:         p.CursorAt,
		BackfillNewestAt: max(p.BackfillNewestAt, Newest(fetched)),
		BackfillResumeAt: Newest(left),
	}
	// An undated item says nothing about dated entries on the next page.
	// With no dated item left in view, stop at the oldest dated fetch.
	if next.BackfillResumeAt == "" {
		for _, item := range fetched {
			if item.UpdatedAt != "" && (next.BackfillResumeAt == "" || item.UpdatedAt < next.BackfillResumeAt) {
				next.BackfillResumeAt = item.UpdatedAt
			}
		}
		if next.BackfillResumeAt == "" {
			next.BackfillResumeAt = p.BackfillResumeAt
		}
	}
	next.BackfillUndatedIDs = slices.Clone(p.BackfillUndatedIDs)
	if next.BackfillResumeAt == p.BackfillResumeAt {
		next.BackfillResumeIDs = slices.Clone(p.BackfillResumeIDs)
	}
	for _, item := range fetched {
		switch item.UpdatedAt {
		case "":
			next.BackfillUndatedIDs = append(next.BackfillUndatedIDs, item.ID)
		case next.BackfillResumeAt:
			next.BackfillResumeIDs = append(next.BackfillResumeIDs, item.ID)
		}
	}
	return next
}

// Newest is the latest update time among items, or empty when none has one.
func Newest(items []Item) string {
	at := ""
	for _, item := range items {
		at = max(at, item.UpdatedAt)
	}
	return at
}
