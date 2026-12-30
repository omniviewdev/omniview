package signalbind_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// liveEvents is the claim of a live events signal that the source of the plugin serves.
func liveEvents() signals.Descriptor {
	source := hubtest.Source(plugin)
	d := offered(source, source.ProviderID, signals.KindEvents, "", 0)
	d.ID, d.Stream = happened, true
	d.Applies.Connection = true
	return d
}

// overLive is a world over the real hub whose connection "one" follows the events of a streaming source.
func overLive(t *testing.T, source *hubtest.StreamFake) (*world, checks.Connection) {
	t.Helper()
	w := worldOver(t, hubOver(t, hubtest.Providers{plugin: source}, nil, "one"))
	c := w.connect("one", []checks.Read{seen(quarter, nil, nil)}, "a")
	pass(5 * time.Second)
	return w, c
}

// report has the source of a session say what it says through the hub.
func report(t *testing.T, s *hubtest.Session, event signals.SessionEvent) {
	t.Helper()
	if err := s.Sink.Report(s.Context, event); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

func readyOf() signals.SessionEvent {
	var event signals.SessionEvent
	event.Kind = signals.SessionReady
	return event
}

func failedSources(n int) signals.SessionEvent {
	var event signals.SessionEvent
	event.Kind, event.Summary.Failed = signals.SessionSummary, count(n)
	return event
}

// send sends the events of one frame through the hub.
func send(t *testing.T, s *hubtest.Session, events ...fakeEvent) {
	t.Helper()
	builder := &fakeSession{connection: "one", numbers: map[string]uint32{}}
	if err := s.Sink.Send(s.Context, builder.frame(events...)); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

func TestAReadySessionWithAFailedSourceIsNotAWholeList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := hubtest.NewStreamFake()
		source.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{liveEvents()}})
		w, c := overLive(t, source)
		s := source.Sessions()[0]
		report(t, s, failedSources(1))
		report(t, s, readyOf())
		w.wantUnknown(c, "a")
		report(t, s, failedSources(0))
		w.wantMessages(c, "a", seen(quarter, nil, nil))
	})
}

func TestASessionThatTheHubWasRefusedIsAskedForAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := hubtest.NewStreamFake()
		source.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{liveEvents()}})
		var opens atomic.Int32
		source.OnOpen(func(context.Context, *hubtest.Session) error {
			if opens.Add(1) == 1 {
				return status.Error(codes.PermissionDenied, "not yet")
			}
			return nil
		})
		w, c := overLive(t, source)
		w.wantUnknown(c, "a")
		pass(time.Minute)
		sessions := source.Sessions()
		if len(sessions) != 2 {
			t.Fatalf("%d sessions after a round, sources %v", len(sessions), w.reasons(c))
		}
		report(t, sessions[1], readyOf())
		w.wantMessages(c, "a", seen(quarter, nil, nil))
	})
}

func TestOneFailedDescriptionEndsNoSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := hubtest.NewStreamFake()
		var broken atomic.Bool
		claim := liveEvents()
		source.OnDescribe(func(context.Context, signals.DescribeRequest) (signals.Catalog, error) {
			if broken.Load() {
				return signals.Catalog{}, errors.New("not now")
			}
			return signals.Catalog{Descriptors: []signals.Descriptor{claim}}, nil
		})
		w, c := overLive(t, source)
		s := source.Sessions()[0]
		report(t, s, readyOf())
		// The round that dates the list is over.
		pass(10 * time.Second)
		send(t, s, event("e1", "a", time.Minute))
		w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off")
		broken.Store(true)
		pass(time.Minute)
		if s.Context.Err() != nil {
			t.Fatal("the session was ended for one description that failed")
		}
		w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off")
		pass(time.Minute)
		w.wantUnknown(c, "a")
		broken.Store(false)
		pass(time.Minute)
		if n := len(source.Sessions()); n != 1 || s.Context.Err() != nil {
			t.Fatalf("%d sessions, the first ended %v", n, s.Context.Err())
		}
		w.wantMessages(c, "a", seen(quarter, nil, nil), "it backed off")
	})
}
