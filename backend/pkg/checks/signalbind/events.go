package signalbind

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const (
	// maxEventSignals is the most events signals that are followed of a connection, and maxSessions the most sessions
	// of them in the host.
	maxEventSignals = 4
	maxSessions     = 32
	// noticeEvery is the least time between two asks that the checks of a connection judge its events again.
	noticeEvery = 10 * time.Second
	// reopenFloor and reopenCeiling bound the wait before a session that ended is opened again, which doubles until one
	// is ready.
	reopenFloor   = time.Second
	reopenCeiling = time.Minute
	reopenGrowth  = 2
	// maxMessage is the most bytes of a message that are held.
	maxMessage = 4 << 10
)

// The columns of an events frame.
const (
	timeColumn = iota
	lastColumn
	severityColumn
	reasonColumn
	messageColumn
	aboutColumn
	countColumn
	idColumn
)

// watch is what is held of the events of one connection. The binder's lock guards it.
type watch struct {
	// id is the connection of the engine, and route the host's.
	id    string
	route Route
	uses  []use
	// asked are the events that the checks ask for, windows the longest window of them that each check reads, and subjects
	// how many objects their types had at the last round.
	asked    asked
	windows  map[string]time.Duration
	subjects int
	// sessions are the sessions of the events signals, by signal.
	sessions map[string]*session
	store    eventStore
	// listed says that the sessions there are to be are known, and gap why they may not be all of the sources. misses
	// counts the catalogs in a row that could not be had whole.
	listed bool
	gap    Reason
	// away says that a saved source that may report events is not connected, so that the list is not whole.
	away   bool
	misses int
	// told is what Sources says of the events for each check, and since when.
	told map[string]stamped
	// confirmed is when a round last found the list of each check whole.
	confirmed map[string]time.Time
	// notify says that the checks are to judge again, and noticed when they were last asked to.
	notify  bool
	noticed time.Time
}

// session is one live session of an events signal. It is the sink of the hub's session: its calls are made one at a
// time, so its table is theirs alone. The binder's lock guards the rest.
type session struct {
	binder *Binder
	watch  *watch
	signal string
	// source is the connection that serves the signal, provider that of the objects, and asked what is held of what it
	// sends: none of them changes.
	source   access.Key
	provider string
	asked    asked
	ctx      context.Context //nolint:containedctx // The life of the hub's session.
	cancel   context.CancelFunc
	// table is what the subjects that the session has named are, by their number.
	table map[uint32]eventSubject

	ready, ended bool
	// refusal is why the source would not serve the session, and broken why a frame said that it failed, which holds for
	// as long as the session does.
	refusal, broken Reason
	// What the last summary that said so counts of the parts of the source that are not followed, the states of the
	// sources that are not, and when a frame last lacked something.
	failed, waiting, pending, dropped int
	stopped                           bool
	unfollowed                        map[string]bool
	lost                              int64
	// openAt is when the session is to be opened, and zero once it has been. wait is how long the last end waited.
	openAt time.Time
	wait   time.Duration
}

var _ hubsignals.LiveSink = (*session)(nil)

// wholeOf is the subject of a whole connection.
func wholeOf(route Route) signals.QuerySubject {
	return signals.QuerySubject{PluginID: route.Key.Plugin, Subject: resourcev2.Subject{
		Route: resourcev2.AccessRoute{Connection: route.Key.Connection}, Reference: nil, Part: nil,
	}}
}

// stamped is a reason and since when it is said.
type stamped struct {
	reason Reason
	since  time.Time
}

// asked are the events that some binding asks for: the reasons by type, nil for every reason.
type asked map[string]map[string]bool

func askedFor(reads []checks.Read) asked {
	out := make(asked)
	for _, read := range reads {
		reasons := read.Binding.Events.Reasons
		held, seen := out[read.Type]
		switch {
		case len(reasons) == 0:
			out[read.Type] = nil
		case seen && held == nil:
		default:
			if held == nil {
				held = make(map[string]bool, len(reasons))
				out[read.Type] = held
			}
			for _, reason := range reasons {
				held[reason] = true
			}
		}
	}
	return out
}

