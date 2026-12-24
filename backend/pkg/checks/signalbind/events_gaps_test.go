package signalbind_test

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

func count(n int) *int { return &n }

// Ready comes also from a source that could not follow some part of itself.
func TestAListIsUnknownWhileAPartOfTheSourceIsNotFollowed(t *testing.T) {
	for name, test := range map[string]struct {
		breaks, mend func(s *fakeSession)
	}{
		"a source failed": {
			breaks: func(s *fakeSession) { s.summary(func(m *signals.Summary) { m.Failed = count(1) }) },
			mend:   func(s *fakeSession) { s.summary(func(m *signals.Summary) { m.Failed = count(0) }) },
		},
		"a source waits": {
			breaks: func(s *fakeSession) { s.summary(func(m *signals.Summary) { m.Waiting = count(1) }) },
			mend:   func(s *fakeSession) { s.summary(func(m *signals.Summary) { m.Waiting = count(0) }) },
		},
		"a source is pending": {
			breaks: func(s *fakeSession) { s.summary(func(m *signals.Summary) { m.Pending = count(1) }) },
			mend:   func(s *fakeSession) { s.summary(func(m *signals.Summary) { m.Pending = count(0) }) },
		},
		"the catalog stopped": {
			breaks: func(s *fakeSession) { s.summary(func(m *signals.Summary) { m.CatalogStopped = true }) },
			mend:   func(s *fakeSession) { s.summary(func(*signals.Summary) {}) },
		},
		"a count that is unknown after one that was not": {
			breaks: func(s *fakeSession) {
				s.summary(func(m *signals.Summary) { m.Dropped = count(1) })
				s.summary(func(*signals.Summary) {})
			},
			mend: func(s *fakeSession) { s.summary(func(m *signals.Summary) { m.Dropped = count(0) }) },
		},
		"a source reconnects": {
			breaks: func(s *fakeSession) { s.state("core", signals.StateReconnecting) },
			mend:   func(s *fakeSession) { s.state("core", signals.StateStreaming) },
		},
		"a source of its own failed": {
			breaks: func(s *fakeSession) { s.state("core", signals.StateFailed) },
			mend:   func(s *fakeSession) { s.state("core", signals.StateRemoved) },
		},
		"a source connects": {
			breaks: func(s *fakeSession) { s.state("core", signals.StateConnecting) },
			mend:   func(s *fakeSession) { s.state("core", signals.StateEnded) },
		},
		"a source is pending a slot": {
			breaks: func(s *fakeSession) { s.state("core", signals.StatePending) },
			mend:   func(s *fakeSession) { s.state("core", signals.StateStreaming) },
		},
		"a source waits for a slot": {
			breaks: func(s *fakeSession) { s.state("core", signals.StateWaiting) },
			mend:   func(s *fakeSession) { s.state("core", signals.StateAvailable) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(_ *testing.T, w *world) {
				c := w.listens("a")
				s := w.session("one", happened)
				s.ready()
				test.breaks(s)
				w.wantUnknown(c, "a")
				test.mend(s)
				w.wantMessages(c, "a", seen(quarter, nil, nil))
			})
		})
	}
}

// A frame that says the source failed or refused holds until the session is opened again.
func TestAFrameOfAFailureHoldsForTheSession(t *testing.T) {
	for _, status := range []signals.Status{signals.StatusFailed, signals.StatusDenied} {
		t.Run(string(status), func(t *testing.T) {
			inWorld(t, func(_ *testing.T, w *world) {
				c := w.listens("a")
				s := w.session("one", happened)
				s.status(status)
				s.ready()
				// Longer than any window of the checks.
				pass(2 * time.Hour)
				w.wantUnknown(c, "a")
			})
		})
	}
}

