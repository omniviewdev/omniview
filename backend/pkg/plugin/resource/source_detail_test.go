package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// openDetail opens the page of one object for a window, as a page does, and syncs it.
func (r *audienceRig) openDetail(ctx context.Context, t *testing.T, id, incarnation string) viewdata.Opened {
	t.Helper()
	detail, err := r.ctrl.ViewArm().Open(ctx, objectBindingOf(r.target, id, incarnation), viewdata.Reader{})
	require.NoError(t, err)
	require.NoError(t, r.ctrl.ViewArm().Sync(ctx, detail.ViewID))
	synctest.Wait()
	return detail
}

// heldList opens the list for a window and answers it with the observations.
func (r *audienceRig) heldList(ctx context.Context, t *testing.T, rows ...resourcev2.SourceObservation) (viewdata.Opened, scriptedSourceOpen) {
	t.Helper()
	list := r.open(ctx, t)
	open := sourceNextOpen(t, r.provider.scriptedSourceProvider)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: rows}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	synctest.Wait()
	return list, open
}

func (r *audienceRig) phase(t *testing.T, view viewdata.Opened) viewdata.Phase {
	t.Helper()
	return lastBindingEvent(t, r, view).State.Phase
}

func removed(open scriptedSourceOpen, id, incarnation string) {
	reference := coverageObservation(open.request.Target, id, incarnation, "1").Record.Reference
	sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &reference}}}})
}

func TestADetailFollowsItsObjectInTheListThatIsHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		target := rig.target.Target
		list, open := rig.heldList(ctx, t, coverageObservation(target, "a", "first", "1"), coverageObservation(target, "b", "first", "1"))
		_, other := rig.window(t)

		detail, beside := rig.openDetail(ctx, t, "a", "first"), rig.openDetail(other, t, "a", "first")
		require.Empty(t, rig.provider.opens, "the plugin is asked nothing for an object that the host holds")
		require.Equal(t, 1, rig.sessions())
		for _, view := range []viewdata.Opened{detail, beside} {
			end := lastBindingEvent(t, rig, view)
			require.Equal(t, viewdata.PhaseReady, end.State.Phase)
			require.Equal(t, viewdata.FreshnessLive, end.State.Freshness)
			require.Equal(t, "1", *end.Status.Count.Value)
			require.Equal(t, []string{"a"}, rig.rows(t, view))
		}

		before := len(rig.events.EventsWithKey(detail.ViewID))
		upserted(open, coverageObservation(target, "b", "first", "2"))
		removed(open, "b", "first")
		synctest.Wait()
		require.Len(t, rig.events.EventsWithKey(detail.ViewID), before, "a change of its neighbour tells it nothing")
		upserted(open, coverageObservation(target, "a", "first", "2"))
		synctest.Wait()
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, detail))

		require.NoError(t, rig.ctrl.ViewArm().Close(ctx, list.ViewID))
		upserted(open, coverageObservation(target, "a", "first", "3"))
		synctest.Wait()
		require.Equal(t, []string{"a", "a", "a"}, rig.delivered(t, detail), "the list stays for the page that reads it")
		require.Empty(t, rig.provider.opens)
	})
}

// The page of an object is of that object, not of its name: one that is deleted is gone, and one that takes its name is another.
func TestADetailInAListIsToldThatItsObjectIsGoneAndReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		target := rig.target.Target
		_, open := rig.heldList(ctx, t, coverageObservation(target, "a", "first", "1"))
		detail, named := rig.openDetail(ctx, t, "a", "first"), rig.openDetail(ctx, t, "a", "")
		require.Empty(t, rig.provider.opens)

		removed(open, "a", "first")
		synctest.Wait()
		require.Equal(t, viewdata.PhaseNotFound, rig.phase(t, detail))
		require.Empty(t, rig.rows(t, detail))
		require.Equal(t, viewdata.PhaseNotFound, rig.phase(t, named))

		upserted(open, coverageObservation(target, "a", "second", "2"))
		synctest.Wait()
		require.Equal(t, viewdata.PhaseReplaced, rig.phase(t, detail))
		require.Empty(t, rig.rows(t, detail), "the page of the first is not told the second")
		require.Equal(t, viewdata.PhaseReady, rig.phase(t, named))
		require.Equal(t, []string{"a"}, rig.rows(t, named))

		require.NoError(t, rig.ctrl.ViewArm().Sync(ctx, detail.ViewID))
		synctest.Wait()
		require.Equal(t, viewdata.PhaseReplaced, rig.phase(t, detail))
		require.Empty(t, rig.rows(t, detail))
		require.Equal(t, "0", *lastBindingEvent(t, rig, detail).Status.Count.Value)
	})
}

