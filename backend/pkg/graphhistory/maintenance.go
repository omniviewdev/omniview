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

// Bounds of one step of clearing an environment.
const (
	// DefaultClearRows is the work of a step that leaves MaxRows at zero.
	DefaultClearRows = 1000
	// MaxClearRows is the most work one step does. A request for more gets this much.
	MaxClearRows = 10_000
)

// Maintenance keeps the history within the size and the age the person chose, removes the details of a population when the host
// asks, and removes everything of an environment when the person chooses to clear it. The policy of age is the host's: it decides the
// horizon from the retention setting, paces the steps between the batches of its writers, decides when to remove details, when to clear and
// when to compact. The policy of size is the history's own, one environment at a time: the host gives it the size the person allows each environment (see
// [Maintenance.SetCap]), and it applies the cap by itself, for that environment alone. The host measures no size and asks [Maintenance.Expire] for a horizon by age
// only, so no environment loses history to the size of another. The implementation does one bounded piece of work per call and says whether more is left.
type Maintenance interface {
	// Usage reports how large the history is as a whole: the size of its files, which the cost of compacting is set against. It reads the headers of the files
	// and no resource, so it is cheap and may be called as often as the host likes. What one environment holds against its cap is [Info.Environments].
	Usage(ctx context.Context) (Usage, error)
	// Expire raises the history start to the horizon of the request and deletes, in one bounded step, some of the history
	// that ended at or before it, including action runs by finish time. An action read does not reach expired runs while
	// a pass still deletes them. The history never starts before its first write, so a horizon earlier than that, which the
	// host asks for while the history is younger than the retention it keeps, moves nothing and deletes nothing. The host
	// calls it again, paced, while the result says More. A call whose horizon is empty, or at or before the history start,
	// continues an unfinished pass and does nothing when none is unfinished. An implementation may finish an unfinished pass
	// before it raises the start to a later horizon, and says More until it has. A horizon later than the clock of the history is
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
	// The attributes of an edge are details of the resource that holds it, as the attributes of a version are: a pass clears the attributes of every edge that the resources of its population held from before Before,
	// an edge that is still current included, and the edge and its interval stay (see [Edge.Attributes]). It is a declared exception to what makes an edge one: after a pass, edges that differed in their attributes
	// alone are edges that are the same but for their intervals, and are not merged however they overlap, so that a read lists each as it listed it, with none of the attributes. A later frame that sends the edge
	// without attributes opens no edge, as a later frame of a version without details opens no version; when edges that were current together read as one after a pass, a frame that stops sending it ends them all.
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
	// Clear removes everything the history recorded of one environment, in bounded steps: the versions of its resources with their
	// labels and attributes, the identities of the resources, their relationships and correlation keys, the coverage of its
	// populations, and its action runs with all their links. For action runs the cutoff uses when the sink recorded the
	// run, not its finish time. It is the operation behind a person's choice to clear what was recorded for a connection,
	// and it deletes for good:
	// nothing that only reads the history can reach it. The environment stays. The handle the host keeps for it is as valid after a
	// pass as before it, and what the host records into it next is the first of a history that begins then, as in an environment that was
	// just made. Another environment is never touched, and nor is anything the host keeps of its own.
	//
	// A pass is the calls that share an environment and a Before. The host calls again, paced, while the result says More, with the
	// Before that the result named. The first call of a pass may leave Before empty, which asks for everything written so far: the
	// implementation takes the instant itself, from its own clock and never earlier than the stamp of any frame it has given, so that
	// every version that exists when it takes it began before it, whatever the clock of the host says and whatever a step of a clock did
	// (see [Sink.Clock]). This fence is also strictly later than every action recording stamp in the environment. The host keeps the returned
	// instant, so a pass cut by a restart goes on with the same one. If a call was cancelled before reporting its instant, Before empty
	// resumes a pending pass or takes a new fence if none is pending. An explicit fence for a new pass must also be strictly later than the
	// environment's latest durable action recording stamp; a fence at or before that stamp is [ErrInvalid] and changes nothing.
	// A pass removes what began before Before (or, for action runs, what was recorded before Before), not what began or was
	// recorded at or after it. A host that stops its writers of the environment and
	// flushes what the sink holds before the first call clears all that was recorded, and what a writer sends later is recorded as the
	// first of the history that the environment has from Before on. A call whose Before is not the one of the unfinished pass begins another
	// pass, and what the earlier one removed stays removed. A pass that is repeated after it ended removes nothing and says so.
	//
	// What a reader sees. From the moment a pass has begun until the call that says More is false has returned, or a call that abandons the pass
	// has, no read answers from the environment: it reads as an environment that the history does not hold, so that a read that names it is
	// [ErrNotFound] and no read that names none, no catalog and no coverage counts anything of it, and [Info] lists neither its horizon nor what it holds against its cap. No answer shows a part of what the pass has
	// removed and a part of what it has not. After the last call the environment is held again and holds nothing recorded before Before: the
	// history of the environment starts at Before, which its horizon (see [Info]) says from then on, and a read that reaches before it says so as
	// a read before the start of the history does.
	//
	// A step is one write that the writers of the history wait for, so recording waits for at most one step and never for a pass, and a step does
	// at most MaxRows of work. A call that fails or is cancelled has removed what its finished steps removed, each step being whole rows, and the next
	// call of the pass goes on. The bytes of what was removed may remain in the files, in the pages that held them and in the log beside them, until
	// [Maintenance.Compact] rewrites the files: a removal is final to a reader at once, and in the files only after a compaction.
	//
	// Abandoning. A host whose person stopped a clearing that could not go on calls once more with Abandon set, and the Before of the pass, or none
	// for whichever pass of the environment is unfinished. The call takes no step: it ends the pass. From the moment it has returned the
	// environment is held again, and what the pass removed stays removed and what it had not removed is there, so that a read shows what remains;
	// the history of the environment starts no later than it did, because what remains from before is still read. It follows that a step of a
	// pass leaves a history that can be read, which is why a step removes a relationship before the versions of the resources at its ends: nothing
	// that remains refers to what a step removed. A pass that is begun again is a pass of its own. A call that abandons a pass that is not under
	// way, because none began, it ended, or its Before is another one, changes nothing and is no error: it says Removed zero and More false.
	//
	// A call is [ErrInvalid], and changes nothing, for a request that breaks [ClearRequest.Validate] and for a Before that is later than the clock of
	// the history. It is [ErrNotFound] for an environment the history does not hold, which has nothing left to clear. It is [ErrLimit] when the disk
	// cannot take the step, [ErrUnavailable] and [ErrClosed] as every call is, and the error of the context when the context ends.
	Clear(ctx context.Context, request ClearRequest) (ClearResult, error)
	// SetCap sets the most that the history of one environment may hold, or removes the cap when the request says zero. The cap is kept with the
	// history, as the horizon is, until it is changed, and survives [Sink.Close] and the opening of the history again; an environment has none until one is set. The environment must be one the history holds:
	// [ErrNotFound] otherwise, and [ErrInvalid] for a request that breaks [CapRequest.Validate], both before anything changes.
	//
	// What the history does at the cap, which it does by itself and never by a call of the host: when a commit leaves an environment holding more than
	// its cap, by the measure of [EnvironmentUsage.UsedBytes], the oldest history of that environment expires first, in bounded steps, until it holds
	// no more than the cap or holds nothing that may expire, and it stops at the first step that leaves it within the cap, so that what is left is the
	// newest history that fits. A write is never refused, held back or dropped for the cap: the frame that took the
	// environment over it is committed as any other, and its changes are what the oldest of the history gives way to. Only history expires, as [Maintenance.Expire]
	// expires it: what ended at or before the horizon that the pass takes, which is raised for the environment before anything is deleted, so that a
	// read never sees a half-expired past and a read that reaches before the new start says so ([Coverage.BeforeHistoryStart]). The live state of
	// the environment is never deleted for its cap: its live versions, its relationships and keys that are current, and the coverage of its populations. An
	// environment whose live state alone is more than its cap stays over it, and says so with [EnvironmentUsage.OverCap]. Another environment is never
	// touched, whatever it holds, by a cap: the one thing that expires every environment together is the horizon that the host asks [Maintenance.Expire] for, by age
	// alone. A call that sets a cap below what the environment holds begins the expiry at once, as a commit would. An expiry that a cap
	// made is told as [EventCommitted] tells it, with Overflow naming the environment, and says the instant it took effect in At.
	SetCap(ctx context.Context, request CapRequest) error
	// Compact rewrites the files to give the space of expired history back to the operating system. It holds writers
	// off for as long as it takes, which grows with the size of the file, and needs free disk space of up to twice the
	// size of the file, so the host calls it only on a person's request. It is also what removes from the files the bytes of the details
	// that [Maintenance.Redact] removed and of the environments that [Maintenance.Clear] cleared. A rewrite that fails
	// or is cancelled leaves that file as it was. If more than one file is rewritten, a completed rewrite is not rolled
	// back when a later rewrite fails. Compaction never changes the retained history.
	Compact(ctx context.Context) error
}

