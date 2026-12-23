package resource

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// teamsCatalog has one type that follows its source, whose rows are each of a team, and whose plugin can pick the rows of a region.
func teamsCatalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog := canonicalTestCatalog("p1", "native::Pod")
	descriptor := &catalog.Types[0]
	descriptor.IdentityDimensions = []resourcev2.Dimension{{Name: "team"}}
	descriptor.QueryDimensions = []resourcev2.Dimension{{Name: "team"}, {Name: "region"}}
	descriptor.Capabilities = append(descriptor.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Guarantee: resourcev2.ContinuityBestEffort})
	for i := range descriptor.Capabilities {
		descriptor.Capabilities[i].Scope = teamScope()
	}
	return catalog, nil
}

// teamScope is every region of the teams, or of every team when none is named.
func teamScope(teams ...string) resourcev2.QueryScope {
	scope := resourcev2.QueryScope{{Dimension: "team", Match: resourcev2.ScopeAny}, {Dimension: "region", Match: resourcev2.ScopeAny}}
	if len(teams) != 0 {
		scope[0] = oneOfScope("team", teams...)
	}
	return scope
}

// inTeam is a Pod of the team.
func inTeam(target resourcev2.ReadTarget, team, id string) resourcev2.SourceObservation {
	return teamRow(target, team, id, "1")
}

// gone is the change that says that a Pod of the team is no more.
func gone(target resourcev2.ReadTarget, team, id string) resourcev2.SourceChange {
	reference := inTeam(target, team, id).Record.Reference
	return resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &reference}
}

// openTeams opens the list of the scope for a reader and syncs it, as a page does.
func (r *audienceRig) openTeams(ctx context.Context, t *testing.T, scope resourcev2.QueryScope) viewdata.Opened {
	t.Helper()
	binding := resourcesBindingOf(r.target)
	binding.Scope = scope
	view, err := r.ctrl.ViewArm().Open(ctx, binding, viewdata.Reader{})
	require.NoError(t, err)
	require.NoError(t, r.ctrl.ViewArm().Sync(ctx, view.ViewID))
	synctest.Wait()
	return view
}

// heldTeams opens the list of every team for a reader, and answers it: a and b are blue, c is red.
func (r *audienceRig) heldTeams(ctx context.Context, t *testing.T) (viewdata.Opened, scriptedSourceOpen) {
	t.Helper()
	view := r.openTeams(ctx, t, teamScope())
	open := sourceNextOpen(t, r.provider.scriptedSourceProvider)
	target := open.request.Target
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{inTeam(target, "blue", "a"), inTeam(target, "blue", "b"), inTeam(target, "red", "c")}}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	synctest.Wait()
	return view, open
}

// told is the last status that the reader of the view was told.
func (r *audienceRig) told(t *testing.T, view viewdata.Opened) viewdata.HostSourceStatus {
	t.Helper()
	var status viewdata.HostSourceStatus
	for _, emitted := range r.events.EventsWithKey(view.ViewID) {
		if event := requireSourceViewEvent(t, emitted); event.Status != nil {
			status = *event.Status
		}
	}
	return status
}

func TestAListNarrowedByIdentityReadsTheWiderListThatIsHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, teamsCatalog)
		_, ctx := rig.window(t)
		wide, open := rig.heldTeams(ctx, t)
		_, other := rig.window(t)

		blue := rig.openTeams(other, t, teamScope("blue"))
		green := rig.openTeams(ctx, t, teamScope("green"))
		require.Empty(t, rig.provider.opens, "the plugin is asked nothing for rows that the host holds")
		require.Same(t, rig.sessionOf(wide), rig.sessionOf(blue))
		require.Equal(t, teamScope("blue"), blue.Target.Scope, "a reader is told what it asked for, not what the host reads")
		require.Equal(t, []string{"a", "b"}, rig.rows(t, blue))
		require.Equal(t, "2", *rig.told(t, blue).Count.Value)
		require.Empty(t, rig.rows(t, green))
		require.Equal(t, "0", *rig.told(t, green).Count.Value)
		require.Equal(t, "3", *rig.told(t, wide).Count.Value)

		target := open.request.Target
		before := len(rig.events.EventsWithKey(blue.ViewID))
		upserted(open, inTeam(target, "red", "d"))
		synctest.Wait()
		require.Len(t, rig.events.EventsWithKey(blue.ViewID), before, "a change of a row it did not ask for tells it nothing")
		upserted(open, inTeam(target, "blue", "e"))
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			gone(target, "blue", "a"), gone(target, "red", "c"),
		}}})
		synctest.Wait()
		require.Equal(t, []string{"b", "e"}, rig.rows(t, blue))
		require.Equal(t, []string{"b", "d", "e"}, rig.rows(t, wide))

		require.NoError(t, rig.ctrl.ViewArm().Close(ctx, wide.ViewID))
		upserted(open, inTeam(target, "blue", "f"))
		synctest.Wait()
		require.Equal(t, []string{"b", "e", "f"}, rig.rows(t, blue), "the list stays for the reader of a part of it")
	})
}

