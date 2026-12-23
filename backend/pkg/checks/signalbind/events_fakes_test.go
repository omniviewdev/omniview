package signalbind_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const (
	happened = "widget.events"
	restarts = plugin + "/widget.restarting"
)

// fakeSession is one live session that the fake hub opened. Its methods send what a provider sends, through the hub.
type fakeSession struct {
	connection, signal string
	request            hubsignals.LiveRequest
	sink               hubsignals.LiveSink
	ctx                context.Context //nolint:containedctx // A test reads whether the session was let go of.
	at                 time.Time
	host               bool
	seq                uint64
	next               uint32
	numbers            map[string]uint32
}

func eventsSignal(id string) signals.Descriptor {
	var d signals.Descriptor
	d.ID, d.Kind, d.Stream = id, signals.KindEvents, true
	return d
}

// Open logs the session, waits for the gate, and returns no handle, which the binder has no use for.
func (h *fakeHub) Open(ctx context.Context, caller invocation.Principal, request hubsignals.LiveRequest, sink hubsignals.LiveSink) (*hubsignals.Live, error) {
	session := &fakeSession{
		connection: request.Origin.Subject.Route.Connection, signal: request.Signal, request: request, sink: sink, ctx: ctx, at: time.Now(),
		host: caller.Kind() == invocation.KindHost, numbers: map[string]uint32{},
	}
	leave, err := h.enter(ctx, call{kind: "open", connection: session.connection, at: time.Now()})
	defer leave()
	h.mu.Lock()
	h.sessions = append(h.sessions, session)
	failure, stuck := h.openErr, h.stuck
	h.mu.Unlock()
	if stuck {
		<-ctx.Done()
		return nil, context.Cause(ctx)
	}
	if err != nil {
		return nil, err
	}
	return nil, failure
}

func (h *fakeHub) opened() []*fakeSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.sessions)
}

// session is the last session opened for a connection and a signal.
func (w *world) session(connection, signal string) *fakeSession {
	w.t.Helper()
	sessions := w.hub.opened()
	for _, s := range slices.Backward(sessions) {
		if s.connection == connection && s.signal == signal {
			return s
		}
	}
	w.t.Fatalf("no session of %s on %s among %d", signal, connection, len(sessions))
	return nil
}

// fakeEvent is one event of a session: what it is about, what it says, and how long ago it happened.
type fakeEvent struct {
	id              string
	about           resourcev2.ResourceReference
	reason, message string
	level           severity.Severity
	ago, last       time.Duration
	count           int64
}

// object is the reference of an object as a session of a whole connection names it: the authority is the connection.
func object(connection, id string) resourcev2.ResourceReference {
	return resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: plugin, Authority: connection, Type: widgets, ID: id}}
}

// event is one of the reason BackOff about an object of connection "one", ago.
func event(id, about string, ago time.Duration) fakeEvent {
	return fakeEvent{id: id, about: object("one", about), reason: "BackOff", message: "it backed off", level: severity.Warning, ago: ago}
}

func (s *fakeSession) frame(events ...fakeEvent) signals.Frame {
	at := signals.Stream{Seq: s.seq + 1, FirstSubject: s.next, FirstSource: 0}
	builder := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(plugin), Stream: &at, Rows: len(events)})
	for i, e := range events {
		subject := resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: s.connection}, Reference: &events[i].about}
		incarnation := ""
		if subject.Reference.Incarnation != nil {
			incarnation = *subject.Reference.Incarnation
		}
		key := fmt.Sprintf("%+v@%s", subject.Reference.Address, incarnation)
		n, known := s.numbers[key]
		if !known {
			var err error
			if n, err = builder.AddSubject(plugin, subject); err != nil {
				panic(err)
			}
			s.numbers[key], s.next = n, n+1
		}
		var last int64
		if e.last > 0 {
			last = time.Now().Add(-e.last).UnixMicro()
		}
		builder.Event(signals.Event{
			Time: time.Now().Add(-e.ago).UnixMicro(), Last: last, Severity: e.level, Reason: e.reason, Message: e.message, Subject: n,
			Count: e.count, ID: e.id,
		})
	}
	frame, err := builder.Frame()
	if err != nil {
		panic(err)
	}
	s.seq++
	return frame
}