func TestADetailThatTheListCannotServeAsksThePlugin(t *testing.T) {
	for name, tc := range map[string]struct {
		id       string
		end      string
		boundary *invocation.Boundary
	}{
		"an object that the list lacks":     {id: "b", end: resourcev2.EnumerationExhausted},
		"a list that rows are missing of":   {id: "a", end: resourcev2.EnumerationPartial},
		"a list that is still loading":      {id: "a"},
		"a reader that a policy may refuse": {id: "a", end: resourcev2.EnumerationExhausted, boundary: invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				if tc.boundary != nil {
					rig.ctrl.boundary = tc.boundary
				}
				_, ctx := rig.window(t)
				rig.open(ctx, t)
				held := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				sourceSend(held.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(held.request.Target, "a")}})
				if tc.end != "" {
					sourceSend(held.stream, sourceBoundary(tc.end))
				}
				synctest.Wait()
				detail := rig.openDetail(ctx, t, tc.id, "")
				sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				require.NotNil(t, rig.sessionOf(detail).object)
			})
		})
	}
}

// What the plugin says that a list left out may name other objects, and the page of one says no more than that something was.
func TestADetailInAListIsNotToldWhatTheListLeftOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(open.request.Target, "a")}})
		end := sourceBoundary(resourcev2.EnumerationExhausted)
		end.SnapshotEnd.Coverage.Limitations = []string{"secret-pod has no status"}
		sourceSend(open.stream, end)
		synctest.Wait()
		detail := rig.openDetail(ctx, t, "a", "")
		require.Empty(t, rig.provider.opens)
		require.Equal(t, []string{pointReadLimitation}, lastBindingEvent(t, rig, detail).Status.Coverage.Limitations)
	})
}

// A list that fails says nothing of the object, whose page opens a read of its own.
func TestADetailLeavesAListThatFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		_, open := rig.heldList(ctx, t, coverageObservation(rig.target.Target, "a", "first", "1"))
		detail := rig.openDetail(ctx, t, "a", "first")
		sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "no longer"}})
		synctest.Wait()
		require.Equal(t, sourceResetReopen, rig.lastReset(t, detail))
		again := rig.openDetail(ctx, t, "a", "first")
		sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		require.NotNil(t, rig.sessionOf(again).object)
	})
}

// A page of one object that is refreshed is told what the host follows. It does not make the host list a whole type again.
func TestARefreshedDetailInAListReadsNoListAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		rig.heldList(ctx, t, coverageObservation(rig.target.Target, "a", "first", "1"))
		detail := rig.openDetail(ctx, t, "a", "first")
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, detail.ViewID))
		synctest.Wait()
		require.Empty(t, rig.provider.opens)
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, detail))
		require.Equal(t, viewdata.PhaseReady, rig.phase(t, detail))
	})
}

// Every Kubernetes type is read by name when its page opens alone. The list holds the object as well, and its page reads it there.
func TestADetailOfATypeThatIsReadByNameFollowsItsObjectInTheList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		_, ctx := windowScope(t, ctrl)
		binding := resourcesBindingOf(target)
		binding.Type = pointWidgetType
		openBinding(ctx, t, ctrl, binding)
		open := sourceNextOpen(t, provider)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "1", "w1", "w2")}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		detail := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		synctest.Wait()
		noOpens(t, provider, "the page of an object of the list")
		require.Equal(t, []string{"w1"}, viewRows(t, events, detail))
		upserted(open, pointWidgetObservations(open.request.Target, "2", "w2")[0])
		upserted(open, pointWidgetObservations(open.request.Target, "2", "w1")[0])
		synctest.Wait()
		require.Equal(t, []string{"w1"}, viewIDs(t, events, detail))

		guarded := pointWidgetBinding(target.Target, "w1")
		guarded.Require = viewdata.RequirePointNotSensitive
		openBinding(ctx, t, ctrl, guarded)
		require.NotNil(t, sourceNextOpen(t, provider).request.Point, "a binding that says how its type must be read has a read of its own")
	})
}

