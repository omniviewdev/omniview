package signalbind_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

func TestEventsAreUnknownUntilTheSessionIsReady(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		start := time.Now()
		c := w.listens("a", "b")
		s := w.session("one", happened)
		request := s.request
		if !s.host || !request.Follow || request.Since != start.Add(-time.Hour).UnixMicro() || request.Origin.Subject.Reference != nil ||
			request.Origin.PluginID != plugin || len(request.Selection.Rules) == 0 {
			t.Errorf("opened %+v", request)
		}
		w.wantUnknown(c, "a")
		s.send(event("e1", "a", time.Minute))
		w.wantUnknown(c, "a")
		s.ready()
		w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off")
		// A session that is ready and holds nothing of an object is a clear.
		w.wantMessages(c, "b", seen(quarter, nil, nil))
	})
}

func TestAnEventListHoldsWhatPassesTheBinding(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		old := event("old", "a", 20*time.Minute)
		old.message = "old"
		grown := event("grown", "a", 30*time.Minute)
		grown.message, grown.last, grown.count = "grown", 2*time.Minute, 7
		early := event("early", "a", 10*time.Minute)
		early.message, early.level = "early", severity.Error
		other := event("other", "a", time.Minute)
		other.message, other.reason = "other", "Pulled"
		s.send(old, grown, early, other)
		w.wantMessages(c, "a", seen(quarter, nil, nil), "early", "grown", "other")
		w.wantMessages(c, "a", seen(quarter, []string{"BackOff"}, nil), "early", "grown")
		w.wantMessages(c, "a", seen(quarter, []string{"BackOff"}, []severity.Severity{severity.Error}), "early")
		w.wantMessages(c, "a", seen(time.Hour, []string{"BackOff"}, nil), "old", "early", "grown")
		events, _ := w.events(c, "a", seen(quarter, []string{"BackOff"}, nil))
		want := []check.EventValue{
			{At: time.UnixMicro(time.Now().Add(-10 * time.Minute).UnixMicro()), Reason: "BackOff", Severity: severity.Error, Message: "early", Count: 1},
			{At: time.UnixMicro(time.Now().Add(-2 * time.Minute).UnixMicro()), Reason: "BackOff", Severity: severity.Warning, Message: "grown", Count: 7},
		}
		if !slices.EqualFunc(events, want, func(a, b check.EventValue) bool {
			return a.At.Equal(b.At) && a.Reason == b.Reason && a.Severity == b.Severity && a.Message == b.Message && a.Count == b.Count
		}) {
			w.t.Errorf("events %+v, want %+v", events, want)
		}
		// Time alone takes an event out of the window.
		pass(6 * time.Minute)
		w.wantMessages(c, "a", seen(quarter, []string{"BackOff"}, nil), "grown")
	})
}

func TestAMessageIsRedactedAndCut(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		e := event("e1", "a", time.Minute)
		e.message = "password=hunter2 " + strings.Repeat("é", 4096)
		s.send(e)
		events, reason := w.events(c, "a", seen(quarter, nil, nil))
		if reason != "" || len(events) != 1 {
			t.Fatalf("events %+v reason %q", events, reason)
		}
		got := events[0].Message
		if strings.Contains(got, "hunter2") || len(got) > 4096 || len(got) < 4000 || !strings.HasSuffix(got, "é") {
			t.Errorf("message of %d bytes: %.60q", len(got), got)
		}
	})
}

