package activity

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The file is shared by its sources: a plugin for what it tells, the host for the runs of each plugin, and the pages. What is open can not go
// and is bounded as it comes. What has ended goes only when there is no room for all: then a source pays that holds more than its share, so no
// source takes the unseen failure of another, or the room for its next run. The shares of [fullSources] sources fit in the file whole.
//
// A record weighs its bytes or its nodes, whichever takes more of the limit of the file.
const (
	fullSources = 16

	messageLimit = 100 // Of one source.
	// seenAge is how long a message stays that somebody saw. One that nobody saw has no age, so a wrong clock takes only what was read.
	seenAge = 7 * 24 * time.Hour

	// historyLimit bounds what was seen. The newest seenRuns of its runs stay whoever ran them, while they fit in seenWeight.
	historyLimit = 1000
	seenRuns     = 500
	seenWeight   = 3 << 19

	unseenShare       = 128
	unseenShareWeight = 448 << 10
	// openUnitWeight is the most of one record, or of a batch with its members, while it is open. The text of its end still fits in a share.
	openUnitWeight = 320 << 10

	openWeight      = 7 << 20
	openShareWeight = 1 << 20
	// A source that holds less than this gets it also when the others have filled the rest.
	leastOpen       = 8
	leastOpenWeight = 64 << 10

	nodeWeight = maxActivityFileBytes / maxActivityJSONNodes
	// recordWeight is what a record takes beside itself: its key, and what its end adds to it.
	recordWeight = 256
)

type amount struct{ records, weight int }

func (a amount) add(b amount) amount { return amount{a.records + b.records, a.weight + b.weight} }
func (a amount) sub(b amount) amount { return amount{a.records - b.records, a.weight - b.weight} }

func (a amount) fits(limit amount) bool {
	return a.records <= limit.records && a.weight <= limit.weight
}

type weighed struct {
	revision      uint64
	weight, depth int
}

func weigh(v *storedRecord) (weighed, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return weighed{}, err
	}
	nodes, depth := activityJSONShape(data)
	return weighed{revision: v.Record.Revision, weight: max(len(data), nodes*nodeWeight) + recordWeight, depth: depth}, nil
}

// weightLocked is the weight of a record of the state, which is another only with another revision.
func (s *Service) weightLocked(id string, v *storedRecord) int {
	if held, ok := s.weights[id]; ok && held.revision == v.Record.Revision {
		return held.weight
	}
	w, err := weigh(v)
	if err != nil {
		return 0 // The write of the state says why.
	}
	if s.weights == nil {
		s.weights = map[string]weighed{}
	}
	s.weights[id] = w
	return w.weight
}

// source is who pays for a record: a plugin over all its generations, the host for a plugin, or all pages together.
func source(owner string) string {
	if uiOwned(owner) {
		return "ui"
	}
	return producer(owner)
}

// batchOf is the ID of the batch that a record is a member of, or its own. They stay and go together, and the batch is what a list shows.
func (s *Service) batchOf(v *storedRecord) string {
	if v.NativeAction != nil && v.NativeAction.BatchChild {
		if _, ok := s.state.Records[v.Record.ParentID]; ok {
			return v.Record.ParentID
		}
	}
	return v.Record.ID
}

// rootOf is the ID of the batch that a record was admitted with, or its own.
func rootOf(v *storedRecord) string {
	if v.NativeAction != nil && v.NativeAction.BatchChild {
		return v.Record.ParentID
	}
	return v.Record.ID
}

// fitUnitsLocked says whether the records, new or with new texts, leave each of them, with its batch, within a limit.
func (s *Service) fitUnitsLocked(limit int, records ...*storedRecord) error {
	next, units := make(map[string]bool, len(records)), map[string]int{}
	for _, v := range records {
		w, err := weigh(v)
		if err != nil {
			return err
		}
		next[v.Record.ID] = true
		units[rootOf(v)] += w.weight
	}
	for id, v := range s.state.Records {
		if _, ok := units[rootOf(&v)]; ok && !next[id] {
			units[rootOf(&v)] += s.weightLocked(id, &v)
		}
	}
	for _, weight := range units {
		if weight > limit {
			return errOverShare
		}
	}
	return nil
}