func (a asked) wants(typ, reason string) bool {
	reasons, ok := a[typ]
	return ok && (reasons == nil || reasons[reason])
}

// asksMore says that a asks for an event that before did not.
func (a asked) asksMore(before asked) bool {
	for typ, reasons := range a {
		held, ok := before[typ]
		switch {
		case !ok:
			return true
		case held == nil:
		case reasons == nil:
			return true
		default:
			for reason := range reasons {
				if !held[reason] {
					return true
				}
			}
		}
	}
	return false
}

// holdEvents makes what is held of the events of a connection match what the checks read of them. A session that was not
// asked for all of it, or whose source refused or failed, is opened again. b.mu is held.
func (b *Binder) holdEvents(id string, c *connection, reads []checks.Read) {
	w := c.events
	if len(reads) == 0 {
		if w != nil {
			w.forget()
			c.events = nil
		}
		return
	}
	if w == nil {
		w = &watch{
			id: id, route: c.route, uses: nil, asked: nil, windows: nil, subjects: 0, sessions: make(map[string]*session),
			store: newEventStore(), listed: false, gap: "", away: false, misses: 0, told: make(map[string]stamped),
			confirmed: make(map[string]time.Time), notify: false, noticed: time.Time{},
		}
		c.events = w
	}
	wanted := askedFor(reads)
	more := wanted.asksMore(w.asked)
	w.route, w.asked = c.route, wanted
	w.uses, w.windows = w.uses[:0:0], make(map[string]time.Duration)
	for _, read := range reads {
		w.uses = append(w.uses, use{check: read.Check, binding: read.Name})
		w.windows[read.Check] = max(w.windows[read.Check], read.Window)
	}
	for _, s := range w.sessions {
		if more || s.refusal != "" || s.broken != "" {
			b.replaceLocked(s)
		}
	}
	w.stamp(b.config.Clock.Now())
}

// replaceLocked ends a session and holds one that is to be opened at once in its place. What the source refused is
// said of it until the new one is ready.
func (b *Binder) replaceLocked(s *session) {
	s.cancel()
	s.watch.store.drop(s.signal)
	next := b.newSession(s.watch, s.signal, s.source, s.wait)
	next.refusal = s.refusal
	s.watch.sessions[s.signal] = next
	b.wakeLocked()
}

// forget ends the sessions of a connection and drops what they brought.
func (w *watch) forget() {
	for _, s := range w.sessions {
		s.cancel()
	}
	clear(w.sessions)
	clear(w.confirmed)
	w.store = newEventStore()
	w.listed, w.gap, w.misses = false, "", 0
}

