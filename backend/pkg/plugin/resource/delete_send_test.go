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
	"github.com/omniviewdev/omniview/backend/pkg/actions"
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

// No DELETE leaves later than two minutes after its yes, however late what stands before its gate answers.
func TestADeleteWhoseCatalogAnswersLateIsNotSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeleteRig(t)
		var reread atomic.Bool
		rig.provider.GetFunc = func(ctx context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			if actions.AfterYes(ctx) {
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
		began := time.Now()
		_, err := yes(asked)
		require.Equal(t, "No answer. Nothing was sent.", requireAppError(t, err).Detail)
		require.Equal(t, 2*time.Minute, time.Since(began), "the wait ends with the yes")
		time.Sleep(time.Hour)
		require.Zero(t, rig.sentCount())
		rig.ctrl.StopConsent()
	})
}

// What the two minutes did not reach was never asked about.
func TestWhatTheTimeDidNotReachIsSaidSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeleteRig(t)
		send := rig.provider.MutateFunc
		rig.provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
			time.Sleep(3 * time.Minute)
			return send(ctx, req)
		}
		ask, yes := deleteDialog(t, rig.ctrl, objects(10)...)
		result, err := yes(ask())
		require.NoError(t, err)
		require.Equal(t, 8, rig.sentCount())
		for _, outcome := range result.Delete.Outcomes[8:] {
			require.Equal(t, "Not reached in time. Nothing was sent.", outcome.Error.Detail)
		}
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
