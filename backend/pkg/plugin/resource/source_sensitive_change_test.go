package resource

import (
	"context"
	"encoding/json"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The derived store is matched on by colour rules and read by checks: it is given the id of an object of a sensitive type, not
// the name the plugin chose for it.
func TestTheDerivedStoreIsGivenTheIDOfAnObjectOfASensitiveType(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := visualCatalog(ctx, request)
			catalog.Types[0].History = &resourcev2.HistoryPolicy{Sensitive: true}
			return catalog, err
		})
		engine := derived.NewEngine(derived.Options{})
		engine.Start()
		rig.ctrl.SetDerived(engine)
		t.Cleanup(func() {
			rig.ctrl.visualDemand.stop()
			engine.Stop()
		})
		_, ctx := rig.window(t)
		view := openReader(ctx, t, rig, resourcesBindingOf(rig.target), viewdata.Reader{})
		open := nextOpenOf(t, rig.provider.scriptedSourceProvider, visualPodType)
		name := "a name the plugin chose"
		row := podRow(open.request.Target, "a", "1", true, "1")
		row.DisplayName = &name
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		held, ok := engine.Facts(toldRows(t, rig, view)["a"].AddressKey)

		require.True(t, ok)
		told, err := json.Marshal(held)
		require.NoError(t, err)
		require.NotContains(t, string(told), name)
		require.Contains(t, string(told), `"name"`)
	})
}

// A window that never searched is told no name either once the type is sensitive: a detail page, a list whose source only
// lists, also when it is refreshed, a list with no search open, and a list whose source contract the same catalog changes.
func TestATypeThatBecomesSensitiveIsNotNamedToAWindowThatNeverSearched(t *testing.T) {
	for name, c := range map[string]struct{ detail, listOnly, contract, late bool }{
		"a detail page alone":                 {detail: true},
		"a list whose source only lists":      {listOnly: true},
		"a list that follows, with no search": {},
		"a source contract that changes too":  {contract: true},
		"first rows that arrive after it":     {listOnly: true, late: true},
	} {
		t.Run(name, func(t *testing.T) {
			neverSearched(t, c.detail, c.listOnly, c.contract, c.late)
		})
	}
}

// neverSearched opens a window on the type and makes it sensitive. With late, the source sends its first rows only after the second catalog, on the stream that was
// opened under the first: a source that only lists is not opened again for a new catalog, and its stream still describes the type as it was.
func neverSearched(t *testing.T, detail, listOnly, contract, late bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var sensitive atomic.Bool
		rig := newAudienceRig(t, func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := visualCatalog(ctx, request)
			if listOnly {
				catalog.Types[0].Capabilities = slices.DeleteFunc(slices.Clone(catalog.Types[0].Capabilities), func(c resourcev2.Capability) bool {
					return c.Operation == resourcev2.OperationSourceUpdates
				})
			}
			if sensitive.Load() {
				catalog.Revision = "r2"
				catalog.Types[0].History = &resourcev2.HistoryPolicy{Sensitive: true}
				if contract {
					capabilities := slices.Clone(catalog.Types[0].Capabilities)
					capabilities[len(capabilities)-1].Guarantee = resourcev2.ContinuityGapFree
					catalog.Types[0].Capabilities = capabilities
				}
			}
			return catalog, err
		})
		_, ctx := rig.window(t)
		var binding viewdata.Binding = resourcesBindingOf(rig.target)
		if detail {
			binding = objectBindingOf(rig.target, "a", "")
		}
		view := openReader(ctx, t, rig, binding, viewdata.Reader{})
		synctest.Wait()
		open := nextOpenOf(t, rig.provider.scriptedSourceProvider, visualPodType)
		name := "a name the plugin chose"
		send := func(open scriptedSourceOpen) {
			row := podRow(open.request.Target, "a", "1", true, "1")
			row.DisplayName = &name
			sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row}}})
			boundary := sourceBoundary(resourcev2.EnumerationExhausted)
			if listOnly {
				boundary.SnapshotEnd.Continuity = resourcev2.ContinuityNotApplicable
			}
			sourceSend(open.stream, boundary)
			synctest.Wait()
		}
		if late {
			sensitive.Store(true)
			admittedReadTarget(t, rig.ctrl, "p1", "conn-1", visualPodType)
			synctest.Wait()
			opens, _ := rig.provider.drain()
			require.Empty(t, opens, "the stream opened under the first catalog is the one that sends")
			send(open)
			told := toldNames(t, rig, view, 0)
			require.NotEmpty(t, told, "the row is told")
			require.NotContains(t, told, name)
			return
		}
		send(open)
		require.Equal(t, []string{name}, toldNames(t, rig, view, 0))
		before := len(rig.events.EventsWithKey(view.ViewID))

		sensitive.Store(true)
		admittedReadTarget(t, rig.ctrl, "p1", "conn-1", visualPodType)
		synctest.Wait()
		switch {
		case listOnly:
			require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
			synctest.Wait()
		default:
			row := podRow(open.request.Target, "a", "2", true, "2")
			row.DisplayName = &name
			sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &row}}}})
			synctest.Wait()
		}

		told := toldNames(t, rig, view, before)
		require.NotEmpty(t, told, "the row is told again")
		require.NotContains(t, told, name)
	})
}

// unconditionalWindows is a readerGate that no policy of its own can turn against a window.
type unconditionalWindows struct{ *readerGate }

func (unconditionalWindows) Unconditional(p invocation.Principal) bool {
	return p.Kind() == invocation.KindWindow
}

