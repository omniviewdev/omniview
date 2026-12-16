package resource

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/query"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// coverQueryRig is a list of Pods that windows hold open, and the finite query that asks for the Pods whose enabled member is set.
type coverQueryRig struct {
	*audienceRig
	encoded string
}

func podRow(target resourcev2.ReadTarget, id, score string, enabled bool, revision string) resourcev2.SourceObservation {
	record := sourceTestRecord(target, id, "")
	record.Body.Map = map[string]resourcev2.Value{
		"score": {Kind: "int64", Int: score}, "enabled": {Kind: "bool", Bool: enabled}, "outside": {Kind: "string", String: "kept"},
	}
	record.SourceRevision = &revision
	return resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}
}

// answer tells a stream of the plugin the rows of its snapshot, as one taken at one point in time: what a finite query evaluates.
func answer(open scriptedSourceOpen, rows ...resourcev2.SourceObservation) {
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: rows}})
	end := sourceBoundary(resourcev2.EnumerationExhausted)
	end.SnapshotEnd.Coverage.Consistency = resourcev2.ConsistencyPointInTime
	end.SnapshotEnd.Continuity = resourcev2.ContinuityGapFree
	if open.request.Mode == resourcev2.SourceModeSnapshot {
		end.SnapshotEnd.Continuity = resourcev2.ContinuityNotApplicable
	}
	sourceSend(open.stream, end)
}

func newCoverQueryRig(t *testing.T) *coverQueryRig {
	t.Helper()
	return newScopedQueryRig(t, func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("p1", "native::Pod")
		catalog.Types[0].Capabilities = append(catalog.Types[0].Capabilities, resourcev2.Capability{
			Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityGapFree,
		})
		return catalog, nil
	}, nil)
}

// teamRow is a Pod of a team, for a catalog whose Pods are identified by their team.
func teamRow(target resourcev2.ReadTarget, team, id, score string) resourcev2.SourceObservation {
	row := podRow(target, id, score, true, "1")
	row.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "team", Value: team}}
	return row
}

// newScopedQueryRig is the rig of the finite query, over a catalog that the caller may change, for a query of the scope it gives (the scope of the rig's list when none).
func newScopedQueryRig(t *testing.T, catalog func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error), scope resourcev2.QueryScope) *coverQueryRig {
	t.Helper()
	rig := newAudienceRig(t, catalog)
	rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return resourcev2.SchemaBinding{State: "available", Revision: new("schema-fixture-1"), Dialect: resourcev2.DialectJSONSchema202012, Document: json.RawMessage(finiteFixtureSchema)}, nil
	}
	if scope == nil {
		scope = rig.target.Target.Scope
	}
	representation := canonicalTestRepresentation()
	score := query.DocumentFieldPath{{Kind: "member", Name: new("score")}}
	spec := query.QuerySpec{
		Version: "omniview.query.v1",
		Targets: []query.Target{{
			TargetID: rig.target.TargetID, Provider: rig.target.Target.Provider, Authority: rig.target.Target.Authority, Type: rig.target.Target.Type,
			AccessRoute: rig.target.Target.Route, Scope: scope,
			Representation: query.RepresentationSelector{ID: representation.ID, Revision: representation.Revision},
		}},
		Predicate:    query.Predicate{Language: "cel", Profile: "omniview.resource-predicate.v1", Source: "resource.enabled == wanted"},
		Declarations: map[string]query.BindingType{"wanted": {Kind: "bool"}},
		Bindings:     map[string]resourcev2.Value{"wanted": {Kind: "bool", Bool: true}},
		Projection:   []query.Projection{{ID: "score", Path: score}},
		Order:        []query.OrderTerm{{Path: score, Direction: "desc", Missing: "last", Null: "last"}},
		Delivery:     query.Delivery{Mode: "once", PageSize: 8},
	}
	encoded, err := json.Marshal(spec)
	require.NoError(t, err)
	return &coverQueryRig{audienceRig: rig, encoded: string(encoded)}
}

// serve opens the list for a window and answers it, so that a session that follows its source holds the rows and is synced.
func (r *coverQueryRig) serve(ctx context.Context, t *testing.T, rows ...resourcev2.SourceObservation) (viewdata.Opened, scriptedSourceOpen) {
	t.Helper()
	list := r.open(ctx, t)
	open := sourceNextOpen(t, r.provider.scriptedSourceProvider)
	answer(open, rows...)
	synctest.Wait()
	return list, open
}

