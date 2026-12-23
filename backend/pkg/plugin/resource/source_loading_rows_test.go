package resource

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The stream is the only source of rows. An independent enumeration would see a different revision.
type loadingRig struct {
	*audienceRig
	reads atomic.Int32
}

func newLoadingRig(t *testing.T) *loadingRig {
	t.Helper()
	rig := &loadingRig{audienceRig: newAudienceRig(t, nil)}
	rig.provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		rig.reads.Add(1)
		return resourcev2.SourcePage{Records: []resourcev2.Record{sourceTestRecord(request.Target, "newer", "")}, Count: resourcev2.Count{Kind: "unknown"}, Coverage: resourcev2.Coverage{Kind: "complete"}, Consistency: "bestEffort"}, nil
	}
	return rig
}

func (r *loadingRig) open(ctx context.Context, t *testing.T, projection viewdata.Projection) viewdata.Opened {
	t.Helper()
	arm := r.ctrl.ViewArm()
	view, err := arm.Open(ctx, resourcesBindingOf(r.target), viewdata.Reader{Projection: projection})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(ctx, view.ViewID))
	return view
}

func (r *loadingRig) upstream(t *testing.T) scriptedSourceOpen {
	t.Helper()
	synctest.Wait()
	opens, _ := r.provider.drain()
	require.Len(t, opens, 1)
	return opens[0]
}

func stageRows(open scriptedSourceOpen, ids ...string) {
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(open.request.Target, ids...)}})
	synctest.Wait()
}

func (r *loadingRig) eventsOf(t *testing.T, view viewdata.Opened) []viewdata.Event {
	t.Helper()
	var events []viewdata.Event
	for _, emitted := range r.events.EventsWithKey(view.ViewID) {
		events = append(events, requireSourceViewEvent(t, emitted))
	}
	return events
}

func idsOf(records []viewdata.ViewRecord) []string {
	ids := make([]string, len(records))
	for i, record := range records {
		ids[i] = record.Record.Reference.Address.ID
	}
	return ids
}

func TestFirstSyncAfterSourceCompletionDeliversOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLoadingRig(t)
		_, ctx := rig.window(t)
		arm := rig.ctrl.ViewArm()
		view, err := arm.Open(ctx, resourcesBindingOf(rig.target), viewdata.Reader{})
		require.NoError(t, err)
		snapshot(rig.upstream(t), "pod")
		synctest.Wait()
		require.Empty(t, rig.eventsOf(t, view))

		require.NoError(t, arm.Sync(ctx, view.ViewID))
		synctest.Wait()
		events := rig.eventsOf(t, view)
		require.Len(t, events, 2)
		require.Equal(t, "snapshot", events[0].Kind)
		require.Equal(t, "pod", events[0].Records[0].Record.Reference.Address.ID)
		require.Equal(t, "snapshotEnd", events[1].Kind)
		require.Equal(t, events[0].ViewGeneration, events[1].ViewGeneration)
		time.Sleep(2 * viewdata.BatchInterval)
		synctest.Wait()
		require.Len(t, rig.eventsOf(t, view), 2)
	})
}

// Hold the native queue between publication and its recipient check.
type heldWindows struct {
	inner   viewdata.Windows
	entered chan struct{}
	release chan struct{}
}

func (w *heldWindows) WindowOf(owner string) (application.Window, error) {
	w.entered <- struct{}{}
	<-w.release
	return w.inner.WindowOf(owner)
}

// Retire just the live controller binding. The session's own stamp has not moved yet.
func (r *loadingRig) retireBinding(change string) {
	c := r.ctrl
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	plugin := c.plugins["p1"]
	connection := r.target.Target.Route.Connection
	switch change {
	case "generation":
		delete(c.plugins, "p1")
	case "epoch":
		if plugin.sourceEpoch == nil {
			plugin.sourceEpoch = make(map[string]uint64)
		}
		plugin.sourceEpoch[connection]++
	case "authority":
		delete(plugin.catalogBindings, connection)
	}
}

func TestLoadingRowsNeedTheLiveBinding(t *testing.T) {
	for _, change := range []string{"generation", "epoch", "authority"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newLoadingRig(t)
				_, ctx := rig.window(t)
				opened := rig.open(ctx, t, viewdata.Projection{})
				upstream := rig.upstream(t)
				s := rig.sessionOf(opened)
				v := s.views[opened.ViewID]
				rig.retireBinding(change)
				stageRows(upstream, "stale")
				require.Empty(t, rig.delivered(t, opened))
				require.Zero(t, v.sequence, "no row was told, even to the view's own queue")
				require.Zero(t, s.viewTransientLedger.used)
			})
		})
	}
}

func TestALoadingViewTakesOneWindowSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLoadingRig(t)
		_, ctx := rig.window(t)
		schemas := rig.ctrl.SchemaArm()
		schema := schemaViewBinding(rig.target.Target.Type, "")
		open := func() error {
			_, err := schemas.Open(ctx, schema, viewdata.Reader{})
			return err
		}
		view := rig.open(ctx, t, viewdata.Projection{})
		stageRows(rig.upstream(t), "r1")
		require.Equal(t, []string{"r1"}, rig.delivered(t, view))
		for range viewdata.MaxWindowViews - 1 {
			require.NoError(t, open())
		}
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(open()))
		require.NoError(t, rig.ctrl.ViewArm().Close(ctx, view.ViewID))
		synctest.Wait()
		require.NoError(t, open())
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(open()))
	})
}

func TestLoadingRowsNeverCrossAudiences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLoadingRig(t)
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
		_, wctx := rig.window(t)
		agent := invocation.ForAgent("agent-session")
		t.Cleanup(func() { rig.ctrl.RetireSourceOwner(agent.Principal().Owner()) })
		windowView := rig.open(wctx, t, viewdata.Projection{})
		window := rig.upstream(t)
		agentView := rig.open(agent.Context(t.Context()), t, viewdata.Projection{})
		other := rig.upstream(t)
		stageRows(window, "window")
		stageRows(other, "agent")
		require.Equal(t, 2, rig.sessions())
		require.Equal(t, []string{"window"}, rig.delivered(t, windowView))
		require.Equal(t, []string{"agent"}, rig.delivered(t, agentView))
		require.Zero(t, rig.reads.Load())
	})
}

// windowHolds is what a window holds of a view after its events: the rows of its snapshot from the first chunk on, and whether the snapshot ended.
func windowHolds(t *testing.T, events []viewdata.Event) ([]string, bool) {
	t.Helper()
	ended := false
	held := map[string]bool{}
	generation, sequence := "", 0
	for _, event := range events {
		if event.Kind == viewdata.KindReset {
			held, generation, ended = map[string]bool{}, "", false
			continue
		}
		if event.ViewGeneration != generation {
			require.Empty(t, generation, "a generation is left by a reset and by nothing else")
			generation, sequence = event.ViewGeneration, 0
		}
		sequence++
		require.Equal(t, strconv.Itoa(sequence), event.Sequence)
		for _, row := range event.Records {
			id := row.Record.Reference.Address.ID
			require.False(t, held[id], "%s is told twice", id)
			held[id] = true
		}
		ended = ended || event.Kind == "snapshotEnd"
	}
	return slices.Sorted(maps.Keys(held)), ended
}

func numberedIDs(from, to int) []string {
	ids := make([]string, 0, to-from)
	for i := from; i < to; i++ {
		ids = append(ids, "row-"+strconv.Itoa(10000+i))
	}
	return ids
}

// stageMany stages the rows in the largest frames that a source may send.
func stageMany(open scriptedSourceOpen, ids []string) {
	for batch := range slices.Chunk(ids, defaultSourceMaxBatchItems) {
		stageRows(open, batch...)
	}
}

func endSnapshot(open scriptedSourceOpen) {
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	synctest.Wait()
}

