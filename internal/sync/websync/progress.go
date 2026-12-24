package websync

// Progress is how far live sync has got through a provider's list, which is newest first.
//
// Every conversation updated at or before CursorAt has been fetched. A run that stops at its
// limit leaves older ones above the cursor, so it also records what it did fetch: everything
// updated after BackfillResumeAt, up to and including BackfillNewestAt. The next run continues
// at BackfillResumeAt. Times are timefmt.FormatUTC text, which sorts in time order.
type Progress struct {
	CursorAt         string
	BackfillNewestAt string
	BackfillResumeAt string
}

// Reached reports whether a list time is at or before the cursor, so the rest of the list is too.
func (p Progress) Reached(at string) bool {
	return at != "" && at <= p.CursorAt
}

// Fetched reports whether an earlier run that stopped at its limit fetched this list time.
func (p Progress) Fetched(at string) bool {
	return at > p.BackfillResumeAt && at <= p.BackfillNewestAt
}

// Finish is the progress after a run that got to the cursor or to the end of the list.
func (p Progress) Finish(newest string) Progress {
	return Progress{CursorAt: max(p.CursorAt, p.BackfillNewestAt, newest)}
}

// Stop is the progress after a run that hit its limit. next is the newest list time it left
// unfetched. Without one there is no place to resume from, so nothing moves.
func (p Progress) Stop(newest, next string) Progress {
	if next == "" {
		return p
	}
	return Progress{
		CursorAt:         p.CursorAt,
		BackfillNewestAt: max(p.BackfillNewestAt, newest),
		BackfillResumeAt: next,
	}
}