func (r *coverQueryRig) ids(t *testing.T, result FiniteQueryResult) []string {
	t.Helper()
	ids := make([]string, len(result.Rows))
	for i, row := range result.Rows {
		ids[i] = row.Reference.Address.ID
	}
	return ids
}

func TestAFiniteQueryIsAnsweredFromTheLiveListOfAWindowAndAsksThePluginNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCoverQueryRig(t)
		_, ctx := rig.window(t)
		target := rig.target.Target
		rig.serve(ctx, t, podRow(target, "a", "7", true, "1"), podRow(target, "b", "9", true, "1"), podRow(target, "c", "5", false, "1"))

		result, err := rig.ctrl.QueryOnce(ctx, "p1", rig.encoded)
		require.NoError(t, err)
		require.Equal(t, resourcev2.Count{Kind: "exact", Value: new("2")}, result.Count)
		require.Equal(t, []string{"b", "a"}, rig.ids(t, result), "the rows of the list that the predicate selects, in the order the query asks")
		require.Equal(t, "complete", result.Source.Coverage)
		require.Equal(t, resourcev2.ConsistencyPointInTime, result.Source.Consistency)
		opens, _ := rig.provider.drain()
		require.Empty(t, opens, "a query that a synced live list covers asks the plugin nothing")
		require.Equal(t, 1, rig.sessions(), "and opens no session of its own")
	})
}

func teamQueryCatalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog := canonicalTestCatalog("p1", "native::Pod")
	descriptor := &catalog.Types[0]
	descriptor.IdentityDimensions = []resourcev2.Dimension{{Name: "team"}}
	descriptor.QueryDimensions = []resourcev2.Dimension{{Name: "team"}}
	descriptor.Capabilities = append(descriptor.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Guarantee: resourcev2.ContinuityGapFree})
	for i := range descriptor.Capabilities {
		descriptor.Capabilities[i].Scope = resourcev2.QueryScope{{Dimension: "team", Match: resourcev2.ScopeAny}}
	}
	return catalog, nil
}

func TestFiniteQueryCoverChargesOnlyTheSelectedTeamForScannedRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newScopedQueryRig(t, teamQueryCatalog, resourcev2.QueryScope{oneOfScope("team", "blue")})
		_, ctx := rig.window(t)
		list := rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		for i := 0; i < maxFiniteScanRows; i += defaultSourceMaxBatchItems {
			rows := make([]resourcev2.SourceObservation, min(defaultSourceMaxBatchItems, maxFiniteScanRows-i))
			for j := range rows {
				rows[j] = teamRow(open.request.Target, "red", strconv.Itoa(i+j), "1")
			}
			sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: rows}})
		}
		answer(open, teamRow(open.request.Target, "blue", "mine", "2"))
		synctest.Wait()
		require.Len(t, rig.sessionOf(list).members, maxFiniteScanRows+1)
		result, err := rig.ctrl.QueryOnce(ctx, "p1", rig.encoded)
		require.NoError(t, err)
		require.Equal(t, []string{"mine"}, rig.ids(t, result))
		require.Empty(t, rig.provider.opens)
	})
}

func TestAFiniteQueryOfOneTeamIsAnsweredFromTheListOfEveryTeamWithTheRowsOfItsTeamOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newScopedQueryRig(t, teamQueryCatalog, resourcev2.QueryScope{oneOfScope("team", "blue")})
		_, ctx := rig.window(t)
		target := rig.target.Target
		rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
			teamRow(target, "blue", "a", "7"), teamRow(target, "red", "b", "9"), teamRow(target, "blue", "c", "5"),
		}}})
		end := sourceBoundary(resourcev2.EnumerationExhausted)
		end.SnapshotEnd.Coverage.Consistency = resourcev2.ConsistencyPointInTime
		end.SnapshotEnd.Continuity = resourcev2.ContinuityGapFree
		end.SnapshotEnd.Coverage.Limitations = []string{"red/b was read with reduced privileges"}
		sourceSend(open.stream, end)
		synctest.Wait()

		result, err := rig.ctrl.QueryOnce(ctx, "p1", rig.encoded)
		require.NoError(t, err)
		require.Equal(t, []string{"a", "c"}, rig.ids(t, result), "the list of every team holds the Pods of the team the query asks for, and the query reads those")
		require.Equal(t, []string{}, result.Source.Limitations)
		require.Empty(t, result.Source.Epoch)
		require.Empty(t, result.Source.Attempt)
		require.Empty(t, result.Source.Revision)
		require.Empty(t, result.Source.ObservedAt)
		require.Equal(t, "1", *result.Rows[0].SourceRevision)
		upserted(open, teamRow(target, "red", "d", "12"))
		synctest.Wait()
		again, err := rig.ctrl.QueryOnce(ctx, "p1", rig.encoded)
		require.NoError(t, err)
		require.Equal(t, result, again, "a change outside the query is not observable, even in the source metadata")
		require.Equal(t, resourcev2.Count{Kind: "exact", Value: new("2")}, result.Count)
		opens, _ := rig.provider.drain()
		require.Empty(t, opens)
		require.Equal(t, 1, rig.sessions())
	})
}