func TestAViewIsToldTheRowsOfASnapshotThatIsStillRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLoadingRig(t)
		scope, ctx := rig.window(t)
		view := rig.open(ctx, t, viewdata.Projection{})
		upstream := rig.upstream(t)
		require.Empty(t, rig.eventsOf(t, view))
		stageRows(upstream, "r3", "r1", "r2")
		events := rig.eventsOf(t, view)
		require.Equal(t, []string{"snapshot"}, kindsOf(events))
		first := events[0]
		require.Equal(t, []string{"r3", "r1", "r2"}, idsOf(first.Records))
		require.Equal(t, "snapshotting", first.Status.State)
		require.Equal(t, resourcev2.Count{Kind: "unknown"}, first.Status.Count)
		key, err := viewdata.KeyOf(access.AudienceOf(scope.Principal()), resourcesBindingOf(rig.target), graphquery.DetailTrimmed)
		require.NoError(t, err)
		require.Equal(t, viewdata.DataState{
			Phase: viewdata.PhaseLoading, Freshness: viewdata.FreshnessStale, Coverage: viewdata.CoveragePartial,
			Source: viewdata.StateSource{Owner: viewdata.OwnerSessions, Key: key.String()},
		}, *first.State)

		stageRows(upstream, "r4")
		require.Len(t, rig.eventsOf(t, view), 1, "less than a chunk waits for more")
		endSnapshot(upstream)
		events = rig.eventsOf(t, view)
		require.Equal(t, []string{"snapshot", "snapshot", "snapshotEnd"}, kindsOf(events))
		require.Equal(t, []string{"r4"}, idsOf(events[1].Records), "the end follows with the rows that were not told")
		require.Nil(t, events[1].Status, "only the first chunk of rows that are still read carries the status")
		rows, ended := windowHolds(t, events)
		require.Equal(t, []string{"r1", "r2", "r3", "r4"}, rows)
		require.True(t, ended)
		require.Equal(t, viewdata.PhaseReady, events[2].State.Phase)
		require.Equal(t, viewdata.CoverageComplete, events[2].State.Coverage)
		require.Zero(t, rig.reads.Load(), "no second provider read")

		s := rig.sessionOf(view)
		require.Nil(t, s.stagedOrder)
		require.Zero(t, s.viewTransientLedger.used)
	})
}

func TestALongSnapshotIsToldInChunksAndEachRowOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLoadingRig(t)
		_, actx := rig.window(t)
		_, bctx := rig.window(t)
		early := rig.open(actx, t, viewdata.Projection{})
		upstream := rig.upstream(t)
		ids := numberedIDs(0, 3*sourceViewChunkRecords)
		stageMany(upstream, ids[:2*sourceViewChunkRecords])
		late := rig.open(bctx, t, viewdata.Projection{})
		synctest.Wait()
		before, _ := windowHolds(t, rig.eventsOf(t, late))
		require.Equal(t, ids[:2*sourceViewChunkRecords], before, "a reader that comes later is told what the session holds")
		stageMany(upstream, ids[2*sourceViewChunkRecords:])
		endSnapshot(upstream)
		for _, view := range []viewdata.Opened{early, late} {
			events := rig.eventsOf(t, view)
			rows, ended := windowHolds(t, events)
			require.Equal(t, ids, rows)
			require.True(t, ended)
			for _, event := range events {
				require.LessOrEqual(t, len(event.Records), sourceViewChunkRecords)
			}
		}

		sourceSend(upstream.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &observationsOf(upstream.request.Target, "new")[0]}}}})
		time.Sleep(2 * viewdata.BatchInterval)
		synctest.Wait()
		events := rig.eventsOf(t, early)
		require.Contains(t, kindsOf(events), viewdata.KindChanges)
		rows, _ := windowHolds(t, events)
		require.Equal(t, ids, rows, "changes go on in the generation of the snapshot")
	})
}

// A source may list a row again before its snapshot ends. The later one is told, also to a view that was told the earlier one.
func TestARowThatIsStagedAgainIsToldAsItIsNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLoadingRig(t)
		_, ctx := rig.window(t)
		view := rig.open(ctx, t, viewdata.Projection{})
		upstream := rig.upstream(t)
		stageRows(upstream, "r1", "r2")
		again := observationsOf(upstream.request.Target, "r1", "r3")
		again[0].Record.Body.Map["name"] = resourcev2.Value{Kind: "string", String: "later"}
		for range 2 {
			sourceSend(upstream.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: again}})
			synctest.Wait()
		}
		endSnapshot(upstream)
		events := rig.eventsOf(t, view)
		require.Equal(t, []string{"snapshot", "snapshot", "snapshotEnd"}, kindsOf(events))
		require.ElementsMatch(t, []string{"r1", "r3"}, idsOf(events[1].Records))
		for _, row := range events[1].Records {
			if row.Record.Reference.Address.ID == "r1" {
				require.Equal(t, "later", viewdatatest.Exact(row.Record).Map["name"].String)
			}
		}
	})
}

