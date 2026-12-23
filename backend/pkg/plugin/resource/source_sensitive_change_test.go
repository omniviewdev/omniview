package resource

import (
	"context"
	"encoding/json"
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
