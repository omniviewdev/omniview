package resource

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The live key index is fed by the ingest: what a source follows of the keys of a type is told to it as it is told to the history, whether or not the type is recorded. It is current as its
// sources are, is emptied as they end, and is asked to list again only by a person and by a person's read that finds a polled type older than its bound.

// newLinksRig is an ingest whose plugin has the types pods and nodes (sources of updates) and a polled type gadgets that is not recorded, with keys on pods and on gadgets, and a live key index.
func newLinksRig(t *testing.T) (*ingestRig, *links.Index) {
	t.Helper()
	rig := polledRig(t)
	index := links.New(links.DefaultLimits())
	t.Cleanup(index.Close)
	rig.ingest.SetLinks(index)
	rig.provider.declare("gadgets", nil, nil)
	keyed := []link.KeyField{{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"}}
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": keyed, "gadgets": keyed}, nil, nil)
	return rig, index
}

func groupHits(index *links.Index, group string) []links.Hit {
	return index.Lookup(links.DigestOf(link.KindAWSVPCID, group), nil)
}

// landed sends the list of a polled session, a gadget that refers to a group, and waits until the index holds it and the source has nothing more to do for it.
func landed(t *testing.T, rig *ingestRig, index *links.Index, open scriptedSourceOpen, group string) {
	t.Helper()
	polledSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, "g-"+group, "", keyedBody(map[string]string{"groups": group}), nil))
	source := polledSource(t, rig)
	require.Eventually(t, func() bool { return len(groupHits(index, group)) == 1 && !source.busy() }, 10*time.Second, time.Millisecond, "the list lands in the index")
}

// requireNoOpen fails when the plugin was asked for a session of the polled type: a list. The sessions of other types that were opened are kept for the test to take.
func requireNoOpen(t *testing.T, rig *ingestRig, why string) {
	t.Helper()
	for {
		select {
		case open := <-rig.provider.opens:
			assert.NotEqual(t, "gadgets", open.request.Target.Type, why)
			rig.opens[open.request.Target.Type] = open
		default:
			return
		}
	}
}

func TestLinkIndexIsEmptyAndStopsReadingWhileHistoryIsOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, index := newLinksRig(t)
		rig.settings.inactive.Store(true)
		rig.ingest.connectionReady("p1", "conn-1")
		synctest.Wait()
		held := rig.ingest.connection("p1", "conn-1")
		require.Empty(t, held.running())
		require.Empty(t, rig.provider.opens)

		rig.settings.enabled.Store(false)
		rig.settings.inactive.Store(false)
		rig.ingest.SettingsChanged()
		open := rig.open(t, "gadgets")
		polledSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, "g", "", keyedBody(map[string]string{"groups": groupA}), nil))
		synctest.Wait()
		require.Len(t, groupHits(index, groupA), 1, "a left-out connection still contributes in memory")
		require.Empty(t, rig.sink.all())
		old := polledSource(t, rig).keySource()

		rig.settings.inactive.Store(true)
		rig.ingest.SettingsChanged()
		assert.Empty(t, index.States(nil), "the switch forgets every cell before it returns")
		index.Begin(old, "")
		assert.Empty(t, index.States(nil), "an in-flight frame cannot repopulate the index")
		assert.Equal(t, GraphRefreshNone, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome)
		synctest.Wait()
		assert.Empty(t, held.running())
		assert.Empty(t, groupHits(index, groupA))

		rig.settings.inactive.Store(false)
		rig.ingest.SettingsChanged()
		open = rig.open(t, "gadgets")
		polledSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, "g", "", keyedBody(map[string]string{"groups": groupB}), nil))
		synctest.Wait()
		assert.Len(t, groupHits(index, groupB), 1)
	})
}