// survey counts the objects whose events the checks read, and reports whether the catalog of the connection is to be
// asked which signals there are.
func (b *Binder) survey(c *planned) bool {
	b.mu.Lock()
	types := slices.Sorted(maps.Keys(c.watch.asked))
	b.mu.Unlock()
	subjects := 0
	for _, typ := range types {
		// A type that cannot be listed counts nothing: it keeps no value from any object.
		_ = b.config.Inputs.Subjects(c.ctx, c.route.Connection, typ, func(batch []checks.Subject) bool {
			subjects += len(batch)
			return true
		})
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	w := c.watch
	w.subjects = subjects
	if c.serves {
		return true
	}
	w.forget()
	w.listed, w.gap = true, ReasonNoProvider
	b.noticeLocked(w)
	return false
}

// follow makes the sessions of a connection those of the events signals that its catalog names. One catalog that could
// not be had whole leaves the last good answer as it was. From the next one on, it says that there may be sources that
// are not followed, and a session whose signal it does not name goes on, since it may be what failed.
func (b *Binder) follow(j *job, catalog hubsignals.Catalog, failure error, present, away []access.Key) {
	b.mu.Lock()
	defer b.mu.Unlock()
	w := j.watch
	if !b.liveLocked(j.conn, nil) || j.conn.held.events != w {
		return
	}
	defer b.noticeLocked(w)
	if failure == nil {
		b.sightedLocked(j.conn.held, &catalog, present)
	}
	b.awayLocked(j.conn.held, away, b.config.Clock.Now())
	if failure != nil || len(catalog.Failures) > 0 {
		w.misses++
	} else {
		w.misses = 0
	}
	// A spared round also keeps the sessions that run, and opens those of the signals that it newly names.
	spared := w.misses == 1 && w.listed && w.gap == ""
	w.listed = true
	if failure != nil {
		if !spared {
			_, w.gap = refusal(failure)
		}
		return
	}
	gap, sources := eventSources(&catalog)
	if !spared {
		w.gap = gap
	}
	if !spared {
		b.closeLocked(w, sources, len(catalog.Failures) == 0)
	}
	b.openLocked(w, sources)
}

// closeLocked ends the sessions whose signal another connection serves now, and, where the catalog is all of them,
// those whose signal is not among the sources.
func (b *Binder) closeLocked(w *watch, sources map[string]access.Key, all bool) {
	for signal, s := range w.sessions {
		// A signal that the catalog names no more, or that another connection serves now.
		source, named := sources[signal]
		if named && source != s.source || !named && all {
			s.cancel()
			w.store.drop(signal)
			delete(w.sessions, signal)
		}
	}
}

// openLocked opens a session for each source that has none, and opens again one that was refused or failed.
func (b *Binder) openLocked(w *watch, sources map[string]access.Key) {
	for _, signal := range slices.Sorted(maps.Keys(sources)) {
		switch s := w.sessions[signal]; {
		case s != nil:
			// A session that was refused, or that a frame said failed, is opened again once a round while the catalog says
			// that its source is fine. A source that said of itself that it refuses is left until a change.
			if !s.ended && s.broken == ReasonUnavailable || s.ended && s.refusal != "" && s.broken != ReasonDenied {
				b.replaceLocked(s)
			}
		case b.sessionsLocked() >= maxSessions:
			w.gap = ReasonOverLimit
		default:
			w.sessions[signal] = b.newSession(w, signal, sources[signal], 0)
		}
	}
}

// savedSource is a saved source of a connection's signals.
type savedSource struct{ subject, source access.Key }

// sightedLocked records of each saved source that was there for a catalog, and that the catalog does not say failed,
// whether it reports events that can be followed. One that was away when the round was planned may not have been asked.
// b.mu is held.
func (b *Binder) sightedLocked(c *connection, catalog *hubsignals.Catalog, present []access.Key) {
	for _, source := range present {
		_, was := c.unreached[source]
		failed := slices.ContainsFunc(catalog.Failures, func(f hubsignals.CatalogFailure) bool { return f.Provider == source })
		if was || failed {
			continue
		}
		reports := func(claim hubsignals.Claim) bool {
			return claim.Provider == source && claim.Descriptor.Kind == signals.KindEvents && claim.Descriptor.Stream
		}
		b.quiet[savedSource{subject: c.route.Key, source: source}] = !slices.ContainsFunc(catalog.Descriptors, func(of hubsignals.Choice) bool {
			return reports(of.Selected) || slices.ContainsFunc(of.Alternatives, reports)
		})
	}
}

// eventSources reads of a catalog the live events signals and the connection that serves each, and why they may not be all.
func eventSources(catalog *hubsignals.Catalog) (Reason, map[string]access.Key) {
	var gap Reason
	if len(catalog.Failures) > 0 {
		gap = ReasonUnavailable
	}
	sources := make(map[string]access.Key)
	for i := range catalog.Descriptors {
		claim := &catalog.Descriptors[i].Selected
		switch descriptor := &claim.Descriptor; {
		case descriptor.Kind != signals.KindEvents:
		case claim.Status != signals.StatusOK:
			_, gap = claimed(claim.Status)
		// What can be asked of and not followed is not in the list.
		case !descriptor.Stream:
			gap = ReasonUnsupported
		case len(sources) == maxEventSignals:
			gap = ReasonOverLimit
		default:
			sources[descriptor.ID] = claim.Provider
		}
	}
	if len(sources) == 0 && gap == "" {
		gap = ReasonUnsupported
	}
	return gap, sources
}

func (b *Binder) sessionsLocked() int {
	total := 0
	for _, c := range b.connections {
		if c.events != nil {
			total += len(c.events.sessions)
		}
	}
	return total
}

// newSession is a session that is to be opened at once. b.mu is held.
func (b *Binder) newSession(w *watch, signal string, source access.Key, wait time.Duration) *session {
	s := &session{
		binder: b, watch: w, signal: signal, source: source, provider: w.route.Connection.Provider, asked: w.asked, ctx: nil,
		cancel: nil, table: make(map[uint32]eventSubject), ready: false, ended: false, refusal: "", broken: "", failed: 0,
		waiting: 0, pending: 0, dropped: 0, stopped: false, unfollowed: make(map[string]bool), lost: 0,
		openAt: b.config.Clock.Now(), wait: wait,
	}
	s.ctx, s.cancel = context.WithCancel(b.ctx)
	return s
}

// recheck has the checks of a connection judge its events again after a round, so that events age out of their windows,
// and records the round for the checks whose events it found whole.
func (b *Binder) recheck(c *planned, started time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.liveLocked(c, nil) && c.held.events == c.watch {
		now := b.config.Clock.Now()
		c.watch.store.expire(now.Add(-eventsKept).UnixMicro())
		for checkID, window := range c.watch.windows {
			if c.watch.state(now.Add(-window).UnixMicro()) == "" {
				c.watch.confirmed[checkID] = started
			}
		}
		b.noticeLocked(c.watch)
	}
}

// noticeLocked records that what is known of the events of a connection changed. The loop has the checks judge again.
func (b *Binder) noticeLocked(w *watch) {
	// A reason that changed is told to the host at once, though the checks are asked at most so often.
	reworded := w.stamp(b.config.Clock.Now())
	if !w.notify || reworded {
		w.notify = true
		b.wakeLocked()
	}
}

// tend opens the sessions that are due and has the checks judge the events that changed, and returns when to do so
// next: zero when nothing waits.
func (b *Binder) tend(now time.Time) time.Time {
	opens, judge, next := b.due(now)
	for _, s := range opens {
		b.work.Go(func() { b.open(s) })
	}
	for id, checkIDs := range judge {
		b.engine.Rejudge(id, checkIDs)
	}
	return next
}

func (b *Binder) due(now time.Time) ([]*session, map[string][]string, time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var next time.Time
	var opens []*session
	judge := make(map[string][]string)
	for id, c := range b.connections {
		w := c.events
		if w == nil {
			continue
		}
		for signal, s := range w.sessions {
			switch {
			case s.openAt.IsZero():
				continue
			case now.Before(s.openAt):
				next = earliest(next, s.openAt)
				continue
			case s.ended:
				s = b.newSession(w, signal, s.source, s.wait)
				w.sessions[signal] = s
			}
			s.openAt = time.Time{}
			opens = append(opens, s)
		}
		switch at := w.noticed.Add(noticeEvery); {
		case !w.notify:
		case now.Before(at):
			next = earliest(next, at)
		default:
			judge[id] = appendChecks(nil, w.uses)
			w.notify, w.noticed = false, now
		}
	}
	return opens, judge, next
}

// open asks the hub for a session, on a goroutine of its own.
func (b *Binder) open(s *session) {
	b.mu.Lock()
	request := hubsignals.LiveRequest{
		Origin: wholeOf(s.watch.route), Signal: s.signal, Selection: signals.DefaultSelection(),
		Since: b.config.Clock.Now().Add(-eventsKept).UnixMicro(), Tail: 0, Follow: true, Previous: false, Current: nil,
	}
	b.mu.Unlock()
	// The session ends with its context: the handle has no other use here.
	if _, err := b.config.Hub.Open(s.ctx, b.caller, request, s); err != nil {
		var why Reason
		if _, source := refusal(err); source == ReasonDenied || source == ReasonUnsupported {
			why = source
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		s.endLocked(why)
	}
}

// liveLocked says that the session is the one that is held for its signal and has not ended.
func (s *session) liveLocked() bool {
	c := s.binder.connections[s.watch.id]
	return c != nil && c.events == s.watch && s.watch.sessions[s.signal] == s && !s.ended
}

// endLocked drops what a session brought, and has it opened again after a wait unless the source refuses it.
func (s *session) endLocked(refusal Reason) {
	if !s.liveLocked() {
		return
	}
	if s.broken == ReasonDenied {
		refusal = ReasonDenied
	}
	s.ended, s.ready, s.refusal = true, false, refusal
	s.cancel()
	s.watch.store.drop(s.signal)
	if refusal == "" {
		s.wait = min(max(reopenGrowth*s.wait, reopenFloor), reopenCeiling)
		s.openAt = s.binder.config.Clock.Now().Add(s.wait)
	}
	s.binder.noticeLocked(s.watch)
	// The loop may be asleep past the time to open the next one.
	s.binder.wakeLocked()
}

// Frame implements signals.LiveSink.
func (s *session) Frame(frame signals.Frame) {
	// Read before the lock is taken: redacting a message is work that no evaluation waits for.
	events, gone := s.read(&frame)
	b := s.binder
	now := b.config.Clock.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !s.liveLocked() {
		return
	}
	news := false
	switch status := frame.Meta.Status; {
	case status == signals.StatusDenied:
		s.broken, news = ReasonDenied, true
	case status == signals.StatusFailed:
		s.broken, news = cmp.Or(s.broken, ReasonUnavailable), true
	case status != signals.StatusOK && status != signals.StatusMissing:
		s.lost, news = now.UnixMicro(), true
	}
	if cut(frame.Meta.Truncated) {
		s.lost, news = now.UnixMicro(), true
	}
	w := s.watch
	w.store.expire(now.Add(-eventsKept).UnixMicro())
	for _, id := range gone {
		if held := w.store.byID[eventID{signal: s.signal, id: string(id)}]; held != nil {
			w.store.remove(held)
			news = true
		}
	}
	for _, event := range events {
		if w.store.put(event) {
			news = true
		}
	}
	if news {
		b.noticeLocked(w)
	}
}

// read adds the subjects that a frame introduces to the table of the session, and returns the events about one that
// some binding asks for, and the ids of the others: one that replaces an event that is held takes it away.
func (s *session) read(frame *signals.Frame) ([]*storedEvent, [][]byte) {
	for i := range frame.Meta.Subjects {
		entry := &frame.Meta.Subjects[i]
		reference := entry.Subject.Reference
		if reference == nil {
			continue
		}
		key, ok := matchKey(reference.Address)
		if !ok {
			continue
		}
		about := eventSubject{
			key: key, provider: strings.Clone(reference.Address.Provider), typ: strings.Clone(reference.Address.Type),
			incarnation: nil,
		}
		if reference.Incarnation != nil {
			about.incarnation = new(strings.Clone(*reference.Incarnation))
		}
		s.table[entry.N] = about
	}
	events := make([]*storedEvent, 0, frame.Rows)
	var gone [][]byte
	for row := range frame.Rows {
		about, known := s.table[frame.Fields[aboutColumn].Refs[row]]
		if known && about.provider == s.provider {
			if reason := eventText(frame.Fields[reasonColumn].Bytes(row)); s.asked.wants(about.typ, reason) {
				events = append(events, s.event(frame, row, about, reason))
				continue
			}
		}
		gone = append(gone, frame.Fields[idColumn].Bytes(row))
	}
	return events, gone
}

func (s *session) event(frame *signals.Frame, row int, about eventSubject, reason string) *storedEvent {
	at := frame.Fields[timeColumn].TimeAt(row)
	if !frame.Fields[lastColumn].IsNull(row) {
		at = frame.Fields[lastColumn].TimeAt(row)
	}
	count := 1
	if !frame.Fields[countColumn].IsNull(row) {
		count = int(frame.Fields[countColumn].Ints[row])
	}
	// The code of a severity is its rank, which admission has held to the six.
	level := severity.All()[frame.Fields[severityColumn].Codes[row]-1]
	return &storedEvent{
		id:    eventID{signal: s.signal, id: string(frame.Fields[idColumn].Bytes(row))},
		about: about, at: at, place: 0,
		value: check.EventValue{
			At: time.UnixMicro(at), Reason: reason, Severity: level,
			Message: eventText(frame.Fields[messageColumn].Bytes(row)), Count: count,
		},
	}
}

// eventText is a text of an event as it is held: redacted, then cut, so that nothing that redaction reads is halved.
func eventText(raw []byte) string {
	text := agentout.Redact(string(raw))
	if len(text) <= maxMessage {
		return text
	}
	n := maxMessage
	for !utf8.RuneStart(text[n]) {
		n--
	}
	return strings.Clone(text[:n])
}

// Report implements signals.LiveSink.
func (s *session) Report(event signals.SessionEvent) {
	if event.Kind == signals.SessionRetired {
		for _, number := range event.Retired.Subjects {
			delete(s.table, number)
		}
		return
	}
	s.binder.mu.Lock()
	defer s.binder.mu.Unlock()
	if !s.liveLocked() {
		return
	}
	lacked := s.lacks()
	switch event.Kind {
	case signals.SessionReady:
		s.ready, s.wait, s.refusal = true, 0, ""
	case signals.SessionSummary:
		s.summarize(&event.Summary)
	case signals.SessionSource:
		s.observe(&event.Source)
	case signals.SessionCaughtUp, signals.SessionEnded, signals.SessionRetired:
		return
	}
	if event.Kind == signals.SessionReady || lacked != s.lacks() {
		s.binder.noticeLocked(s.watch)
		// A judgement rests on the age of a list, which a round gives it: one is brought forward for a list that the
		// report made whole. What a round itself makes whole it dates as it ends.
		if s.watch.unaged() {
			s.binder.hurry = true
			s.binder.wakeLocked()
		}
	}
}

// summarize takes the counts of a summary. A count that it does not know leaves what was known.
func (s *session) summarize(summary *signals.Summary) {
	for _, count := range [...]struct {
		said *int
		held *int
	}{{summary.Failed, &s.failed}, {summary.Waiting, &s.waiting}, {summary.Pending, &s.pending}, {summary.Dropped, &s.dropped}} {
		if count.said != nil {
			*count.held = *count.said
		}
	}
	s.stopped = summary.CatalogStopped
}

// observe takes the state of one source of the session.
func (s *session) observe(source *signals.SourceInfo) {
	switch source.State {
	case signals.StateWaiting, signals.StatePending, signals.StateConnecting, signals.StateReconnecting, signals.StateFailed:
		s.unfollowed[strings.Clone(source.ID)] = true
	case signals.StateAvailable, signals.StateStreaming, signals.StateEnded, signals.StateRemoved:
		delete(s.unfollowed, source.ID)
	}
}

// lacks says that some part of the source is not known to be followed.
func (s *session) lacks() bool {
	return s.failed > 0 || s.waiting > 0 || s.pending > 0 || s.dropped > 0 || s.stopped || len(s.unfollowed) > 0
}

// End implements signals.LiveSink.
func (s *session) End(cause hubsignals.EndCause) {
	var why Reason
	if cause == hubsignals.EndDenied {
		why = ReasonDenied
	}
	s.binder.mu.Lock()
	defer s.binder.mu.Unlock()
	s.endLocked(why)
}

// whole says that no event from an instant on, in microseconds, can be missing.
func (w *watch) whole(from int64) bool { return len(w.sessions) > 0 && w.state(from) == "" }

// answer is the events of an object that a binding asks for, oldest first.
func (w *watch) answer(subject *checks.Subject, declared *check.Events, window time.Duration, now time.Time) eval.BindingValue {
	var out, unknown eval.BindingValue
	unknown.Reason = check.ReasonUnavailable
	from := now.Add(-window).UnixMicro()
	object := &subject.Reference
	key, ok := matchKey(object.Address)
	if !ok || !w.whole(from) {
		return unknown
	}
	var found []*storedEvent
	for _, event := range w.store.bySubject[key] {
		if event.at < from || !ofObject(object.Incarnation, event.about.incarnation) || !passes(declared, &event.value) {
			continue
		}
		// Where neither incarnation tells whose an event is, one from before the object was made is of an object that had
		// its name. Where they do, the clocks of the two sources are not compared.
		if (object.Incarnation == nil || event.about.incarnation == nil) && !subject.Created.IsZero() &&
			event.at < subject.Created.UnixMicro() {
			continue
		}
		if len(found) == eval.MaxEvents {
			return unknown
		}
		found = append(found, event)
	}
	slices.SortFunc(found, func(a, b *storedEvent) int {
		return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.id.signal, b.id.signal), cmp.Compare(a.id.id, b.id.id))
	})
	out.Events = make([]check.EventValue, len(found))
	for i, event := range found {
		out.Events[i] = event.value
	}
	return out
}

