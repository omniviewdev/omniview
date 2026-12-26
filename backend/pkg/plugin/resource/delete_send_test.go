package resource

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// linkingGraph counts nothing and links what a test says to every target, each read taking a moment.
type linkingGraph struct{ linked func() *access.LinkedEvidence }

func (linkingGraph) CountDependents(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts {
	return access.NotCounted()
}

func (g linkingGraph) LinkedResources(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) *access.LinkedEvidence {
	// Twelve of these fit the moment a question waits, so that each link read of the question is whole.
	time.Sleep(5 * time.Millisecond)
	return g.linked()
}

// deleteRig is a controller over one plugin that reads and deletes what it is asked to, noting what it sent.
type deleteRig struct {
	ctrl     *controller
	provider *mockProvider
	sending  sync.Mutex
	sent     []string
}

func newDeleteRig(t *testing.T) *deleteRig {
	t.Helper()
	rig := &deleteRig{}
	rig.ctrl, _ = newTestControllerWithEmitter(t)
	newTestActionRecorder(t, rig.ctrl)
	rig.provider = finiteTestProvider("native")
	rig.provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(req), nil
	}
	rig.provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		rig.note(req.Reference.Address.ID)
		return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
	}
	registerMockPlugin(rig.ctrl, "p1", rig.provider)
	return rig
}

func (r *deleteRig) note(id string) {
	r.sending.Lock()
	defer r.sending.Unlock()
	r.sent = append(r.sent, id)
}

func (r *deleteRig) sentCount() int {
	r.sending.Lock()
	defer r.sending.Unlock()
	return len(r.sent)
}

func objects(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = "o" + strconv.Itoa(i)
	}
	return ids
}

// Every object's links are read again after the yes, however many are read at once: one that holds a new one, or whose links cannot be read where they could be, is left.
func TestEveryObjectsLinksAreReadAgainAfterTheYes(t *testing.T) {
	consumer := access.LinkedResource{Direction: "from", Relationship: "uses", Plugin: "p1", Type: "pods", Connection: "", Name: "consumer", Hidden: false}
	unchecked := access.LinksNotChecked()
	for said, after := range map[string]*access.LinkedEvidence{
		"New linked resource":                         {Items: []access.LinkedResource{consumer}},
		"Linked resources could not be checked again": &unchecked,
	} {
		synctest.Test(t, func(t *testing.T) {
			rig := newDeleteRig(t)
			var yet atomic.Bool
			rig.ctrl.SetDependents(linkingGraph{linked: func() *access.LinkedEvidence {
				if yet.Load() {
					return after
				}
				return nil
			}})
			ask, yes := deleteDialog(t, rig.ctrl, objects(12)...)
			asked := ask()
			yet.Store(true)
			_, err := yes(asked)
			require.Contains(t, requireAppError(t, err).Detail, said, "every one of the twelve is left, so the delete says why")
			require.Zero(t, rig.sentCount(), said)
			rig.ctrl.StopConsent()
		})
	}
}

// Nothing is left for want of a place to read its links in: where none changed, every object goes.
func TestLinksThatDidNotChangeHoldNoObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeleteRig(t)
		rig.ctrl.SetDependents(linkingGraph{linked: func() *access.LinkedEvidence { return nil }})
		ask, yes := deleteDialog(t, rig.ctrl, objects(12)...)
		_, err := yes(ask())
		require.NoError(t, err)
		require.Equal(t, 12, rig.sentCount())
		rig.ctrl.StopConsent()
	})
}

// What stands before the gate may not answer either: nothing passes it later.
func TestADeleteWhoseCatalogAnswersLateIsNotSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeleteRig(t)
		var yet, reread atomic.Bool
		rig.provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			if yet.Load() {
				reread.Store(true)
			}
			return batchDeleteRecord(req), nil
		}
		rig.provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if reread.Load() {
				time.Sleep(3 * time.Minute) // It ignores what it is told.
			}
			return canonicalTestCatalog("native", "pods"), nil
		})
		ask, yes := deleteDialog(t, rig.ctrl, "one")
		asked := ask()
		yet.Store(true)
		began := time.Now()
		_, err := yes(asked)
		require.Equal(t, "No answer. Nothing was sent.", requireAppError(t, err).Detail)
		require.Equal(t, 10*time.Second, time.Since(began))
		time.Sleep(time.Hour)
		require.Zero(t, rig.sentCount())
		rig.ctrl.StopConsent()
	})
}

