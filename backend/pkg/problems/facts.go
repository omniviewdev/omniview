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
	// said is what the source last published, within its bounds, and saidAt when that changed.
	said   Record
	saidAt time.Time
	// first is when the record was first seen, and count how often it has opened. Neither ever goes back.
	first time.Time
	count int
	// coolUntil is when a record that is no longer said leaves. It is zero for one that is said.
	coolUntil time.Time
	// fingerprint is what a snooze holds of the record, of what was published and not of what is kept of it, and raw tells
	// a change of what is not kept.
	fingerprint string
	raw         uint64
	// published is the last publication of its source that said it.
	published uint64
	// shown is what the list last said of it: nil for one that it has said nothing of yet.
	shown *Record
}

// flapping says whether the clears, of which the latest are last, make a record flap at now.
func flapping(clears []time.Time, now time.Time) bool {
	return len(clears) >= flapCycles && now.Sub(clears[len(clears)-flapCycles]) < flapWindow
}

// present is what the list says of a record at now. snoozed is its snooze, or nil.
func present(it *item, clears []time.Time, snoozed *snooze, now time.Time) Record {
	out := it.said
	out.FirstSeen = it.first
	if out.LastSeen.IsZero() {
		out.LastSeen = it.saidAt
	}
	out.Count = it.count
	out.Flapping = flapping(clears, now)
	switch {
	case !it.coolUntil.IsZero():
		out.State = StateResolving
	case out.State == StateOpen && snoozed != nil && snoozed.holds(it.fingerprint, now):
		out.State = StateSnoozed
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

// fingerprint is what a snooze holds of a record: its severity, its sentence and the digest of its evidence.
func fingerprint(record *Record) string {
	held := string(record.Severity) + "\x00" + record.Title + "\x00" + record.EvidenceDigest
	if record.Tie != "" {
		held = "tie\x00" + record.Tie
	}
	sum := sha256.Sum256([]byte(held))
	return hex.EncodeToString(sum[:])
}