func TestPolledLinkIndexSweepsUnmentionedMemberScopesOnlyAfterAWholeList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := polledRig(t)
		index := links.New(links.DefaultLimits())
		t.Cleanup(index.Close)
		rig.ingest.SetLinks(index)
		rig.provider.declareKeys("r1", map[string][]link.KeyField{"gadgets": {{Kind: link.KindAWSVPCID, Path: "spec.groups", Relationship: "uses"}}}, nil, nil)
		catalog := rig.provider.currentCatalog()
		rig.provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			result, err := catalog(ctx, req)
			regions := []string{"east"}
			for i := range result.Types {
				typ := &result.Types[i]
				if typ.Type != "gadgets" {
					continue
				}
				typ.IdentityDimensions, typ.QueryDimensions = ingestDimensions([]string{"region", "zone"}), ingestDimensions([]string{"region", "zone"})
				for j := range typ.Capabilities {
					typ.Capabilities[j].Scope = resourcev2.QueryScope{
						{Dimension: "region", Match: resourcev2.ScopeOneOf, Values: &regions}, {Dimension: "zone", Match: resourcev2.ScopeAny},
					}
				}
			}
			return result, err
		})
		rig.ingest.connectionReady("p1", "conn-1")
		list := func(enumeration string, groups ...string) {
			open := rig.open(t, "gadgets")
			var observations []resourcev2.SourceObservation
			for _, group := range groups {
				row := ingestObservation(open, "g", "", keyedBody(map[string]string{"groups": group}), nil)
				row.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "region", Value: "east"}, {Dimension: "zone", Value: group}}
				observations = append(observations, row)
			}
			polledSnapshot(open, enumeration, observations...)
			synctest.Wait()
		}
		refresh := func() {
			rig.clock.move(links.RefreshInterval)
			require.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome)
		}
		list(resourcev2.EnumerationExhausted, groupA, groupB)
		require.Len(t, groupHits(index, groupA), 1)
		ends := rig.sink.of("end", "gadgets")
		require.Len(t, ends, 2)
		assert.False(t, ends[0].complete, "history never closes a member-scope population by absence")
		assert.True(t, mustState(t, index, "gadgets").Whole)

		refresh()
		list(resourcev2.EnumerationPartial, groupB)
		assert.Len(t, groupHits(index, groupA), 1)
		assert.False(t, mustState(t, index, "gadgets").Whole)
		refresh()
		list(resourcev2.EnumerationExhausted, groupB)
		assert.Empty(t, groupHits(index, groupA))
		assert.Len(t, groupHits(index, groupB), 1)
		refresh()
		list(resourcev2.EnumerationExhausted)
		assert.Empty(t, groupHits(index, groupB))
		state := mustState(t, index, "gadgets")
		assert.Equal(t, links.Indexed, state.Phase)
		assert.True(t, state.Whole)
		assert.Equal(t, rig.clock.Now(), state.ListedAt)
	})
}

// idleLinkSource registers a source without a poll goroutine, so the test controls the exact point of a hand-off or disconnect.
func idleLinkSource(t *testing.T, g *GraphIngest) *ingestSource {
	t.Helper()
	key := ingestConnectionKey{pluginID: "p1", connection: "conn-1"}
	held := g.newConnection(key)
	t.Cleanup(held.cancel)
	g.connections[key] = held
	typ := ingestType{typ: "gadgets", polled: true, keysOnly: true, keys: ingestKeys{owner: "p1", fields: []link.KeyField{{Kind: link.KindAWSVPCID, Path: "spec.groups"}}}}
	s := newIngestSource(held, typ, "", "r1", nil)
	s.listing.Store(false)
	held.sources[typ.typ] = s
	s.followFeed()
	return s
}

func TestLinkIndexRejectsASessionFromAReplacedPlanner(t *testing.T) {
	rig, index := newLinksRig(t)
	old := idleLinkSource(t, rig.ingest)
	rig.ingest.connectionStopped("p1", "conn-1")
	current := idleLinkSource(t, rig.ingest)
	index.Begin(current.keySource(), "")
	index.Part(current.keySource(), "", []graphextract.KeyMember{{Name: "g", Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupA}}}})
	index.End(current.keySource(), true, rig.clock.Now())

	late := newIngestSource(old.conn, old.typ, "", "r1", nil)
	defer late.cancel()
	assert.Zero(t, late.session)
	late.followFeed()
	late.forgetKeys()
	assert.Len(t, groupHits(index, groupA), 1, "the planner that lost ownership cannot replace or forget the new source")
}

func TestPolledLinkOpenFailureMarksColdAndListedTypesFailed(t *testing.T) {
	rig, index := newLinksRig(t)
	s := idleLinkSource(t, rig.ingest)
	err := errors.New("cannot open")
	require.True(t, s.listEnded(err))
	assert.Equal(t, links.Failed, mustState(t, index, "gadgets").Phase)
	first := rig.clock.Now()
	index.Begin(s.keySource(), "")
	index.Part(s.keySource(), "", []graphextract.KeyMember{{Name: "g", Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupA}}}})
	index.End(s.keySource(), true, first)
	rig.clock.move(time.Hour)
	require.True(t, s.listEnded(err))
	state := mustState(t, index, "gadgets")
	assert.Equal(t, links.Failed, state.Phase)
	assert.Equal(t, first, state.ListedAt)
	assert.Len(t, groupHits(index, groupA), 1)
}