// expectNewRead answers only a new plugin enumeration. A cached answer
// would return the previous row, without opening a stream.
func (r *coverQueryRig) expectNewRead(ctx context.Context, t *testing.T) FiniteQuerySource {
	t.Helper()
	var result FiniteQueryResult
	var err error
	done := make(chan struct{})
	go func() {
		result, err = r.ctrl.QueryOnce(ctx, "p1", r.encoded)
		close(done)
	}()
	synctest.Wait()
	opens, _ := r.provider.drain()
	require.Len(t, opens, 1)
	require.Equal(t, resourcev2.SourceModeSnapshot, opens[0].request.Mode)
	answer(opens[0], podRow(r.target.Target, "new", "9", true, "2"))
	<-done
	require.NoError(t, err)
	require.Equal(t, []string{"new"}, r.ids(t, result))
	require.Equal(t, opens[0].request.Generation, result.Source.Attempt)
	synctest.Wait()
	return result.Source
}

func TestQueryOnceNeverUsesAnotherWindowsCover(t *testing.T) {
	for _, mode := range []string{"following", "snapshot"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var rig *coverQueryRig
				if mode == "following" {
					rig = newCoverQueryRig(t)
				} else {
					rig = newScopedQueryRig(t, listOfPodsWithoutUpdates, nil)
				}
				_, a := rig.window(t)
				_, b := rig.window(t)
				list, open := rig.serve(a, t, podRow(rig.target.Target, "old", "7", true, "1"))
				first, err := rig.ctrl.QueryOnce(a, "p1", rig.encoded)
				require.NoError(t, err)
				require.Equal(t, open.request.Generation, first.Source.Attempt)
				time.Sleep(time.Second)

				own := rig.expectNewRead(b, t)
				require.NotEmpty(t, own.Epoch)
				require.NotEqual(t, first.Source.Epoch, own.Epoch)
				require.NotEqual(t, first.Source.Attempt, own.Attempt)
				require.NotEmpty(t, own.ObservedAt)
				require.NotEqual(t, first.Source.ObservedAt, own.ObservedAt)
				require.Equal(t, []string{"old"}, rig.rows(t, list))
			})
		})
	}
}

func TestQueryOnceRefusesCoverOwedRunRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newScopedQueryRig(t, listOfPodsWithoutUpdates, nil)
		_, ctx := rig.window(t)
		row := podRow(rig.target.Target, "old", "7", true, "1")
		list, _ := rig.serve(ctx, t, row)
		rig.runEnds(t, "p1", "conn-1", "old", sdkaction.OutcomeSucceeded)
		answer(sourceNextOpen(t, rig.provider.scriptedSourceProvider), row)
		synctest.Wait()
		rig.runEnds(t, "p1", "conn-1", "old", sdkaction.OutcomeSucceeded)
		synctest.Wait()
		rig.expectNewRead(ctx, t)
		require.Equal(t, []string{"old"}, rig.currentRows(t, list))
		time.Sleep(sourceRunRefreshInterval)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1, "the query does not discharge the list's refresh")
	})
}

func TestQueryOnceFreshSkipsEvenExactSnapshotSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newScopedQueryRig(t, listOfPodsWithoutUpdates, nil)
		_, ctx := rig.window(t)
		rig.serve(ctx, t, podRow(rig.target.Target, "old", "7", true, "1"))
		spec, err := query.Decode([]byte(rig.encoded))
		require.NoError(t, err)
		spec.Delivery.Fresh = true
		encoded, err := json.Marshal(spec)
		require.NoError(t, err)
		rig.encoded = string(encoded)
		rig.expectNewRead(ctx, t)
	})
}