// fitEndLocked says whether the text of an end fits. The members of an open batch are still open with it.
func (s *Service) fitEndLocked(v *storedRecord) error {
	if first, ok := s.state.Records[rootOf(v)]; ok && first.Record.ID != v.Record.ID && !eligible(first.Record) {
		return s.fitOpenLocked(v.Owner, v)
	}
	return s.fitUnitsLocked(unseenShareWeight, v)
}

var (
	errOverShare = fmt.Errorf("%w: %w", ErrLimit, errStorageLimit)
	errOverAll   = fmt.Errorf("%w: %w", ErrHostLimit, errStorageLimit)
)

// openLimit is how much all sources may hold open together before one that holds mine gets no more.
func openLimit(owner string, mine amount) amount {
	switch {
	case mine.fits(amount{leastOpen, leastOpenWeight}):
		return amount{MaxNonterminalActivities, openWeight}
	case strings.HasPrefix(owner, "native:"):
		return amount{MaxNonterminalActivities * 4 / 5, openWeight * 3 / 4}
	default:
		return amount{MaxNonterminalActivities / 2, openWeight / 2}
	}
}

// fitReportLocked says whether a new text of open work fits. It leaves room for more to begin.
func (s *Service) fitReportLocked(v *storedRecord) error {
	return s.fitWithinLocked(openShareWeight-leastOpenWeight, v.Owner, v)
}

// fitOpenLocked says whether records of one owner, new ones or new texts of its own, still fit in what may be open.
func (s *Service) fitOpenLocked(owner string, records ...*storedRecord) error {
	return s.fitWithinLocked(openShareWeight, owner, records...)
}

func (s *Service) fitWithinLocked(share int, owner string, records ...*storedRecord) error {
	if err := s.fitUnitsLocked(openUnitWeight, records...); err != nil {
		return err
	}
	var mine, all amount
	next := make(map[string]int, len(records))
	grows := 0
	for _, v := range records {
		w, err := weigh(v)
		if err != nil {
			return err
		}
		next[v.Record.ID] = w.weight
		grows += w.weight
	}
	for id, v := range s.state.Records {
		// The members of a batch that ended stay as long as it is open.
		if first := s.state.Records[s.batchOf(&v)]; eligible(v.Record) && eligible(first.Record) {
			continue
		}
		weight := s.weightLocked(id, &v)
		if changed, ok := next[id]; ok {
			grows -= weight
			weight = changed
			delete(next, id)
		}
		all.weight += weight
		if source(v.Owner) == source(owner) {
			mine.weight += weight
		}
	}
	for _, weight := range next {
		mine.weight += weight
		all.weight += weight
	}
	switch {
	case grows <= 0:
		return nil
	case mine.weight > share:
		return errOverShare
	case all.weight > openLimit(owner, mine).weight:
		return errOverAll
	default:
		return nil
	}
}

// The order in which history goes: what was seen before what was not, messages before runs.
const (
	goesSeenMessage = iota
	goesSeenRun
	goesSeenFailure
	// From here on nobody saw it. Information goes for whatever else is unseen, whoever told it.
	goesInformation
	goesWarning
	goesError
	// An agent in a loop does not hide what a person ran.
	goesAgentFailure
	goesFailure
)

func historyRank(v *storedRecord) int {
	r := &v.Record
	isSeen, isDealt := r.Visibility.Read, r.Visibility.ToastDismissed || v.NativeAction != nil && v.NativeAction.Superseded
	switch {
	case r.Kind == kindMessage && (isSeen || isDealt), r.Alert != nil:
		return goesSeenMessage
	case r.Kind == kindMessage && r.Severity == severityError:
		return goesError
	case r.Kind == kindMessage && r.Severity == severityWarning:
		return goesWarning
	case r.Kind == kindMessage:
		return goesInformation
	case isDealt, r.Task.State != stateFailed && r.Task.State != stateUnknown:
		return goesSeenRun
	case isSeen:
		return goesSeenFailure
	case v.Actor != nil && v.Actor.Kind != actorYou:
		return goesAgentFailure
	default:
		return goesFailure
	}
}

// unit is what goes at once: a record, or a batch with its members.
type unit struct {
	id         string
	ids        []string
	source     string
	amount     amount
	rank       int
	revision   uint64 // It only grows, which a time of the day does not.
	message    bool
	kept, gone bool
}

func (u *unit) unseen() bool { return u.rank >= goesInformation }