func (s *fakeSession) send(events ...fakeEvent) { s.sink.Frame(s.frame(events...)) }

func (s *fakeSession) ready() {
	var report signals.SessionEvent
	report.Kind = signals.SessionReady
	s.sink.Report(report)
}

// sent is a number of events about one object, which are too many for one frame of a test to matter.
func (s *fakeSession) sendMany(n int, about string, ago time.Duration) {
	const batch = 500
	for start := 0; start < n; start += batch {
		var events []fakeEvent
		for i := start; i < min(start+batch, n); i++ {
			events = append(events, event(about+"-"+strconv.Itoa(i), about, ago))
		}
		s.send(events...)
	}
}

// seen is a read of the events of a subject by a check.
func seen(window time.Duration, reasons []string, severities []severity.Severity) checks.Read {
	declared := &check.Events{Reasons: reasons, Severities: severities, Window: window.String()}
	return checks.Read{Check: restarts, Type: widgets, Name: "seen", Binding: check.Binding{Events: declared}, Window: window}
}

// listens is a world whose hub serves one events signal and whose connection "one" has a check that reads it.
func (w *world) listens(keys ...string) checks.Connection {
	w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{eventsSignal(happened)} })
	c := w.connect("one", []checks.Read{seen(quarter, nil, nil)}, keys...)
	pass(time.Second)
	return c
}

// ids are the reasons, counts and ages of the events that the binder answers for an object, and the reason when it
// answers none.
func (w *world) events(c checks.Connection, key string, read checks.Read) ([]check.EventValue, check.Reason) {
	w.t.Helper()
	got := w.ask(c, key, read)
	return got.Events, got.Reason
}

func (w *world) wantUnknown(c checks.Connection, key string) {
	w.t.Helper()
	if events, reason := w.events(c, key, seen(quarter, nil, nil)); reason != check.ReasonUnavailable || events != nil {
		w.t.Fatalf("events of %s = %+v reason %q, want unknown", key, events, reason)
	}
}

// wantMessages checks the messages of the events of an object, in the order they are answered.
func (w *world) wantMessages(c checks.Connection, key string, read checks.Read, want ...string) {
	w.t.Helper()
	events, reason := w.events(c, key, read)
	var got []string
	for _, e := range events {
		got = append(got, e.Message)
	}
	if reason != "" || !slices.Equal(got, want) {
		w.t.Fatalf("events of %s = %v reason %q, want %v", key, got, reason, want)
	}
}

func (s *fakeSession) report(event signals.SessionEvent) { s.sink.Report(event) }

// summary reports the counts of the session's catalog, as a source says them.
func (s *fakeSession) summary(change func(*signals.Summary)) {
	var event signals.SessionEvent
	event.Kind = signals.SessionSummary
	change(&event.Summary)
	s.report(event)
}

// state reports the state of one source of the session.
func (s *fakeSession) state(id string, state signals.SourceState) {
	var event signals.SessionEvent
	event.Kind, event.Source.ID, event.Source.State = signals.SessionSource, id, state
	s.report(event)
}

// status sends a frame that holds nothing but a status.
func (s *fakeSession) status(status signals.Status) {
	s.sink.Frame(signals.NoData(signals.KindEvents, status, "hostile provider text"))
}

// reads is a world whose connection "one" reads events with each of the reads, for the objects.
func (w *world) follows(reads []checks.Read, keys ...string) checks.Connection {
	w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{eventsSignal(happened)} })
	c := w.connect("one", reads, keys...)
	pass(time.Second)
	return c
}
