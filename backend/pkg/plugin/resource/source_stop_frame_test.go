package resource

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// heldContext holds the second session that asks it for its admission, so that the first one stays as an invalidation
// left it: retired and out of the coordinator, and not closed yet.
type heldContext struct {
	context.Context
	asked   *atomic.Int32
	first   *atomic.Pointer[sourceSession]
	session *sourceSession
	held    chan struct{}
	resume  chan struct{}
}

func (c heldContext) Value(key any) any {
	if _, admission := key.(sourceEpochKey); admission {
		switch c.asked.Add(1) {
		case 1:
			c.first.Store(c.session)
		case 2:
			close(c.held)
			<-c.resume
		}
	}
	return c.Context.Value(key)
}

// A frame of a listing that arrives while its connection stops is not taken: the session has let go of what it would be
// put in.
func TestAFrameThatArrivesWhileTheConnectionStopsIsNotTaken(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	other := admittedReadTarget(t, ctrl, "p1", "conn-2", "native::Pod")
	generations := make(map[*sourceSession]string)
	for _, read := range []ResolvedTarget{target, other} {
		sourceTestOpen(t, ctrl, read)
		open := sourceNextOpen(t, provider)
		ctrl.sources.mu.Lock()
		for _, s := range ctrl.sources.sessions {
			if s.target.Route.Connection == read.Target.Route.Connection {
				generations[s] = open.request.Generation
			}
		}
		ctrl.sources.mu.Unlock()
	}
	require.Len(t, generations, 2)
	var asked atomic.Int32
	var first atomic.Pointer[sourceSession]
	held, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	for s := range generations {
		s.mu.Lock()
		s.ctx = heldContext{Context: s.ctx, asked: &asked, first: &first, session: s, held: held, resume: resume}
		s.mu.Unlock()
	}
	ctrl.pluginsMu.Lock()
	ctrl.plugins["p1"].sourceEpoch = map[string]uint64{"conn-1": 1, "conn-2": 1}
	ctrl.pluginsMu.Unlock()
	go func() {
		defer close(done)
		ctrl.sources.invalidate("p1", "")
	}()
	<-held
	defer func() {
		close(resume)
		<-done
	}()

	s := first.Load()
	observation := resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(s.target, "late", ""))}
	descriptor := canonicalTestCatalog("p1", s.target.Type).Types[0]
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.receivingLocked(generations[s], nil) {
		_, err := s.applyLocked(
			resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{observation}}},
			sourceFrameContext{ctx: s.ctx, target: s.target, descriptor: &descriptor},
		)
		require.NoError(t, err)
	}
	require.Empty(t, s.staging)
}