func TestPolledLinkFailuresBackOffUntilSuccess(t *testing.T) {
	rig, _ := newLinksRig(t)
	source := idleLinkSource(t, rig.ingest)
	fail := errors.New("cannot list")
	for _, delay := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute} {
		require.True(t, source.listEnded(fail))
		source.listing.Store(false)
		rig.clock.move(delay - time.Second)
		rig.ingest.LinkIndexing("p1", "conn-1", true)
		require.Empty(t, source.relist)
		rig.clock.move(time.Second)
		rig.ingest.LinkIndexing("p1", "conn-1", true)
		require.Len(t, source.relist, 1)
		<-source.relist
	}
	require.True(t, source.listEnded(nil))
	require.True(t, source.listEnded(fail))
	source.listing.Store(false)
	rig.clock.move(links.RefreshInterval)
	rig.ingest.LinkIndexing("p1", "conn-1", true)
	assert.Len(t, source.relist, 1)
}

func TestARefreshOfSomeTypesListsThoseAndNoOther(t *testing.T) {
	rig, _ := newLinksRig(t)
	gadgets := idleLinkSource(t, rig.ingest)
	typ := gadgets.typ
	typ.typ = "widgets"
	widgets := newIngestSource(gadgets.conn, typ, "", "r1", nil)
	widgets.listing.Store(false)
	gadgets.conn.sources[typ.typ] = widgets
	widgets.followFeed()

	assert.Equal(t, GraphRefreshNone, rig.ingest.RefreshLinks("p1", "conn-1", []string{"pods"}, false).Outcome, "no type of these is polled")
	assert.Empty(t, gadgets.relist)
	assert.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", []string{"pods", "widgets"}, false).Outcome, "a request for nothing takes no interval")
	assert.Empty(t, gadgets.relist)
	assert.Len(t, widgets.relist, 1)

	rig.clock.move(links.RefreshInterval)
	assert.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome)
	assert.Len(t, gadgets.relist, 1, "a request that names no type is for all of them")
}

// idleKeyed adds to the connection of an idle source another polled source, which holds or refers to the keys given.
func idleKeyed(source *ingestSource, name string, polled bool, fields ...link.KeyField) *ingestSource {
	typ := source.typ
	typ.typ, typ.polled, typ.keys.fields = name, polled, fields
	added := newIngestSource(source.conn, typ, "", "r1", nil)
	added.listing.Store(false)
	source.conn.sources[name] = added
	added.followFeed()
	return added
}

// began takes the request that a source holds, as the list that answers it begins and ends.
func began(t *testing.T, source *ingestSource) {
	t.Helper()
	require.Eventually(t, func() bool { return len(source.relist) == 1 }, 10*time.Second, time.Millisecond)
	<-source.relist
	source.listing.Store(false)
}

func TestARequestInsideTheIntervalIsKeptAndRunsOnceWhenItEnds(t *testing.T) {
	rig, _ := newLinksRig(t)
	gadgets := idleLinkSource(t, rig.ingest)
	widgets := idleKeyed(gadgets, "widgets", true, gadgets.typ.keys.fields...)
	others := idleKeyed(gadgets, "others", true, gadgets.typ.keys.fields...)
	require.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", []string{"gadgets"}, false).Outcome)
	began(t, gadgets)
	due := graphquery.Instant(graphhistory.InstantOf(rig.clock.Now().Add(links.RefreshInterval)))

	rig.clock.move(10 * time.Second)
	for _, types := range [][]string{{"widgets"}, {"gadgets", "widgets"}, {"widgets"}} {
		kept := rig.ingest.RefreshLinks("p1", "conn-1", types, false)
		assert.Equal(t, GraphRefreshScheduled, kept.Outcome)
		assert.Equal(t, due, kept.RetryAt, "it runs when the interval ends")
	}
	assert.Equal(t, 1, rig.clock.waiting(), "the requests are one")
	assert.Empty(t, gadgets.relist)
	assert.Empty(t, widgets.relist)

	rig.clock.move(20 * time.Second)
	rig.clock.fire()
	began(t, gadgets)
	began(t, widgets)
	rig.ingest.work.Wait()
	assert.Empty(t, others.relist, "a type that nobody asked for is not listed")
	assert.Zero(t, rig.clock.waiting(), "and nothing comes after it")
	assert.Equal(t, GraphRefreshScheduled, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome, "the list that was kept took the interval")
}