func TestAnEventMatchesAnObjectByItsAddressAndIncarnation(t *testing.T) {
	first, next := "first", "next"
	for name, test := range map[string]struct {
		change  func(*resourcev2.ResourceReference)
		subject func(*checks.Subject)
		matches bool
	}{
		"the same address under another authority": {matches: true},
		"another id":       {change: func(r *resourcev2.ResourceReference) { r.Address.ID = "b" }},
		"another type":     {change: func(r *resourcev2.ResourceReference) { r.Address.Type = gadgets }},
		"another provider": {change: func(r *resourcev2.ResourceReference) { r.Address.Provider = "other-plugin" }},
		"another scope": {change: func(r *resourcev2.ResourceReference) {
			r.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "shelf", Value: "low"}}
		}},
		"another incarnation": {
			change:  func(r *resourcev2.ResourceReference) { r.Incarnation = &next },
			subject: func(s *checks.Subject) { s.Reference.Incarnation = &first },
		},
		"the same incarnation": {
			change:  func(r *resourcev2.ResourceReference) { r.Incarnation = &first },
			subject: func(s *checks.Subject) { s.Reference.Incarnation = &first },
			matches: true,
		},
		"an event without the incarnation of the object": {
			subject: func(s *checks.Subject) { s.Reference.Incarnation = &first },
			matches: true,
		},
		"an earlier event of the object's own incarnation": {
			change: func(r *resourcev2.ResourceReference) { r.Incarnation = &first },
			subject: func(s *checks.Subject) {
				s.Reference.Incarnation, s.Created = &first, time.Now().Add(-30*time.Second)
			},
			matches: true,
		},
		"an earlier event of an object without an incarnation": {
			change:  func(r *resourcev2.ResourceReference) { r.Incarnation = &first },
			subject: func(s *checks.Subject) { s.Created = time.Now().Add(-30 * time.Second) },
		},
		"an event before the object was made": {subject: func(s *checks.Subject) { s.Created = time.Now().Add(-30 * time.Second) }},
		"an event after the object was made": {
			subject: func(s *checks.Subject) { s.Created = time.Now().Add(-2 * time.Minute) },
			matches: true,
		},
		"an object without an incarnation": {change: func(r *resourcev2.ResourceReference) { r.Incarnation = &first }, matches: true},
	} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				c := w.listens("a")
				s := w.session("one", happened)
				s.ready()
				e := event("e1", "a", time.Minute)
				if test.change != nil {
					test.change(&e.about)
				}
				s.send(e)
				subject := subjectOf(c, widgets, "a")
				subject.Reference.Address.Authority = "the-host-knows-more"
				if test.subject != nil {
					test.subject(subject)
				}
				got, err := w.binder.Binding(t.Context(), subject, bindingRequest(seen(quarter, nil, nil)))
				if err != nil || got.Reason != "" || (len(got.Events) == 1) != test.matches {
					t.Errorf("got %+v, %v; matches %v", got, err, test.matches)
				}
			})
		})
	}
}

func TestAnEventThatGrowsHasTheChecksJudgeOnceInTenSeconds(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		// Past the round that dates the list, and past what may be asked after it.
		pass(35 * time.Second)
		w.engine.taken(c.ID)
		judged := func(want int) {
			t.Helper()
			synctest.Wait()
			if got := w.engine.taken(c.ID); len(got) != want {
				t.Fatalf("judged again %v, want %d times", got, want)
			}
		}
		happenedAt := time.Now().Add(-time.Minute)
		grown := func(count int64) fakeEvent {
			e := event("e1", "a", time.Since(happenedAt))
			e.count = count
			return e
		}
		first := grown(1)
		s.send(first)
		judged(1)
		for count := int64(2); count < 5; count++ {
			pass(time.Second)
			s.send(grown(count))
			judged(0)
		}
		pass(6 * time.Second)
		judged(0)
		pass(time.Second)
		judged(1)
		events, _ := w.events(c, "a", seen(quarter, nil, nil))
		if len(events) != 1 || events[0].Count != 4 {
			t.Errorf("events %+v, want one that happened four times", events)
		}
		// Neither the same event again nor one about a type that no check follows is news.
		pass(11 * time.Second)
		w.engine.taken(c.ID)
		s.send(grown(4))
		judged(0)
		elsewhere := event("e2", "a", time.Minute)
		elsewhere.about.Address.Type = gadgets
		s.send(elsewhere)
		judged(0)
	})
}

