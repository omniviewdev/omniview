package resource

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func resourcesBindingOf(target ResolvedTarget) viewdata.ResourcesBinding {
	return viewdata.ResourcesBinding{
		Plugin: "p1", Connection: target.Target.Route.Connection, Type: target.Target.Type, Scope: target.Target.Scope,
		Representation: target.Target.Representation, Updates: viewdata.UpdatesIfSupported, First: viewdata.FirstNone,
	}
}

// windowScope issues the principal of a window and retires the window when the test ends, as the realm retires a window that closes.
func windowScope(t *testing.T, ctrl *controller) (*invocation.Scope, context.Context) {
	t.Helper()
	scope := invocation.NewScope(invocation.KindWindow)
	t.Cleanup(func() { ctrl.RetireSourceOwner(scope.Principal().Owner()) })
	return scope, scope.Context(t.Context())
}

func viewOf(ctrl *controller, id string) *sourceView {
	ctrl.sources.mu.Lock()
	defer ctrl.sources.mu.Unlock()
	return ctrl.sources.views[id]
}

func TestTheResourcesArmTellsTheReaderTheStateOfItsBindingWithTheStatusOfItsView(t *testing.T) {
	ctrl, events, provider, target := sourceTestFixture(t)
	confirmed := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	ctrl.sources.now = func() time.Time { return confirmed }
	arm := ctrl.ViewArm()
	scope, ctx := windowScope(t, ctrl)
	binding := resourcesBindingOf(target)

	opened, err := arm.Open(ctx, binding, viewdata.Reader{TargetID: "page-label", ExpectedProvider: &target.Target.Provider, ExpectedAuthority: &target.Target.Authority})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(ctx, opened.ViewID))
	snapshot(sourceNextOpen(t, provider), "a")

	end := waitSourceView(t, events, opened.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "snapshotEnd" && e.Status != nil && e.Status.State == "following"
	})
	key, err := viewdata.KeyOf(access.AudienceOf(scope.Principal()), binding, graphquery.DetailTrimmed)
	require.NoError(t, err)
	require.NotNil(t, end.State)
	require.True(t, end.State.AsOf.Equal(confirmed), "the data stands as of the end of the snapshot the session read")
	end.State.AsOf = time.Time{}
	require.Equal(t, viewdata.DataState{
		Phase: viewdata.PhaseReady, Freshness: viewdata.FreshnessLive, Coverage: viewdata.CoverageComplete,
		Source: viewdata.StateSource{Owner: viewdata.OwnerSessions, Key: key.String()},
	}, *end.State, "the table of the source sessions, for the key of this binding and this audience")

	chunk := waitSourceView(t, events, opened.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshot" })
	require.Nil(t, chunk.State, "an event that carries no status is told as it is")
	require.Equal(t, "page-label", opened.TargetID, "the view tells the label the reader gave once, with its open")
	require.Equal(t, "page-label", end.TargetID, "and with the event that ends its snapshot, with the route, so that no record carries either")
	require.Equal(t, target.Target.Route, *end.Route)
	require.NotEmpty(t, chunk.Records[0].Key)
}

func TestAViewOpenedForALabelNamesTheProviderAndAuthorityOfTheTargetItStandsFor(t *testing.T) {
	ctrl, _, _, target := sourceTestFixture(t)
	arm := ctrl.ViewArm()
	_, ctx := windowScope(t, ctrl)
	binding := resourcesBindingOf(target)
	provider, authority := target.Target.Provider, target.Target.Authority

	refused := map[string]viewdata.Reader{
		"a label alone":            {TargetID: "page-label"},
		"a label and a provider":   {TargetID: "page-label", ExpectedProvider: &provider},
		"a label and an authority": {TargetID: "page-label", ExpectedAuthority: &authority},
	}
	for name, reader := range refused {
		opened, err := arm.Open(ctx, binding, reader)
		require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), name)
		require.Contains(t, err.Error(), "targetId", name)
		require.Zero(t, opened, name)
	}
	ctrl.sources.mu.Lock()
	require.Empty(t, ctrl.sources.views, "a refused open makes no view")
	require.Empty(t, ctrl.sources.sessions, "and acquires no upstream")
	ctrl.sources.mu.Unlock()

	accepted := map[string]viewdata.Reader{
		"no label and no target":     {},
		"no label and a provider":    {ExpectedProvider: &provider},
		"a label and the target":     {TargetID: "page-label", ExpectedProvider: &provider, ExpectedAuthority: &authority},
		"no label and the authority": {ExpectedAuthority: &authority},
	}
	for name, reader := range accepted {
		opened, err := arm.Open(ctx, binding, reader)
		require.NoError(t, err, name)
		require.NotEmpty(t, opened.ViewID, name)
	}
}

