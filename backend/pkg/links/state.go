package links

import "time"

// Phase says how much of a type the index knows.
type Phase uint8

// The phases of a type, in the order a type passes through them.
const (
	// Cold: the host follows the type, and no list of it has landed. The index knows nothing of it, which is not that it holds no key: a cold type says "not yet known".
	Cold Phase = iota
	// Listing: a list of the type is under way. What an earlier list left is still held, and what this one names is held as it arrives.
	Listing
	// Indexed: a list ended, at the time that ListedAt says, and what the type holds since then is what its source said. A type of updates is kept current by them.
	Indexed
	// Failed: the last list failed, or the source lost its place. What the index holds is the last that was seen, and no resource was closed for it until it is settled (see [Index.Settle]).
	Failed
)

// String names a phase for a log or a test.
func (p Phase) String() string {
	switch p {
	case Cold:
		return "cold"
	case Listing:
		return "listing"
	case Indexed:
		return "indexed"
	case Failed:
		return "failed"
	}
	return "unknown"
}

// TypeState says what the index knows of one type of one connection that bears keys.
type TypeState struct {
	Plugin     string
	Connection string
	Type       string
	Phase      Phase
	// Polled says that the type has no source of updates: it is current as of ListedAt and no later, until it is listed again.
	Polled bool
	// ListedAt is when the last list that ended was made, by the clock of the host, and zero while none has ended.
	ListedAt time.Time
	// Whole says that the last list that ended was exhaustive: what it did not name was not there. A list that the plugin cut names what it saw and closes nothing.
	Whole bool
	// Resources is how many resources of the type the index holds that bear keys.
	Resources int
	// Dropped is how many resources of the type were left out for want of room, since it was last listed: the index is bounded, and what the bound leaves out is counted here.
	Dropped int
}

// Shown says that what the index holds of the type may be read: a list of it ended once. While another is under way, after one that failed and after one that was not whole, it is the last that was
// seen, and [TypeState.Complete] says that it may not be all.
func (s *TypeState) Shown() bool { return !s.ListedAt.IsZero() }

// Complete says that the index holds every resource of the type that bears a key, as its source says it now: the one ground for an answer that nothing is linked, and for an exact count.
func (s *TypeState) Complete() bool { return s.Phase == Indexed && s.Whole && s.Dropped == 0 }

// Stale says that a read of a person should ask for the type to be listed again: it is polled, no list of it is under way, and the last list ended more than MaxAge before now, or
// none has. A type that is kept current by updates is never stale, whatever the time of its last list.
func Stale(state TypeState, now time.Time) bool {
	if !state.Polled || state.Phase == Listing {
		return false
	}
	return state.ListedAt.IsZero() || now.Sub(state.ListedAt) > MaxAge
}

// Resource names a resource that bears keys as the source that follows its type names it: the connection, the type, the scope key of its address (the canonical text of its identity
// dimensions, which is how the history keys a scope) and its name, which is the ID of its address.
type Resource struct {
	Plugin     string
	Connection string
	Type       string
	Scope      string
	Name       string
}

// Key is a key that a resource carries, with its value as the digest of it. A key that the resource refers to has the relationship of the reference; a key that it holds has none.
type Key struct {
	Kind         string
	Digest       Digest
	Relationship string
}

// Hit is a resource that carries a key a lookup asked for: the relationship it refers to the value under, or none if it holds the value.
type Hit struct {
	Resource
	Relationship string
}

// Change says that what the index holds of a connection changed: a key began or ended on one of its resources, or a type of it changed phase (a list landed, or failed). It carries the
// kinds of the keys that changed and no value, no digest and no resource, so that what is told of a change is not what is read.
type Change struct {
	Plugin     string
	Connection string
	Type       string
	// Kinds are the kinds of the keys that began or ended, sorted and each once.
	Kinds []string
	// State says that the phase of the type changed, or that a list of it ended.
	State bool
}