func TestASessionThatAFrameSaidFailedIsOpenedAgainOnceARound(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		for range 3 {
			w.session("one", happened).status(signals.StatusFailed)
			pass(time.Minute)
		}
		if n := len(w.hub.opened()); n != 4 {
			t.Fatalf("%d sessions after three rounds that a frame failed, want one more a round", n)
		}
		w.session("one", happened).ready()
		w.wantMessages(c, "a", seen(quarter, nil, nil))
	})
}

func TestASourceThatSaysItRefusesReadsAsDeniedAndIsNotAskedAgain(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.status(signals.StatusDenied)
		s.sink.End(hubsignals.EndFailed)
		if got := w.reasons(c); got != "map[denied:1]" {
			t.Errorf("sources %v", got)
		}
		pass(10 * time.Minute)
		if n := len(w.hub.opened()); n != 1 {
			t.Fatalf("%d sessions of a source that refused, want the one", n)
		}
		w.change(c.ID, []checks.Read{seen(quarter, nil, nil)})
		pass(11 * time.Second)
		w.session("one", happened).ready()
		w.wantMessages(c, "a", seen(quarter, nil, nil))
	})
}

func TestASessionThatWasRefusedIsTriedOnceARoundWhileTheCatalogNamesIt(t *testing.T) {
	for name, class := range map[string]hubsignals.Class{"denied": hubsignals.ClassDenied, "unsupported": hubsignals.ClassUnsupported} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				w.hub.set(func() { w.hub.openErr = hubsignals.NewError(class) })
				c := w.listens("a")
				pass(3 * time.Minute)
				if n := len(w.hub.opened()); n != 4 {
					t.Fatalf("%d opens in four rounds, want one a round", n)
				}
				w.wantUnknown(c, "a")
				w.hub.set(func() { w.hub.openErr = nil })
				pass(time.Minute)
				w.session("one", happened).ready()
				w.wantMessages(c, "a", seen(quarter, nil, nil))
			})
		})
	}
}

// One catalog that could not be had says nothing of the sessions that run.
func TestOneFailedCatalogKeepsTheLastAnswerForARound(t *testing.T) {
	for name, breaks := range map[string]func(w *world){
		"the call fails": func(w *world) {
			w.hub.set(func() { w.hub.catalogErr = hubsignals.NewError(hubsignals.ClassUnavailable) })
		},
		"a source is not described": func(w *world) {
			w.hub.set(func() {
				w.hub.descriptors = nil
				w.hub.failures = []hubsignals.CatalogFailure{{Class: hubsignals.ClassUnavailable}}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				c := w.listens("a")
				s := w.session("one", happened)
				s.ready()
				s.send(event("e1", "a", time.Minute))
				breaks(w)
				pass(time.Minute)
				if s.ctx.Err() != nil {
					t.Fatal("the session was ended for one catalog")
				}
				w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off")
				pass(time.Minute)
				if s.ctx.Err() != nil {
					t.Fatal("the session was ended for a catalog that names nothing")
				}
				w.wantUnknown(c, "a")
			})
		})
	}
}

// back reads the events of the reason BackOff, which is what most of the noise of a source is not.
func back(window time.Duration) checks.Read {
	return seen(window, []string{"BackOff"}, nil)
}

func TestOnlyEventsThatSomeBindingAsksForAreHeldAndAnnounced(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.follows([]checks.Read{back(quarter)}, "a")
		s := w.session("one", happened)
		s.ready()
		s.send(event("e1", "a", 5*time.Minute))
		pass(20 * time.Second)
		w.engine.taken(c.ID)
		var noise []fakeEvent
		for i := range 500 {
			e := event("noise", "a", time.Minute)
			e.id, e.reason = e.id+string(rune('a'+i%26))+strings.Repeat("x", i/26), "Pulled"
			noise = append(noise, e)
		}
		for range 25 {
			for i := range noise {
				noise[i].id += "y"
			}
			s.send(noise...)
		}
		synctest.Wait()
		if got := w.engine.taken(c.ID); len(got) != 0 {
			t.Errorf("judged again %d times for events that no check asks for", len(got))
		}
		// 12,500 events of another reason took no room.
		w.wantMessages(c, "a", back(quarter), "it backed off")
	})
}