// What the two minutes did not reach was never asked about.
func TestWhatTheTimeDidNotReachIsSaidSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeleteRig(t)
		// It answers one request at a time and often enough to be there: forty objects do not fit two minutes.
		turn := make(chan struct{}, 1)
		var yet atomic.Bool
		serve := func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			if yet.Load() {
				time.Sleep(3 * time.Second)
			}
		}
		rig.provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			serve()
			return batchDeleteRecord(req), nil
		}
		var began time.Time
		var after atomic.Int32
		send := rig.provider.MutateFunc
		rig.provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
			if time.Since(began) > 2*time.Minute {
				after.Add(1)
			}
			serve()
			return send(ctx, req)
		}
		ask, yes := deleteDialog(t, rig.ctrl, objects(40)...)
		asked := ask()
		yet.Store(true)
		began = time.Now()
		result, err := yes(asked)
		require.NoError(t, err)
		require.Zero(t, after.Load(), "no DELETE later than two minutes after the yes")
		require.Equal(t, "Not reached in time. Nothing was sent.", result.Delete.Outcomes[39].Error.Detail)
		rig.ctrl.StopConsent()
		time.Sleep(time.Hour)
	})
}

// cutServer answers each call after 100 ms until the twelfth DELETE, and then not before twenty seconds later, as cut says.
type cutServer struct {
	cut func(back time.Time) error
	mu  sync.Mutex
	// back is when the server answers again, set by the cut.
	back  time.Time
	calls int
	// late counts the DELETEs that reached the server after the cut.
	late atomic.Int32
}

func (s *cutServer) answer() error {
	time.Sleep(100 * time.Millisecond)
	s.mu.Lock()
	back := s.back
	s.mu.Unlock()
	if back.IsZero() {
		return nil
	}
	return s.cut(back)
}

// sending notes a DELETE that arrives, and cuts the server with the twelfth.
func (s *cutServer) sending() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.back.IsZero() && time.Now().After(s.back.Add(-20*time.Second)) {
		s.late.Add(1)
	}
	if s.calls++; s.calls == 12 {
		s.back = time.Now().Add(20 * time.Second)
	}
}

// A server that stops answering gets no more of a delete, however soon it is back: nothing is deleted by itself later. What was out is unknown, and the rest was not sent.
func TestNothingMoreIsStartedOnceTheServerDoesNotAnswer(t *testing.T) {
	for name, cut := range map[string]func(time.Time) error{
		"it hangs": func(back time.Time) error {
			time.Sleep(time.Until(back))
			return nil
		},
		"it refuses the connection": func(back time.Time) error {
			if time.Now().Before(back) {
				return resourcev2.NewError("UNAVAILABLE", "connection refused")
			}
			return nil
		},
	} {
		synctest.Test(t, func(t *testing.T) {
			rig := newDeleteRig(t)
			server := &cutServer{cut: cut}
			var yet atomic.Bool
			rig.provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
				if yet.Load() {
					if err := server.answer(); err != nil {
						return resourcev2.Record{}, err
					}
				}
				return batchDeleteRecord(req), nil
			}
			send := rig.provider.MutateFunc
			rig.provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
				server.sending()
				record, err := send(ctx, req)
				if failed := server.answer(); failed != nil {
					return resourcev2.Record{}, failed
				}
				return record, err
			}
			ask, yes := deleteDialog(t, rig.ctrl, objects(40)...)
			asked := ask()
			yet.Store(true)
			result, err := yes(asked)
			require.NoError(t, err, name)
			time.Sleep(time.Hour)
			require.Zero(t, server.late.Load(), "%s: a DELETE after the cut", name)
			require.Less(t, rig.sentCount(), 30, name)
			require.Equal(t, "No answer. Nothing was sent.", result.Delete.Outcomes[39].Error.Detail, name)
			rig.ctrl.StopConsent()
		})
	}
}

// A connection that the host tells as lost gets nothing more.
func TestNothingMoreIsStartedOnALostConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeleteRig(t)
		input := nativeDeleteBatchRequest(t, rig.ctrl, "probe")
		send := rig.provider.MutateFunc
		rig.provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
			if rig.sentCount() == 0 {
				rig.ctrl.health.mu.Lock()
				rig.ctrl.health.entries = map[healthKey]*healthEntry{{plugin: "p1", connection: input.Route.Connection}: {lost: &apperror.AppError{}}}
				rig.ctrl.health.mu.Unlock()
			}
			time.Sleep(time.Second)
			return send(ctx, req)
		}
		ask, yes := deleteDialog(t, rig.ctrl, objects(20)...)
		result, err := yes(ask())
		require.NoError(t, err)
		require.LessOrEqual(t, rig.sentCount(), 8)
		require.Equal(t, "No answer. Nothing was sent.", result.Delete.Outcomes[19].Error.Detail)
		rig.ctrl.StopConsent()
	})
}

