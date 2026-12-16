package resource

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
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

	opened, err := arm.Open(ctx, binding, viewdata.Reader{TargetID: "page-label"})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(ctx, opened.ViewID))
	snapshot(sourceNextOpen(t, provider), "a")

	end := waitSourceView(t, events, opened.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "snapshotEnd" && e.Status != nil && e.Status.State == "following"
	})
	key, err := viewdata.KeyOf(access.AudienceOf(scope.Principal()), binding)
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
	require.Equal(t, "page-label", chunk.Records[0].TargetID, "the records carry the label the reader gave")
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
	ctrl.sources.mu.Lock()
	require.Zero(t, ctrl.sources.viewsOfLocked(refused.Principal().Owner()))
	require.Equal(t, 1, ctrl.sources.viewsOfLocked(reader.Principal().Owner()))
	ctrl.sources.mu.Unlock()
	upserted(open, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(open.request.Target, "b", ""))})
	waitSourceView(t, events, opened.ViewID, func(e viewdata.Event) bool { return e.Kind == "changes" && len(e.Upserts) == 1 })
}

func TestAViewOfABindingIsTheOwnersAndTheHostOnlyRecordsWhetherItsPanelIsShown(t *testing.T) {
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
	require.True(t, view.isVisible(), "a panel is shown until it says it is hidden")

	require.NoError(t, arm.Visible(owner, opened.ViewID, false))
	require.False(t, view.isVisible())
	require.NoError(t, arm.Visible(owner, opened.ViewID, true))
	require.True(t, view.isVisible())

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
	t.Run("a catalog that selects by name reads the object by it", func(t *testing.T) {
		ctrl, provider, target := widgetsFixture(t, "team", "name")
		_, ctx := windowScope(t, ctrl)
		_, err := ctrl.ViewArm().Open(ctx, widgetBinding(target), viewdata.Reader{})
		require.NoError(t, err)
		require.Equal(t, resourcev2.QueryScope{oneOfScope("team", "blue"), oneOfScope("name", "w1")}, sourceNextOpen(t, provider).request.Target.Scope)
	})
	t.Run("a catalog that does not is read through the collection its identity gives", func(t *testing.T) {
		ctrl, provider, target := widgetsFixture(t, "team")
		_, ctx := windowScope(t, ctrl)
		_, err := ctrl.ViewArm().Open(ctx, widgetBinding(target), viewdata.Reader{})
		require.NoError(t, err)
		require.Equal(t, resourcev2.QueryScope{oneOfScope("team", "blue")}, sourceNextOpen(t, provider).request.Target.Scope)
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

	early := resourcesBindingOf(target)
	early.First = viewdata.FirstPage
	_, err = arm.Open(ctx, early, viewdata.Reader{})
	require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
	require.Contains(t, err.Error(), "first")

	_, err = arm.Open(ctx, viewdata.SchemaBinding{Plugin: "p1", Connection: "conn-1", Type: "acme::Widget"}, viewdata.Reader{})
	require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err), "the arm of the source sessions reads no schema")
}
