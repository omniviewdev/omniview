package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// toldRows are the records that a view told its window, by the id of the resource: the last told of each.
func toldRows(t *testing.T, rig *audienceRig, view viewdata.Opened) map[string]viewdata.ViewRecord {
	t.Helper()
	rows := map[string]viewdata.ViewRecord{}
	for _, emitted := range rig.events.EventsWithKey(view.ViewID) {
		event := requireSourceViewEvent(t, emitted)
		for _, record := range append(slices.Clone(event.Records), event.Upserts...) {
			rows[record.Record.Reference.Address.ID] = record
		}
	}
	return rows
}

// bindingOfKind is the binding of one of the two sources that deliver records, for the pod "a" of the rig's list.
func bindingOfKind(kind string, rig *audienceRig) viewdata.Binding {
	if kind == "object" {
		return objectBindingOf(rig.target, "a", "")
	}
	return resourcesBindingOf(rig.target)
}

// openReader opens a view of the binding for a reader and syncs it, as a page does.
func openReader(ctx context.Context, t *testing.T, rig *audienceRig, binding viewdata.Binding, reader viewdata.Reader) viewdata.Opened {
	t.Helper()
	arm := rig.ctrl.ViewArm()
	view, err := arm.Open(ctx, binding, reader)
	require.NoError(t, err)
	require.NoError(t, arm.Sync(ctx, view.ViewID))
	return view
}

// factsRig is a host whose pods declare the facts "tier" and "tags", with the derived store that keeps them, and the history policy of the type as given.
func factsRig(t *testing.T, sensitive bool) *audienceRig {
	t.Helper()
	rig := newAudienceRig(t, func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := visualCatalog(ctx, request)
		catalog.Types[0].Facts = append(catalog.Types[0].Facts, resourcev2.FactField{Name: "tags", Kind: resourcev2.FactKindStrings})
		if sensitive {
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
	return rig
}

func TestAReaderThatNamesFieldsIsToldThemAndNothingElseOfTheBodyAndNoOtherReaderIsToldLess(t *testing.T) {
	for _, kind := range []string{"resources", "object"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				_, ctx := rig.window(t)
				binding := bindingOfKind(kind, rig)
				narrow := openReader(ctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/score"}}})
				whole := openReader(ctx, t, rig, binding, viewdata.Reader{})
				open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{podRow(open.request.Target, "a", "3", true, "1")}}})
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				synctest.Wait()
				upserted(open, podRow(open.request.Target, "a", "4", true, "2"))
				synctest.Wait()

				narrowRow, wholeRow := toldRows(t, rig, narrow)["a"], toldRows(t, rig, whole)["a"]
				require.Equal(t, map[string]resourcev2.Value{"score": {Kind: "int64", Int: "4"}}, viewdatatest.Exact(narrowRow.Record).Map, "the fields the reader named, in the snapshot and in the change after it, and no other")
				require.Equal(t, "partial", narrowRow.Record.Coverage.Kind, "and the record says that it is not the whole object")
				require.Equal(t, "complete", narrowRow.ProjectedFrom)
				require.Empty(t, wholeRow.ProjectedFrom)
				require.Equal(t, "2", *narrowRow.Record.SourceRevision, "the revision of the record is the reader's too")
				require.Equal(t, "kept", viewdatatest.Exact(wholeRow.Record).Map["outside"].String, "a reader that names no field is told the whole body")
				require.Equal(t, "complete", wholeRow.Record.Coverage.Kind)

				// The rows that the session holds are never cut to what a reader takes: they are what the host reads back from it, and what a reader that opens later is told.
				held, err := materializeSourceRecord(rig.sessionOf(narrow).members[narrowRow.AddressKey], nil)
				require.NoError(t, err)
				require.Equal(t, "kept", held.Body.Map["outside"].String)
				require.Equal(t, "complete", held.Coverage.Kind)
				later := openReader(ctx, t, rig, binding, viewdata.Reader{})
				synctest.Wait()
				require.Equal(t, "kept", viewdatatest.Exact(toldRows(t, rig, later)["a"].Record).Map["outside"].String)
			})
		})
	}
}