// Usage is how large the history is, in bytes.
type Usage struct {
	// FileBytes is the size of the main file on disk.
	FileBytes int64 `json:"fileBytes"`
	// LogBytes is the size of the files that sit beside it, such as a write-ahead log.
	LogBytes int64 `json:"logBytes"`
	// UsedBytes is the part of the main file that holds data: the rest is reused by the next writes. It is not [EnvironmentUsage.UsedBytes], the measure of
	// one environment that its cap bounds.
	UsedBytes int64 `json:"usedBytes"`
	// FreeBytes is the part that held data that expired: later writes reuse it, and only [Maintenance.Compact] gives it
	// back to the operating system.
	FreeBytes int64 `json:"freeBytes"`
	// HistoryStart is the earliest instant the history answers for any environment, and empty while nothing has
	// been recorded. It is never before the first write: a history that was never expired starts at its first write, and not
	// at a horizon that was asked for. The host reads it before a pass of expiry, to tell the windows whether the pass moved it.
	HistoryStart Instant `json:"historyStart"`
}

// ExpireRequest asks for one step of expiry.
type ExpireRequest struct {
	// Horizon is the instant before which the history may be deleted: what ended at or before it expires. The host
	// asks for the clock minus the retention it keeps, an instant no writer observes at.
	Horizon Instant `json:"horizon"`
	// MaxRows bounds the work of the step: the intervals and action runs it deletes and the identities it releases
	// together. Zero takes DefaultExpireRows and a value over MaxExpireRows is lowered to it.
	MaxRows int `json:"maxRows"`
}