// state is why the events of a connection from an instant on, in microseconds, are not known, and empty when they are.
func (w *watch) state(from int64) Reason {
	if w.listed && w.away {
		return ReasonNotConnected
	}
	if w.gap != "" {
		return w.gap
	}
	if !w.listed {
		return ReasonWaiting
	}
	var waiting, ended bool
	incomplete := w.store.lost >= from
	for _, signal := range slices.Sorted(maps.Keys(w.sessions)) {
		s := w.sessions[signal]
		switch {
		case s.refusal == ReasonDenied || s.broken == ReasonDenied:
			return ReasonDenied
		case s.refusal != "":
			return s.refusal
		case s.ended || s.broken != "":
			ended = true
		case !s.ready:
			waiting = true
		}
		incomplete = incomplete || s.lacks() || s.lost >= from
	}
	switch {
	case ended:
		return ReasonUnavailable
	case waiting:
		return ReasonWaiting
	case incomplete:
		return ReasonIncomplete
	}
	return ""
}

// unaged says that the list of some check is whole and that no round has given it an age.
func (w *watch) unaged() bool {
	for checkID := range w.windows {
		if told, known := w.told[checkID]; known && told.reason == "" && w.confirmed[checkID].IsZero() {
			return true
		}
	}
	return false
}

// stamp records since when the state of each check is what it is, and reports whether one is another.
func (w *watch) stamp(now time.Time) bool {
	changed := false
	for checkID, window := range w.windows {
		reason := w.state(now.Add(-window).UnixMicro())
		if told, known := w.told[checkID]; !known || told.reason != reason {
			w.told[checkID] = stamped{reason: reason, since: now}
			changed = true
		}
	}
	return changed
}

// sources adds what keeps the checks from the events to out.
func (w *watch) sources(out []Source, now time.Time) []Source {
	w.stamp(now)
	for _, u := range w.uses {
		told := w.told[u.check]
		if told.reason == "" {
			continue
		}
		out = append(out, Source{
			Check: u.check, Binding: u.binding, Kind: check.KindEvents, Reason: told.reason, Subjects: w.subjects, Since: told.since,
			Source: access.Key{Plugin: "", Connection: ""},
		})
	}
	return out
}