func TestAReaderThatTakesNoBodyIsToldTheIdentityOfARecordAndNoMemberOfIt(t *testing.T) {
	for _, kind := range []string{"resources", "object"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				_, ctx := rig.window(t)
				// Read from the text a window sends, as the open of a view does.
				projection, err := viewdata.DecodeProjection([]byte(`{"noBody":true,"displayName":true}`))
				require.NoError(t, err)
				identity := openReader(ctx, t, rig, bindingOfKind(kind, rig), viewdata.Reader{Projection: projection})
				open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				name := "Alpha"
				row := podRow(open.request.Target, "a", "3", true, "1")
				row.DisplayName = &name
				// The member with the empty name is a member like any other: no pointer stands for no body.
				row.Record.Body.Map[""] = resourcev2.Value{Kind: "string", String: "unnamed"}
				sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row}}})
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				synctest.Wait()

				told := func(revision string) {
					t.Helper()
					got := toldRows(t, rig, identity)["a"]
					require.Empty(t, viewdatatest.Exact(got.Record).Map, "no member of the body reaches the window")
					require.Equal(t, "Alpha", got.DisplayName)
					require.Equal(t, "a", got.Record.Reference.Address.ID)
					require.Equal(t, revision, *got.Record.SourceRevision)
					require.Equal(t, "partial", got.Record.Coverage.Kind)
					require.Equal(t, "complete", got.ProjectedFrom, "what the source read is still said")
					require.Empty(t, got.Facts)
					encoded, encodeErr := json.Marshal(got)
					require.NoError(t, encodeErr)
					require.NotContains(t, string(encoded), "unnamed")
					require.NotContains(t, string(encoded), "kept")
				}
				told("1")
				change := podRow(open.request.Target, "a", "4", true, "2")
				change.DisplayName = &name
				upserted(open, change)
				synctest.Wait()
				told("2")
			})
		})
	}
}

func TestWhatAReaderIsToldOfABodyIsWhatItsProjectionNames(t *testing.T) {
	number := func(value string) resourcev2.Value { return resourcev2.Value{Kind: "int64", Int: value} }
	text := func(value string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: value} }
	whole := map[string]resourcev2.Value{"score": number("3"), "outside": text("kept")}
	for name, combination := range map[string]struct {
		projection string
		body       map[string]resourcev2.Value
		coverage   string
	}{
		"no body and no field: the identity alone":   {projection: `{"noBody":true}`, body: map[string]resourcev2.Value{}, coverage: "partial"},
		"no body and empty fields: the same":         {projection: `{"noBody":true,"fields":[]}`, body: map[string]resourcev2.Value{}, coverage: "partial"},
		"no body but the fields: those fields":       {projection: `{"noBody":true,"fields":["/score"]}`, body: map[string]resourcev2.Value{"score": number("3")}, coverage: "partial"},
		"no body but a field it has not: none of it": {projection: `{"noBody":true,"fields":["/absent"]}`, body: map[string]resourcev2.Value{}, coverage: "partial"},
		"empty fields and no flag: the whole body":   {projection: `{"fields":[]}`, body: whole, coverage: "complete"},
	} {
		for _, kind := range []string{"resources", "object"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					rig := newAudienceRig(t, nil)
					_, ctx := rig.window(t)
					projection, err := viewdata.DecodeProjection([]byte(combination.projection))
					require.NoError(t, err)
					view := openReader(ctx, t, rig, bindingOfKind(kind, rig), viewdata.Reader{Projection: projection})
					open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
					row := podRow(open.request.Target, "a", "3", true, "1")
					row.Record.Body.Map = maps.Clone(whole)
					sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row}}})
					sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
					synctest.Wait()

					told := toldRows(t, rig, view)["a"]
					require.Equal(t, combination.body, viewdatatest.Exact(told.Record).Map)
					require.Equal(t, combination.coverage, told.Record.Coverage.Kind)
				})
			})
		}
	}
}