func TestASessionIsOpenedAgainWhenAWiderReadAsksForMore(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.follows([]checks.Read{back(quarter)}, "a")
		s := w.session("one", happened)
		s.ready()
		// A narrower or equal read keeps the session.
		w.change(c.ID, []checks.Read{back(5 * time.Minute)})
		synctest.Wait()
		if s.ctx.Err() != nil || len(w.hub.opened()) != 1 {
			t.Fatal("opened again for a read that asks for no more")
		}
		w.change(c.ID, []checks.Read{seen(quarter, []string{"BackOff", "OOMKilling"}, nil)})
		synctest.Wait()
		if s.ctx.Err() == nil || len(w.hub.opened()) != 2 {
			t.Fatalf("%d sessions, the first ended %v", len(w.hub.opened()), s.ctx.Err())
		}
		w.wantUnknown(c, "a")
	})
}

func TestTheStoreHoldsSoManyBytes(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.listens("a", "b")
		s := w.session("one", happened)
		s.ready()
		long := strings.Repeat("x ", 2048)
		var events []fakeEvent
		for i := range 500 {
			e := event("e"+strings.Repeat("i", i%50)+string(rune('a'+i/50)), "b", time.Minute)
			e.message = long
			events = append(events, e)
		}
		s.send(event("first", "a", 2*time.Minute))
		for batch := range 10 {
			for i := range events {
				events[i].id += string(rune('0' + batch))
			}
			s.send(events...)
		}
		// 5,000 events of 4 KiB are more than the store holds, though not more than it counts: the oldest are gone.
		w.wantUnknown(c, "a")
	})
}

func TestAnUnknownListIsOfTheWindowThatTheCheckReads(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.follows([]checks.Read{back(5 * time.Minute)}, "a")
		s := w.session("one", happened)
		s.ready()
		frame := s.frame(event("e1", "a", time.Minute))
		frame.Meta.Truncated = signals.Cut(signals.CauseRows)
		s.sink.Frame(frame)
		if got := w.reasons(c); got != "map[incomplete:1]" {
			t.Errorf("sources %v", got)
		}
		if got := w.binder.LastRound(c.ID, restarts); !got.IsZero() {
			t.Errorf("a round at %v of a list that lacks events", got)
		}
		pass(6 * time.Minute)
		if got := w.reasons(c); got != "map[]" {
			t.Errorf("sources %v once the window is past what was lost", got)
		}
		if got := w.binder.LastRound(c.ID, restarts); got.IsZero() {
			t.Error("no round of a list that is whole for the window that is read")
		}
	})
}

func TestARoundIsConfirmedOnlyByAWholeList(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		s.summary(func(m *signals.Summary) { m.Failed = count(1) })
		pass(2 * time.Minute)
		s.summary(func(m *signals.Summary) { m.Failed = count(0) })
		if got := w.binder.LastRound(c.ID, restarts); !got.IsZero() {
			t.Errorf("a round at %v, while every round found a part not followed", got)
		}
	})
}

func TestAReadySessionIsOpenedAgainAsSoonAsANewOne(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.listens("a")
		for range 3 {
			w.session("one", happened).sink.End(hubsignals.EndFailed)
			pass(time.Minute)
		}
		s := w.session("one", happened)
		s.ready()
		before := len(w.hub.opened())
		s.sink.End(hubsignals.EndFailed)
		pass(time.Second)
		if n := len(w.hub.opened()); n != before+1 {
			t.Errorf("%d sessions a second after a ready one ended, want %d", n, before+1)
		}
	})
}

