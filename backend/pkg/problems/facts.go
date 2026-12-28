package problems

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"
)

// What the registry holds are facts: what each source published and when, when a record was cleared, and what a person
// snoozed. What the list says of them is computed from them and the time alone, by present.

func compareSources(a, b Source) int {
	return cmp.Or(
		cmp.Compare(a.Name, b.Name), cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection),
		cmp.Compare(a.Window, b.Window),
	)
}

// identity tells one record from every other.
type identity struct {
	source Source
	key    string
}

// item is what is held of one record.
type item struct {
	// said is what the source last published, within its bounds, with when it was first and last seen and how often it
	// has opened as the list counts them, and saidAt when that changed. It is never changed, so that what the list shows
	// is it where nothing but the source says what is shown.
	said   *Record
	saidAt time.Time
	// first is when the record was first seen, and count how often it has opened. Neither ever goes back.
	first time.Time
	count int
	// coolUntil is when a record that is no longer said leaves. It is zero for one that is said.
	coolUntil time.Time
	// opens is how often it has opened since it came into the list, openedAt when it last did, clearedAt when its source
	// last stopped saying it, and open how long it was said before that, all times together.
	opens               int
	openedAt, clearedAt time.Time
	open                time.Duration
	// seenAt is when its source last said it of a connection that was being read. As of the last clear, after is that or
	// the start of a later gap where one lies in between, openUnknown says that a gap lies in the time it was open, and
	// blind that the clear proves nothing.
	seenAt, after      time.Time
	openUnknown, blind bool
	// needsRead is of a check's record that was cleared with a gap before it, and the others are what its clear stands on,
	// as [Registry.Proofs] was told.
	needsRead, fresh  bool
	readAt, clearRead time.Time
	// proof is of a record that cools down, and removals counts those of what it is about as it was last said.
	proof    proof
	removals uint64
	// stoodUnder is what it stood under as it last left the list, for what resolved.
	stoodUnder *stoodUnder
	// marks are what a snooze holds of the record, of what was published and not of what is kept of it, and raw tells a
	// change of what is not kept.
	marks marks
	raw   uint64
	// published is the last publication of its source that said it.
	published uint64
	// born is the revision that the record came into the list with, and deleted says that it was said to be gone and
	// stays for the problems under it.
	born    uint64
	deleted bool
	// shown is what the list last said of it: nil for one that it has said nothing of yet.
	shown *Record
	// stood is the record that was shown longest of those that another wording followed since it opened, stoodFor how
	// long it stood while it was read, and titledAt since when the one that is shown is worded so.
	stood    *Record
	stoodFor time.Duration
	titledAt time.Time
}

// flapping says whether the clears, of which the latest are last, make a record flap at now.
func flapping(clears []time.Time, now time.Time) bool {
	return len(clears) >= flapCycles && now.Sub(clears[len(clears)-flapCycles]) < flapWindow
}

// present is what the list says of a record at now. snoozed is its snooze, or nil, and hidden says that the snooze of
// its cause hides it. What is put away stays so while it clears.
func present(it *item, clears []time.Time, snoozed *snooze, hidden bool, now time.Time) Record {
	out := *it.said
	out.Flapping = flapping(clears, now)
	switch {
	case out.State == StateOpen && (hidden || snoozed != nil && snoozed.holds(it.marks, now)):
		out.State = StateSnoozed
	case !it.coolUntil.IsZero():
		out.State = StateResolving
	}
	return out
}

// lasting is how long a record that is no longer said stays, after so many clears within the window.
func lasting(cycles int) time.Duration {
	out := cooldown
	for range max(cycles-flapCycles+1, 0) {
		out = min(out+out, maxCooldown)
	}
	return out
}

// recent are the clears that still count at now.
func recent(clears []time.Time, now time.Time) []time.Time {
	at := slices.IndexFunc(clears, func(at time.Time) bool { return now.Sub(at) < flapWindow })
	if at < 0 {
		return nil
	}
	return clears[at:]
}

// marks are the fingerprints of a record: of what the yes to a question holds, and of what a snooze with an end and one
// without are held to. words are what one that is hidden with its cause is held to.
type marks struct {
	shown, timed, open string
	words              short
}

// marksOf takes the marks of a record: of its severity, its sentence and the digest of its evidence, and of what its
// tie says in place of those.
func marksOf(record *Record) marks {
	said := fingerprint(string(record.Severity) + "\x00" + record.Title + "\x00" + record.EvidenceDigest)
	out := marks{shown: said, timed: said, open: said, words: wordsOf(record)}
	if tie := record.Tie; tie != nil {
		for _, one := range []struct {
			to   *string
			tied string
		}{{&out.shown, tie.Shown}, {&out.timed, tie.Timed}, {&out.open, tie.Open}} {
			if one.tied != "" {
				*one.to = fingerprint("tie\x00" + one.tied)
			}
		}
	}
	return out
}

func fingerprint(held string) string {
	sum := sha256.Sum256([]byte(held))
	return hex.EncodeToString(sum[:])
}