func TestViewProjectionKeepsAcquisitionUncertainty(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		binding := resourcesBindingOf(rig.target)
		cut := openReader(ctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/score"}}})
		whole := openReader(ctx, t, rig, binding, viewdata.Reader{})
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		row := podRow(open.request.Target, "a", "3", true, "1")
		row.Record.Coverage = resourcev2.Coverage{Kind: "unknown", Paths: []string{}, Reason: "Source uncertainty."}
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		check := func(want resourcev2.Coverage) {
			t.Helper()
			synctest.Wait()
			projected := toldRows(t, rig, cut)["a"]
			require.Equal(t, want.Kind, projected.ProjectedFrom)
			require.Equal(t, want, toldRows(t, rig, whole)["a"].Record.Coverage)
			want.Kind = "partial"
			require.Equal(t, want, projected.Record.Coverage, "a cut never replaces the acquisition paths or reason")
		}
		check(row.Record.Coverage)
		row.Record.Coverage = resourcev2.Coverage{Kind: "partial", Paths: []string{"/score"}, Reason: "Incomplete score."}
		upserted(open, row)
		check(row.Record.Coverage)
	})
}

func TestNoRecordOfAViewCarriesItsRouteOrItsLabelAndTheViewTellsBothOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		view := openReader(ctx, t, rig, resourcesBindingOf(rig.target), viewdata.Reader{})
		require.NotEmpty(t, view.TargetID, "the host makes the label of a reader that holds no target, and tells it with the open")
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(open, "a")
		synctest.Wait()
		upserted(open, podRow(open.request.Target, "a", "2", true, "2"))
		synctest.Wait()

		var ends, records int
		for _, emitted := range rig.events.EventsWithKey(view.ViewID) {
			event := requireSourceViewEvent(t, emitted)
			if event.Kind == "snapshotEnd" {
				ends++
				require.NotNil(t, event.Route)
				require.Equal(t, rig.target.Target.Route, *event.Route, "the end of a snapshot tells the route once for every record of it")
				require.Equal(t, view.TargetID, event.TargetID, "and the label of the target")
			} else {
				require.Nil(t, event.Route, "no other event tells the route")
				require.Empty(t, event.TargetID)
			}
			for _, record := range append(slices.Clone(event.Records), event.Upserts...) {
				records++
				encoded, err := json.Marshal(record)
				require.NoError(t, err)
				var members map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(encoded, &members))
				require.ElementsMatch(t, []string{"key", "addressKey", "record"}, slices.Collect(maps.Keys(members)), "a record holds its identity and the resource, and nothing its view repeats")
			}
		}
		require.Equal(t, 1, ends)
		require.Equal(t, 2, records)
	})
}

func TestADisplayNameIsToldToAReaderThatTakesWholeRecordsOrNamesItAndIsEmptyWhenThePluginGaveNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		binding := resourcesBindingOf(rig.target)
		readers := map[string]viewdata.Opened{
			"whole":               openReader(ctx, t, rig, binding, viewdata.Reader{}),
			"fields":              openReader(ctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/score"}}}),
			"fields and the name": openReader(ctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/score"}, DisplayName: true}}),
		}
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		name := "Alpha"
		named := podRow(open.request.Target, "a", "1", true, "1")
		named.DisplayName = &name
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{named, podRow(open.request.Target, "b", "1", true, "1")}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		want := map[string]string{"whole": "Alpha", "fields": "", "fields and the name": "Alpha"}
		for reader, view := range readers {
			rows := toldRows(t, rig, view)
			require.Equal(t, want[reader], rows["a"].DisplayName, reader)
			require.Empty(t, rows["b"].DisplayName, "%s: the plugin gave this resource no name", reader)
			encoded, err := json.Marshal(rows["b"])
			require.NoError(t, err)
			require.NotContains(t, string(encoded), "displayName", "%s: an empty name is not told", reader)
		}
	})
}