func TestAListThatDoesNotHoldTheRowsServesNoNarrowerOne(t *testing.T) {
	for name, tc := range map[string]struct {
		held, asked resourcev2.QueryScope
		hold        string
	}{
		"another team":                    {teamScope("red"), teamScope("blue"), resourcev2.EnumerationExhausted},
		"rows that the plugin picked":     {resourcev2.QueryScope{{Dimension: "team", Match: resourcev2.ScopeAny}, oneOfScope("region", "east")}, teamScope("blue"), resourcev2.EnumerationExhausted},
		"rows that the plugin is to pick": {teamScope(), resourcev2.QueryScope{oneOfScope("team", "blue"), oneOfScope("region", "east")}, resourcev2.EnumerationExhausted},
		"a list that is still loading":    {teamScope(), teamScope("blue"), ""},
		"a list that rows are missing of": {teamScope(), teamScope("blue"), resourcev2.EnumerationPartial},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, teamsCatalog)
				_, ctx := rig.window(t)
				rig.openTeams(ctx, t, tc.held)
				held := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				if tc.hold != "" {
					sourceSend(held.stream, sourceBoundary(tc.hold))
					synctest.Wait()
				}
				view := rig.openTeams(ctx, t, tc.asked)
				require.Equal(t, tc.asked, sourceNextOpen(t, rig.provider.scriptedSourceProvider).request.Target.Scope)
				require.Nil(t, viewOf(rig.ctrl, view.ViewID).scope)
			})
		})
	}
}

// oneTeamOnly refuses the window every read of all the teams, and nothing else.
func oneTeamOnly(window *invocation.Scope) *invocation.Boundary {
	return invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, _ string, target invocation.Target) error {
		encoded, ok := target.Scope["query-scope"]
		if !ok || p.Owner() != window.Principal().Owner() {
			return nil
		}
		var scope resourcev2.QueryScope
		if err := json.Unmarshal([]byte(encoded), &scope); err != nil {
			return err
		}
		if slices.ContainsFunc(scope, func(c resourcev2.ScopeConstraint) bool {
			return c.Dimension == "team" && c.Match == resourcev2.ScopeAny
		}) {
			return errReaderRefused
		}
		return nil
	}))
}

// A reader that may see one team reads that team alone, and nothing of it says that the host holds the rest.
func TestAReaderOfOneTeamNeverReadsTheListOfEveryTeam(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, teamsCatalog)
		_, ctx := rig.window(t)
		rig.heldTeams(ctx, t)
		narrow, narrowCtx := rig.window(t)
		rig.ctrl.boundary = oneTeamOnly(narrow)

		view := rig.openTeams(narrowCtx, t, teamScope("blue"))
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		require.Equal(t, teamScope("blue"), open.request.Target.Scope)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{inTeam(open.request.Target, "blue", "a")}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Equal(t, []string{"a"}, rig.rows(t, view))
	})
}

// lastReset is the reason of the last event that the view was told, and empty when it is no reset.
func (r *audienceRig) lastReset(t *testing.T, view viewdata.Opened) string {
	t.Helper()
	events := r.events.EventsWithKey(view.ViewID)
	require.NotEmpty(t, events)
	if last := requireSourceViewEvent(t, events[len(events)-1]); last.Reset != nil {
		return last.Reset.Reason
	}
	return ""
}

// A list of every team may fail where the list of one does not: the person lost the others, or they are too many. The reader of the one is told to open its list again, which then reads
// that team alone, and is not told a failure that is not its own.
func TestAReaderOfAPartIsNotKeptByAListThatFailed(t *testing.T) {
	for _, code := range []string{"FORBIDDEN", "RESOURCE_LIMIT"} {
		t.Run(code, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, teamsCatalog)
				_, ctx := rig.window(t)
				wide, open := rig.heldTeams(ctx, t)
				blue := rig.openTeams(ctx, t, teamScope("blue"))
				sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: code, Message: "no longer"}})
				synctest.Wait()
				require.Equal(t, sourceStateFailed, rig.told(t, wide).State)
				require.Equal(t, sourceStateFollowing, rig.told(t, blue).State)
				require.Equal(t, sourceResetReopen, rig.lastReset(t, blue))
				require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(rig.ctrl.ViewArm().Sync(ctx, blue.ViewID)))
				require.False(t, rig.hasView(blue))

				again := rig.openTeams(ctx, t, teamScope("blue"))
				require.Equal(t, teamScope("blue"), sourceNextOpen(t, rig.provider.scriptedSourceProvider).request.Target.Scope)
				require.True(t, rig.hasView(again))
			})
		})
	}
}