func TestARequestWhileAListIsUnderWayIsKeptForOneAfterIt(t *testing.T) {
	rig, _ := newLinksRig(t)
	source := idleLinkSource(t, rig.ingest)
	require.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome)
	assert.Equal(t, GraphRefreshJoined, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome, "a list that has not begun answers it too")
	<-source.relist
	assert.Equal(t, GraphRefreshScheduled, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome, "one that began before may not hold what changed since")
	source.listing.Store(false)
	rig.clock.move(links.RefreshInterval)
	rig.clock.fire()
	began(t, source)
}

func TestAKeptRequestEndsWithItsConnectionTheSwitchAndTheIngest(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, rig *ingestRig){
		"the connection": func(_ *testing.T, rig *ingestRig) { rig.ingest.connectionStopped("p1", "conn-1") },
		"the switch": func(_ *testing.T, rig *ingestRig) {
			rig.settings.inactive.Store(true)
			rig.ingest.applyLinkSwitch()
			rig.settings.inactive.Store(false)
			rig.ingest.applyLinkSwitch()
		},
		"the ingest": func(t *testing.T, rig *ingestRig) { require.NoError(t, rig.ingest.Shutdown(t.Context())) },
	} {
		t.Run(name, func(t *testing.T) {
			rig, _ := newLinksRig(t)
			source := idleLinkSource(t, rig.ingest)
			require.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome)
			began(t, source)
			require.Equal(t, GraphRefreshScheduled, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome)
			end(t, rig)
			rig.clock.move(links.RefreshInterval)
			rig.clock.fire()
			rig.ingest.work.Wait()
			assert.Empty(t, source.relist)
		})
	}
}

func TestARefreshOfATypeListsThePolledTypesThatHoldWhatItRefersTo(t *testing.T) {
	rig, _ := newLinksRig(t)
	const other = link.KindAWSVPCID + "-other"
	holder := idleLinkSource(t, rig.ingest)
	unrelated := idleKeyed(holder, "queues", true, link.KeyField{Kind: other, Path: "id"})
	referring := idleKeyed(holder, "ports", true, link.KeyField{Kind: link.KindAWSVPCID, Path: "spec.group", Relationship: "uses"})
	idleKeyed(holder, "records", false, link.KeyField{Kind: link.KindAWSVPCID, Path: "spec.group", Relationship: "exposes"}, link.KeyField{Kind: other, Path: "id"})

	require.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", []string{"records"}, false).Outcome, "also where the type itself is kept current by updates")
	assert.Len(t, holder.relist, 1)
	assert.Empty(t, unrelated.relist, "it holds a kind that the type holds too, and refers to by nothing")
	assert.Empty(t, referring.relist, "it refers to the same thing and holds none")
}

func TestWhatAPersonWroteListsTheTypesThatPointAtItToo(t *testing.T) {
	const name = link.KindAWSVPCID + "-name"
	world := func(t *testing.T) (*ingestRig, *ingestSource, *ingestSource, *ingestSource, *ingestSource) {
		rig, _ := newLinksRig(t)
		zones := idleLinkSource(t, rig.ingest)
		zones.typ.keys.fields = []link.KeyField{{Kind: name, Path: "name"}}
		typ := zones.typ
		typ.typ, typ.keys.fields = "records", []link.KeyField{{Kind: name + "-alias", Path: "alias", Relationship: "exposes"}}
		typ.reader.Rules = []graphextract.Rule{graphextract.NewRule(ingestDeclared(resourcev2.RelOwns, "gadgets", resourcev2.EdgeIncoming, ingestFieldPath("spec.zone")), nil)}
		records := newIngestSource(zones.conn, typ, "", "r1", nil)
		records.listing.Store(false)
		zones.conn.sources["records"] = records
		records.followFeed()
		checks := idleKeyed(zones, "checks", true, link.KeyField{Kind: name, Path: "zone", Relationship: "uses"})
		others := idleKeyed(zones, "others", true, link.KeyField{Kind: name + "-other", Path: "zone", Relationship: "uses"})
		return rig, zones, records, checks, others
	}

	rig, zones, records, checks, others := world(t)
	require.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", []string{"gadgets"}, true).Outcome)
	assert.Len(t, zones.relist, 1)
	assert.Len(t, records.relist, 1, "it declares a relationship to the type: a change of a record is an action on its zone")
	assert.Len(t, checks.relist, 1, "it refers to a value that the type holds")
	assert.Empty(t, others.relist)

	rig, zones, records, checks, _ = world(t)
	require.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", []string{"gadgets"}, false).Outcome)
	assert.Len(t, zones.relist, 1)
	assert.Empty(t, records.relist, "a refresh of what is drawn asks for no more")
	assert.Empty(t, checks.relist)
}

