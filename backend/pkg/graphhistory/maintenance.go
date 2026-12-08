package graphhistory

import "context"

// Bounds of one expiry step.
const (
	// DefaultExpireRows is the work of a step that leaves MaxRows at zero.
	DefaultExpireRows = 1000
	// MaxExpireRows is the most work one step does. A request for more gets this much.
	MaxExpireRows = 10_000
)

// Maintenance keeps the history within the size and the age the person chose. The policy is the host's: it decides the
// horizon from the retention setting, watches the size against the cap, paces the steps between the batches of its
// writers and decides when to compact. The implementation does one bounded piece of work per call and says whether
// more is left.
type Maintenance interface {
	// Usage reports how large the history is. It reads the headers of the files and no resource, so it is cheap and may
	// be called as often as the host likes.
	Usage(ctx context.Context) (Usage, error)
	// Expire raises the history start to the horizon of the request and deletes, in one bounded step, some of the history
	// that ended at or before it. The history never starts before its first write, so a horizon earlier than that, which the
	// host asks for while the history is younger than the retention it keeps, moves nothing and deletes nothing. The host
	// calls it again, paced, while the result says More. A call whose horizon is empty, or at or before the history start,
	// continues an unfinished pass and does nothing when none is unfinished. A horizon later than the clock of the history is
	// [ErrInvalid]. A writer that still records at or before the horizon will find its next batch refused, and meets
	// [ErrRelist].
	Expire(ctx context.Context, request ExpireRequest) (ExpireResult, error)
	// Compact rewrites the files to give the space of expired history back to the operating system. It holds writers
	// off for as long as it takes, which grows with the size of the file, and needs free disk space of up to twice the
	// size of the file, so the host calls it only on a person's request. A call that fails or is cancelled leaves the files as
	// they were.
	Compact(ctx context.Context) error
}

// Usage is how large the history is, in bytes.
type Usage struct {
	// FileBytes is the size of the main file on disk.
	FileBytes int64 `json:"fileBytes"`
	// LogBytes is the size of the files that sit beside it, such as a write-ahead log.
	LogBytes int64 `json:"logBytes"`
	// UsedBytes is the part of the main file that holds data. A size cap bounds this figure, because the rest is
	// reused by the next writes.
	UsedBytes int64 `json:"usedBytes"`
	// FreeBytes is the part that held data that expired: later writes reuse it, and only [Maintenance.Compact] gives it
	// back to the operating system.
	FreeBytes int64 `json:"freeBytes"`
	// HistoryStart is the earliest instant the history answers for any environment, and empty while nothing has
	// been recorded. It is never before the first write: a history that was never expired starts at its first write, and not
	// at a horizon that was asked for. The host reads it to choose how much of the oldest history to delete when the history
	// is over its size cap, and a start before the first write would make that delete nothing.
	HistoryStart Instant `json:"historyStart"`
}

// ExpireRequest asks for one step of expiry.
type ExpireRequest struct {
	// Horizon is the instant before which the history may be deleted: what ended at or before it expires. The host
	// asks for the clock minus the retention it keeps, an instant no writer observes at.
	Horizon Instant `json:"horizon"`
	// MaxRows bounds the work of the step: the intervals it deletes and the identities it releases together. Zero
	// takes DefaultExpireRows and a value over MaxExpireRows is lowered to it.
	MaxRows int `json:"maxRows"`
}

// ExpireResult says what one step did.
type ExpireResult struct {
	// HistoryStart is the history start after the step: the horizon asked for when it is later than the start before the
	// step, and that start otherwise. The history never starts before its first write, so a horizon earlier than that does
	// not move it. It is empty while nothing has been recorded.
	HistoryStart Instant `json:"historyStart"`
	// Removed is the number of intervals the step deleted and identities it released.
	Removed int `json:"removed"`
	// More is true when the step stopped at its bound and another call, with the same request, continues the pass.
	More bool `json:"more"`
}