// ExpireResult says what one step did.
type ExpireResult struct {
	// HistoryStart is the history start after the step: the horizon asked for when it is later than the start before the
	// step, and that start otherwise. A pass of an earlier horizon that is unfinished is finished first: its steps leave
	// the start where it is, and a step after its end moves it. The history never starts before its first write, so a
	// horizon earlier than that does not move it. It is empty while nothing has been recorded.
	HistoryStart Instant `json:"historyStart"`
	// Removed is the number of intervals and action runs the step deleted and identities it released.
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
	// MaxVersions bounds the work of the step. Each version or edge that loses details costs one unit; only versions
	// contribute to [RedactResult.Removed]. Zero takes DefaultRedactVersions and a value over MaxRedactVersions is
	// lowered to it. The calls of one pass may differ in it.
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
	// counted, so the sum over a pass is the number of versions that lost their details. A step that clears only
	// edge attributes, or one that repeats a completed pass, reports zero.
	Removed int `json:"removed"`
	// Edges counts edge intervals whose attributes this step removed. The host
	// refreshes observers even when no resource version changed. Removed + Edges
	// is at most the step's effective MaxVersions.
	Edges int `json:"edges,omitempty"`
	// More is true when the pass is unfinished: the step stopped at its bound before it had dealt with every version or edge the
	// request reaches, and another call with the same request goes on. A step may say More after it removed fewer than
	// MaxVersions, none included, when it stopped at a bound of its own, so a host never takes a Removed of zero for the end
	// of a pass: it calls again until More is false.
	More bool `json:"more"`
	// Before is the instant the pass uses: the request's when it named one, and the instant the implementation took when it
	// did not. It is never empty. The host keeps it and sends it with every later call of the pass.
	Before Instant `json:"before"`
}

// ClearRequest asks for one step of the clearing of an environment.
type ClearRequest struct {
	// Environment is the history to clear: the handle that [Sink.EnsureEnvironment] returned for it.
	Environment Environment `json:"environment"`
	// Before is the cutoff in the history's clock. What began before it is removed, and what began at or after it is never touched.
	// For an action run, use when the sink recorded it instead. Empty resumes a pending pass or starts one for everything written so far.
	// An explicit Before is never later than the clock of the history. See [Maintenance.Clear] for the bounds of a new fence.
	Before Instant `json:"before"`
	// MaxRows bounds the work of the step: the versions, relationship intervals, key intervals, coverage intervals, identities and action
	// runs it deletes together. Zero takes DefaultClearRows and a value over MaxClearRows is lowered to it. Calls of one pass may differ in it.
	MaxRows int `json:"maxRows"`
	// Abandon asks for the end of the unfinished pass of the environment, and for no step (see [Maintenance.Clear]): the pass whose Before the request
	// names, or whichever is unfinished when Before is empty. MaxRows is ignored.
	Abandon bool `json:"abandon"`
}

// Validate refuses a request that no implementation can serve: an environment that is empty or not valid text, a Before that is not empty and
// not in canonical form (see [Instant]) or not positive, and, unless it abandons a pass, a negative MaxRows. A Before that is later than the clock
// of the history is for the implementation to refuse, as it alone knows that clock.
func (r ClearRequest) Validate() error {
	if r.Environment == "" || !ValidText(string(r.Environment)) {
		return fmt.Errorf("%w: clearing a history needs the environment that holds it", ErrInvalid)
	}
	if r.Before != "" {
		before, err := r.Before.Micros()
		if err != nil {
			return err
		}
		if before <= 0 {
			return fmt.Errorf("%w: clearing a history needs an instant before which to clear it, or none to clear all that is written", ErrInvalid)
		}
	}
	if !r.Abandon && r.MaxRows < 0 {
		return fmt.Errorf("%w: the most rows a step clears is not negative", ErrInvalid)
	}
	return nil
}

// ClearResult says what one step did.
type ClearResult struct {
	// Removed is the number of rows the step deleted, of the kinds MaxRows counts. A step may remove none and still say More: it stopped at a
	// bound of its own, so a host never takes a Removed of zero for the end of a pass: it calls again until More is false.
	Removed int `json:"removed"`
	// More is true when the pass is unfinished: the step stopped at its bound before it had dealt with everything the request reaches, and another
	// call with the same request goes on. It is false when nothing is left, so that the next call with the same Before removes nothing and says
	// false again.
	More bool `json:"more"`
	// Before is the instant the pass uses: the request's when it named one, and the instant the implementation took when it did not. It is never
	// empty, but in the answer to a call that abandons a pass when none was under way: it is then the instant of the pass that ended, and empty when
	// there was none. The host keeps it and sends it with every later call of the pass.
	Before Instant `json:"before"`
}
