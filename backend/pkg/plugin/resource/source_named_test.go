package resource

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// namedTeamsCatalog has one type that follows its source, whose rows are each of a team, and are read by name.
func namedTeamsCatalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog, err := teamsCatalog(ctx, request)
	descriptor := &catalog.Types[0]
	descriptor.QueryDimensions = []resourcev2.Dimension{{Name: "team"}, {Name: "name", SelectsID: true}}
	for i := range descriptor.Capabilities {
		descriptor.Capabilities[i].Scope = namedScope(nil, nil)
	}
	return catalog, err
}

// namedScope is the rows of these names in these teams: any where none is given.
func namedScope(teams, names []string) resourcev2.QueryScope {
	scope := resourcev2.QueryScope{{Dimension: "team", Match: resourcev2.ScopeAny}, {Dimension: "name", Match: resourcev2.ScopeAny}}
	if teams != nil {
		scope[0] = oneOfScope("team", teams...)
	}
	if names != nil {
		scope[1] = oneOfScope("name", names...)
	}
	return scope
}

// heldNamed opens a list for a window and answers it: a and b are blue, and another a is red.
func (r *audienceRig) heldNamed(ctx context.Context, t *testing.T, teams ...string) (viewdata.Opened, scriptedSourceOpen) {
	t.Helper()
	list := r.openTeams(ctx, t, namedScope(teams, nil))
	open := sourceNextOpen(t, r.provider.scriptedSourceProvider)
	target := open.request.Target
	rows := []resourcev2.SourceObservation{inTeam(target, "blue", "a"), inTeam(target, "blue", "b")}
	if teams == nil {
		rows = append(rows, inTeam(target, "red", "a"))
	}
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: rows}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	synctest.Wait()
	return list, open
}

func TestABindingOfOneNameReadsThatRowAloneInTheListThatIsHeld(t *testing.T) {
	for name, held := range map[string][]string{"of every team": nil, "of its team": {"blue"}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, namedTeamsCatalog)
				_, ctx := rig.window(t)
				_, open := rig.heldNamed(ctx, t, held...)
				target := open.request.Target

				one := rig.openTeams(ctx, t, namedScope([]string{"blue"}, []string{"a"}))
				both := rig.openTeams(ctx, t, namedScope([]string{"blue"}, []string{"a", "b"}))
				require.Empty(t, rig.provider.opens, "the plugin is asked nothing for rows that the host holds")
				require.Equal(t, []string{"a"}, rig.rows(t, one))
				require.Equal(t, "1", *rig.told(t, one).Count.Value)
				require.Equal(t, []string{"a", "b"}, rig.rows(t, both))

				before := len(rig.events.EventsWithKey(one.ViewID))
				upserted(open, inTeam(target, "blue", "b"))
				sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{gone(target, "blue", "b")}}})
				synctest.Wait()
				require.Len(t, rig.events.EventsWithKey(one.ViewID), before, "a change of its neighbour tells it nothing")

				sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{gone(target, "blue", "a")}}})
				synctest.Wait()
				require.Empty(t, rig.rows(t, one))
				require.NoError(t, rig.ctrl.ViewArm().Sync(ctx, one.ViewID))
				synctest.Wait()
				require.Equal(t, "0", *rig.told(t, one).Count.Value)
				upserted(open, inTeam(target, "blue", "a"))
				synctest.Wait()
				require.Equal(t, []string{"a"}, rig.rows(t, one))
			})
		})
	}
}

// Whether a row that a list lacks exists is a question for the plugin, and so is a name in more teams than one.
func TestABindingOfNamesThatTheListCannotServeAsksThePlugin(t *testing.T) {
	for name, asked := range map[string]resourcev2.QueryScope{
		"a name the list lacks":     namedScope([]string{"blue"}, []string{"c"}),
		"one of two names is there": namedScope([]string{"blue"}, []string{"a", "c"}),
		"a name in every team":      namedScope(nil, []string{"a"}),
		"a name in two teams":       namedScope([]string{"blue", "red"}, []string{"a"}),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, namedTeamsCatalog)
				_, ctx := rig.window(t)
				rig.heldNamed(ctx, t)
				view := rig.openTeams(ctx, t, asked)
				open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				require.Equal(t, asked, open.request.Target.Scope)
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				synctest.Wait()
				require.Empty(t, rig.rows(t, view))
				require.Equal(t, "0", *rig.told(t, view).Count.Value, "what is not there is told as an empty list that was read to its end")
			})
		})
	}
}

// A plugin that says that it reads by name and answers more than the name is not believed.
func TestABindingOfOneNameIsToldNothingElseThatThePluginAnswers(t *testing.T) {
	for name, teams := range map[string][]string{"in one team": {"blue"}, "in two teams": {"blue", "red"}, "in every team": nil} {
		t.Run(name, func(t *testing.T) { answersMoreThanTheName(t, teams) })
	}
}

func answersMoreThanTheName(t *testing.T, teams []string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, namedTeamsCatalog)
		_, ctx := rig.window(t)
		view := rig.openTeams(ctx, t, namedScope(teams, []string{"b"}))
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		target := open.request.Target
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
			inTeam(target, "blue", "a"), inTeam(target, "blue", "b"),
		}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		upserted(open, inTeam(target, "blue", "c"))
		synctest.Wait()
		require.Equal(t, []string{"b"}, rig.delivered(t, view))
		require.Equal(t, "1", *rig.told(t, view).Count.Value)
	})
}

// A list that was read again and says that rows are missing cannot tell whether the named row is gone.
func TestABindingOfOneNameLeavesAListThatCannotTellOfItsRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, namedTeamsCatalog)
		_, ctx := rig.window(t)
		list, _ := rig.heldNamed(ctx, t)
		view := rig.openTeams(ctx, t, namedScope([]string{"blue"}, []string{"a"}))
		require.Empty(t, rig.provider.opens)
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, list.ViewID))
		again := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		sourceSend(again.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{inTeam(again.request.Target, "blue", "b")}}})
		sourceSend(again.stream, sourceBoundary(resourcev2.EnumerationPartial))
		synctest.Wait()
		require.Equal(t, sourceResetReopen, rig.lastReset(t, view))
	})
}

// A list goes on under a new authority. The rows that a binding named are of the former one, and are not said to be gone.
func TestABindingOfOneNameIsAskedToOpenAgainUnderAnotherAuthority(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog := newBumpableCatalog(t)
		named, err := namedTeamsCatalog(t.Context(), resourcev2.CatalogRequest{})
		require.NoError(t, err)
		named.Revision = catalog.catalog.Revision
		catalog.catalog = named
		rig := newAudienceRig(t, catalog.get)
		_, ctx := rig.window(t)
		rig.heldNamed(ctx, t)
		view := rig.openTeams(ctx, t, namedScope([]string{"blue"}, []string{"a"}))
		require.Empty(t, rig.provider.opens)
		catalog.rebind(t, rig)
		synctest.Wait()
		require.Equal(t, sourceResetReopen, rig.lastReset(t, view))
	})
}
