package graphhistory

import (
	"context"
	"fmt"
)

// Bounds of one expiry step.
const (
	// DefaultExpireRows is the work of a step that leaves MaxRows at zero.
	DefaultExpireRows = 1000
	// MaxExpireRows is the most work one step does. A request for more gets this much.
	MaxExpireRows = 10_000
)

// Bounds of one step of redaction.
const (
	// DefaultRedactVersions is the work of a step that leaves MaxVersions at zero.
	DefaultRedactVersions = 1000
	// MaxRedactVersions is the most work one step does. A request for more gets this much.
	MaxRedactVersions = 10_000
)

// Maintenance keeps the history within the size and the age the person chose, and removes the details of a population
// when the host asks. The policy is the host's: it decides the horizon from the retention setting, watches the size
// against the cap, paces the steps between the batches of its writers, decides when to remove details and when to compact.
// The implementation does one bounded piece of work per call and says whether more is left.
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
	// Redact removes the details of one population that were recorded before an instant, in one bounded step. The details of a
	// version are its labels, the keys of its withheld labels and its attributes. The step removes them from the versions
	// of the population's resources that began before the Before of the pass, at most MaxVersions of them, and says
	// whether more are left. The host calls it again, paced, while the result says More, with the Before that the result named.
	// A pass is the calls that share a population and a Before: a call with another of either begins another pass, and what an
	// earlier pass removed stays removed. A call that fails or is cancelled has removed what its finished steps removed, each
	// step being whole versions, and the next call goes on. A pass that is repeated after it ended removes nothing and says
	// so, and a history that has recorded nothing has nothing to remove: the result is empty and More is false.
	//
	// The first call of a pass may leave Before empty, which asks for everything written so far: the implementation takes the
	// instant itself, from its own clock and never earlier than the stamp of any frame it has given the population, so that every
	// version that exists when it takes it began before it, whatever the clock of the host says and whatever a step of a clock
	// did. It says which instant it took in the result, the host keeps it, and every later call of the pass carries it: a call
	// that is cancelled before it answers has told the host no instant, and the host asks again with Before empty, which is a pass
	// with a later instant that removes what the first did and no more than the versions that began since.
	//
	// A host that names Before on the first call, as it does when the details of the population were recorded again after a person
	// was asked, names an instant it took from [Sink.Clock] when it met them, so that nothing recorded since is removed.
	//
	// It removes details and nothing else. What stays, of every version it reaches and of every one it leaves, is the identity of
	// the resource, its incarnation, the start and the end of the version and why it ended, the source revision and the times the
	// version keeps as evidence, every relationship of the resource and the coverage of the population: no version, interval,
	// relationship or coverage is deleted, merged or moved, so the history still says that the resource changed, and when. A
	// read returns a version that lost its details as it returns one that never had any, and no read tells the two apart: an
	// implementation cannot say afterwards whether a version ever had details, so the host keeps its own record of what it
	// asked to remove. The bytes of removed details may remain in the files, in the pages that held them and in the log beside
	// them, until [Maintenance.Compact] rewrites the files: a removal is final to a reader at once, and in the files only after a
	// compaction.
	//
	// A step is one write that the writers of the history wait for, so recording waits for at most one step and never for a
	// pass, and a step does at most MaxVersions of work. A version that a writer begins before Before while a pass runs may
	// or may not lose its details, as the pass has or has not reached it, so a host that cannot accept that stops sending
	// details of the population before its first call, and flushes what the sink holds: Before is
	// exclusive, and a frame queued in the very microsecond that Before names begins at Before, which the pass does not touch.
	//
	// A call is [ErrInvalid], and changes nothing, for a request that breaks [RedactRequest.Validate] and for a Before that is
	// later than the clock of the history. It is [ErrNotFound] for a population whose environment the history does not hold,
	// [ErrLimit] when the disk cannot take the step, [ErrUnavailable] and [ErrClosed] as every call is, and the error of the
	// context when the context ends.
	Redact(ctx context.Context, request RedactRequest) (RedactResult, error)
	// Compact rewrites the files to give the space of expired history back to the operating system. It holds writers
	// off for as long as it takes, which grows with the size of the file, and needs free disk space of up to twice the
	// size of the file, so the host calls it only on a person's request. It is also what removes from the files the bytes of
	// the details that [Maintenance.Redact] removed. A call that fails or is cancelled leaves the files as they were.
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

// RedactRequest asks for one step of the removal of details.
type RedactRequest struct {
	// Population names the resources whose versions are reached: the environment, the resource type and a scope key. As in
	// every population, an empty scope means every scope of the type. A resource of another type, scope or environment is not
	// touched.
	Population Population `json:"population"`
	// Before is the instant at which the host stopped sending details of the population: a version that began before it
	// loses its details, and one that began at or after it is never touched, whenever it was written. A version that is still
	// current and began before it loses them too, and a later frame of the same content without details opens no new version,
	// so that stopping the details first leaves no churn. A version that ended at or before the history start is left to
	// [Maintenance.Expire] and is not counted. It is empty only on the first call of a pass that asks for everything written
	// so far (see [Maintenance.Redact]); otherwise it is never later than the clock of the history: a pass vouches for
	// instants that have passed. The calls of one pass carry the same Before.
	Before Instant `json:"before"`
	// MaxVersions bounds the work of the step: the versions it removes details from. Zero takes DefaultRedactVersions and a
	// value over MaxRedactVersions is lowered to it. The calls of one pass may differ in it.
	MaxVersions int `json:"maxVersions"`
}

// Validate refuses a request that no implementation can serve: a population that is not valid (see [Population.Validate]),
// a Before that is not empty and not in canonical form (see [Instant]) or not positive, and a negative MaxVersions. A Before
// that is later than the clock of the history is for the implementation to refuse, as it alone knows that clock.
func (r RedactRequest) Validate() error {
	if err := r.Population.Validate(); err != nil {
		return err
	}
	if r.Before != "" {
		before, err := r.Before.Micros()
		if err != nil {
			return err
		}
		if before <= 0 {
			return fmt.Errorf("%w: a removal of details needs an instant before which to remove them, or none to remove all that is written", ErrInvalid)
		}
	}
	if r.MaxVersions < 0 {
		return fmt.Errorf("%w: the most versions a step removes details from is not negative", ErrInvalid)
	}
	return nil
}

// RedactResult says what one step did.
type RedactResult struct {
	// Removed is the number of versions the step removed details from. A version that held none is no work and is not
	// counted, so the sum over a pass is the number of versions that lost their details, and the sum over a pass that is repeated
	// is zero.
	Removed int `json:"removed"`
	// More is true when the pass is unfinished: the step stopped at its bound before it had dealt with every version that the
	// request reaches, and another call with the same request goes on. A step may say More after it removed fewer than
	// MaxVersions, none included, when it stopped at a bound of its own, so a host never takes a Removed of zero for the end
	// of a pass: it calls again until More is false.
	More bool `json:"more"`
	// Before is the instant the pass uses: the request's when it named one, and the instant the implementation took when it
	// did not. It is never empty. The host keeps it and sends it with every later call of the pass.
	Before Instant `json:"before"`
}