func TestASessionThatEndsIsDroppedAndOpenedAgain(t *testing.T) {
	for _, cause := range []hubsignals.EndCause{
		hubsignals.EndCompleted, hubsignals.EndFailed, hubsignals.EndClosed, hubsignals.EndRestarted, hubsignals.EndReconfigured,
	} {
		t.Run(string(cause), func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				c := w.listens("a")
				s := w.session("one", happened)
				s.ready()
				s.send(event("e1", "a", time.Minute))
				s.sink.End(cause)
				w.wantUnknown(c, "a")
				pass(time.Second)
				if n := len(w.hub.opened()); n != 2 {
					t.Fatalf("%d sessions, want the one opened again", n)
				}
				next := w.session("one", happened)
				w.wantUnknown(c, "a")
				next.ready()
				// What the ended session held is gone: the new one says it again.
				w.wantMessages(c, "a", seen(quarter, nil, nil))
				// An end of the session that was replaced is nothing.
				s.sink.End(cause)
				s.send(event("e2", "a", time.Minute))
				w.wantMessages(c, "a", seen(quarter, nil, nil))
			})
		})
	}
}

func TestASessionThatKeepsEndingIsOpenedLessAndLessOften(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.listens("a")
		var waits []time.Duration
		for range 8 {
			before, ended := len(w.hub.opened()), time.Now()
			w.session("one", happened).sink.End(hubsignals.EndFailed)
			for len(w.hub.opened()) == before {
				pass(time.Second)
			}
			waits = append(waits, time.Since(ended))
		}
		want := []time.Duration{
			time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, time.Minute, time.Minute,
		}
		if !slices.Equal(waits, want) {
			t.Errorf("waits %v, want %v", waits, want)
		}
	})
}

func TestAnOpenThatFailsIsTriedAgain(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() { w.hub.openErr = errors.New("token=hunter2") })
		c := w.listens("a")
		pass(6 * time.Second)
		if n := len(w.hub.opened()); n != 4 {
			t.Errorf("%d opens in seven seconds, want 4", n)
		}
		w.wantUnknown(c, "a")
	})
}

func TestAListThatMayLackEventsIsUnknown(t *testing.T) {
	for name, lose := range map[string]func(s *fakeSession){
		"a source that failed": func(s *fakeSession) { s.sink.Frame(signals.NoData(signals.KindEvents, signals.StatusFailed, "lost")) },
		"a truncated frame": func(s *fakeSession) {
			frame := s.frame(event("e1", "a", time.Minute))
			frame.Meta.Truncated = signals.Cut(signals.CauseRows)
			s.sink.Frame(frame)
		},
		"sources left out": func(s *fakeSession) {
			dropped := 1
			var report signals.SessionEvent
			report.Kind, report.Summary.Dropped = signals.SessionSummary, &dropped
			s.sink.Report(report)
		},
		"more than a list holds":           func(s *fakeSession) { s.sendMany(257, "a", time.Minute) },
		"more than the store holds":        func(s *fakeSession) { s.sendMany(10_000, "b", 2*time.Minute); s.send(event("e1", "a", time.Minute)) },
		"an event older than a full store": func(s *fakeSession) { s.sendMany(10_000, "b", time.Minute); s.send(event("e1", "a", 2*time.Minute)) },
	} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(_ *testing.T, w *world) {
				c := w.listens("a", "b")
				s := w.session("one", happened)
				s.ready()
				lose(s)
				w.wantUnknown(c, "a")
			})
		})
	}
}

func TestAWholeListIsOfTheWindowThatLostNothing(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.listens("a", "b")
		s := w.session("one", happened)
		s.ready()
		s.sendMany(256, "a", time.Minute)
		if events, reason := w.events(c, "a", seen(quarter, nil, nil)); reason != "" || len(events) != 256 {
			w.t.Fatalf("%d events reason %q, want all 256", len(events), reason)
		}
		// The store drops the oldest, which a short window does not reach.
		s.sendMany(9_744, "b", time.Minute)
		s.send(event("new", "c", time.Second))
		w.wantUnknown(c, "b")
		w.wantMessages(c, "c", seen(30*time.Second, nil, nil), "it backed off")
	})
}

