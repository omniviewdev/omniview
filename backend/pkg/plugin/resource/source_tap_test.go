package resource

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func ptrOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// openedBeside opens a list of the rig's Pods for a window, answers it with the rows, and opens the detail of one Pod for the same window. It returns the list's view, the stream the plugin
// opened for the list, and the detail's view.
func openedBeside(ctx context.Context, t *testing.T, rig *audienceRig, pod, incarnation string, rows ...string) (viewdata.Opened, scriptedSourceOpen, viewdata.Opened) {
	t.Helper()
	list := rig.open(ctx, t)
	open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
	snapshot(open, rows...)
	synctest.Wait()
	arm := rig.ctrl.ViewArm()
	detail, err := arm.Open(ctx, objectBindingOf(rig.target, pod, incarnation), viewdata.Reader{})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(ctx, detail.ViewID))
	synctest.Wait()
	return list, open, detail
}

func TestAPodsDetailBesideItsListReadsTheListAndAsksThePluginNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, open, detail := openedBeside(ctx, t, rig, "a", "", "a", "b")
		opens, _ := rig.provider.drain()
		require.Empty(t, opens, "a Pods list with a Pod's detail open is one plugin watch")
		require.Equal(t, 2, rig.sessions(), "the detail is a session of its own, with the readers and the admission of its own")

		end := lastBindingEvent(t, rig, detail)
		require.Equal(t, viewdata.PhaseReady, end.State.Phase)
		require.Equal(t, viewdata.FreshnessLive, end.State.Freshness)
		requireCoverageRows(t, rig.events, detail, end, "a")

		upserted(open, coverageObservation(open.request.Target, "b", "", "2"))
		upserted(open, coverageObservation(open.request.Target, "a", "", "2"))
		synctest.Wait()
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, detail), "a change of the Pod reaches its detail, and a change of its neighbour does not")
		require.Equal(t, []string{"a", "b"}, rig.rows(t, list))
	})
}

func TestADetailAsksThePluginForItsOwnStreamWhenNoListCoversIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		arm := rig.ctrl.ViewArm()
		detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		own := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(own, "a", "b")
		synctest.Wait()
		require.Equal(t, viewdata.PhaseReady, lastBindingEvent(t, rig, detail).State.Phase)

		// A list that opens while the detail is read does not take the detail from its stream: the join is made when a session opens.
		rig.open(ctx, t)
		sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		require.Equal(t, 2, rig.sessions())
	})
}

func TestAListThatLosesItsLastReaderHandsItsDetailToAStreamOfItsOwnAndTheDetailSeesNoGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, _, detail := openedBeside(ctx, t, rig, "a", "", "a", "b")
		opens, _ := rig.provider.drain()
		require.Empty(t, opens)
		told := len(rig.events.EventsWithKey(detail.ViewID))

		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1, "the detail opens a stream of its own before its cover lingers out")
		own := opens[0]
		require.Equal(t, 2, rig.sessions(), "the list lingers for a reader that may return")
		require.Len(t, rig.events.EventsWithKey(detail.ViewID), told, "the detail is told nothing while its own stream opens: it keeps its rows, and its state")

		snapshot(own, "a", "b")
		synctest.Wait()
		resyncs := 0
		for _, emitted := range rig.events.EventsWithKey(detail.ViewID) {
			event := requireSourceViewEvent(t, emitted)
			if event.Status != nil {
				require.Equal(t, "following", event.Status.State, "no event of the detail says that it opens, reads or has lost anything")
			}
			if event.State != nil {
				require.Equal(t, viewdata.PhaseReady, event.State.Phase)
				require.Equal(t, viewdata.FreshnessLive, event.State.Freshness)
			}
			if event.Kind == "reset" {
				resyncs++
				require.Equal(t, "resync", event.Reset.Reason)
			}
		}
		require.Equal(t, 1, resyncs, "the swap of the stream is one resync, whose snapshot replaces the rows the detail holds")
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, detail))

		time.Sleep(sourceSessionLinger + time.Second)
		synctest.Wait()
		require.Equal(t, 1, rig.sessions(), "the list is closed at the end of its linger, and nothing reads it")
		upserted(own, coverageObservation(own.request.Target, "a", "", "3"))
		synctest.Wait()
		require.Equal(t, []string{"a", "a", "a"}, rig.delivered(t, detail), "the detail follows its own stream")
	})
}