func TestADetailOfAnotherAudienceNeverReadsTheListOfAWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
		_, ctx := rig.window(t)
		rig.open(ctx, t)
		snapshot(sourceNextOpen(t, rig.provider.scriptedSourceProvider), "a")
		synctest.Wait()

		agent := invocation.ForAgent("agent-session")
		t.Cleanup(func() { rig.ctrl.RetireSourceOwner(agent.Principal().Owner()) })
		_, err := rig.ctrl.ViewArm().Open(agent.Context(t.Context()), objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1, "an agent's detail opens a stream of its own: a window's list is never read for it")

		rig.ctrl.pluginsMu.RLock()
		generation := rig.ctrl.plugins["p1"]
		rig.ctrl.pluginsMu.RUnlock()
		want := sourceCover{pluginID: "p1", audience: access.AudienceOf(agent.Principal()), generation: generation, binding: sourceBinding{}, target: rig.target.Target, exact: false}
		require.Empty(t, rig.ctrl.sources.coverCandidates(want), "and no session of the window's audience is a candidate for the agent")
	})
}

func TestAListThatIsFilteredOrNarrowerThanAnObjectNeverServesIt(t *testing.T) {
	everyone := resourcev2.QueryScope{{Dimension: "team", Match: resourcev2.ScopeAny}, {Dimension: "region", Match: resourcev2.ScopeAny}}
	for _, tc := range []struct {
		name   string
		scope  resourcev2.QueryScope
		serves bool
	}{
		{"every team in every region", everyone, true},
		{"the team of the object", resourcev2.QueryScope{oneOfScope("team", "blue", "green"), {Dimension: "region", Match: resourcev2.ScopeAny}}, true},
		{"another team", resourcev2.QueryScope{oneOfScope("team", "red"), {Dimension: "region", Match: resourcev2.ScopeAny}}, false},
		{"a region that the plugin picks", resourcev2.QueryScope{{Dimension: "team", Match: resourcev2.ScopeAny}, oneOfScope("region", "east")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, provider, target := widgetsFixture(t, "team", "region")
				_, ctx := windowScope(t, ctrl)
				arm := ctrl.ViewArm()
				list := viewdata.ResourcesBinding{Plugin: "p1", Connection: "conn-1", Type: "acme::Widget", Scope: tc.scope, Representation: target.Target.Representation, Updates: viewdata.UpdatesIfSupported}
				listView, err := arm.Open(ctx, list, viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, arm.Sync(ctx, listView.ViewID))
				open := sourceNextOpen(t, provider)
				record := sourceTestRecord(open.request.Target, "one", "")
				record.Reference = *widgetBinding(target).Subject.Reference
				if tc.serves {
					sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
				}
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				synctest.Wait()

				detail, err := arm.Open(ctx, widgetBinding(target), viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, arm.Sync(ctx, detail.ViewID))
				synctest.Wait()
				if tc.serves {
					require.Empty(t, provider.opens, "the list holds the object: no stream is opened for its page")
				} else {
					require.Len(t, provider.opens, 1, "the list may not hold the object, or may hold less than the plugin gives for it: the detail asks the plugin")
				}
			})
		})
	}
}

func TestAScopeCoversAnotherByTheIdentityItHoldsAndNotByASelectionOnlyDimensionItDoesNot(t *testing.T) {
	identity := []resourcev2.Dimension{{Name: "team"}}
	everyValue := func(dimension string) resourcev2.ScopeConstraint {
		return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeAny}
	}
	for _, tc := range []struct {
		name         string
		outer, inner resourcev2.QueryScope
		want         bool
	}{
		{"the same scope", resourcev2.QueryScope{everyValue("team")}, resourcev2.QueryScope{everyValue("team")}, true},
		{"every value holds a value", resourcev2.QueryScope{everyValue("team")}, resourcev2.QueryScope{oneOfScope("team", "blue")}, true},
		{"values hold their subset", resourcev2.QueryScope{oneOfScope("team", "blue", "red")}, resourcev2.QueryScope{oneOfScope("team", "red")}, true},
		{"values do not hold every value", resourcev2.QueryScope{oneOfScope("team", "blue")}, resourcev2.QueryScope{everyValue("team")}, false},
		{"values do not hold another value", resourcev2.QueryScope{oneOfScope("team", "blue")}, resourcev2.QueryScope{oneOfScope("team", "blue", "red")}, false},
		{"a selector is the very selector", resourcev2.QueryScope{everyValue("team"), oneOfScope("name", "x", "y")}, resourcev2.QueryScope{oneOfScope("team", "blue"), oneOfScope("name", "y", "x")}, true},
		{"a selector does not hold another", resourcev2.QueryScope{everyValue("team"), oneOfScope("name", "x", "y")}, resourcev2.QueryScope{everyValue("team"), oneOfScope("name", "x")}, false},
		{"a selector does not hold a wider one", resourcev2.QueryScope{everyValue("team"), oneOfScope("name", "x")}, resourcev2.QueryScope{everyValue("team"), everyValue("name")}, false},
		{"every value of a selector is not narrowed by the host", resourcev2.QueryScope{everyValue("team"), everyValue("name")}, resourcev2.QueryScope{everyValue("team"), oneOfScope("name", "x")}, false},
		{"scopes of other dimensions", resourcev2.QueryScope{everyValue("team")}, resourcev2.QueryScope{everyValue("team"), everyValue("name")}, false},
	} {
		require.Equal(t, tc.want, scopeCovers(tc.outer, tc.inner, identity), tc.name)
	}

	address := resourcev2.ResourceAddress{Scope: []resourcev2.ScopeEntry{{Dimension: "team", Value: "blue"}}}
	require.True(t, addressWithinScope(address, resourcev2.QueryScope{everyValue("team")}))
	require.True(t, addressWithinScope(address, resourcev2.QueryScope{oneOfScope("team", "blue")}))
	require.False(t, addressWithinScope(address, resourcev2.QueryScope{oneOfScope("team", "red")}))
}

func TestTheProjectionOfADetailInAListIsItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		row := func(revision string) resourcev2.SourceObservation {
			o := podRow(open.request.Target, "a", revision, true, revision)
			o.Record.Body.Map["a/b"] = resourcev2.Value{Kind: "list", List: []resourcev2.Value{
				{Kind: "string", String: "private"},
				{Kind: "map", Map: map[string]resourcev2.Value{"~name": {Kind: "string", String: revision}, "extra": {Kind: "bool", Bool: true}}},
			}}
			return o
		}
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row("1")}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		arm := rig.ctrl.ViewArm()
		read := func(fields ...string) viewdata.Opened {
			detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{Projection: viewdata.Projection{Fields: fields}})
			require.NoError(t, err)
			require.NoError(t, arm.Sync(ctx, detail.ViewID))
			synctest.Wait()
			return detail
		}
		score, name, whole := read("/score"), read("/a~1b/1/~0name", "/missing"), read()
		upserted(open, row("2"))
		synctest.Wait()
		require.Empty(t, rig.provider.opens)
		for _, detail := range []viewdata.Opened{score, name, whole} {
			var generation string
			var revisions []string
			for _, emitted := range rig.events.EventsWithKey(detail.ViewID) {
				event := requireSourceViewEvent(t, emitted)
				// Sync may replace a snapshot that already committed. Check every projection, but count revisions in the final generation only.
				if event.ViewGeneration != generation {
					generation, revisions = event.ViewGeneration, revisions[:0]
				}
				for _, rec := range append(event.Records, event.Upserts...) {
					rev := *rec.Record.SourceRevision
					revisions = append(revisions, rev)
					body := viewdatatest.Exact(rec.Record).Map
					switch detail.ViewID {
					case score.ViewID:
						require.Equal(t, map[string]resourcev2.Value{"score": {Kind: "int64", Int: rev}}, body)
						require.Equal(t, "partial", rec.Record.Coverage.Kind)
					case name.ViewID:
						require.Len(t, body, 1)
						items := body["a/b"].List
						require.Len(t, items, 2)
						require.Equal(t, "null", items[0].Kind)
						require.Equal(t, map[string]resourcev2.Value{"~name": {Kind: "string", String: rev}}, items[1].Map)
					case whole.ViewID:
						require.Equal(t, "kept", body["outside"].String)
						require.Equal(t, "private", body["a/b"].List[0].String)
						require.Equal(t, "complete", rec.Record.Coverage.Kind)
					}
				}
			}
			require.Equal(t, []string{"1", "2"}, revisions)
		}
	})
}

// The reference of a page may name the dimensions of its object in another order than the plugin does.
func TestADetailIsToldThatItsObjectIsGoneInWhateverOrderItIsNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog := canonicalTestCatalog("p1", "native::Pod")
			descriptor := &catalog.Types[0]
			descriptor.IdentityDimensions = []resourcev2.Dimension{{Name: "team"}, {Name: "region"}}
			descriptor.QueryDimensions = descriptor.IdentityDimensions
			descriptor.Capabilities = append(descriptor.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Guarantee: resourcev2.ContinuityBestEffort})
			for i := range descriptor.Capabilities {
				descriptor.Capabilities[i].Scope = teamScope()
			}
			return catalog, nil
		})
		_, ctx := rig.window(t)
		record := sourceTestRecord(rig.target.Target, "a", "")
		record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "team", Value: "blue"}, {Dimension: "region", Value: "east"}}
		_, open := rig.heldList(ctx, t, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)})
		binding := objectBindingOf(rig.target, "a", "")
		binding.Subject.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "region", Value: "east"}, {Dimension: "team", Value: "blue"}}
		detail := openBinding(ctx, t, rig.ctrl, binding)
		synctest.Wait()
		require.Empty(t, rig.provider.opens)
		require.Equal(t, viewdata.PhaseReady, rig.phase(t, detail))
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &record.Reference}}}})
		synctest.Wait()
		require.Equal(t, viewdata.PhaseNotFound, rig.phase(t, detail))
		require.Empty(t, rig.rows(t, detail))
	})
}