func TestBindingsOfOneKeyShareAnUpstreamAndAnotherAudienceDoesNot(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	arm := ctrl.ViewArm()
	binding := resourcesBindingOf(target)

	for range 2 {
		_, ctx := windowScope(t, ctrl)
		_, err := arm.Open(ctx, binding, viewdata.Reader{})
		require.NoError(t, err)
	}
	sourceNextOpen(t, provider)
	require.Empty(t, provider.opens, "two windows are one audience, and read one upstream")

	agent := invocation.ForAgent("agent-session")
	t.Cleanup(func() { ctrl.RetireSourceOwner(agent.Principal().Owner()) })
	_, err := arm.Open(agent.Context(t.Context()), binding, viewdata.Reader{})
	require.NoError(t, err)
	sourceNextOpen(t, provider)
	ctrl.sources.mu.Lock()
	sessions := len(ctrl.sources.sessions)
	ctrl.sources.mu.Unlock()
	require.Equal(t, 2, sessions, "a window and an agent never read one upstream")
}

func TestAReaderTheHostRefusesDoesNotJoinTheUpstreamAnotherWindowReads(t *testing.T) {
	ctrl, events, provider, target := sourceTestFixture(t)
	arm := ctrl.ViewArm()
	binding := resourcesBindingOf(target)
	reader, readerCtx := windowScope(t, ctrl)
	refused, refusedCtx := windowScope(t, ctrl)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, _ invocation.Target) error {
		if operation == viewdata.OperationOpen && p.Owner() == refused.Principal().Owner() {
			return errors.New("the host does not admit this window for the target")
		}
		return nil
	}))

	opened, err := arm.Open(readerCtx, binding, viewdata.Reader{})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(readerCtx, opened.ViewID))
	open := sourceNextOpen(t, provider)
	snapshot(open, "a")
	waitSourceView(t, events, opened.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshotEnd" && e.Status.State == "following" })

	_, err = arm.Open(refusedCtx, binding, viewdata.Reader{})
	require.Error(t, err, "a window that the host does not admit for the target joins nothing")
	require.Empty(t, ctrl.sources.viewsOf(refused.Principal().Owner()))
	require.Len(t, ctrl.sources.viewsOf(reader.Principal().Owner()), 1)
	upserted(open, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(open.request.Target, "b", ""))})
	waitSourceView(t, events, opened.ViewID, func(e viewdata.Event) bool { return e.Kind == "changes" && len(e.Upserts) == 1 })
}

func TestAViewOfABindingIsTheOwnersAndOnlyItsOwnerStartsAndEndsThePauseOfItsPanel(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	arm := ctrl.ViewArm()
	_, owner := windowScope(t, ctrl)
	_, other := windowScope(t, ctrl)
	opened, err := arm.Open(owner, resourcesBindingOf(target), viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/spec"}}})
	require.NoError(t, err)
	sourceNextOpen(t, provider)
	view := viewOf(ctrl, opened.ViewID)
	require.NotNil(t, view)
	require.Equal(t, []string{"/spec"}, view.projection.Fields, "the view keeps what its reader takes of a record")

	for name, call := range map[string]func() error{
		"sync":    func() error { return arm.Sync(other, opened.ViewID) },
		"refresh": func() error { return arm.Refresh(other, opened.ViewID) },
		"visible": func() error { return arm.Visible(other, opened.ViewID, false) },
	} {
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(call()), "another window's %s finds no view", name)
	}
	require.NoError(t, arm.Close(other, opened.ViewID), "closing another window's view is no error and no effect")
	require.NotNil(t, viewOf(ctrl, opened.ViewID))
	require.False(t, view.hidden.Armed(), "a panel is shown until it says it is hidden, and a panel that is shown holds no timer")

	require.NoError(t, arm.Visible(owner, opened.ViewID, false))
	require.True(t, view.hidden.Armed(), "a panel that is hidden starts the pause")
	require.NoError(t, arm.Visible(owner, opened.ViewID, true))
	require.False(t, view.hidden.Armed(), "and one that is shown again ends it")

	require.NoError(t, arm.Close(owner, opened.ViewID))
	require.Nil(t, viewOf(ctrl, opened.ViewID))
	require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(arm.Sync(owner, opened.ViewID)))
}

