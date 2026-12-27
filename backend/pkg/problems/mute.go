package problems

import (
	"crypto/sha256"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// A snooze of a cause hides with it what was under it when the person was asked and is as it was then: one entry, which
// holds of each of those problems the words and the severity that it was hidden at, and the causes that any of them had.
// One that says another thing, gets worse or gets a cause that it did not have is hidden no more. One that came under the
// cause later was never hidden. It all ends when the snooze of the cause does, and also when the cause is seen to be
// well, or is not among what its source says though the source read what would say it: it is deleted, its check is off, or
// it went while the application was closed. What is still open then is so for a reason of its own. A connection that stops,
// one whose plugin is not there to check it, and one that read the cause's type in part prove nothing and free nothing.
// After a restart nothing is hidden with a cause until that is listed again.

// MaxMuted is the most problems that one snooze of a cause hides with it: past that it hides the cause alone.
const MaxMuted = 1000

// maxMutedInAll bounds what all snoozes hide with their causes: past it the oldest of those snoozes goes.
const maxMutedInAll = 10 * MaxMuted

// short is a short hash of the words of a problem, or of what names a cause.
type short [6]byte

// coverKey is a short hash of what names a record: what is written of one that is hidden with its cause.
type coverKey [9]byte

// muted is what is held of one problem that is hidden with its cause.
type muted struct {
	words short
	rank  int
	// causes are the places in the causes of the snooze of those that the problem had.
	causes []int
	// of is the record, once it has been in the list in this run.
	of identity
}

func shortOf(text string) short {
	sum := sha256.Sum256([]byte(text))
	return short(sum[:])
}

func coverOf(id identity) coverKey {
	sum := sha256.Sum256([]byte(id.name()))
	return coverKey(sum[:])
}

// wordsOf is what a problem that is hidden with its cause is held to: its sentence, or what its tie says stands for it.
// Not its evidence, which moves with a count while the problem is the same.
func wordsOf(record *Record) short {
	if tie := record.Tie; tie != nil && tie.Timed != "" {
		return shortOf("tie\x00" + tie.Timed)
	}
	return shortOf(record.Title)
}

func causeMark(c *cause) short {
	if c.isThing() {
		return shortOf("thing\x00" + c.thing.Plugin + "\x00" + c.thing.Connection + "\x00" + c.thing.Key)
	}
	return shortOf(c.record.name())
}

// worse says that a severity is past the one that a snooze was taken at, which ends it.
func worse(now severity.Severity, rank int) bool { return rank > 0 && now.Rank() > rank }

// mutedBy is the cause whose snooze hides a record with it now: not one that has not been listed since it was read from
// the settings. mu is held.
func (r *Registry) mutedBy(id identity) (identity, bool) {
	cause, ok := r.coveredBy(id)
	return cause, ok && !r.snoozes[cause].unseen
}

// coveredBy is the cause whose snooze holds a record. mu is held.
func (r *Registry) coveredBy(id identity) (identity, bool) {
	if len(r.covered) == 0 {
		return identity{}, false //nolint:exhaustruct // Of no record.
	}
	cause, ok := r.covered[coverOf(id)]
	return cause, ok
}

// causesOf are the sure causes of each of the records, as the links say them.
func causesOf(sets []*linkSet, records map[identity]coverKey) map[identity][]short {
	out := map[identity][]short{}
	for _, set := range sets {
		for i := range set.links {
			link := &set.links[i]
			if _, ok := records[link.to]; ok && !link.weak && !link.part {
				out[link.to] = append(out[link.to], causeMark(link.from))
			}
		}
	}
	return out
}

// cover has a snooze hide with its cause the problems under it, as the person was asked about them when the links were
// asked: none where they are too many, and not one that says another thing, is of another severity or has another cause
// by now. mu is held.
func (r *Registry) cover(cause identity, held *snooze, under []*Record, asked []*linkSet) {
	if len(under) == 0 || len(under) > MaxMuted {
		return
	}
	keys := make(map[identity]coverKey, len(under))
	for _, one := range under {
		id := identity{one.Source, one.Key}
		if it := r.sources[id.source][id.key]; it != nil && it.shown != nil && it.shown.Title == one.Title && it.shown.Severity == one.Severity {
			keys[id] = coverOf(id)
		}
	}
	then, now := causesOf(asked, keys), causesOf(r.linked, keys)
	held.under = make(map[coverKey]muted, len(keys))
	if it := r.sources[cause.source][cause.key]; it != nil && it.shown != nil {
		held.causeType, held.causeCheck = it.shown.Labels[typeLabel], it.shown.Labels[checkLabel]
	}
	for id, key := range keys {
		if slices.ContainsFunc(now[id], func(mark short) bool { return !slices.Contains(then[id], mark) }) {
			continue
		}
		one := muted{words: r.sources[id.source][id.key].marks.words, rank: r.sources[id.source][id.key].shown.Severity.Rank(), causes: nil, of: id}
		for _, mark := range then[id] {
			at := slices.Index(held.causes, mark)
			if at < 0 {
				at, held.causes = len(held.causes), append(held.causes, mark)
			}
			one.causes = append(one.causes, at)
		}
		held.under[key] = one
		r.covered[key] = cause
		r.moved[id] = true
	}
}

// stir has what a snooze holds presented anew. It was on no screen as rows that a cause could have to leave in place.
// mu is held.
func (r *Registry) stir(cause identity) {
	for _, one := range r.snoozes[cause].under {
		if one.of.key != "" {
			r.moved[one.of], r.unmuted[one.of] = true, true
		}
	}
}

// freeUnder ends what the snooze of a cause hides with it, and keeps the snooze of the cause itself. mu is held.
func (r *Registry) freeUnder(cause identity) {
	held := r.snoozes[cause]
	if len(held.under) == 0 {
		return
	}
	r.stir(cause)
	for key := range held.under {
		if r.covered[key] == cause {
			delete(r.covered, key)
		}
	}
	held.under, held.causes, held.causeType, held.causeCheck, held.unseen = nil, nil, "", "", false
	r.snoozes[cause] = held
	r.unsaved = true
}

// drop ends the snooze of one record, and of what was hidden with it. mu is held.
func (r *Registry) drop(id identity) {
	held, ok := r.snoozes[id]
	if !ok {
		return
	}
	delete(r.snoozes, id)
	r.moved[id] = true
	if len(held.under) == 0 {
		return
	}
	// A group that comes back whole was on no screen: each of it may fold under the cause as before.
	r.unmuted[id] = true
	for key, one := range held.under {
		if r.covered[key] != id {
			continue
		}
		delete(r.covered, key)
		if one.of.key != "" {
			r.moved[one.of], r.unmuted[one.of] = true, true
		}
	}
}

// free takes one problem out of what is hidden with its cause. mu is held.
func (r *Registry) free(id identity, cause identity, key coverKey) {
	delete(r.covered, key)
	delete(r.snoozes[cause].under, key)
	r.moved[id] = true
}

// heard is what a record that is published ends of what hides it with a cause, and says whether it ended that. mu is
// held.
func (r *Registry) heard(id identity, now severity.Severity, words short) bool {
	cause, ok := r.coveredBy(id)
	if !ok {
		return false
	}
	key := coverOf(id)
	one := r.snoozes[cause].under[key]
	if one.words != words || worse(now, one.rank) {
		r.free(id, cause, key)
		return true
	}
	one.of = id
	r.snoozes[cause].under[key] = one
	return false
}

// causedAnew ends the hiding of the problems that a link of the revision at gives a cause that none of those hidden
// with theirs had: what is new is not hidden. An owner is no cause. It says whether it ended any. mu is held.
func (r *Registry) causedAnew(links []heldLink, at uint64) bool {
	if len(r.covered) == 0 {
		return false
	}
	ended := false
	for i := range links {
		link := &links[i]
		if link.since != at || link.weak || link.part {
			continue
		}
		cause, ok := r.coveredBy(link.to)
		if !ok {
			continue
		}
		key, mark := coverOf(link.to), causeMark(link.from)
		held := r.snoozes[cause]
		if !slices.ContainsFunc(held.under[key].causes, func(n int) bool { return held.causes[n] == mark }) {
			r.free(link.to, cause, key)
			ended = true
		}
	}
	return ended
}

// MutedWith is how many problems of the list the snooze of a record hides with it.
func (r *Registry) MutedWith(source Source, key string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	listed := 0
	for _, one := range r.snoozes[identity{source, key}].under {
		if r.sources[one.of.source][one.of.key] != nil {
			listed++
		}
	}
	return listed
}

// lasts says that the end a is later than the end b: the zero time is of one that no time ends.
func lasts(a, b time.Time) bool { return !b.IsZero() && (a.IsZero() || a.After(b)) }

func encodeShort(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// encodeMuted writes what a snooze hides with its cause into its entry.
func encodeMuted(held *snooze, entry map[string]any) {
	if len(held.under) == 0 {
		return
	}
	causes := make([]any, len(held.causes))
	for i := range held.causes {
		causes[i] = encodeShort(held.causes[i][:])
	}
	under := make(map[string]any, len(held.under))
	for key, one := range held.under {
		var written strings.Builder
		written.WriteString(strconv.Itoa(one.rank))
		written.WriteByte('.')
		written.WriteString(encodeShort(one.words[:]))
		for _, at := range one.causes {
			written.WriteByte('.')
			written.WriteString(strconv.Itoa(at))
		}
		under[encodeShort(key[:])] = written.String()
	}
	entry["causes"], entry["under"] = causes, under
	entry["type"], entry["check"] = held.causeType, held.causeCheck
}

// decodeInto reads exactly the bytes of one hash.
func decodeInto(to []byte, text string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(text)
	return err == nil && copy(to, decoded) == len(to) && len(decoded) == len(to)
}

// decodeMuted reads what [encodeMuted] wrote: one that cannot be read is hidden no more.
func decodeMuted(held *snooze, entry map[string]any) {
	under, _ := entry["under"].(map[string]any)
	if len(under) == 0 || len(under) > MaxMuted {
		return
	}
	causes, _ := entry["causes"].([]any)
	held.causes = make([]short, len(causes))
	for i, raw := range causes {
		text, _ := raw.(string)
		// One that cannot be read is no cause that a problem has: what it hid for it shows at its next link.
		decodeInto(held.causes[i][:], text)
	}
	held.causeType, _ = entry["type"].(string)
	held.causeCheck, _ = entry["check"].(string)
	held.under = make(map[coverKey]muted, len(under))
	for name, raw := range under {
		text, _ := raw.(string)
		parts := strings.Split(text, ".")
		var key coverKey
		var one muted
		rank, err := strconv.Atoi(parts[0])
		if err != nil || len(parts) < 2 || !decodeInto(key[:], name) || !decodeInto(one.words[:], parts[1]) {
			continue
		}
		one.rank = rank
		for _, part := range parts[2:] {
			if at, unread := strconv.Atoi(part); unread == nil && at >= 0 && at < len(held.causes) {
				one.causes = append(one.causes, at)
			}
		}
		held.under[key] = one
	}
}