func TestARefreshIsNotWidenedThroughAKindThatNearlyEveryTypeHolds(t *testing.T) {
	const common = link.KindAWSVPCID + "-arn"
	for _, holders := range []int{maxWidenedTypes, maxWidenedTypes + 1} {
		t.Run(strconv.Itoa(holders), func(t *testing.T) {
			rig, _ := newLinksRig(t)
			first := idleLinkSource(t, rig.ingest)
			first.typ.keys.fields = []link.KeyField{{Kind: common, Path: "arn"}}
			all := []*ingestSource{first}
			for i := 1; i < holders; i++ {
				all = append(all, idleKeyed(first, fmt.Sprintf("held-%d", i), true, link.KeyField{Kind: common, Path: "arn"}))
			}
			idleKeyed(first, "instances", false, link.KeyField{Kind: common, Path: "role", Relationship: "uses"})
			pointer := idleKeyed(first, "pointer", true, link.KeyField{Kind: common, Path: "role", Relationship: "uses"})
			want := GraphRefreshStarted
			if holders > maxWidenedTypes {
				want = GraphRefreshNone
			}
			assert.Equal(t, want, rig.ingest.RefreshLinks("p1", "conn-1", []string{"instances"}, false).Outcome)
			for _, source := range all {
				assert.Len(t, source.relist, map[bool]int{true: 0, false: 1}[holders > maxWidenedTypes])
			}

			rig.clock.move(links.RefreshInterval)
			rig.ingest.RefreshLinks("p1", "conn-1", []string{"gadgets"}, true)
			assert.Len(t, pointer.relist, map[bool]int{true: 0, false: 1}[holders > maxWidenedTypes], "nor to what points at a value of it")
		})
	}
}

type reconnectClock struct {
	*ingestFakeClock
	reconnect func()
}

func (c *reconnectClock) Now() time.Time {
	if reconnect := c.reconnect; reconnect != nil {
		c.reconnect = nil
		reconnect()
	}
	return c.ingestFakeClock.Now()
}

func TestLinkRefreshCannotTakeTheIntervalOfAReconnectedGeneration(t *testing.T) {
	rig, _ := newLinksRig(t)
	old := idleLinkSource(t, rig.ingest)
	rig.ingest.clock = &reconnectClock{ingestFakeClock: rig.clock, reconnect: func() {
		rig.ingest.connectionStopped("p1", "conn-1")
		idleLinkSource(t, rig.ingest)
	}}

	assert.Equal(t, GraphRefreshNone, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome)
	assert.Empty(t, old.relist)
	assert.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome)
}