// historyLocked is what may go. keep is in it, but does not go.
func (s *Service) historyLocked(keep string, may func(*storedRecord) bool) []*unit {
	units := map[string]*unit{}
	for id, v := range s.state.Records {
		root := s.batchOf(&v)
		first := s.state.Records[root]
		if !may(&first) {
			continue
		}
		u := units[root]
		if u == nil {
			u = &unit{
				id: root, ids: nil, source: source(first.Owner), amount: amount{records: 0, weight: 0}, rank: historyRank(&first), revision: first.Record.Revision,
				message: first.Record.Kind == kindMessage, kept: false, gone: false,
			}
			units[root] = u
		}
		u.ids = append(u.ids, id)
		u.amount = u.amount.add(amount{1, s.weightLocked(id, &v)})
		u.kept = u.kept || id == keep || !may(&v)
	}
	return slices.SortedFunc(maps.Values(units), func(a, b *unit) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.revision, b.revision))
	})
}

// shares is the history by its sources, each in the order in which it goes.
type shares struct {
	units     map[string][]*unit
	forgotten []string
}

func sharesOf(units []*unit) *shares {
	h := &shares{units: map[string][]*unit{}, forgotten: nil}
	for _, u := range units {
		h.units[u.source] = append(h.units[u.source], u)
	}
	return h
}

func (h *shares) forget(u *unit) {
	u.gone = true
	h.forgotten = append(h.forgotten, u.ids...)
}

// weigh is the weight of the units that count.
func (h *shares) weigh(counts func(*unit) bool) int {
	weight := 0
	for _, units := range h.units {
		for _, u := range units {
			if !u.gone && counts(u) {
				weight += u.amount.weight
			}
		}
	}
	return weight
}

// bound forgets the first units of a source that count, until those that stay fit. The last one stays.
func (h *shares) bound(name string, limit amount, counts func(*unit) bool) {
	var held amount
	left := 0
	for _, u := range h.units[name] {
		if !u.gone && counts(u) {
			held, left = held.add(u.amount), left+1
		}
	}
	for _, u := range h.units[name] {
		if held.fits(limit) || left <= 1 {
			return
		}
		if !u.gone && !u.kept && counts(u) {
			h.forget(u)
			held, left = held.sub(u.amount), left-1
		}
	}
}

// boundAll forgets units until those that count fit. The writer pays where it holds more than an equal part, and else the source that holds most.
func (h *shares) boundAll(writer string, limit amount, counts, goes func(*unit) bool) {
	var total amount
	used, next := map[string]amount{}, map[string][]*unit{}
	for name, units := range h.units {
		for _, u := range units {
			if u.gone || !counts(u) {
				continue
			}
			used[name] = used[name].add(u.amount)
			total = total.add(u.amount)
			if !u.kept && goes(u) {
				next[name] = append(next[name], u)
			}
		}
	}
	for !total.fits(limit) && len(next) > 0 {
		holds := func(name string) int { return used[name].records }
		all := total.records
		if total.weight > limit.weight {
			holds, all = func(name string) int { return used[name].weight }, total.weight
		}
		payer := writer
		if _, ok := next[writer]; !ok || holds(writer)*len(used) <= all {
			payer = slices.MaxFunc(slices.Sorted(maps.Keys(next)), func(a, b string) int { return cmp.Compare(holds(a), holds(b)) })
		}
		u := next[payer][0]
		h.forget(u)
		used[payer], total = used[payer].sub(u.amount), total.sub(u.amount)
		if next[payer] = next[payer][1:]; len(next[payer]) == 0 {
			delete(next, payer)
		}
	}
}

// lastRuns are the newest runs that were seen, as many as seenRuns records.
func (h *shares) lastRuns() map[*unit]bool {
	var runs []*unit
	for _, units := range h.units {
		for _, u := range units {
			if !u.gone && (u.rank == goesSeenRun || u.rank == goesSeenFailure) {
				runs = append(runs, u)
			}
		}
	}
	slices.SortFunc(runs, func(a, b *unit) int { return cmp.Compare(b.revision, a.revision) })
	last, records := map[*unit]bool{}, 0
	for _, u := range runs {
		if records >= seenRuns {
			break
		}
		last[u] = true
		records += u.amount.records
	}
	return last
}

// pruneLocked forgets the history that there is no room for, but never keep. writer is the owner of what was just written.
func (s *Service) pruneLocked(writer, keep string) []string {
	return s.forgetLocked(s.boundedLocked(writer, keep))
}