func TestAnUpstreamIsReadAgainAtMostOnceInFiveSecondsForReadersThatAskButNotForOneThatRetries(t *testing.T) {
	ctrl, events, provider, target := sourceTestFixture(t)
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC).UnixNano())
	ctrl.sources.now = func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	arm := ctrl.ViewArm()
	_, ctx := windowScope(t, ctrl)
	opened, err := arm.Open(ctx, resourcesBindingOf(target), viewdata.Reader{})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(ctx, opened.ViewID))
	snapshot(sourceNextOpen(t, provider), "a")
	waitSourceView(t, events, opened.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshotEnd" && e.Status.State == "following" })

	require.NoError(t, arm.Refresh(ctx, opened.ViewID))
	second := sourceNextOpen(t, provider)
	require.NoError(t, arm.Refresh(ctx, opened.ViewID))
	require.NoError(t, arm.Refresh(ctx, opened.ViewID))
	require.Empty(t, provider.opens, "a read that began a moment ago serves every reader that asks")

	clock.Add(int64(5 * time.Second))
	require.NoError(t, arm.Refresh(ctx, opened.ViewID))
	third := sourceNextOpen(t, provider)
	require.NotSame(t, second.stream, third.stream)

	sourceSend(third.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "UNAVAILABLE", Message: "unreachable"}})
	waitSourceView(t, events, opened.ViewID, func(e viewdata.Event) bool { return e.Status != nil && e.Status.State == "failed" })
	require.NoError(t, arm.Refresh(ctx, opened.ViewID))
	sourceNextOpen(t, provider)
}

// widgetsFixture is a plugin whose type is selected by a team, as identity, and by the name of an object, as a dimension that no identity names.
func widgetsFixture(t *testing.T, queryDimensions ...string) (*controller, *scriptedSourceProvider, ResolvedTarget) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &scriptedSourceProvider{opens: make(chan scriptedSourceOpen, 16), mockProvider: &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog := canonicalTestCatalog("p1", "acme::Widget")
			descriptor := &catalog.Types[0]
			descriptor.IdentityDimensions = []resourcev2.Dimension{{Name: "team"}}
			everything := resourcev2.QueryScope{}
			for _, name := range queryDimensions {
				descriptor.QueryDimensions = append(descriptor.QueryDimensions, resourcev2.Dimension{Name: name})
				everything = append(everything, resourcev2.ScopeConstraint{Dimension: name, Match: resourcev2.ScopeAny})
			}
			descriptor.Capabilities = append(descriptor.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Guarantee: resourcev2.ContinuityBestEffort})
			for i := range descriptor.Capabilities {
				descriptor.Capabilities[i].Scope = slices.Clone(everything)
			}
			return catalog, nil
		},
	}}
	registerMockPlugin(ctrl, "p1", provider)
	return ctrl, provider, admittedReadTarget(t, ctrl, "p1", "conn-1", "acme::Widget")
}

func widgetBinding(target ResolvedTarget) viewdata.ObjectBinding {
	address := resourcev2.ResourceAddress{
		Provider: target.Target.Provider, Authority: target.Target.Authority, Type: "acme::Widget",
		Scope: []resourcev2.ScopeEntry{{Dimension: "team", Value: "blue"}}, ID: "w1",
	}
	return viewdata.ObjectBinding{
		Plugin: "p1", Representation: target.Target.Representation,
		Subject: resourcev2.Subject{Route: target.Target.Route, Reference: &resourcev2.ResourceReference{Address: address}},
	}
}

func oneOfScope(dimension string, values ...string) resourcev2.ScopeConstraint {
	return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: &values}
}

func TestTheObjectArmReadsTheCollectionThatHoldsTheOneObject(t *testing.T) {
	t.Run("a selection-only name dimension cannot be inferred from an opaque id", func(t *testing.T) {
		ctrl, provider, target := widgetsFixture(t, "team", "name")
		_, ctx := windowScope(t, ctrl)
		_, err := ctrl.ViewArm().Open(ctx, widgetBinding(target), viewdata.Reader{})
		require.NoError(t, err)
		require.Equal(t, resourcev2.QueryScope{oneOfScope("team", "blue"), {Dimension: "name", Match: resourcev2.ScopeAny}}, sourceNextOpen(t, provider).request.Target.Scope)
	})
	t.Run("a catalog that does not is read through the collection its identity gives", func(t *testing.T) {
		ctrl, provider, target := widgetsFixture(t, "team")
		_, ctx := windowScope(t, ctrl)
		_, err := ctrl.ViewArm().Open(ctx, widgetBinding(target), viewdata.Reader{})
		require.NoError(t, err)
		require.Equal(t, resourcev2.QueryScope{oneOfScope("team", "blue")}, sourceNextOpen(t, provider).request.Target.Scope)
	})
}