func TestTheLiveIndexIsFedByASourceOfUpdatesWhetherOrNotItIsRecordedAndLosesWhatTheSourceFedWhenTheSourceEnds(t *testing.T) {
	rig, index := newLinksRig(t)
	rig.ingest.connectionReady("p1", "conn-1")
	pods, gadgets := rig.open(t, "pods"), rig.open(t, "gadgets")

	state, known := index.State("p1", "conn-1", "pods")
	require.True(t, known, "a source says it follows a type before it lists it")
	assert.Equal(t, links.Cold, state.Phase, "and a type that nothing was listed of is not known yet, which is not that it has no key")
	assert.Empty(t, groupHits(index, groupA))

	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"groups": groupA + "," + groupB}), nil))
	require.Eventually(t, func() bool { state, _ = index.State("p1", "conn-1", "pods"); return state.Phase == links.Indexed }, 10*time.Second, time.Millisecond)
	assert.Equal(t, []links.Hit{{Resource: links.Resource{Plugin: "p1", Connection: "conn-1", Type: "pods", Scope: "", Name: "pod-1"}, Relationship: "uses"}}, groupHits(index, groupA))
	assert.False(t, state.Polled)
	view := graphLinkSource{ingest: rig.ingest}
	assert.False(t, view.LiveOnly("p1", "conn-1", "pods"), "recorded sources need an admitted population; the live-only route cannot bypass it")

	// A source of updates keeps it current as it updates.
	next := ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"groups": groupB}), nil)
	sourceSend(pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &next}}}})
	require.Eventually(t, func() bool { return len(groupHits(index, groupA)) == 0 && len(groupHits(index, groupB)) == 1 }, 10*time.Second, time.Millisecond)

	// What the ingest says of a connection's keys is what the index says of its types: the polled type that was not listed is cold, and a type of updates is never stale.
	rig.clock.move(time.Hour)
	indexing := rig.ingest.LinkIndexing("p1", "conn-1", true)
	require.Len(t, indexing.Types, 2)
	assert.Equal(t, "gadgets", indexing.Types[0].Type)
	assert.Equal(t, links.Cold, indexing.Types[0].Phase)
	assert.True(t, indexing.Types[0].Polled)
	assert.Equal(t, links.Indexed, indexing.Types[1].Phase)
	requireNoOpen(t, rig, "the connect list of gadgets is under way, which a read joins, and a type of updates is asked for nothing")
	_ = gadgets

	// A history that is cleared ends the sources that record into it, and what they fed leaves the index.
	rig.ingest.stopRecordingIn("env-1")
	require.Eventually(t, func() bool { _, followed := index.State("p1", "conn-1", "pods"); return !followed }, 10*time.Second, time.Millisecond)
	assert.Empty(t, groupHits(index, groupB), "a cleared history takes the keys of the types it recorded out of the index")
	recorded := len(rig.sink.of("part", "pods"))

	// Recording is turned off: the type bears keys, so it is followed for them alone, from nothing, and the connection is indexed all the same.
	rig.settings.enabled.Store(false)
	rig.ingest.SettingsChanged()
	pods = rig.open(t, "pods")
	state, known = index.State("p1", "conn-1", "pods")
	require.True(t, known)
	assert.Equal(t, links.Cold, state.Phase, "a cold index says it does not know, and is never read as one that holds no link")
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"groups": groupB}), nil))
	require.Eventually(t, func() bool { return len(groupHits(index, groupB)) == 1 }, 10*time.Second, time.Millisecond, "links show for a connection that is not recorded")
	assert.Len(t, rig.sink.of("part", "pods"), recorded, "and nothing of it is written to the history")
	require.True(t, view.LiveOnly("p1", "conn-1", "pods"), "a live-only source can supply a link")

	// A connection that is not connected has no key in the index.
	rig.ingest.connectionStopped("p1", "conn-1")
	require.Eventually(t, func() bool { return len(index.States(nil)) == 0 }, 10*time.Second, time.Millisecond, "a source that ends tells the index")
	assert.Empty(t, groupHits(index, groupB))
	assert.False(t, view.LiveOnly("p1", "conn-1", "pods"))
}

func TestAPolledTypeIsIndexedByOneListAndRefreshedOnlyWhenAPersonAsksOrReadsPastTheBound(t *testing.T) {
	rig, index := newLinksRig(t)
	rig.ingest.connectionReady("p1", "conn-1")
	landed(t, rig, index, rig.open(t, "gadgets"), groupA)

	state, known := index.State("p1", "conn-1", "gadgets")
	require.True(t, known)
	assert.Equal(t, links.Indexed, state.Phase)
	assert.True(t, state.Polled)
	assert.True(t, state.Whole)
	assert.Equal(t, rig.clock.Now(), state.ListedAt, "the index is as of the time its list was made, by the clock of the host")
	requireNoOpen(t, rig, "nothing lists the type again on its own")

	// A person's refresh asks for one list, and a second within the interval is kept, with when it runs.
	assert.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome)
	landed(t, rig, index, rig.open(t, "gadgets"), groupB)
	assert.Empty(t, groupHits(index, groupA), "a complete list closes what it does not name")
	kept := rig.ingest.RefreshLinks("p1", "conn-1", nil, false)
	assert.Equal(t, GraphRefreshScheduled, kept.Outcome)
	assert.Equal(t, graphquery.Instant(graphhistory.InstantOf(rig.clock.Now().Add(links.RefreshInterval))), kept.RetryAt)
	requireNoOpen(t, rig, "nothing is asked for before the interval ends")
	rig.clock.move(links.RefreshInterval)
	rig.clock.fire()
	landed(t, rig, index, rig.open(t, "gadgets"), groupA)

	// A read that is not a person's, and a read of an index that is not older than its bound, ask for nothing.
	rig.ingest.LinkIndexing("p1", "conn-1", true)
	rig.clock.move(links.MaxAge + time.Second)
	rig.ingest.LinkIndexing("p1", "conn-1", false)
	requireNoOpen(t, rig, "a read that is not a person's, or that finds the index fresh, asks for no list")

	// Two readers who find the type older than its bound arrive together, and one list is asked for.
	var readers sync.WaitGroup
	for range 2 {
		readers.Go(func() { rig.ingest.LinkIndexing("p1", "conn-1", true) })
	}
	readers.Wait()
	landed(t, rig, index, rig.open(t, "gadgets"), groupB)
	requireNoOpen(t, rig, "exactly one list was asked for")
	assert.Equal(t, rig.clock.Now(), mustState(t, index, "gadgets").ListedAt)
}

