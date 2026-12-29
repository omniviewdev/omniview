package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// heldScan is a connection that is started, with a disk for the scan of its names. It counts what the scan asks of the plugin, which answers with one row, "scanned".
func heldScan(t *testing.T) (*audienceRig, *atomic.Int32) {
	t.Helper()
	rig := newAudienceRig(t, teamsCatalog)
	rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := teamsCatalog(ctx, request)
		// The scan reads the names in a representation that no list reads.
		model := canonicalTestRepresentation()
		model.ID = "model"
		catalog.Revision, catalog.Types[0].Representations = "r2", append(catalog.Types[0].Representations, model)
		catalog.Types[0].DefaultRepresentation, catalog.Types[0].ModelRepresentation = catalog.Types[0].Representations[0].ID, "model"
		return catalog, err
	})
	useInventoryTestDisk(t, rig.ctrl)
	rig.ctrl.connections["p1"] = []types.Connection{{ID: "conn-1"}}
	rig.provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
	}
	asked := new(atomic.Int32)
	rig.provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		asked.Add(1)
		page := estateTestPage(req, "scanned", nil)
		page.Records[0].Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "team", Value: "blue"}}
		page.Records[0].Representation.ID = req.Target.Representation
		return page, nil
	}
	_, err := rig.ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
	require.NoError(t, err)
	synctest.Wait() // The start binds the connection again, which would open a list again that a reader opened meanwhile.
	return rig, asked
}

// ofTeam is a Pod of the team, with the incarnation that a name needs to be found.
func ofTeam(target resourcev2.ReadTarget, team, id string) resourcev2.SourceObservation {
	row := inTeam(target, team, id)
	row.Record.Reference.Incarnation = new("uid-" + id)
	return row
}

// scanList opens the list of every team for a reader, and answers it: a and b are blue, c is red.
func (r *audienceRig) scanList(ctx context.Context, t *testing.T) (viewdata.Opened, scriptedSourceOpen) {
	t.Helper()
	list := r.openTeams(ctx, t, teamScope())
	open := sourceNextOpen(t, r.provider.scriptedSourceProvider)
	target := open.request.Target
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{ofTeam(target, "blue", "a"), ofTeam(target, "blue", "b"), ofTeam(target, "red", "c")}}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	synctest.Wait()
	return list, open
}

func scanned(r EstateInventoryReport) bool { return r.Exhausted == 1 && r.Pending+r.Running == 0 }

func TestAScanReadsTheNamesOfAListThatTheHostHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, asked := heldScan(t)
		_, reader := rig.window(t)
		list, open := rig.scanList(reader, t)
		inv := rig.ctrl.ConfigureEstateInventory(nil, EstateInventoryOptions{PageSize: 2})
		defer inv.Close()
		window, _ := estateSharedWindow(t, inv)
		estateTestReport(t, inv, scanned)
		for _, name := range []string{"a", "b", "c"} {
			require.True(t, estateSharedFinds(t, rig.ctrl, window, name), name)
		}

		upserted(open, ofTeam(open.request.Target, "red", "d"))
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{gone(open.request.Target, "blue", "a")}}})
		time.Sleep(estateInventoryRefresh + 2*time.Second)
		estateTestReport(t, inv, scanned)
		require.True(t, estateSharedFinds(t, rig.ctrl, window, "d"))
		require.Zero(t, asked.Load(), "the plugin is not asked for names that the host holds")

		require.NoError(t, rig.ctrl.ViewArm().Close(reader, list.ViewID))
		rig.ctrl.sources.closeIdle("p1", "conn-1")
		time.Sleep(estateInventoryRefresh + 2*time.Second)
		estateTestReport(t, inv, scanned)
		require.EqualValues(t, 1, asked.Load(), "a type that nobody reads is scanned")
		require.True(t, estateSharedFinds(t, rig.ctrl, window, "scanned"))
	})
}

// A held list is read page by page in the order of its keys, which is not the order the host holds its rows in: each
// name is in one of the pages.
func TestAScanOfAHeldListOfManyPagesMissesNoName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, asked := heldScan(t)
		_, reader := rig.window(t)
		_, open := rig.scanList(reader, t)
		more := []string{"m", "e", "k", "d", "h", "f", "l", "g", "j", "i"}
		for _, name := range more {
			upserted(open, ofTeam(open.request.Target, "blue", name))
		}
		synctest.Wait()
		inv := rig.ctrl.ConfigureEstateInventory(nil, EstateInventoryOptions{PageSize: 3})
		defer inv.Close()
		window, _ := estateSharedWindow(t, inv)
		estateTestReport(t, inv, scanned)

		for _, name := range append(more, "a", "b", "c") {
			require.True(t, estateSharedFinds(t, rig.ctrl, window, name), name)
		}
		require.Zero(t, asked.Load())
	})
}

func TestAScanThatLosesItsListStartsAgainAtThePlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, asked := heldScan(t)
		_, reader := rig.window(t)
		_, open := rig.scanList(reader, t)
		inv := rig.ctrl.ConfigureEstateInventory(nil, EstateInventoryOptions{PageSize: 2, PagePace: time.Second})
		defer inv.Close()
		window, _ := estateSharedWindow(t, inv)
		estateTestReportWithin(t, inv, 5*time.Second, func(r EstateInventoryReport) bool { return r.Pages == 1 })
		sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "RESOURCE_LIMIT", Message: "no longer"}})
		estateTestReportWithin(t, inv, 10*time.Second, scanned)
		require.EqualValues(t, 1, asked.Load())
		require.True(t, estateSharedFinds(t, rig.ctrl, window, "scanned"))
	})
}

func TestAScanOfAPartTakesOnlyItsRowsOfAHeldList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, asked := heldScan(t)
		_, reader := rig.window(t)
		rig.scanList(reader, t)
		rule := EstateInventoryRule{PluginID: "p1", ResourceType: "native::Pod", Representation: "native", PartitionDimension: "", Scope: teamScope("blue")}
		inv := rig.ctrl.ConfigureEstateInventory(estateTestPolicy(rule))
		defer inv.Close()
		window, _ := estateSharedWindow(t, inv)
		estateTestReport(t, inv, scanned)
		require.Zero(t, asked.Load())
		require.True(t, estateSharedFinds(t, rig.ctrl, window, "b"))
		require.False(t, estateSharedFinds(t, rig.ctrl, window, "c"))
	})
}

func TestAScanDoesNotReadAListThatItsWindowMayNotSee(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, asked := heldScan(t)
		_, reader := rig.window(t)
		rig.scanList(reader, t)
		window := invocation.NewScope(invocation.KindWindow)
		rig.ctrl.boundary = oneTeamOnly(window)
		rule := EstateInventoryRule{PluginID: "p1", ResourceType: "native::Pod", Representation: "native", PartitionDimension: "", Scope: teamScope("blue")}
		inv := rig.ctrl.ConfigureEstateInventory(estateTestPolicy(rule))
		defer inv.Close()
		_, err := inv.Attach(window.Context(t.Context()))
		require.NoError(t, err)
		estateTestReport(t, inv, scanned)
		require.EqualValues(t, 1, asked.Load())
		require.False(t, estateSharedFinds(t, rig.ctrl, window, "b"))
	})
}
