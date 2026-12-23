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
	// types are the types whose objects the checks read events of, and subjects how many objects they had at the last
	// round.
	types    map[string]bool
	subjects int
	// sessions are the sessions of the events signals, by signal.
	sessions map[string]*session
	store    eventStore
	// listed says that the sessions there are to be are known, and gap why they may not be all of the sources.
	listed bool
	gap    Reason
	// reason is what Sources says of the events, and since when.
	reason Reason
	since  time.Time
	// confirmed is when a round last found the list whole.
	confirmed time.Time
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
	// source is the connection that serves the signal.
	source access.Key
	ctx    context.Context //nolint:containedctx // The life of the hub's session.
	cancel context.CancelFunc
	// table is what the subjects that the session has named are, by their number.
	table map[uint32]eventSubject

	ready, ended bool
	// refusal is why the source will not serve the session until the connection's reads are asked again.
	refusal Reason
	// partial says that the source left something of itself out, and lost is when a frame last lacked something.
	partial bool
	lost    int64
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

// holdEvents makes what is held of the events of a connection match what the checks read of them. A source that refused
// is asked again. b.mu is held.
func (b *Binder) holdEvents(id string, c *connection, uses []use, types map[string]bool) {
	w := c.events
	if len(uses) == 0 {
		if w != nil {
			w.forget()
			c.events = nil
		}
		return
	}
	if w == nil {
		w = &watch{
			id: id, route: c.route, uses: nil, types: nil, subjects: 0, sessions: make(map[string]*session), store: newEventStore(),
			listed: false, gap: "", reason: ReasonWaiting, since: b.config.Clock.Now(), confirmed: time.Time{}, notify: false,
			noticed: time.Time{},
		}
		c.events = w
	}
	w.route, w.uses, w.types = c.route, uses, types
	// A source that refused is opened again. Its session stays an ended one until then, so that the list is not whole.
	for _, s := range w.sessions {
		if s.refusal != "" {
			s.refusal, s.openAt = "", b.config.Clock.Now()
		}
	}
}

// forget ends the sessions of a connection and drops what they brought.
func (w *watch) forget() {
	for _, s := range w.sessions {
		s.cancel()
	}
	clear(w.sessions)
	w.store = newEventStore()
	w.listed, w.gap, w.confirmed = false, "", time.Time{}
}

// servedBy says that a session of the connection is served by a plugin.
func (w *watch) servedBy(pluginID string) bool {
	for _, s := range w.sessions {
		if s.source.Plugin == pluginID {
			return true
		}
	}
	return false
}