func TestASessionThatReportsNothingLeftOutIsWhole(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		none := 0
		var report signals.SessionEvent
		report.Kind, report.Summary.Dropped = signals.SessionSummary, &none
		s.sink.Report(report)
		frame := s.frame(event("e1", "a", time.Minute))
		frame.Meta.Truncated = signals.Cut(signals.CauseClockSkew)
		s.sink.Frame(frame)
		w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off")
	})
}

func TestARetiredNumberNamesNothing(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		s.send(event("e1", "a", time.Minute))
		var report signals.SessionEvent
		report.Kind, report.Retired.Subjects = signals.SessionRetired, []uint32{0}
		s.sink.Report(report)
		// What was taken stays.
		w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off")
	})
}

func TestEveryEventsSignalOfAConnectionIsFollowed(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.descriptors = []signals.Descriptor{eventsSignal("a.events"), eventsSignal("b.events"), descriptor(usage, unit.Ratio, 0)}
		})
		c := w.connect("one", []checks.Read{seen(quarter, nil, nil)}, "a")
		pass(time.Second)
		if n := len(w.hub.opened()); n != 2 {
			t.Fatalf("%d sessions, want the two that are live", n)
		}
		w.session("one", "a.events").ready()
		w.wantUnknown(c, "a")
		w.session("one", "b.events").ready()
		w.session("one", "a.events").send(event("e1", "a", 2*time.Minute))
		e := event("e1", "a", time.Minute)
		e.message = "another source"
		w.session("one", "b.events").send(e)
		w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off", "another source")
		// A signal that the catalog names no more is let go of, with its events.
		gone := w.session("one", "b.events")
		w.hub.set(func() { w.hub.descriptors = w.hub.descriptors[:1] })
		pass(time.Minute)
		if gone.ctx.Err() == nil {
			t.Error("the session of a signal that is gone goes on")
		}
		w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off")
	})
}

func TestMoreSignalsOrSessionsThanTheHostFollowsAreUnknown(t *testing.T) {
	five := func(w *world) {
		w.hub.set(func() {
			w.hub.descriptors = nil
			for _, id := range []string{"a.events", "b.events", "c.events", "d.events", "e.events"} {
				w.hub.descriptors = append(w.hub.descriptors, eventsSignal(id))
			}
		})
	}
	t.Run("of a connection", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			five(w)
			c := w.connect("one", []checks.Read{seen(quarter, nil, nil)}, "a")
			pass(time.Second)
			if n := len(w.hub.opened()); n != 4 {
				t.Fatalf("%d sessions, want 4", n)
			}
			for _, s := range w.hub.opened() {
				s.ready()
			}
			w.wantUnknown(c, "a")
			if got := w.reasons(c); got != "map[over-limit:1]" {
				t.Errorf("sources %v", got)
			}
		})
	})
	t.Run("of the host", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			five(w)
			var last checks.Connection
			for i := range 9 {
				last = w.connect(string(rune('a'+i)), []checks.Read{seen(quarter, nil, nil)}, "a")
			}
			pass(time.Minute)
			if n := len(w.hub.opened()); n != 32 {
				t.Fatalf("%d sessions in the host, want 32", n)
			}
			w.wantUnknown(last, "a")
		})
	})
}

func TestEventsNeverCrossConnections(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{eventsSignal(happened)} })
		one := w.connect("one", []checks.Read{seen(quarter, nil, nil)}, "a")
		two := w.connect("two", []checks.Read{seen(quarter, nil, nil)}, "a")
		pass(30 * time.Second)
		w.session("one", happened).ready()
		w.session("two", happened).ready()
		w.session("one", happened).send(event("e1", "a", time.Minute))
		w.wantMessages(one, "a", seen(quarter, nil, nil), "it backed off")
		w.wantMessages(two, "a", seen(quarter, nil, nil))
	})
}