func TestQueryOnceRefusesBestEffortCoverAfterChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newScopedQueryRig(t, nil, nil)
		_, ctx := rig.window(t)
		list := rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		end := sourceBoundary(resourcev2.EnumerationExhausted)
		end.SnapshotEnd.Coverage.Consistency = resourcev2.ConsistencyPointInTime
		sourceSend(open.stream, end)
		upserted(open, podRow(rig.target.Target, "old", "7", true, "1"))
		synctest.Wait()
		require.Equal(t, []string{"old"}, rig.rows(t, list))
		rig.expectNewRead(ctx, t)
	})
}

func TestQueryOnceDoesNotExtendCoverLinger(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCoverQueryRig(t)
		_, ctx := rig.window(t)
		list, _ := rig.serve(ctx, t, podRow(rig.target.Target, "old", "7", true, "1"))
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		synctest.Wait()
		time.Sleep(sourceSessionLinger / 2)
		rig.expectNewRead(ctx, t)
		time.Sleep(sourceSessionLinger / 2)
		synctest.Wait()
		require.Zero(t, rig.sessions())
	})
}

func TestAFiniteQueryOfASessionThatKeepsChangingDeliversItsPinnedRevisionEveryTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCoverQueryRig(t)
		_, ctx := rig.window(t)
		target := rig.target.Target
		rows := []resourcev2.SourceObservation{podRow(target, "a", "7", true, "1"), podRow(target, "b", "9", true, "1")}
		list, open := rig.serve(ctx, t, rows...)

		// The count of admissions of a query, which the churn is timed by: it happens once the rows are read, and before they are delivered.
		var admissions, churnAt atomic.Int32
		churn := func() {}
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
			if operation == "resource.Enumerate" && admissions.Add(1) == churnAt.Load() {
				churn()
			}
			return nil
		}))
		first, err := rig.ctrl.QueryOnce(ctx, "p1", rig.encoded)
		require.NoError(t, err)
		require.Equal(t, []string{"b", "a"}, rig.ids(t, first))
		perQuery := admissions.Load()

		for round, added := range []string{"c", "d", "e"} {
			admissions.Store(0)
			churnAt.Store(perQuery - 1)
			churn = func() {
				upserted(open, podRow(target, added, "20", true, "2"))
				synctest.Wait()
				require.NoError(t, rig.ctrl.refreshView(ctx, "p1", list.ViewID))
			}
			result, queryErr := rig.ctrl.QueryOnce(ctx, "p1", rig.encoded)
			require.NoError(t, queryErr, "a session that changes while its rows are delivered is not a reset")
			require.Len(t, result.Rows, 2+round, "the revision that was pinned when the query read the rows: the change made after it is not in the result")
			require.NotContains(t, rig.ids(t, result), added)

			rows = append(rows, podRow(target, added, "20", true, "2"))
			open = sourceNextOpen(t, rig.provider.scriptedSourceProvider)
			answer(open, rows...)
			synctest.Wait()
		}
	})
}

func TestAFiniteQueryWhoseGrantIsRevokedIsRefusedAndTheLiveListOfAnotherWindowStaysOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCoverQueryRig(t)
		_, holderCtx := rig.window(t)
		caller, callerCtx := rig.window(t)
		target := rig.target.Target
		list, open := rig.serve(holderCtx, t, podRow(target, "a", "7", true, "1"))
		shared := rig.open(callerCtx, t)
		synctest.Wait()
		session := rig.sessionOf(list)
		require.Same(t, session, rig.sessionOf(shared))
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, _ invocation.Target) error {
			if operation == "resource.Enumerate" && p.Owner() == caller.Principal().Owner() {
				session.mu.Lock()
				defer session.mu.Unlock()
				for interest := range session.readers {
					if interest.owner == p.Owner() && interest.read.baseline.epoch != "" {
						return errors.New("private grant refusal")
					}
				}
			}
			return nil
		}))
		// The grant lapses only once the query finished traversing its pin.
		result, err := rig.ctrl.QueryOnce(callerCtx, "p1", rig.encoded)
		require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
		require.Equal(t, FiniteQueryResult{}, result)
		require.NotContains(t, err.Error(), "private grant refusal")

		require.True(t, rig.hasView(list), "the other window's list is not touched")
		upserted(open, podRow(target, "b", "9", true, "2"))
		synctest.Wait()
		require.Equal(t, []string{"a", "b"}, rig.rows(t, list))
		opens, _ := rig.provider.drain()
		require.Empty(t, opens)
		require.Equal(t, 1, rig.sessions())
	})
}
