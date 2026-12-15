package resource

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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

	// A connection that is not connected has no key in the index.
	rig.ingest.connectionStopped("p1", "conn-1")
	require.Eventually(t, func() bool { return len(index.States(nil)) == 0 }, 10*time.Second, time.Millisecond, "a source that ends tells the index")
	assert.Empty(t, groupHits(index, groupB))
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

	// A person's refresh asks for one list, and a second within the interval is refused, with when it may come again.
	assert.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1").Outcome)
	landed(t, rig, index, rig.open(t, "gadgets"), groupB)
	assert.Empty(t, groupHits(index, groupA), "a complete list closes what it does not name")
	refused := rig.ingest.RefreshLinks("p1", "conn-1")
	assert.Equal(t, GraphRefreshRefused, refused.Outcome)
	assert.Equal(t, graphquery.Instant(graphhistory.InstantOf(rig.clock.Now().Add(links.RefreshInterval))), refused.RetryAt)
	requireNoOpen(t, rig, "a refusal asks for nothing")
	rig.clock.move(links.RefreshInterval)
	assert.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1").Outcome)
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

func TestARefreshWhileTheConnectListIsUnderWayJoinsItAndAFailedListIsListedAgainOnlyWhenAsked(t *testing.T) {
	rig, index := newLinksRig(t)
	rig.ingest.connectionReady("p1", "conn-1")
	connecting := rig.open(t, "gadgets")

	assert.Equal(t, GraphRefreshJoined, rig.ingest.RefreshLinks("p1", "conn-1").Outcome, "the list of the connecting is under way: the request is one with it")
	assert.Equal(t, GraphRefreshNone, rig.ingest.RefreshLinks("p1", "no-such-connection").Outcome)
	landed(t, rig, index, connecting, groupA)
	requireNoOpen(t, rig, "a request that joined a list asks for none")

	// A list that fails is not listed again by the host, and says it failed.
	rig.provider.refusing(func(resourcev2.SourceOpenRequest) error { return errors.New("the plugin cannot list") })
	assert.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1").Outcome)
	source := polledSource(t, rig)
	require.Eventually(t, func() bool { return source.retrying.Load() && !source.busy() }, 10*time.Second, time.Millisecond)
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

	hasher.become(true)
	assert.Equal(t, GraphRefreshStarted, rig.ingest.RefreshLinks("p1", "conn-1").Outcome)
	second := rig.open(t, "gadgets")
	polledSnapshot(second, resourcev2.EnumerationExhausted, ingestObservation(second, "g-1", "", body, nil))
	hashed := fmt.Sprintf("h1:p1.token:%d", len(tokenA))
	require.Eventually(t, func() bool { return len(index.Lookup(links.DigestOf("p1.token", hashed), nil)) == 1 }, 10*time.Second, time.Millisecond)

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
		invocation.NewScope(invocation.KindWindow), ingestAdmitAll(), rig.settings, rig.ingest, logging.NewNop())
	service := NewGraphQueryService(admission, nil, access.New(rig.ingest))
	rig.ingest.connectionReady("p1", "conn-1")
	landed(t, rig, index, rig.open(t, "gadgets"), groupA)
	request := GraphRefreshLinksRequest{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: "conn-1"}}

	started, err := service.RefreshLinks(context.Background(), request)
	require.NoError(t, err)
	assert.Equal(t, GraphRefreshStarted, started.Outcome)
	assert.Empty(t, started.RetryAt)
	landed(t, rig, index, rig.open(t, "gadgets"), groupB)
	refused, err := service.RefreshLinks(context.Background(), request)
	require.NoError(t, err)
	assert.Equal(t, GraphRefreshRefused, refused.Outcome, "a second call in the interval is refused, and a window draws the mark from it")
	assert.NotEmpty(t, refused.RetryAt)

	_, err = service.RefreshLinks(context.Background(), GraphRefreshLinksRequest{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: ""}})
	assert.Error(t, err, "a call names a plugin and a connection")
}