func TestObjectBindingAdmitsWholeSelectionOnlyScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider, target := widgetsFixture(t, "region")
		reader, ctx := windowScope(t, ctrl)
		_, other := windowScope(t, ctrl)
		want := resourcev2.QueryScope{{Dimension: "region", Match: resourcev2.ScopeAny}}
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, at invocation.Target) error {
			if p.Owner() == reader.Principal().Owner() && operation == viewdata.OperationOpen && at.Scope["query-scope"] == encodeInvocationQueryScope(want) {
				return errReaderRefused
			}
			return nil
		}))
		arm, binding := ctrl.ViewArm(), widgetBinding(target)
		_, err := arm.Open(other, binding, viewdata.Reader{})
		require.NoError(t, err)
		require.Equal(t, want, sourceNextOpen(t, provider).request.Target.Scope)
		_, err = arm.Open(ctx, binding, viewdata.Reader{})
		requireCode(t, "FORBIDDEN", err)
	})
}

func objectBindingOf(target ResolvedTarget, id, incarnation string) viewdata.ObjectBinding {
	ref := sourceTestRecord(target.Target, id, incarnation).Reference
	return viewdata.ObjectBinding{
		Plugin: "p1", Representation: target.Target.Representation,
		Subject: resourcev2.Subject{Route: target.Target.Route, Reference: &ref},
	}
}

func TestObjectBindingKeysSurviveSourceRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		arm := rig.ctrl.ViewArm()
		bindings := []viewdata.Binding{
			objectBindingOf(rig.target, "a", "first"), objectBindingOf(rig.target, "b", "first"),
			objectBindingOf(rig.target, "a", "second"), resourcesBindingOf(rig.target),
		}
		var sessions []*sourceSession
		for _, binding := range bindings {
			view, err := arm.Open(ctx, binding, viewdata.Reader{})
			require.NoError(t, err)
			sessions = append(sessions, rig.sessionOf(view))
		}
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, len(bindings), "different object ids, incarnations and the collection are different bindings even with the same target")

		// Move just the route epoch. The same bindings remain valid and must rekey independently.
		connection := rig.target.Target.Route.Connection
		rig.ctrl.pluginsMu.Lock()
		generation := rig.ctrl.plugins["p1"]
		if generation.sourceEpoch == nil {
			generation.sourceEpoch = make(map[string]uint64)
		}
		generation.sourceEpoch[connection]++
		epoch := generation.sourceEpoch[connection]
		rig.ctrl.pluginsMu.Unlock()
		rig.ctrl.sources.recoverBinding("p1", connection, generation, epoch)
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, len(bindings))
		_, other := rig.window(t)
		for i, binding := range bindings {
			// Object sessions belong to one window across recovery. The
			// collection is still shared by all windows of the audience.
			owner := ctx
			if _, collection := binding.(viewdata.ResourcesBinding); collection {
				owner = other
			}
			view, err := arm.Open(owner, binding, viewdata.Reader{})
			require.NoError(t, err)
			require.Same(t, sessions[i], rig.sessionOf(view))
		}
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Empty(t, opens)
	})
}

func lastBindingEvent(t *testing.T, rig *audienceRig, view viewdata.Opened) viewdata.Event {
	t.Helper()
	synctest.Wait()
	events := rig.events.EventsWithKey(view.ViewID)
	require.NotEmpty(t, events)
	event := requireSourceViewEvent(t, events[len(events)-1])
	require.NotNil(t, event.State)
	return event
}