// A number that a session retired names nothing, whatever a later row says.
func TestARetiredSubjectIsForgotten(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		s.send(event("e1", "a", time.Minute))
		var report signals.SessionEvent
		report.Kind, report.Retired.Subjects = signals.SessionRetired, []uint32{0}
		s.report(report)
		late := event("e2", "a", time.Minute)
		late.message = "of a retired number"
		s.send(late)
		w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off")
		if events, _ := w.events(c, "a", seen(quarter, nil, nil)); slices.ContainsFunc(events, func(e check.EventValue) bool {
			return e.Message == late.message
		}) {
			w.t.Errorf("events %+v", events)
		}
	})
}

func TestASignalThatCannotBeFollowedLeavesTheListUnknown(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		polled := eventsSignal("widget.polled")
		polled.Stream = false
		w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{eventsSignal(happened), polled} })
		c := w.connect("one", []checks.Read{seen(quarter, nil, nil)}, "a")
		pass(time.Second)
		w.session("one", happened).ready()
		w.wantUnknown(c, "a")
		if got := w.reasons(c); got != "map[unsupported:1]" {
			t.Errorf("sources %v", got)
		}
	})
}

func TestAnUpdateThatIsNoLongerAskedRemovesTheEvent(t *testing.T) {
	for name, change := range map[string]func(s *fakeSession, e *fakeEvent){
		"of another reason":   func(_ *fakeSession, e *fakeEvent) { e.reason = "Pulled" },
		"of another provider": func(_ *fakeSession, e *fakeEvent) { e.about.Address.Provider = "other-plugin" },
		"of a retired subject": func(s *fakeSession, _ *fakeEvent) {
			var report signals.SessionEvent
			report.Kind, report.Retired.Subjects = signals.SessionRetired, []uint32{0}
			s.report(report)
		},
	} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				c := w.follows([]checks.Read{back(quarter)}, "a")
				s := w.session("one", happened)
				s.ready()
				e := event("e1", "a", time.Minute)
				s.send(e)
				w.wantMessages(c, "a", back(quarter), "it backed off")
				// Past the round that dates the list, and past what may be asked after it.
				pass(35 * time.Second)
				w.engine.taken(c.ID)

				change(s, &e)
				s.send(e)

				w.wantMessages(c, "a", back(quarter))
				synctest.Wait()
				if got := w.engine.taken(c.ID); len(got) != 1 {
					t.Errorf("judged again %v, want once", got)
				}
			})
		})
	}
}

// A catalog with a failure may name a signal by another source only because the one that serves it failed.
func TestASparedRoundKeepsTheSessionThatIsFollowed(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		s.send(event("e1", "a", time.Minute))
		w.hub.set(func() {
			w.hub.provider = access.Key{Plugin: "source-plugin", Connection: "watcher"}
			w.hub.failures = []hubsignals.CatalogFailure{{Class: hubsignals.ClassUnavailable}}
		})
		pass(time.Minute)
		if s.ctx.Err() != nil || len(w.hub.opened()) != 1 {
			t.Fatalf("%d sessions, the first ended %v", len(w.hub.opened()), s.ctx.Err())
		}
		w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off")
		pass(time.Minute)
		if s.ctx.Err() == nil || len(w.hub.opened()) != 2 {
			t.Fatalf("%d sessions after a second such catalog", len(w.hub.opened()))
		}
	})
}

// The catalog of the connection does not name what applies to objects alone, so it answers for no type.
func TestAPartialLiveCatalogStandsInForNoCatalogOfAType(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.descriptors = []signals.Descriptor{eventsSignal(happened), descriptor(usage, unit.Ratio, 0)}
			w.hub.live = func(out *hubsignals.Catalog) {
				out.Descriptors = out.Descriptors[:1]
				out.Failures = []hubsignals.CatalogFailure{{Class: hubsignals.ClassDeadline}}
			}
		})
		c := w.connect("one", []checks.Read{seen(quarter, nil, nil), avg()}, "a")
		pass(5 * time.Second)
		w.wantValue(c, "a", avg(), 0.5)
	})
}