func TestACheckTurnedOffEndsItsSessionsAndItsEventsAreGone(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		s.send(event("e1", "a", time.Minute))
		w.change(c.ID, nil)
		synctest.Wait()
		if s.ctx.Err() == nil {
			t.Error("the session goes on")
		}
		w.wantUnknown(c, "a")
		// What the ended session still sends is nothing.
		s.send(event("e2", "a", time.Minute))
		s.sink.End(hubsignals.EndFailed)
		pass(3 * time.Minute)
		if n := len(w.hub.opened()); n != 1 {
			t.Errorf("%d sessions with the check off", n)
		}
		w.change(c.ID, []checks.Read{seen(quarter, nil, nil)})
		pass(time.Second)
		w.session("one", happened).ready()
		w.wantMessages(c, "a", seen(quarter, nil, nil))
	})
}

func TestARetiredPluginLosesItsEvents(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		s.send(event("e1", "a", time.Minute))
		w.binder.Retired(plugin, "")
		synctest.Wait()
		if s.ctx.Err() == nil {
			t.Error("the session goes on")
		}
		w.wantUnknown(c, "a")
		pass(11 * time.Second)
		w.session("one", happened).ready()
		w.wantMessages(c, "a", seen(quarter, nil, nil))
	})
}

func TestAHeldOpenHoldsNothing(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		w.hub.set(func() { w.hub.stuck = true })
		c := w.listens("a")
		w.wantUnknown(c, "a")
		_ = w.binder.Sources(c.ID)
		w.change(c.ID, []checks.Read{seen(quarter, nil, nil)})
		w.binder.Close()
	})
}

func TestSourcesSayWhyEventsAreUnknown(t *testing.T) {
	for name, test := range map[string]struct {
		change func(w *world)
		then   func(w *world)
		want   string
	}{
		"not ready":           {want: "map[waiting:2]"},
		"ready":               {then: func(w *world) { w.session("one", happened).ready() }, want: "map[]"},
		"no signals":          {change: func(w *world) { w.host.silent[plugin] = true }, want: "map[no-provider:2]"},
		"no live events":      {change: func(w *world) { w.hub.descriptors = nil }, want: "map[unsupported:2]"},
		"the claim is denied": {change: func(w *world) { w.hub.claim = signals.StatusDenied }, want: "map[denied:2]"},
		"the catalog fails":   {change: func(w *world) { w.hub.catalogErr = errors.New("token=hunter2") }, want: "map[unavailable:2]"},
		"the session ended":   {then: func(w *world) { w.session("one", happened).sink.End(hubsignals.EndFailed) }, want: "map[unavailable:2]"},
		"events were lost": {then: func(w *world) {
			s := w.session("one", happened)
			s.ready()
			s.sendMany(10_001, "a", time.Minute)
		}, want: "map[incomplete:2]"},
	} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				w.hub.descriptors = []signals.Descriptor{eventsSignal(happened)}
				if test.change != nil {
					test.change(w)
				}
				c := w.connect("one", []checks.Read{seen(quarter, nil, nil)}, "a", "b")
				synctest.Wait()
				if test.then != nil {
					test.then(w)
				}
				if got := w.reasons(c); got != test.want {
					t.Errorf("sources %v, want %v", got, test.want)
				}
				w.wantEventSources(c)
			})
		})
	}
}

// wantEventSources checks that each source of a connection names the binding that reads events, and since when.
func (w *world) wantEventSources(c checks.Connection) {
	w.t.Helper()
	for _, s := range w.binder.Sources(c.ID) {
		if s.Kind != check.KindEvents || s.Check != restarts || s.Binding != "seen" || s.Since.IsZero() {
			w.t.Errorf("source %+v", s)
		}
	}
}