// survey counts the objects whose events the checks read, and reports whether the catalog of the connection is to be
// asked which signals there are.
func (b *Binder) survey(c *planned) bool {
	b.mu.Lock()
	types := slices.Sorted(maps.Keys(c.watch.types))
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

// follow makes the sessions of a connection those of the events signals that its catalog names. A catalog that failed
// leaves them as they are, and says that there may be sources that are not followed.
func (b *Binder) follow(j *job, catalog hubsignals.Catalog, failure error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	w := j.watch
	if !b.liveLocked(j.conn, nil) || j.conn.held.events != w {
		return
	}
	defer b.noticeLocked(w)
	w.listed = true
	if failure != nil {
		_, w.gap = refusal(failure)
		return
	}
	var sources map[string]access.Key
	w.gap, sources = eventSources(&catalog)
	for signal, s := range w.sessions {
		// A signal that the catalog names no more, or that another connection serves now.
		if source, named := sources[signal]; !named || source != s.source {
			s.cancel()
			w.store.drop(signal)
			delete(w.sessions, signal)
		}
	}
	for _, signal := range slices.Sorted(maps.Keys(sources)) {
		switch {
		case w.sessions[signal] != nil:
		case b.sessionsLocked() >= maxSessions:
			w.gap = ReasonOverLimit
		default:
			w.sessions[signal] = b.newSession(w, signal, sources[signal], 0)
		}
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
		case descriptor.Kind != signals.KindEvents || !descriptor.Stream:
		case claim.Status != signals.StatusOK:
			_, gap = claimed(claim.Status)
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
		binder: b, watch: w, signal: signal, source: source, ctx: nil, cancel: nil, table: make(map[uint32]eventSubject),
		ready: false, ended: false, refusal: "", partial: false, lost: 0, openAt: b.config.Clock.Now(), wait: wait,
	}
	s.ctx, s.cancel = context.WithCancel(b.ctx)
	return s
}

// recheck has the checks of a connection judge its events again after a round, so that events age out of their windows,
// and records the round that found them whole.
func (b *Binder) recheck(c *planned, started time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.liveLocked(c, nil) && c.held.events == c.watch {
		now := b.config.Clock.Now()
		c.watch.store.expire(now.Add(-eventsKept).UnixMicro())
		if c.watch.state(now) == "" {
			c.watch.confirmed = started
		}
		b.noticeLocked(c.watch)
	}
}

// noticeLocked records that what is known of the events of a connection changed. The loop has the checks judge again.
func (b *Binder) noticeLocked(w *watch) {
	w.stamp(b.config.Clock.Now())
	if !w.notify {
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
	events := s.read(&frame)
	b := s.binder
	now := b.config.Clock.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !s.liveLocked() {
		return
	}
	news := false
	if cut(frame.Meta.Truncated) || frame.Meta.Status != signals.StatusOK && frame.Meta.Status != signals.StatusMissing {
		s.lost, news = now.UnixMicro(), true
	}
	w := s.watch
	w.store.expire(now.Add(-eventsKept).UnixMicro())
	for _, event := range events {
		if w.store.put(event) && w.types[event.about.typ] && event.about.provider == w.route.Connection.Provider {
			news = true
		}
	}
	if news {
		b.noticeLocked(w)
	}
}

// read adds the subjects that a frame introduces to the table of the session, and returns the events that are about one.
func (s *session) read(frame *signals.Frame) []*storedEvent {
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
	for row := range frame.Rows {
		about, known := s.table[frame.Fields[aboutColumn].Refs[row]]
		if !known {
			continue
		}
		events = append(events, s.event(frame, row, about))
	}
	return events
}

func (s *session) event(frame *signals.Frame, row int, about eventSubject) *storedEvent {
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
			At: time.UnixMicro(at), Reason: eventText(frame.Fields[reasonColumn].Bytes(row)), Severity: level,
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
	switch event.Kind {
	case signals.SessionReady:
		s.ready, s.wait = true, 0
	case signals.SessionSummary:
		partial := event.Summary.Dropped != nil && *event.Summary.Dropped > 0
		if partial == s.partial {
			return
		}
		s.partial = partial
	case signals.SessionSource, signals.SessionCaughtUp, signals.SessionEnded, signals.SessionRetired:
		return
	}
	s.binder.noticeLocked(s.watch)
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
func (w *watch) whole(from int64) bool {
	if !w.listed || w.gap != "" || len(w.sessions) == 0 || w.store.lost >= from {
		return false
	}
	for _, s := range w.sessions {
		if !s.ready || s.ended || s.partial || s.lost >= from {
			return false
		}
	}
	return true
}

// answer is the events of an object that a binding asks for, oldest first.
func (w *watch) answer(
	object *resourcev2.ResourceReference, declared *check.Events, window time.Duration, now time.Time,
) eval.BindingValue {
	var out, unknown eval.BindingValue
	unknown.Reason = check.ReasonUnavailable
	from := now.Add(-window).UnixMicro()
	key, ok := matchKey(object.Address)
	if !ok || !w.whole(from) {
		return unknown
	}
	var found []*storedEvent
	for _, event := range w.store.bySubject[key] {
		if event.at < from || !ofObject(object.Incarnation, event.about.incarnation) || !passes(declared, &event.value) {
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

// state is why the events of a connection are not known, and empty when they are.
func (w *watch) state(now time.Time) Reason {
	if w.gap != "" {
		return w.gap
	}
	if !w.listed {
		return ReasonWaiting
	}
	from := now.Add(-eventsKept).UnixMicro()
	var waiting, ended bool
	incomplete := w.store.lost >= from
	for _, signal := range slices.Sorted(maps.Keys(w.sessions)) {
		s := w.sessions[signal]
		switch {
		case s.refusal != "":
			return s.refusal
		case s.ended:
			ended = true
		case !s.ready:
			waiting = true
		}
		incomplete = incomplete || s.partial || s.lost >= from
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

// stamp records since when the state is what it is.
func (w *watch) stamp(now time.Time) {
	if state := w.state(now); state != w.reason {
		w.reason, w.since = state, now
	}
}

// sources adds what keeps the checks from the events to out.
func (w *watch) sources(out []Source, now time.Time) []Source {
	w.stamp(now)
	if w.reason == "" {
		return out
	}
	for _, u := range w.uses {
		out = append(out, Source{
			Check: u.check, Binding: u.binding, Kind: check.KindEvents, Reason: w.reason, Subjects: w.subjects, Since: w.since,
			Source: access.Key{Plugin: "", Connection: ""},
		})
	}
	return out
}