// A reader that the host stops admitting for every team, and still admits for one, is asked to open its list again. It is not told that it closed, and not refused.
func TestAReaderOfAPartThatIsRefusedTheWholeOpensItsListAgain(t *testing.T) {
	for name, ask := range map[string]func(*audienceRig, context.Context, scriptedSourceOpen, viewdata.Opened) error{
		"at the next change": func(_ *audienceRig, _ context.Context, open scriptedSourceOpen, _ viewdata.Opened) error {
			upserted(open, inTeam(open.request.Target, "red", "d"))
			return nil
		},
		"at a refresh": func(rig *audienceRig, ctx context.Context, _ scriptedSourceOpen, view viewdata.Opened) error {
			return rig.ctrl.ViewArm().Refresh(ctx, view.ViewID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, teamsCatalog)
				_, ctx := rig.window(t)
				_, open := rig.heldTeams(ctx, t)
				narrow, narrowCtx := rig.window(t)
				blue := rig.openTeams(narrowCtx, t, teamScope("blue"))
				require.Empty(t, rig.provider.opens)
				rig.ctrl.boundary = oneTeamOnly(narrow)

				if err := ask(rig, narrowCtx, open, blue); err != nil {
					require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
				} else {
					synctest.Wait()
					require.Equal(t, sourceResetReopen, rig.lastReset(t, blue))
				}
				synctest.Wait()
				require.False(t, rig.hasView(blue))
				require.Subset(t, []string{"a", "b"}, rig.rows(t, blue), "nothing of another team was told")
				rig.openTeams(narrowCtx, t, teamScope("blue"))
				require.Equal(t, teamScope("blue"), sourceNextOpen(t, rig.provider.scriptedSourceProvider).request.Target.Scope)
			})
		})
	}
}

// What reads a session with no view, as a watch of the graph does, is told of every change that the session reads: it reads a session of what it asked for.
func TestAFollowerWithoutAViewReadsOnlyWhatItAskedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, teamsCatalog)
		_, ctx := rig.window(t)
		rig.heldTeams(ctx, t)
		binding, target := resourcesBindingOf(rig.target), rig.target.Target
		binding.Scope, target.Scope = teamScope("blue"), teamScope("blue")
		admitted, err := rig.ctrl.admit(ctx, sourceOpenOperation, readTarget("p1", target))
		require.NoError(t, err)
		interest, err := rig.ctrl.sources.acquireBinding(admitted, "p1", target, "required", binding, false)
		require.NoError(t, err)
		defer rig.ctrl.sources.releaseInterest(interest)
		require.Equal(t, teamScope("blue"), sourceNextOpen(t, rig.provider.scriptedSourceProvider).request.Target.Scope)
	})
}

// Leaving a list for one team of it, and back, reads neither again: the list stays for its next reader, who may ask for less.
func TestANarrowerListReadsTheListThatNoReaderHasOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, teamsCatalog)
		_, ctx := rig.window(t)
		two := rig.openTeams(ctx, t, teamScope("blue", "red"))
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		target := open.request.Target
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{inTeam(target, "blue", "a"), inTeam(target, "red", "c")}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.NoError(t, rig.ctrl.ViewArm().Close(ctx, two.ViewID))

		red := rig.openTeams(ctx, t, teamScope("red"))
		require.Empty(t, rig.provider.opens)
		require.Equal(t, []string{"c"}, rig.rows(t, red))
		require.False(t, streamClosed(open))
		upserted(open, inTeam(target, "red", "d"))
		synctest.Wait()
		require.Equal(t, []string{"c", "d"}, rig.rows(t, red))
	})
}

// A source that the host binds again tells the reader of a part its new target, which is still the part it asked for, and only the rows of that part.
func TestAReaderOfAPartKeepsItsPartWhenTheSourceIsBoundAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, teamsCatalog)
		_, ctx := rig.window(t)
		rig.heldTeams(ctx, t)
		blue := rig.openTeams(ctx, t, teamScope("blue"))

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

		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		require.Equal(t, teamScope(), open.request.Target.Scope)
		require.Empty(t, rig.provider.opens, "the list is read again once, for both readers")
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
			inTeam(open.request.Target, "blue", "b"), inTeam(open.request.Target, "red", "c"),
		}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.NoError(t, rig.ctrl.ViewArm().Sync(ctx, blue.ViewID))
		synctest.Wait()
		require.Equal(t, []string{"b"}, rig.rows(t, blue))
		require.Equal(t, "1", *rig.told(t, blue).Count.Value)
	})
}