func TestADisplayNameOfASensitiveTypeIsNeverToldAsTheSearchNamesItByItsID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := factsRig(t, true)
		_, ctx := rig.window(t)
		binding := resourcesBindingOf(rig.target)
		readers := map[string]viewdata.Opened{
			"whole":    openReader(ctx, t, rig, binding, viewdata.Reader{}),
			"the name": openReader(ctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/score"}, DisplayName: true}}),
		}
		open := nextOpenOf(t, rig.provider.scriptedSourceProvider, visualPodType)
		name := "a name the plugin chose"
		row := podRow(open.request.Target, "a", "1", true, "1")
		row.DisplayName = &name
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		for reader, view := range readers {
			told := toldRows(t, rig, view)["a"]
			require.Equal(t, "a", told.Record.Reference.Address.ID, reader)
			require.Empty(t, told.DisplayName, "%s: the type is sensitive", reader)
		}
	})
}

// A long list is told while it is read, before the end that commits it: a name is withheld from the first row on.
func TestADisplayNameOfASensitiveTypeIsNotToldWhileTheListLoads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := factsRig(t, true)
		_, ctx := rig.window(t)
		view := openReader(ctx, t, rig, resourcesBindingOf(rig.target), viewdata.Reader{})
		open := nextOpenOf(t, rig.provider.scriptedSourceProvider, visualPodType)
		name := "a name the plugin chose"
		row := podRow(open.request.Target, "a", "1", true, "1")
		row.DisplayName = &name
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row}}})
		synctest.Wait()

		told, shown := toldRows(t, rig, view)["a"]
		require.True(t, shown, "the row is told before the end of the list")
		require.Empty(t, told.DisplayName)
	})
}

func TestViewProjectedChangesDoNotChargeUnselectedBodies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		view := openReader(ctx, t, rig, resourcesBindingOf(rig.target), viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/score"}}})
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(open, "a")
		synctest.Wait()
		row := podRow(open.request.Target, "a", "4", true, "2")
		row.Record.Body.Map["outside"] = resourcev2.Value{Kind: "string", String: strings.Repeat("x", 700<<10)}
		upserted(open, row)
		synctest.Wait()
		events := rig.events.EventsWithKey(view.ViewID)
		change := requireSourceViewEvent(t, events[len(events)-1])
		require.Equal(t, viewdata.KindChanges, change.Kind, "a cut field cannot overflow a change and force a resnapshot")
		require.Len(t, change.Upserts, 1)
		require.Equal(t, map[string]resourcev2.Value{"score": {Kind: "int64", Int: "4"}}, viewdatatest.Exact(change.Upserts[0].Record).Map)
	})
}

func TestViewChangesDoNotChargeWithheldSensitiveNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := factsRig(t, true)
		_, ctx := rig.window(t)
		view := openReader(ctx, t, rig, resourcesBindingOf(rig.target), viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/score"}, DisplayName: true}})
		open := nextOpenOf(t, rig.provider.scriptedSourceProvider, visualPodType)
		snapshot(open, "a")
		synctest.Wait()
		row := podRow(open.request.Target, "a", "4", true, "2")
		row.DisplayName = new(strings.Repeat("x", 700<<10))
		upserted(open, row)
		synctest.Wait()
		events := rig.events.EventsWithKey(view.ViewID)
		change := requireSourceViewEvent(t, events[len(events)-1])
		require.Equal(t, viewdata.KindChanges, change.Kind, "a withheld name cannot overflow a change and force a resnapshot")
		require.Len(t, change.Upserts, 1)
		require.Empty(t, change.Upserts[0].DisplayName)
		require.Equal(t, "4", viewdatatest.Exact(change.Upserts[0].Record).Map["score"].Int)
	})
}