func TestAListThatIsReadingAgainWhenItLosesItsLastReaderHandsItsDetailOverAndTheDetailIsNotTouchedByTheList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, _, detail := openedBeside(ctx, t, rig, "a", "", "a", "b")
		require.NoError(t, rig.ctrl.refreshView(ctx, "p1", list.ViewID))
		again := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		told := len(rig.events.EventsWithKey(detail.ViewID))

		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1, "the list is mid-resync, and the detail opens a stream of its own")
		require.Len(t, rig.events.EventsWithKey(detail.ViewID), told, "the detail is told nothing while it does")

		// The list's re-read ends while it lingers: nothing of it reaches the detail, which now reads its own stream.
		snapshot(again, "a", "b")
		snapshot(opens[0], "a", "b")
		synctest.Wait()
		for _, emitted := range rig.events.EventsWithKey(detail.ViewID) {
			if event := requireSourceViewEvent(t, emitted); event.Status != nil {
				require.Equal(t, "following", event.Status.State)
			}
		}
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, detail))
	})
}

func TestADetailOpenedWhileItsListLingersOpensAStreamOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list := rig.open(ctx, t)
		snapshot(sourceNextOpen(t, rig.provider.scriptedSourceProvider), "a")
		synctest.Wait()
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		synctest.Wait()
		require.Equal(t, 1, rig.sessions(), "the list lingers: it holds its rows for a reader that may return, and has none")

		arm := rig.ctrl.ViewArm()
		detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1, "a session that lingers has no reader to keep it open for a detail: the detail asks the plugin")
	})
}

func TestAChangeMadeWhileADetailChangesStreamsReachesItInTheSnapshotOfItsOwnStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, _, detail := openedBeside(ctx, t, rig, "a", "", "a")
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)

		// The Pod changed while the stream opened: its snapshot says so.
		sourceSend(opens[0].stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{coverageObservation(opens[0].request.Target, "a", "", "9")}}})
		sourceSend(opens[0].stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		requireCoverageRows(t, rig.events, detail, lastBindingEvent(t, rig, detail), "a")
		var revisions []string
		for _, emitted := range rig.events.EventsWithKey(detail.ViewID) {
			for _, record := range requireSourceViewEvent(t, emitted).Records {
				revisions = append(revisions, ptrOrEmpty(record.Record.SourceRevision))
			}
		}
		require.Equal(t, []string{"", "9"}, revisions, "the detail holds the Pod as its own stream read it")
	})
}

func TestADetailTheListDoesNotHoldIsToldNotFoundOnlyWhenTheListSaysItReadEverything(t *testing.T) {
	for _, tc := range []struct {
		name, enumeration string
		want              viewdata.Phase
	}{
		{"a list that read every Pod", resourcev2.EnumerationExhausted, viewdata.PhaseNotFound},
		{"a list that did not read every Pod", resourcev2.EnumerationPartial, viewdata.PhaseUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				_, ctx := rig.window(t)
				rig.open(ctx, t)
				open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				sourceSend(open.stream, sourceBoundary(tc.enumeration))
				synctest.Wait()
				arm := rig.ctrl.ViewArm()
				detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, arm.Sync(ctx, detail.ViewID))
				synctest.Wait()
				opens, _ := rig.provider.drain()
				require.Empty(t, opens)
				require.Equal(t, tc.want, lastBindingEvent(t, rig, detail).State.Phase)
			})
		})
	}
}