// The host knows the visuals of a row once the snapshot is committed. A row that was told before that is told again with them.
func TestARowToldWhileItsListLoadsIsToldItsVisualsAtTheEnd(t *testing.T) {
	ctrl, events, provider, target, _, _ := visualFixture(t)
	view := sourceTestOpen(t, ctrl, target)
	open := nextOpenOf(t, provider, visualPodType)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		tiered(target.Target, "gold", "gold", nil), tiered(target.Target, "plain", "silver", nil),
	}}})
	first := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool { return e.Kind == sourceEventSnapshot && len(e.Records) == 2 })
	require.Nil(t, recordsByID(first.Records)["gold"].Visuals)

	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	last := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool { return e.Kind == sourceEventSnapshot && len(e.Records) == 1 })
	require.Equal(t, first.ViewGeneration, last.ViewGeneration)
	require.Equal(t, []string{"gold"}, idsOf(last.Records))
	require.Equal(t, "gold", last.Records[0].Visuals.Self.Identity)
}

// A source that lists the same rows over and over makes the session keep the order of the rows it holds, and not of every time they were listed.
func TestTheOrderOfLoadingRowsIsBoundedByTheRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLoadingRig(t)
		_, ctx := rig.window(t)
		view := rig.open(ctx, t, viewdata.Projection{})
		upstream := rig.upstream(t)
		stageRows(upstream, "r1", "r2")
		s := rig.sessionOf(view)
		for range 3 * sourceViewChunkRecords {
			stageRows(upstream, "r1")
			require.LessOrEqual(t, len(s.stagedOrder), 4+sourceViewChunkRecords)
		}
		endSnapshot(upstream)
		var held []string
		ended := false
		for _, event := range rig.eventsOf(t, view) {
			if event.Kind == viewdata.KindReset {
				held = nil
			}
			held, ended = append(held, idsOf(event.Records)...), event.Kind == "snapshotEnd"
		}
		slices.Sort(held)
		require.Equal(t, []string{"r1", "r2"}, slices.Compact(held))
		require.True(t, ended)
	})
}

func TestLoadingRowsWaitForTheListenerOfTheirOwnView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLoadingRig(t)
		_, actx := rig.window(t)
		_, bctx := rig.window(t)
		arm := rig.ctrl.ViewArm()
		opened := func(ctx context.Context) viewdata.Opened {
			view, err := arm.Open(ctx, resourcesBindingOf(rig.target), viewdata.Reader{})
			require.NoError(t, err)
			return view
		}
		a := opened(actx)
		upstream := rig.upstream(t)
		stageRows(upstream, "r2", "r1")
		b := opened(bctx)
		synctest.Wait()
		require.Empty(t, rig.eventsOf(t, a))
		require.NoError(t, arm.Sync(bctx, b.ViewID))
		synctest.Wait()
		require.Empty(t, rig.eventsOf(t, a), "another window's Sync releases nothing")
		require.Equal(t, []string{"r2", "r1"}, idsOf(rig.eventsOf(t, b)[0].Records))
		require.NoError(t, arm.Sync(actx, a.ViewID))
		synctest.Wait()
		require.Equal(t, []string{"r2", "r1"}, idsOf(rig.eventsOf(t, a)[0].Records))
		require.NotEqual(t, rig.eventsOf(t, a)[0].Records[0].Key, rig.eventsOf(t, b)[0].Records[0].Key)
	})
}

// A reader that lost its place asks to sync. It is told the rows again from the first, in another generation.
func TestASyncWhileTheSnapshotIsReadTellsTheRowsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLoadingRig(t)
		_, ctx := rig.window(t)
		view := rig.open(ctx, t, viewdata.Projection{})
		upstream := rig.upstream(t)
		stageRows(upstream, "r1", "r2")
		require.NoError(t, rig.ctrl.ViewArm().Sync(ctx, view.ViewID))
		synctest.Wait()
		events := rig.eventsOf(t, view)
		require.Equal(t, []string{"snapshot", viewdata.KindReset, "snapshot"}, kindsOf(events))
		require.Equal(t, []string{"r1", "r2"}, idsOf(events[2].Records))
		endSnapshot(upstream)
		rows, ended := windowHolds(t, rig.eventsOf(t, view))
		require.Equal(t, []string{"r1", "r2"}, rows)
		require.True(t, ended)
	})
}