func TestObjectBindingFollowsOnlyItsReferenceThroughDeleteAndRecreate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		arm := rig.ctrl.ViewArm()
		opened, err := arm.Open(ctx, objectBindingOf(rig.target, "a", "first"), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, opened.ViewID))
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		first := coverageObservation(open.request.Target, "a", "first", "1")
		other := coverageObservation(open.request.Target, "b", "first", "1")
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{first, other}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		end := lastBindingEvent(t, rig, opened)
		require.Equal(t, viewdata.PhaseReady, end.State.Phase)
		requireCoverageRows(t, rig.events, opened, end, "a")

		upserted(open, other)
		upserted(open, coverageObservation(open.request.Target, "a", "first", "2"))
		change := lastBindingEvent(t, rig, opened)
		require.Len(t, change.Upserts, 1)
		require.Equal(t, first.Record.Reference, change.Upserts[0].Record.Reference)
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			{Kind: resourcev2.SourceChangeRemove, Reference: &first.Record.Reference},
		}}})
		gone := lastBindingEvent(t, rig, opened)
		require.Equal(t, viewdata.PhaseNotFound, gone.State.Phase)
		require.Empty(t, rig.rows(t, opened))

		upserted(open, coverageObservation(open.request.Target, "a", "second", "3"))
		require.Equal(t, viewdata.PhaseReplaced, lastBindingEvent(t, rig, opened).State.Phase)
		require.NoError(t, arm.Sync(ctx, opened.ViewID))
		replaced := lastBindingEvent(t, rig, opened)
		require.Equal(t, viewdata.PhaseReplaced, replaced.State.Phase)
		requireCoverageRows(t, rig.events, opened, replaced)
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, opened), "neither a sibling nor the new incarnation reached the reader")

		// A delayed removal of the old incarnation must not erase the proof
		// that a replacement currently owns this address.
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			{Kind: resourcev2.SourceChangeRemove, Reference: &first.Record.Reference},
		}}})
		require.Equal(t, viewdata.PhaseReplaced, lastBindingEvent(t, rig, opened).State.Phase)
		current := coverageObservation(open.request.Target, "a", "second", "3")
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			{Kind: resourcev2.SourceChangeRemove, Reference: &current.Record.Reference},
		}}})
		require.Equal(t, viewdata.PhaseNotFound, lastBindingEvent(t, rig, opened).State.Phase)
	})
}

func TestObjectBindingSnapshotDistinguishesReplacementFromUnprovenAbsence(t *testing.T) {
	for _, tc := range []struct {
		name, enumeration, requested, observed string
		want                                   viewdata.Phase
	}{
		{"wrong incarnation", resourcev2.EnumerationExhausted, "old", "new", viewdata.PhaseReplaced},
		{"partial with a replacement", resourcev2.EnumerationPartial, "old", "new", viewdata.PhaseReplaced},
		{"unconfirmed incarnation", resourcev2.EnumerationExhausted, "old", "", viewdata.PhaseUnavailable},
		{"unpinned identity", resourcev2.EnumerationExhausted, "", "new", viewdata.PhaseReady},
		{"missing", resourcev2.EnumerationExhausted, "old", "absent", viewdata.PhaseNotFound},
		{"incomplete", resourcev2.EnumerationPartial, "old", "absent", viewdata.PhaseUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				_, ctx := rig.window(t)
				arm := rig.ctrl.ViewArm()
				opened, err := arm.Open(ctx, objectBindingOf(rig.target, "a", tc.requested), viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, arm.Sync(ctx, opened.ViewID))
				open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				if tc.observed != "absent" {
					record := coverageObservation(open.request.Target, "a", tc.observed, "1")
					sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{record}}})
				}
				sourceSend(open.stream, sourceBoundary(tc.enumeration))
				end := lastBindingEvent(t, rig, opened)
				require.Equal(t, tc.want, end.State.Phase)
				if tc.want == viewdata.PhaseReady {
					requireCoverageRows(t, rig.events, opened, end, "a")
				} else {
					require.Empty(t, rig.delivered(t, opened))
				}
			})
		})
	}
}