func TestADetailThatNamesAnIncarnationIsToldTheListHoldsAnotherAndThenThatItIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		current := coverageObservation(open.request.Target, "a", "new", "1")
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{current}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		arm := rig.ctrl.ViewArm()
		detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", "old"), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Empty(t, opens)
		require.Equal(t, viewdata.PhaseReplaced, lastBindingEvent(t, rig, detail).State.Phase)
		require.Empty(t, rig.delivered(t, detail), "the Pod that replaced the one the detail names is not shown to it")

		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			{Kind: resourcev2.SourceChangeRemove, Reference: &current.Record.Reference},
		}}})
		synctest.Wait()
		require.Equal(t, viewdata.PhaseNotFound, lastBindingEvent(t, rig, detail).State.Phase)
	})
}

func TestADetailReadFromAListIsToldHowCompleteTheListWasAndNeverWhyNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list := rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(open.request.Target, "a")}})
		end := sourceBoundary(resourcev2.EnumerationPartial)
		end.SnapshotEnd.Coverage.Limitations = []string{"the team of another window cannot be read"}
		sourceSend(open.stream, end)
		synctest.Wait()
		arm := rig.ctrl.ViewArm()
		detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Empty(t, opens)

		told := lastBindingEvent(t, rig, detail)
		require.Equal(t, resourcev2.EnumerationPartial, told.Status.Coverage.Enumeration)
		require.Empty(t, told.Status.Coverage.Limitations, "the detail is told how much of the list was read, and not why the rest was not: that speaks of rows it may not read")
		require.Equal(t, viewdata.CoveragePartial, told.State.Coverage)
		require.Equal(t, viewdata.PhaseReady, told.State.Phase)
		var listTold []string
		for _, emitted := range rig.events.EventsWithKey(list.ViewID) {
			if event := requireSourceViewEvent(t, emitted); event.Status != nil && event.Status.Coverage != nil {
				listTold = event.Status.Coverage.Limitations
			}
		}
		require.Equal(t, []string{"the team of another window cannot be read"}, listTold, "the list is told what the plugin said")
	})
}

func TestAListThatReadsAgainWithoutTheObjectKeepsItForTheDetailUnlessItReadEverything(t *testing.T) {
	for _, tc := range []struct {
		name, enumeration string
		want              viewdata.Phase
	}{
		{"a snapshot that read every Pod", resourcev2.EnumerationExhausted, viewdata.PhaseNotFound},
		{"a snapshot that did not", resourcev2.EnumerationPartial, viewdata.PhaseReady},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				_, ctx := rig.window(t)
				list, open, detail := openedBeside(ctx, t, rig, "a", "", "a", "b")
				require.NoError(t, rig.ctrl.refreshView(ctx, "p1", list.ViewID))
				again := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				require.NotSame(t, open.stream, again.stream)
				sourceSend(again.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(again.request.Target, "b")}})
				sourceSend(again.stream, sourceBoundary(tc.enumeration))
				synctest.Wait()
				opens, _ := rig.provider.drain()
				require.Empty(t, opens, "a refresh of the list is read by the detail from the list: the detail opens nothing")
				require.Equal(t, tc.want, lastBindingEvent(t, rig, detail).State.Phase)
			})
		})
	}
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
		want := sourceCover{pluginID: "p1", audience: access.AudienceOf(agent.Principal()), generation: generation, binding: sourceBinding{}, target: rig.target.Target, live: true, exact: false}
		require.Empty(t, rig.ctrl.sources.coverCandidates(want, nil), "and no session of the window's audience is a candidate for the agent")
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
				list := viewdata.ResourcesBinding{Plugin: "p1", Connection: "conn-1", Type: "acme::Widget", Scope: tc.scope, Representation: target.Target.Representation, Updates: viewdata.UpdatesIfSupported, First: viewdata.FirstNone}
				listView, err := arm.Open(ctx, list, viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, arm.Sync(ctx, listView.ViewID))
				open := sourceNextOpen(t, provider)
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				synctest.Wait()

				detail, err := arm.Open(ctx, widgetBinding(target), viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, arm.Sync(ctx, detail.ViewID))
				synctest.Wait()
				if tc.serves {
					require.Empty(t, provider.opens, "the list holds every row of the object's collection: no stream is opened for the detail")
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