// The rows of a snapshot that never ends are taken back: by the reset of a stream that broke, before the next one is read, and by a failure.
func TestASnapshotThatBreaksTakesItsRowsBack(t *testing.T) {
	for _, end := range []struct {
		name string
		err  error
	}{
		{"a stream that broke is read again", nil},
		{"a stream that failed", resourcev2.NewError("PROVIDER_ERROR", "broken")},
		{"a refusal", resourcev2.NewError("FORBIDDEN", "no")},
	} {
		t.Run(end.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newLoadingRig(t)
				_, ctx := rig.window(t)
				view := rig.open(ctx, t, viewdata.Projection{})
				upstream := rig.upstream(t)
				stageRows(upstream, "r1", "r2")
				require.Equal(t, []string{"r1", "r2"}, rig.delivered(t, view))
				if s := rig.sessionOf(view); end.err == nil {
					upstream.stream.Close()
				} else {
					s.receiveError(s.generation, end.err)
				}
				synctest.Wait()
				rows, ended := windowHolds(t, rig.eventsOf(t, view))
				require.Empty(t, rows)
				require.Equal(t, end.err != nil, ended)
				if end.err != nil {
					events := rig.eventsOf(t, view)
					require.Equal(t, "failed", events[len(events)-1].Status.State)
					return
				}
				time.Sleep(sourceReopenBackoff[0])
				next := rig.upstream(t)
				stageRows(next, "r2")
				endSnapshot(next)
				rows, ended = windowHolds(t, rig.eventsOf(t, view))
				require.Equal(t, []string{"r2"}, rows)
				require.True(t, ended)
			})
		})
	}
}

func TestRowsThatFindNoRoomGoWithTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLoadingRig(t)
		_, actx := rig.window(t)
		_, bctx := rig.window(t)
		arm := rig.ctrl.ViewArm()
		crowded, err := arm.Open(actx, resourcesBindingOf(rig.target), viewdata.Reader{})
		require.NoError(t, err)
		named := rig.open(bctx, t, viewdata.Projection{Fields: []string{"/name"}})
		upstream := rig.upstream(t)
		v := rig.sessionOf(crowded).views[crowded.ViewID]
		limit := v.transientLedger.limit()
		require.True(t, v.transientLedger.reserve(limit))
		require.NoError(t, arm.Sync(actx, crowded.ViewID))
		rows := observationsOf(upstream.request.Target, "wide", "next")
		// Its bound is over a batch and its JSON is not: it takes a chunk of its own when the snapshot ends.
		rows[0].Record.Body.Map["blob"] = resourcev2.Value{Kind: "string", String: strings.Repeat("x", viewdata.BatchBytes/jsonByteExpansion)}
		sourceSend(upstream.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: rows}})
		synctest.Wait()
		require.Empty(t, rig.eventsOf(t, crowded))
		require.Equal(t, []string{"wide", "next"}, idsOf(rig.eventsOf(t, named)[0].Records), "a reader pays for the fields it names")
		v.transientLedger.release(limit)
		endSnapshot(upstream)
		for _, view := range []viewdata.Opened{crowded, named} {
			names, ended := windowHolds(t, rig.eventsOf(t, view))
			require.Equal(t, []string{"next", "wide"}, names)
			require.True(t, ended)
		}
	})
}

// The host is asked about a reader when a chunk is made and when its window takes it. A refused reader is told no row, and what a chunk held is let go.
func TestLoadingRowsAreForAdmittedReaders(t *testing.T) {
	for _, at := range []string{"the chunk", "the hand-over", "the commit"} {
		t.Run(at, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newLoadingRig(t)
				gate := rig.gate()
				_, actx := rig.window(t)
				b, bctx := rig.window(t)
				held := &heldWindows{inner: testViewWindows{emitter: rig.events}, entered: make(chan struct{}, 8), release: make(chan struct{})}
				if at == "the hand-over" {
					rig.ctrl.sources.delivery.SetWindows(held)
				}
				allowed, refused := rig.open(actx, t, viewdata.Projection{}), rig.open(bctx, t, viewdata.Projection{})
				upstream := rig.upstream(t)
				if at == "the chunk" {
					gate.refuse(b)
				}
				stageRows(upstream, "r1", "r2")
				if at != "the chunk" {
					gate.refuse(b)
				}
				close(held.release)
				endSnapshot(upstream)
				require.False(t, rig.hasView(refused))
				rows, ended := windowHolds(t, rig.eventsOf(t, refused))
				require.Empty(t, rows)
				require.False(t, ended)
				if at != "the commit" {
					require.Empty(t, rig.delivered(t, refused))
				}
				rows, ended = windowHolds(t, rig.eventsOf(t, allowed))
				require.Equal(t, []string{"r1", "r2"}, rows)
				require.True(t, ended)
				require.Zero(t, rig.sessionOf(allowed).viewTransientLedger.used)
			})
		})
	}
}