// A source that refused is asked again when the reads change, and until it answers the list is not whole.
func TestASourceThatRefusedKeepsTheListUnknownWhenTheReadsChange(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{eventsSignal("a.events"), eventsSignal("b.events")} })
		c := w.connect("one", []checks.Read{seen(quarter, nil, nil)}, "a")
		pass(time.Second)
		w.session("one", "a.events").ready()
		w.session("one", "b.events").sink.End(hubsignals.EndDenied)
		w.wantUnknown(c, "a")
		w.change(c.ID, []checks.Read{seen(quarter, nil, nil)})
		synctest.Wait()
		w.wantUnknown(c, "a")
		if got := w.reasons(c); got == "map[]" {
			t.Errorf("sources %v while a source is not followed", got)
		}
	})
}

// A signal that another connection now serves is opened again there.
func TestASignalThatAnotherSourceServesIsOpenedThere(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		s.send(event("e1", "a", time.Minute))
		w.hub.set(func() { w.hub.provider = access.Key{Plugin: "source-plugin", Connection: "watcher"} })
		pass(time.Minute)
		if s.ctx.Err() == nil || len(w.hub.opened()) != 2 {
			t.Fatalf("%d sessions, the first ended %v", len(w.hub.opened()), s.ctx.Err())
		}
		w.wantUnknown(c, "a")
		w.session("one", happened).ready()
		w.wantMessages(c, "a", seen(quarter, nil, nil))
	})
}

func TestAStoppedConnectionLosesItsSessionsAndEvents(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		s.send(event("e1", "a", time.Minute))
		w.binder.Stopped(c.ID)
		w.wantUnknown(c, "a")
		if s.ctx.Err() == nil {
			t.Error("the session goes on")
		}
	})
}

// A check that waits for what a run did waits for a round of the events too: the sessions have to be whole.
func TestTheLastRoundOfEventsIsOfARoundThatFoundThemWhole(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		if got := w.binder.LastRound(c.ID, restarts); !got.IsZero() {
			t.Errorf("a round at %v of sessions that are not ready", got)
		}
		w.session("one", happened).ready()
		ready := time.Now()
		pass(2 * time.Minute)
		got := w.binder.LastRound(c.ID, restarts)
		if !got.After(ready) {
			t.Errorf("a round at %v, want one after the session was ready at %v", got, ready)
		}
		w.session("one", happened).sink.End(hubsignals.EndFailed)
		if ended := w.binder.LastRound(c.ID, restarts); !ended.IsZero() {
			t.Errorf("a round at %v of a session that ended", ended)
		}
	})
}

// A round may be long. A list that becomes whole during one is as old as the round: nothing says what it held before the
// round asked.
func TestAListThatBecomesWholeDuringARoundIsDatedAtItsStart(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.descriptors = []signals.Descriptor{eventsSignal(happened), descriptor(usage, unit.Ratio, 0)}
		})
		start := time.Now()
		c := w.connect("one", []checks.Read{avg(), seen(quarter, nil, nil)}, "a")
		pass(time.Second)
		// The next round, a minute after the first, waits half a minute for its values.
		w.hub.set(func() { w.hub.delay = 30 * time.Second })
		pass(69 * time.Second)
		w.session("one", happened).ready()
		pass(21 * time.Second)
		if got := w.binder.LastRound(c.ID, restarts); !got.Equal(start.Add(time.Minute)) {
			t.Errorf("the list is dated %v after the first round, want at the start of the round that found it, after 1m", got.Sub(start))
		}
	})
}

// What a session brought is its own. The one that takes its place sends what there is, and an event that it does not send
// is gone.
func TestAReplacedSessionDropsItsEvents(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.follows([]checks.Read{seen(quarter, []string{"BackOff"}, nil)}, "a")
		s := w.session("one", happened)
		s.send(event("e1", "a", time.Minute))
		s.ready()
		w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off")
		// Every reason is asked now, which the session was not opened for.
		w.change(c.ID, []checks.Read{seen(quarter, nil, nil)})
		pass(time.Second)
		w.session("one", happened).ready()
		w.wantMessages(c, "a", seen(quarter, nil, nil))
	})
}