// A list that is read again and says that rows are missing cannot tell whether the object is gone. The page asks the plugin.
func TestADetailLeavesAListThatCannotTellOfItsObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, _ := rig.heldList(ctx, t, coverageObservation(rig.target.Target, "a", "first", "1"))
		detail := rig.openDetail(ctx, t, "a", "first")
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, list.ViewID))
		sourceSend(sourceNextOpen(t, rig.provider.scriptedSourceProvider).stream, sourceBoundary(resourcev2.EnumerationPartial))
		synctest.Wait()
		require.Equal(t, sourceResetReopen, rig.lastReset(t, detail))
		again := rig.openDetail(ctx, t, "a", "first")
		sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		require.NotNil(t, rig.sessionOf(again).object)
	})
}

// A list goes on under a new authority. An object of the former one is not of it, and is not said to be gone.
func TestADetailOfAnotherAuthorityThanItsListIsAskedToOpenAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog := newBumpableCatalog(t)
		rig := newAudienceRig(t, catalog.get)
		_, ctx := rig.window(t)
		rig.heldList(ctx, t, coverageObservation(rig.target.Target, "a", "first", "1"))
		detail := rig.openDetail(ctx, t, "a", "first")
		require.Empty(t, rig.provider.opens)
		catalog.rebind(t, rig)
		synctest.Wait()
		require.Equal(t, sourceResetReopen, rig.lastReset(t, detail))
		_, err := rig.ctrl.ViewArm().Open(ctx, objectBindingOf(rig.target, "a", "first"), viewdata.Reader{})
		require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(err))
	})
}

// A window that closes its list keeps no search of its rows for the page of one of them.
func TestTheSearchOfAListEndsWithTheListAndNotWithAPageInIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		window, ctx := rig.window(t)
		list, _ := rig.heldList(ctx, t, coverageObservation(rig.target.Target, "a", "first", "1"))
		detail := rig.openDetail(ctx, t, "a", "first")
		session := rig.sessionOf(detail)
		searches := func() bool {
			session.mu.Lock()
			defer session.mu.Unlock()
			return session.searchActors[window.Principal().Owner()] != nil
		}
		require.True(t, searches())
		require.NoError(t, rig.ctrl.ViewArm().Close(ctx, list.ViewID))
		synctest.Wait()
		require.False(t, searches())
		require.True(t, rig.hasView(detail))
	})
}

// A read that follows a record reads the list that the page of the record reads: it opens nothing, and hears of its record alone.
func TestAFollowOfARecordReadsTheListThatIsHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		_, ctx := windowScope(t, ctrl)
		binding := resourcesBindingOf(target)
		binding.Type = pointWidgetType
		openBinding(ctx, t, ctrl, binding)
		open := sourceNextOpen(t, provider)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "1", "w1", "w2")}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		var heard atomic.Int32
		var ended atomic.Pointer[error]
		reference := pointWidgetObservations(open.request.Target, "1", "w1")[0].Record.Reference
		stop, err := (&readHost{c: ctrl}).FollowRecord(ctx, viewdata.FollowRecord{Plugin: "p1", Route: target.Target.Route, Reference: reference}, func(err error) {
			if err != nil {
				ended.Store(&err)
			}
			heard.Add(1)
		})
		require.NoError(t, err)
		noOpens(t, provider, "a follow of a record of the list")

		upserted(open, pointWidgetObservations(open.request.Target, "2", "w2")[0])
		synctest.Wait()
		require.Zero(t, heard.Load(), "a change of its neighbour tells it nothing")
		upserted(open, pointWidgetObservations(open.request.Target, "2", "w1")[0])
		synctest.Wait()
		require.EqualValues(t, 1, heard.Load())
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &reference}}}})
		synctest.Wait()
		require.EqualValues(t, 2, heard.Load())
		require.Nil(t, ended.Load())
		stop()
	})
}