// trimLocked forgets what an earlier host kept above the limits, and tells how much of it nobody had seen.
func (s *Service) trimLocked() error {
	history, alerts := s.boundedLocked("", ""), s.boundedAlertsLocked()
	unseen := 0
	for _, h := range []*shares{history, alerts} {
		for _, id := range h.forgotten {
			v := s.state.Records[id]
			if !v.Record.Visibility.Read && s.batchOf(&v) == id && (v.Record.Alert != nil || historyRank(&v) >= goesInformation) {
				unseen++
			}
		}
		s.forgetLocked(h)
	}
	if unseen == 0 {
		return nil
	}
	words := "%d activities that nobody had seen were not kept."
	if unseen == 1 {
		words = "%d activity that nobody had seen was not kept."
	}
	spec := sdk.Spec{Source: nil, Severity: severityWarning, ParentID: "", Presentation: resourcev2.ActivityPresentation{
		Title: "Older activity was removed", Message: fmt.Sprintf(words, unseen), Details: "", Progress: nil, Metrics: nil, Actions: nil, Run: nil,
	}}
	r, err := s.specLocked(hostOwner, spec, now())
	if err != nil {
		return err
	}
	r.Kind = kindMessage
	v := storedRecord{Record: r, Owner: hostOwner, Actor: nil, Origin: nil, PreImage: nil, NativeAction: nil}
	if err = s.prepareCommitLocked(&v, s.state.Revision+1, time.Now().UTC()); err != nil {
		return err
	}
	s.state.Revision++
	s.state.Records[r.ID] = v
	return nil
}

// hostOwner is the owner of what the host tells of itself.
const hostOwner = "native:" + ident.HostPlugin

func (s *Service) boundedLocked(writer, keep string) *shares {
	h := sharesOf(s.historyLocked(keep, func(v *storedRecord) bool { return eligible(v.Record) }))
	writer = source(writer)
	unseen := (*unit).unseen
	seen := func(u *unit) bool { return !u.unseen() }
	at := time.Now()
	for name, units := range h.units {
		for _, u := range units {
			if u.message && !u.kept && seen(u) && s.olderLocked(u.id, at, seenAge) {
				h.forget(u)
			}
		}
		h.bound(name, amount{messageLimit, maxActivityFileBytes}, func(u *unit) bool { return u.message })
	}
	const unseenWeight = fullSources * unseenShareWeight
	unseenLimit := amount{fullSources * unseenShare, unseenWeight}
	h.boundAll(writer, unseenLimit, unseen, func(u *unit) bool { return u.rank == goesInformation })
	h.boundAll(writer, unseenLimit, unseen, unseen)
	// What was seen also has the room that the unseen leaves.
	room := unseenWeight + seenWeight - h.weigh(unseen)
	last := h.lastRuns()
	h.boundAll(writer, amount{historyLimit, room}, seen, func(u *unit) bool { return seen(u) && !last[u] })
	h.boundAll(writer, amount{maxActivityJSONNodes, room}, seen, seen)
	return h
}

// olderLocked says whether a record is older by the time of the day. One of the future is new.
func (s *Service) olderLocked(id string, at time.Time, age time.Duration) bool {
	r := s.state.Records[id].Record
	return at.Sub(orderedActivityTime(id, r.UpdatedAt, r.Revision).at) > age
}

func (s *Service) forgetLocked(h *shares) []string {
	for _, id := range h.forgotten {
		delete(s.state.Records, id)
	}
	if len(s.weights) > len(s.state.Records)+historyLimit {
		maps.DeleteFunc(s.weights, func(id string, _ weighed) bool { _, ok := s.state.Records[id]; return !ok })
	}
	return h.forgotten
}

// boundedAlertsLocked bounds the alerts that an earlier host left open. Nobody may be there any more who resolves them.
func (s *Service) boundedAlertsLocked() *shares {
	h := sharesOf(s.historyLocked("", func(v *storedRecord) bool { return !eligible(v.Record) && v.Record.Alert != nil }))
	all := func(*unit) bool { return true }
	for name := range h.units {
		h.bound(name, amount{maxUnresolvedAlertsPerProducer, openShareWeight}, all)
	}
	h.boundAll("", openLimit("", amount{MaxNonterminalActivities, maxActivityFileBytes}), all, all)
	return h
}