func TestViewAuthorityRebindReopensEachTargetAndRetiresOldRoots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog := newBumpableCatalog(t)
		rig := newAudienceRig(t, catalog.get)
		_, ctx := rig.window(t)
		binding := resourcesBindingOf(rig.target)
		target := rig.target.Target
		views := []viewdata.Opened{
			openReader(ctx, t, rig, binding, viewdata.Reader{TargetID: "page-label", ExpectedProvider: &target.Provider, ExpectedAuthority: &target.Authority}),
			openReader(ctx, t, rig, binding, viewdata.Reader{}),
		}
		send := func(open scriptedSourceOpen) {
			row := coverageObservation(open.request.Target, "a", "uid", "1")
			sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row}}})
			sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
			synctest.Wait()
		}
		send(sourceNextOpen(t, rig.provider.scriptedSourceProvider))
		old := make(map[string]ExtensionRootProof)
		for _, view := range views {
			old[view.ViewID] = requireCoverageRows(t, rig.events, view, lastBindingEvent(t, rig, view), "a")["a"]
			_, err := rig.ctrl.extensionRootMember(ctx, old[view.ViewID], nil)
			require.NoError(t, err)
		}
		catalog.rebind(t, rig)
		next := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		require.NotEqual(t, target.Authority, next.request.Target.Authority)
		send(next)
		for _, view := range views {
			end := lastBindingEvent(t, rig, view)
			require.NotEmpty(t, end.TargetID)
			require.NotEqual(t, view.TargetID, end.TargetID)
			var reset viewdata.Event
			for _, emitted := range rig.events.EventsWithKey(view.ViewID) {
				event := requireSourceViewEvent(t, emitted)
				if event.Kind == viewdata.KindReset {
					reset = event
				}
				if event.ViewGeneration == end.ViewGeneration && event.Kind == "snapshot" {
					require.Equal(t, end.TargetID, reset.TargetID, "the reopened identity precedes the first row")
					require.Equal(t, end.Route, reset.Route)
					require.Equal(t, next.request.Target.Provider, reset.Reset.Provider)
					require.Equal(t, next.request.Target.Authority, reset.Reset.Authority)
					require.Equal(t, next.request.Mode, reset.Reset.Mode)
				}
			}
			proof := requireCoverageRows(t, rig.events, view, end, "a")["a"]
			member, err := rig.ctrl.extensionRootMember(ctx, proof, nil)
			require.NoError(t, err)
			require.Equal(t, end.TargetID, member.targetID)
			_, err = rig.ctrl.extensionRootMember(ctx, old[view.ViewID], nil)
			require.Error(t, err)
		}
	})
}

func TestViewFailedReplacementDoesNotReportRetiredConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog := newBumpableCatalog(t)
		rig := newAudienceRig(t, catalog.get)
		_, ctx := rig.window(t)
		arm := rig.ctrl.ViewArm()
		opened, err := arm.Open(ctx, resourcesBindingOf(rig.target), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, opened.ViewID))
		snapshot(sourceNextOpen(t, rig.provider.scriptedSourceProvider), "old")
		require.False(t, lastBindingEvent(t, rig, opened).State.AsOf.IsZero())
		catalog.rebind(t, rig)
		replacement := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		require.NotEqual(t, rig.target.Target.Authority, replacement.request.Target.Authority)
		sourceSend(replacement.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "UNAVAILABLE", Message: "unreachable"}})
		failed := lastBindingEvent(t, rig, opened)
		require.Equal(t, viewdata.PhaseUnavailable, failed.State.Phase)
		require.True(t, failed.State.AsOf.IsZero())
		require.Empty(t, rig.rows(t, opened))
	})
}

func TestTheArmRefusesWhatItCannotReadAsTheFormatSaysAndAStaleAddress(t *testing.T) {
	ctrl, _, target := widgetsFixture(t, "team", "name")
	arm := ctrl.ViewArm()
	_, ctx := windowScope(t, ctrl)

	withPart := widgetBinding(target)
	withPart.Subject.Part = &resourcev2.Part{Kind: "container", Name: "app"}
	_, err := arm.Open(ctx, withPart, viewdata.Reader{})
	require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
	require.Contains(t, err.Error(), "subject.part")

	stale := widgetBinding(target)
	address := stale.Subject.Reference.Address
	address.Authority = "an-authority-the-route-no-longer-has"
	stale.Subject.Reference = &resourcev2.ResourceReference{Address: address}
	_, err = arm.Open(ctx, stale, viewdata.Reader{})
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))

	previous := widgetBinding(target)
	previous.Subject.Reference.Address.Provider = "prior-provider"
	_, err = arm.Open(ctx, previous, viewdata.Reader{ExpectedProvider: &previous.Subject.Reference.Address.Provider})
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	_, err = arm.Open(ctx, previous, viewdata.Reader{})
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))

	unproven := widgetBinding(target)
	_, err = arm.Open(ctx, unproven, viewdata.Reader{TargetID: "page-label"})
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "an object binding is read for a label as a resources binding is")
	require.Contains(t, err.Error(), "targetId")

	early := resourcesBindingOf(target)
	early.First = viewdata.FirstPage
	_, err = arm.Open(ctx, early, viewdata.Reader{})
	require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
	require.Contains(t, err.Error(), "first")

	_, err = arm.Open(ctx, viewdata.SchemaBinding{Plugin: "p1", Connection: "conn-1", Type: "acme::Widget"}, viewdata.Reader{})
	require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err), "the arm of the source sessions reads no schema")
}