func mustState(t *testing.T, index *links.Index, typ string) links.TypeState {
	t.Helper()
	state, known := index.State("p1", "conn-1", typ)
	require.True(t, known)
	return state
}

func TestARefreshWhileTheConnectListIsUnderWayIsKeptForOneAfterItAndAFailedListIsListedAgainOnlyWhenAsked(t *testing.T) {
	rig, index := newLinksRig(t)
	rig.ingest.connectionReady("p1", "conn-1")
	connecting := rig.open(t, "gadgets")

	assert.Equal(t, GraphRefreshScheduled, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome, "the list of the connecting is under way: the request is kept for one after it")
	assert.Equal(t, GraphRefreshNone, rig.ingest.RefreshLinks("p1", "no-such-connection", nil, false).Outcome)
	landed(t, rig, index, connecting, groupA)
	requireNoOpen(t, rig, "a request that is kept asks for none yet")

	// A list that fails is not listed again by the host, and says it failed.
	rig.provider.refusing(func(resourcev2.SourceOpenRequest) error { return errors.New("the plugin cannot list") })
	rig.clock.move(links.RefreshInterval)
	rig.clock.fire()
	source := polledSource(t, rig)
	require.Eventually(t, func() bool { return source.retrying.Load() && !source.busy() }, 10*time.Second, time.Millisecond)
	assert.Equal(t, links.Failed, mustState(t, index, "gadgets").Phase)
	assert.Len(t, groupHits(index, groupA), 1, "what a list that failed did not name is not closed")
	rig.clock.move(links.MaxAge + time.Second)
	rig.provider.refusing(nil)
	rig.ingest.LinkIndexing("p1", "conn-1", true)
	landed(t, rig, index, rig.open(t, "gadgets"), groupB)
}

