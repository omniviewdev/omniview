package activity

import (
	"slices"
	"time"
)

// tally is how much the state holds, kept with each record that comes, changes or goes, so that a write asks for it and does not count.
// It is of the records that are put into it: whoever changes the state without it sets [Service.tally] to nil, and the next that asks counts all.
type tally struct {
	records map[string]held
	// members are the ones of each batch, by its ID, whether or not the batch is there.
	members map[string]*members

	// open is the weight of what can not go, by its sources, and allOpen that of all.
	open    map[string]int
	allOpen int
	// seen and unseen are what may go, and messages what may go of each source that is a message.
	seen, unseen amount
	messages     map[string]amount
	// oldest is no later than the time of any message that was seen.
	oldest time.Time
}

type members struct {
	ids    []string
	weight int
}

// class is what decides where a record counts.
type class struct {
	// batch is the ID of the batch that it was admitted with, and empty for any other.
	batch, source string
	ended         bool
	rank          int
	message       bool
}

type held struct {
	class
	weight int
	at     time.Time
}

func heldOf(v *storedRecord, weight int) held {
	h := held{class: class{batch: "", source: source(v.Owner), ended: eligible(v.Record), rank: historyRank(v), message: v.Record.Kind == kindMessage}, weight: weight, at: time.Time{}}
	if root := rootOf(v); root != v.Record.ID {
		h.batch = root
	}
	if h.message {
		h.at = orderedActivityTime(v.Record.ID, v.Record.UpdatedAt, v.Record.Revision).at
	}
	return h
}

func newTally(records map[string]storedRecord) *tally {
	t := &tally{
		records: make(map[string]held, len(records)), members: map[string]*members{}, open: map[string]int{}, allOpen: 0,
		seen: amount{0, 0}, unseen: amount{0, 0}, messages: map[string]amount{}, oldest: time.Time{},
	}
	for id, v := range records {
		t.put(id, heldOf(&v, weightOf(&v)))
	}
	return t
}

// weightOf is the weight of a record of the state. One that has none can not be written, and the write says why.
func weightOf(v *storedRecord) int {
	w, err := weigh(v)
	if err != nil {
		return 0
	}
	return w.weight
}

func (t *tally) put(id string, next held) {
	before, had := t.records[id]
	// The members of a batch count as the batch does.
	var ids []string
	if m := t.members[id]; m != nil && (!had || before.class != next.class) {
		ids = m.ids
	}
	t.countAll(ids, -1)
	if had {
		t.count(before, -1)
		t.leave(id, before)
	}
	t.records[id] = next
	t.join(id, next)
	t.count(next, 1)
	t.countAll(ids, 1)
}

func (t *tally) drop(id string) {
	before, had := t.records[id]
	if !had {
		return
	}
	var ids []string
	if m := t.members[id]; m != nil {
		ids = m.ids
	}
	t.countAll(ids, -1)
	t.count(before, -1)
	t.leave(id, before)
	delete(t.records, id)
	t.countAll(ids, 1)
}

func (t *tally) join(id string, h held) {
	if h.batch == "" {
		return
	}
	m := t.members[h.batch]
	if m == nil {
		m = &members{ids: nil, weight: 0}
		t.members[h.batch] = m
	}
	m.ids = append(m.ids, id)
	m.weight += h.weight
}

func (t *tally) leave(id string, h held) {
	m := t.members[h.batch]
	if h.batch == "" || m == nil {
		return
	}
	i := slices.Index(m.ids, id)
	m.ids[i] = m.ids[len(m.ids)-1]
	m.ids = m.ids[:len(m.ids)-1]
	m.weight -= h.weight
	if len(m.ids) == 0 {
		delete(t.members, h.batch)
	}
}

func (t *tally) countAll(ids []string, by int) {
	for _, id := range ids {
		t.count(t.records[id], by)
	}
}

// firstOf is what says how a record counts: its batch, if that is there, or itself.
func (t *tally) firstOf(h held) held {
	if h.batch != "" {
		if first, ok := t.records[h.batch]; ok {
			return first
		}
	}
	return h
}

func (t *tally) isOpen(h held) bool { return !h.ended || !t.firstOf(h).ended }

// count adds a record to where it counts, or takes it out of there.
func (t *tally) count(h held, by int) {
	first := t.firstOf(h)
	if !h.ended || !first.ended {
		t.allOpen += by * h.weight
		if t.open[h.source] += by * h.weight; t.open[h.source] == 0 {
			delete(t.open, h.source)
		}
	}
	if !first.ended {
		return
	}
	mine := amount{by, by * h.weight}
	if first.rank >= goesInformation {
		t.unseen = t.unseen.add(mine)
	} else {
		t.seen = t.seen.add(mine)
		if first.message && by > 0 && (t.oldest.IsZero() || first.at.Before(t.oldest)) {
			t.oldest = first.at
		}
	}
	if first.message {
		if t.messages[first.source] = t.messages[first.source].add(mine); t.messages[first.source].records == 0 {
			delete(t.messages, first.source)
		}
	}
}

// unitWeight is that of a record with the members that it has.
func (t *tally) unitWeight(root string) int {
	weight := t.records[root].weight
	if m := t.members[root]; m != nil {
		weight += m.weight
	}
	return weight
}

// fits says that [Service.boundedLocked] would forget nothing.
func (t *tally) fits(at time.Time) bool {
	if !t.unseen.fits(unseenLimit()) || !t.seen.fits(amount{historyLimit, unseenLimit().weight + seenWeight - t.unseen.weight}) {
		return false
	}
	if !t.oldest.IsZero() && at.Sub(t.oldest) > seenAge {
		return false
	}
	for _, held := range t.messages {
		if !held.fits(messagesLimit()) {
			return false
		}
	}
	return true
}

// lookForOldest makes oldest exact, after some of the messages went.
func (t *tally) lookForOldest() {
	t.oldest = time.Time{}
	for _, h := range t.records {
		if h.message && h.rank < goesInformation && (t.oldest.IsZero() || h.at.Before(t.oldest)) {
			t.oldest = h.at
		}
	}
}

func (s *Service) tallyLocked() *tally {
	if s.tally == nil {
		s.tally = newTally(s.state.Records)
	}
	return s.tally
}

// putLocked is the one way of a record into the state while the host runs.
func (s *Service) putLocked(v *storedRecord, weight int) {
	t := s.tallyLocked()
	s.state.Records[v.Record.ID] = *v
	t.put(v.Record.ID, heldOf(v, weight))
}

// dropLocked is the one way out of it.
func (s *Service) dropLocked(id string) {
	t := s.tallyLocked()
	delete(s.state.Records, id)
	t.drop(id)
}