// One object that is refused stops only itself.
func TestOneRefusedObjectStopsOnlyItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeleteRig(t)
		send := rig.provider.MutateFunc
		rig.provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
			if req.Reference.Address.ID == "o1" {
				return resourcev2.Record{}, resourcev2.NewError("FORBIDDEN", "A policy refuses this one.")
			}
			return send(ctx, req)
		}
		ask, yes := deleteDialog(t, rig.ctrl, objects(20)...)
		result, err := yes(ask())
		require.NoError(t, err)
		require.Equal(t, 19, rig.sentCount())
		require.Equal(t, "failed", result.Delete.Outcomes[1].Status)
		require.Equal(t, "p1 says: A policy refuses this one.", result.Delete.Outcomes[1].Error.Detail)
		rig.ctrl.StopConsent()
	})
}

// Eight objects are read and sent at once, no more, and a slow one holds only itself.
func TestADeleteReadsAndSendsEightAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeleteRig(t)
		// busy counts the workers at the provider, whether they read or send.
		var busy, highest atomic.Int32
		peak := func() func() {
			now := busy.Add(1)
			for {
				before := highest.Load()
				if now <= before || highest.CompareAndSwap(before, now) {
					break
				}
			}
			time.Sleep(100 * time.Millisecond)
			return func() { busy.Add(-1) }
		}
		var yet atomic.Bool
		rig.provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			defer peak()()
			if yet.Load() && req.Reference.Address.ID == "o0" {
				time.Sleep(5 * time.Second)
			}
			return batchDeleteRecord(req), nil
		}
		send := rig.provider.MutateFunc
		rig.provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
			defer peak()()
			return send(ctx, req)
		}
		ask, yes := deleteDialog(t, rig.ctrl, objects(26)...)
		asked := ask()
		require.EqualValues(t, 8, highest.Swap(0), "the question's reads")
		yet.Store(true)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, err := yes(asked)
			assert.NoError(t, err)
		}()
		time.Sleep(4 * time.Second)
		require.Equal(t, 25, rig.sentCount(), "all but the slow one are sent")
		<-done
		require.EqualValues(t, 8, highest.Load(), "after the yes")
		require.Equal(t, 26, rig.sentCount())
		rig.ctrl.StopConsent()
	})
}

// A provider that answers one at a time keeps the others waiting: that wait is not their ten seconds.
func TestAProviderThatAnswersOneAtATimeLosesNoObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeleteRig(t)
		// A channel, and not a mutex: a wait on it lets the bubble's clock go on.
		turn := make(chan struct{}, 1)
		var yet atomic.Bool
		serve := func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			if yet.Load() {
				time.Sleep(1500 * time.Millisecond)
			}
		}
		rig.provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			serve()
			return batchDeleteRecord(req), nil
		}
		send := rig.provider.MutateFunc
		rig.provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
			serve()
			return send(ctx, req)
		}
		ask, yes := deleteDialog(t, rig.ctrl, objects(16)...)
		asked := ask()
		yet.Store(true)
		_, err := yes(asked)
		require.NoError(t, err)
		require.Equal(t, 16, rig.sentCount())
		rig.ctrl.StopConsent()
	})
}

// slowLinkGraph reads the links of an object in six seconds once the person said yes.
type slowLinkGraph struct {
	linkingGraph
	yet *atomic.Bool
}

func (g slowLinkGraph) LinkedResources(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) *access.LinkedEvidence {
	if g.yet.Load() {
		time.Sleep(6 * time.Second)
	}
	return nil
}

// The server answers with the record it was asked for: what is read of the links after it is no silence of the server.
func TestTheRecordsAnswerIsTheServers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeleteRig(t)
		var yet atomic.Bool
		rig.ctrl.SetDependents(slowLinkGraph{linkingGraph: linkingGraph{linked: nil}, yet: &yet})
		rig.provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			if yet.Load() {
				time.Sleep(6 * time.Second)
			}
			return batchDeleteRecord(req), nil
		}
		ask, yes := deleteDialog(t, rig.ctrl, "one")
		asked := ask()
		yet.Store(true)
		_, err := yes(asked)
		require.NoError(t, err)
		require.Equal(t, 1, rig.sentCount())
		rig.ctrl.StopConsent()
	})
}