// A reader that joins the session between the commit of a new catalog and the refresh of its sessions is the first to describe the session by it. The readers that
// were there are told their rows again then: the refresh finds nothing left to change.
func TestAReaderThatJoinsBeforeTheCatalogRefreshHasTheHeldRowsToldAgainByID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sensitive atomic.Bool
		rig := newAudienceRig(t, func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := visualCatalog(ctx, request)
			if sensitive.Load() {
				catalog.Revision = "r2"
				catalog.Types[0].History = &resourcev2.HistoryPolicy{Sensitive: true}
			}
			return catalog, err
		})
		// The host shows a window all it asks for, so that a detail page reads its object from a list that the host holds.
		gate := newReaderGate()
		rig.ctrl.boundary = invocation.NewBoundary(unconditionalWindows{gate})
		// The host reads the list and each window reads one object of it, so that no search of a window reads the session.
		rig.ingest(t)
		synctest.Wait()
		open := nextOpenOf(t, rig.provider.scriptedSourceProvider, visualPodType)
		name := "a name the plugin chose"
		row := podRow(open.request.Target, "a", "1", true, "1")
		row.DisplayName = &name
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		window, ctx := rig.window(t)
		view := rig.openDetail(ctx, t, "a", "")
		require.Equal(t, []string{name}, toldNames(t, rig, view, 0))
		before := len(rig.events.EventsWithKey(view.ViewID))

		// The refresh asks the host about the window before it takes the session, and is held there: the catalog is committed and no session is described by it.
		sensitive.Store(true)
		refresh := gate.parkNext(window, observedWatchOperation, nil)
		admittedReadTarget(t, rig.ctrl, "p1", "conn-1", visualPodType)
		<-refresh.reached
		_, joining := rig.window(t)
		rig.openDetail(joining, t, "a", "")
		require.Equal(t, 1, rig.sessions())
		close(refresh.release)
		synctest.Wait()

		told := toldNames(t, rig, view, before)
		require.NotEmpty(t, told, "the row is told again")
		require.NotContains(t, told, name)
	})
}

// toldNames is the display name of every row the view was told since the event it names.
func toldNames(t *testing.T, rig *audienceRig, view viewdata.Opened, since int) []string {
	t.Helper()
	var names []string
	for _, emitted := range rig.events.EventsWithKey(view.ViewID)[since:] {
		event := requireSourceViewEvent(t, emitted)
		for _, record := range append(event.Records, event.Upserts...) {
			names = append(names, record.DisplayName)
		}
	}
	return names
}

// A new catalog of the same contract may say that a type is sensitive while a window holds its rows: they are told again,
// and none with the name the plugin chose.
func TestATypeThatBecomesSensitiveIsToldAgainWithoutItsDisplayNames(t *testing.T) {
	for name, recordedByTheHost := range map[string]bool{"a page's own session": false, "a session that the host records": true} {
		t.Run(name, func(t *testing.T) {
			becomesSensitive(t, recordedByTheHost)
		})
	}
}

func becomesSensitive(t *testing.T, recordedByTheHost bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var sensitive atomic.Bool
		rig := newAudienceRig(t, func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := visualCatalog(ctx, request)
			if sensitive.Load() {
				catalog.Revision = "r2"
				catalog.Types[0].History = &resourcev2.HistoryPolicy{Sensitive: true}
			}
			return catalog, err
		})
		engine := derived.NewEngine(derived.Options{})
		engine.Start()
		rig.ctrl.SetDerived(engine)
		t.Cleanup(func() {
			rig.ctrl.visualDemand.stop()
			engine.Stop()
		})
		owner := invocation.NewScope(invocation.KindWindow)
		t.Cleanup(func() { rig.ctrl.RetireSourceOwner(owner.Principal().Owner()) })
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(rig.ctrl, owner)
		searchObserved(t, service, "chose", ObservedResourceScope{})
		if recordedByTheHost {
			require.NoError(t, rig.ctrl.sources.attachReadInterest(rig.ingest(t)))
		}
		view := openReader(ctx, t, rig, resourcesBindingOf(rig.target), viewdata.Reader{})
		synctest.Wait()
		open := nextOpenOf(t, rig.provider.scriptedSourceProvider, visualPodType)
		name := "a name the plugin chose"
		row := podRow(open.request.Target, "a", "1", true, "1")
		row.DisplayName = &name
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Equal(t, name, toldRows(t, rig, view)["a"].DisplayName)
		address := toldRows(t, rig, view)["a"].AddressKey
		before := len(rig.events.EventsWithKey(view.ViewID))

		sensitive.Store(true)
		admittedReadTarget(t, rig.ctrl, "p1", "conn-1", visualPodType)
		synctest.Wait()

		retold := 0
		for _, emitted := range rig.events.EventsWithKey(view.ViewID)[before:] {
			event := requireSourceViewEvent(t, emitted)
			for _, record := range append(event.Records, event.Upserts...) {
				retold++
				require.Empty(t, record.DisplayName, "a row told after the type became sensitive")
			}
		}
		require.Positive(t, retold, "the row is told again")
		if recordedByTheHost {
			// A session that the host records keeps its members: what the derived store holds of them is renamed. The other
			// reads its source again and has told the store nothing of the new list yet.
			held, ok := engine.Facts(address)
			require.True(t, ok)
			facts, err := json.Marshal(held)
			require.NoError(t, err)
			require.NotContains(t, string(facts), name)
		}
		require.Empty(t, searchObserved(t, service, "chose", ObservedResourceScope{}).Hits, "and the search names it by its id")
	})
}