func TestFactsAreToldOnlyWhenTheProjectionNamesThemAndTheTypeDeclaresThemSensitiveOrNot(t *testing.T) {
	for _, sensitive := range []bool{false, true} {
		t.Run(fmt.Sprintf("sensitive=%v", sensitive), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := factsRig(t, sensitive)
				_, ctx := rig.window(t)
				binding := resourcesBindingOf(rig.target)
				readers := map[string]viewdata.Opened{
					"none":     openReader(ctx, t, rig, binding, viewdata.Reader{}),
					"names":    openReader(ctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{Facts: []string{"tier", "leak", "missing"}}}),
					"fields":   openReader(ctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/score"}, Facts: []string{"tier"}}}),
					"displays": openReader(ctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{DisplayName: true}}),
				}
				open := nextOpenOf(t, rig.provider.scriptedSourceProvider, visualPodType)
				// "a" carries a fact its type declares, "b" carries another that its type does not declare beside it, and "c" carries none.
				gold := tiered(open.request.Target, "a", "gold", nil)
				leaky := tiered(open.request.Target, "b", "gold", map[string]resourcev2.FactValue{"leak": resourcev2.StringFact("a token")})
				sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: append([]resourcev2.SourceObservation{gold, leaky}, observationsOf(open.request.Target, "c")...)}})
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				synctest.Wait()

				facts := func(reader, id string) string {
					encoded, err := json.Marshal(toldRows(t, rig, readers[reader])[id].Facts)
					require.NoError(t, err)
					return string(encoded)
				}
				for _, id := range []string{"a", "b", "c"} {
					require.Equal(t, "null", facts("none", id), "a reader that names no fact is told none, whatever the record holds")
					require.Equal(t, "null", facts("displays", id), "and a reader that names the display name only is told none")
				}
				for _, reader := range []string{"names", "fields"} {
					require.JSONEq(t, `{"tier":"gold"}`, facts(reader, "a"), "%s: the fact that it named and the type declares", reader)
					require.Equal(t, "null", facts(reader, "b"), "%s: facts that do not match the declaration of the type are not kept, so none is told, the declared one with them", reader)
					require.Equal(t, "null", facts(reader, "c"), reader)
				}
				// The reader that names a fact the type does not declare is told nothing for it.
				require.NotContains(t, facts("names", "a"), "leak")
				require.NotContains(t, facts("names", "a"), "missing")
				held := rig.sessionOf(readers["names"]).members[toldRows(t, rig, readers["names"])["b"].AddressKey]
				_, kept := held.facts.Lookup("leak")
				require.False(t, kept, "the session itself keeps no fact its type does not declare")
			})
		})
	}
}

func TestTheSizeThatTheDeliveryCountsForARecordIsNeverLessThanTheRecordItTells(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := factsRig(t, false)
		_, ctx := rig.window(t)
		binding := resourcesBindingOf(rig.target)
		// The two readers take what makes a record larger than its identity: one the facts and not the name, the other the name and not the facts. The sizes that are bounds (a string is counted at six
		// bytes a byte) leave slack for the rest of the record, so the text is long enough that a size which left out what a reader takes would be less than the record by more than that slack.
		facts := openReader(ctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/score"}, Facts: []string{"tier", "tags"}}})
		named := openReader(ctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/score"}, DisplayName: true}})
		open := nextOpenOf(t, rig.provider.scriptedSourceProvider, visualPodType)
		tags := make([]string, 30)
		for i := range tags {
			tags[i] = strings.Repeat("\"t\u00e9\"", 40)
		}
		tagged := tiered(open.request.Target, "a", "gold", map[string]resourcev2.FactValue{"tags": resourcev2.StringsFact(tags)})
		long := strings.Repeat("\"\n\u00e9", 700)
		called := podRow(open.request.Target, "b", "1", true, "1")
		called.DisplayName = &long
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{tagged, called}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		require.Len(t, toldRows(t, rig, facts)["a"].Facts, 2)
		require.Equal(t, long, toldRows(t, rig, named)["b"].DisplayName)
		for reader, id := range map[string]string{facts.ViewID: "a", named.ViewID: "b"} {
			told := toldRows(t, rig, viewdata.Opened{ViewID: reader})[id]
			encoded, err := json.Marshal(told)
			require.NoError(t, err)
			rig.ctrl.sources.mu.Lock()
			v := rig.ctrl.sources.views[reader]
			rig.ctrl.sources.mu.Unlock()
			estimate, ok := v.sourceViewRecordSize(rig.sessionOf(facts).members[told.AddressKey], told.Record.Representation, 1<<30)
			require.True(t, ok)
			require.GreaterOrEqual(t, estimate, len(encoded), "a record is never told at a size that the delivery has not counted")
		}
	})
}