func TestTheKeysOfASensitiveKindAreInTheIndexOnlyAsTheDigestOfTheirHashAndTheCoverageSaysWhenTheCustodyHasNone(t *testing.T) {
	rig, index := newLinksRig(t)
	hasher := &fakeKeyHasher{ready: false}
	rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(hasher, func(kind string) bool { return kind == "p1.token" }))
	rig.provider.declareKeys("r2", map[string][]link.KeyField{"gadgets": {
		{Kind: "p1.token", Path: "spec.token", Split: "", Relationship: ""}, {Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"},
	}}, []link.KindSpec{ownKind("token")}, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	body := keyedBody(map[string]string{"token": tokenA, "groups": groupA})
	first := rig.open(t, "gadgets")
	polledSnapshot(first, resourcev2.EnumerationExhausted, ingestObservation(first, "g-1", "", body, nil))
	source := polledSource(t, rig)
	require.Eventually(t, func() bool { return len(groupHits(index, groupA)) == 1 && !source.busy() }, 10*time.Second, time.Millisecond)

	indexing := rig.ingest.LinkIndexing("p1", "conn-1", false)
	assert.True(t, indexing.Left.Withheld, "the keys of the kind were left out, and the coverage the index is read with says why")
	assert.Equal(t, []GraphKeyLeft{{Kind: "p1.token", Reason: "withheld", Count: 1}}, indexing.Left.Left)
	view := graphLinkSource{ingest: rig.ingest}
	assert.Empty(t, view.Indexing("p1", "conn-1", false).Left, "connection totals cannot be attributed to the caller's readable resources")

	hasher.become(true)
	assert.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1", nil, false).Outcome)
	second := rig.open(t, "gadgets")
	polledSnapshot(second, resourcev2.EnumerationExhausted, ingestObservation(second, "g-1", "", body, nil))
	hashed := fmt.Sprintf("h1:p1.token:%d", len(tokenA))
	require.Eventually(t, func() bool { return len(index.Lookup(links.DigestOf("p1.token", hashed), nil)) == 1 && !source.busy() }, 10*time.Second, time.Millisecond)

	held := indexMemory(index)
	assert.NotContains(t, held, tokenA, "the plain value of a sensitive kind is never in the index")
	assert.NotContains(t, held, hashed, "nor is the hash that stands in for it: the index holds the digest of it")
	assert.Contains(t, held, "g-1", "the search finds what the index does hold")
	requireNoLeak(t, tokenA, rig.ingest.LinkIndexing("p1", "conn-1", false), rig.logs.Records())
}

// indexMemory is every text that the index holds in its memory, found by walking what it points to.
func indexMemory(root any) string {
	var found strings.Builder
	collectMemory(reflect.ValueOf(root), &found, make(map[uintptr]bool))
	return found.String()
}

// collectMemory writes the strings and the bytes that v holds, and what it points to, to out.
func collectMemory(v reflect.Value, out *strings.Builder, seen map[uintptr]bool) {
	kind := v.Kind()
	if kind == reflect.String {
		out.WriteString(v.String())
		out.WriteByte(0)
		return
	}
	if kind == reflect.Pointer {
		if !v.IsNil() && !seen[v.Pointer()] {
			seen[v.Pointer()] = true
			collectMemory(v.Elem(), out, seen)
		}
		return
	}
	if kind == reflect.Struct {
		for i := range v.NumField() {
			collectMemory(v.Field(i), out, seen)
		}
		return
	}
	if kind == reflect.Slice || kind == reflect.Array {
		collectMemoryItems(v, out, seen)
		return
	}
	if kind == reflect.Map {
		for iterator := v.MapRange(); iterator.Next(); {
			collectMemory(iterator.Key(), out, seen)
			collectMemory(iterator.Value(), out, seen)
		}
	}
}

// collectMemoryItems writes the bytes of a slice or an array of bytes, and the items of any other.
func collectMemoryItems(v reflect.Value, out *strings.Builder, seen map[uintptr]bool) {
	if v.Type().Elem().Kind() == reflect.Uint8 {
		for i := range v.Len() {
			out.WriteByte(byte(v.Index(i).Uint()))
		}
		out.WriteByte(0)
		return
	}
	for i := range v.Len() {
		collectMemory(v.Index(i), out, seen)
	}
}

func TestEverySourceThatFollowsATypeIsNumberedAndTheSourceThatReplacesAnotherHasAGreaterNumber(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	feed := new(recordingFeed)
	rig.ingest.SetKeyFeed(feed)
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"}}}, nil, nil)

	rig.ingest.connectionReady("p1", "conn-1")
	rig.open(t, "pods")
	rig.ingest.connectionStopped("p1", "conn-1")
	require.Eventually(t, func() bool {
		feed.mu.Lock()
		defer feed.mu.Unlock()
		for _, call := range feed.calls {
			if call.kind == "forget" {
				return true
			}
		}
		return false
	}, 10*time.Second, time.Millisecond)
	rig.ingest.connectionReady("p1", "conn-1")
	rig.open(t, "pods")

	feed.mu.Lock()
	defer feed.mu.Unlock()
	require.Len(t, feed.follows, 2, "a source says it follows a type before it says anything else")
	assert.Less(t, feed.follows[0].Session, feed.follows[1].Session, "a source that comes after another has a greater number, so that the end of the first is never taken for the end of the second")
	assert.False(t, feed.follows[0].Polled)
	assert.Equal(t, "pods", feed.follows[0].Type)
}

func TestRefreshLinksAsksTheConnectionThroughTheServiceAndSaysWhatItDid(t *testing.T) {
	rig, index := newLinksRig(t)
	admission := NewGraphHistoryAdmission(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		newCallersRealm([]string{"browser", "host"}, "host"), ingestAdmitAll(), rig.settings, rig.ingest, logging.NewNop())
	service := NewGraphQueryService(admission, nil, access.New(rig.ingest), nil)
	rig.ingest.connectionReady("p1", "conn-1")
	landed(t, rig, index, rig.open(t, "gadgets"), groupA)
	request := GraphRefreshLinksRequest{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: "conn-1"}}

	_, err := service.RefreshLinks(asCaller(t.Context(), "browser"), request)
	require.Equal(t, "FORBIDDEN", codeOf(t, err), "a view-only page cannot make the plugin list or take the host's refresh interval")
	ctx := asCaller(t.Context(), "host")
	started, err := service.RefreshLinks(ctx, request)
	require.NoError(t, err)
	assert.Equal(t, GraphRefreshStarted, started.Outcome)
	assert.Empty(t, started.RetryAt)
	landed(t, rig, index, rig.open(t, "gadgets"), groupB)
	kept, err := service.RefreshLinks(ctx, request)
	require.NoError(t, err)
	assert.Equal(t, GraphRefreshScheduled, kept.Outcome, "a second call in the interval is kept, and a window draws the mark from it")
	assert.NotEmpty(t, kept.RetryAt)

	_, err = service.RefreshLinks(ctx, GraphRefreshLinksRequest{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: ""}})
	assert.Error(t, err, "a call names a plugin and a connection")
}
