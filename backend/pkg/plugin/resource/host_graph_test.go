package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkgraph "github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph/hostgraphtest"
)

func rigWidget(name string) *resourcev2.ResourceReference {
	return &resourcev2.ResourceReference{
		Address:     resourcev2.ResourceAddress{Provider: rigPlugin, Authority: rigConnection, Type: "widgets", Scope: nil, ID: name},
		Incarnation: nil,
	}
}

func sentenceOf(t *testing.T, err error) string {
	t.Helper()
	var classified *resourcev2.ResourceOperationError
	require.ErrorAs(t, err, &classified)
	return classified.Message
}

// recordedConformance is the test that Conform is given: it keeps what Conform reports of the golden reads, by the name of the case that each message begins with, and leaves the watches' own
// failures (which stop the test) to the real one.
type recordedConformance struct {
	testing.TB
	mu     sync.Mutex
	failed map[string]bool
}

func (r *recordedConformance) Errorf(format string, args ...any) {
	name, _, _ := strings.Cut(fmt.Sprintf(format, args...), ":")
	r.mu.Lock()
	r.failed[name] = true
	r.mu.Unlock()
}

// dropped removes every member of a decoded JSON document that has one of the names.
func dropped(value any, names ...string) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, member := range typed {
			if slices.Contains(names, key) {
				delete(typed, key)
				continue
			}
			typed[key] = dropped(member, names...)
		}
	case []any:
		for i := range typed {
			typed[i] = dropped(typed[i], names...)
		}
	}
	return value
}

// unordered puts the lists that have one of the names in the order of their members' text, so that two lists with the same members are equal whichever order a host gave them in.
func unordered(value any, names ...string) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, member := range typed {
			typed[key] = unordered(member, names...)
			if list, isList := typed[key].([]any); isList && slices.Contains(names, key) {
				text := func(item any) string { encoded, _ := json.Marshal(item); return string(encoded) }
				slices.SortFunc(list, func(a, b any) int { return strings.Compare(text(a), text(b)) })
			}
		}
	case []any:
		for i := range typed {
			typed[i] = unordered(typed[i], names...)
		}
	}
	return value
}

// The golden reads that this host answers differently from the SDK's double, each with what differs. None is a leak and none is a contract that a plugin can read in the documentation of the SDK: the double
// fixes an order that the contract does not give, or tells what the host does not (see the PR). The test holds each to exactly the difference it names: with that difference taken out of both answers the host's
// is the golden one, and a case that does not differ any more is a case to take off this list.
//
//   - Edges of a neighbourhood: the double lists the edges of the walk up before those of the walk down; the host lists them as the history keeps them.
//   - Changes at one instant: the double lists them in the order they were put; the history lists the resources of one commit in its own order, which the cursor of the page follows.
//   - Incarnation: a find, the changes and a diff name a resource without the incarnation (the hub says it of a neighbourhood and of a history); the double names it everywhere.
//   - Depth of a diff: the double gives depth zero to the neighbours a diff reaches; the hub gives them the depth of the walk.
//   - State of a node: the double says it as of the instant read; the hub says it as of now, which is what the documentation of the SDK says.
func knownDivergences() map[string]func(any) any {
	return map[string]func(any) any{
		"neighbourhood_both":            func(v any) any { return unordered(v, "edges") },
		"changes_populations":           func(v any) any { return unordered(v, "nodes") },
		"changes_resource":              func(v any) any { return unordered(dropped(v, "incarnation"), "nodes", "edges") },
		"find_labels":                   func(v any) any { return dropped(v, "incarnation") },
		"find_prefix":                   func(v any) any { return dropped(v, "incarnation") },
		"diff_widget":                   func(v any) any { return dropped(v, "incarnation", "depth") },
		"neighbourhood_at_first_commit": func(v any) any { return dropped(v, "state") },
	}
}

func decoded(t *testing.T, message proto.Message) any {
	t.Helper()
	encoded, err := protojson.Marshal(message)
	require.NoError(t, err)
	var value any
	require.NoError(t, json.Unmarshal(encoded, &value))
	return value
}

// The contract of the SDK for a host: the golden reads over the reference history, then the watches. The reference history stamps each frame a microsecond after the one before it, so it cannot give the
// commits the exact instants of the double. It keeps them in order and on the side of each instant that the two golden requests that name one need, so the instants are left out of the comparison.
func TestHostGraphConformsToTheSDKContract(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	conn := rig.connect(rig.process)
	known := knownDivergences()
	cases, err := hostgraphtest.Cases()
	require.NoError(t, err)
	// The answers of the cases that differ are read first: the contract ends by retiring the process, which answers nothing afterwards.
	for _, golden := range cases {
		normalize, listed := known[golden.Name]
		if !listed {
			continue
		}
		got := golden.Response.ProtoReflect().New().Interface()
		require.NoError(t, conn.Invoke(t.Context(), rigServicePath+golden.Method, golden.Request, got), golden.Name)
		hostgraphtest.Mask(got, true)
		hostgraphtest.Mask(golden.Response, true)
		assert.Equal(t, normalize(decoded(t, golden.Response)), normalize(decoded(t, got)), "%s: only the known difference remains", golden.Name)
	}
	recorded := &recordedConformance{TB: t, mu: sync.Mutex{}, failed: make(map[string]bool)}
	hostgraphtest.Conform(recorded, conn, true, &hostGraphDriver{rig: rig, process: rig.process, staged: nil})
	for _, golden := range cases {
		_, listed := known[golden.Name]
		assert.Equal(t, listed, recorded.failed[golden.Name], "%s: the known differences are exactly the cases that differ", golden.Name)
	}
	for name := range recorded.failed {
		_, listed := known[name]
		assert.True(t, listed, "%s: the host's answer differs from the golden fixture, and the difference is not one of the known ones", name)
	}
}

// A plugin names no plugin but its own: every other is refused in one answer before the host is asked anything, whether the other plugin has a connection that is open or not, so that a refusal tells
// nothing of what exists.
func TestHostGraphRefusesEveryOtherPluginInTheSameWords(t *testing.T) {
	rig := newHostGraphRig(t, true)
	rig.load(hostgraphtest.Standard())
	rig.loadNeighbour()
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	ctx := t.Context()
	foreign := []sdkgraph.Target{{PluginID: rigOtherPlugin, Connection: rigOtherConnection}, {PluginID: "nonesuch", Connection: "nowhere"}}
	reads := map[string]func(sdkgraph.Target) error{
		"Info": func(target sdkgraph.Target) error {
			_, err := graph.Info(ctx, sdkgraph.InfoRequest{PluginID: target.PluginID, Connection: target.Connection})
			return err
		},
		"Neighbourhood": func(target sdkgraph.Target) error {
			target.Reference = rigWidget("w1")
			_, err := graph.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{Target: target, Down: 1})
			return err
		},
		"History": func(target sdkgraph.Target) error {
			target.Reference = rigWidget("w1")
			_, err := graph.History(ctx, sdkgraph.HistoryRequest{Target: target})
			return err
		},
		"Changes": func(target sdkgraph.Target) error {
			_, err := graph.Changes(ctx, sdkgraph.ChangesRequest{Connections: []sdkgraph.WatchConnection{{PluginID: target.PluginID, Connection: target.Connection}}})
			return err
		},
		"Find": func(target sdkgraph.Target) error {
			_, err := graph.Find(ctx, sdkgraph.FindRequest{Target: target, Prefix: "w", Type: "widgets"})
			return err
		},
		"Coverage": func(target sdkgraph.Target) error {
			_, err := graph.Coverage(ctx, sdkgraph.CoverageRequest{Target: target})
			return err
		},
		"Catalog": func(target sdkgraph.Target) error {
			_, err := graph.Catalog(ctx, sdkgraph.CatalogRequest{Target: target})
			return err
		},
		"ActionRuns": func(target sdkgraph.Target) error {
			_, err := graph.ActionRuns(ctx, sdkgraph.ActionRunsRequest{Target: target})
			return err
		},
		"Path": func(target sdkgraph.Target) error {
			target.Reference = rigWidget("w1")
			_, err := graph.Path(ctx, sdkgraph.PathRequest{From: target, To: target, Direction: sdkgraph.PathDown})
			return err
		},
		"Explain": func(target sdkgraph.Target) error {
			target.Reference = rigWidget("w1")
			_, err := graph.Explain(ctx, sdkgraph.ExplainRequest{From: target, To: target})
			return err
		},
		"Diff": func(target sdkgraph.Target) error {
			target.Reference = rigWidget("w1")
			_, err := graph.Diff(ctx, sdkgraph.DiffRequest{Target: target, From: hostgraphtest.Epoch()})
			return err
		},
		"Watch": func(target sdkgraph.Target) error {
			stream, err := graph.Watch(ctx, sdkgraph.WatchRequest{Connections: []sdkgraph.WatchConnection{{PluginID: target.PluginID, Connection: target.Connection}}})
			if err == nil {
				_ = stream.Close()
			}
			return err
		},
	}
	for name, read := range reads {
		var sentence string
		for i, target := range foreign {
			err := read(target)
			require.Error(t, err, name)
			assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), name)
			if i == 0 {
				sentence = sentenceOf(t, err)
			}
			assert.Equal(t, sentence, sentenceOf(t, err), "%s: a plugin that exists and one that does not are refused alike", name)
		}
	}
	// Its own plugin may be named, and is the default.
	own, err := graph.Info(ctx, sdkgraph.InfoRequest{PluginID: rigPlugin, Connection: rigConnection})
	require.NoError(t, err)
	assert.True(t, own.Available)
}

// What a plugin reads of its own connection is the same whether or not another plugin's connection holds resources that declare relationships to its own: every answer of the golden calls is equal once the
// opaque names are masked, and none names the other plugin.
func TestHostGraphAnswersDoNotChangeWithAnotherPluginsLinkedResources(t *testing.T) {
	alone, neighbour := newHostGraphRig(t, false), newHostGraphRig(t, true)
	alone.load(hostgraphtest.Standard())
	neighbour.load(hostgraphtest.Standard())
	neighbour.loadNeighbour()
	cases, err := hostgraphtest.Cases()
	require.NoError(t, err)
	connAlone, connNeighbour := alone.connect(alone.process), neighbour.connect(neighbour.process)
	for _, golden := range cases {
		a, b := golden.Response.ProtoReflect().New().Interface(), golden.Response.ProtoReflect().New().Interface()
		require.NoError(t, connAlone.Invoke(t.Context(), rigServicePath+golden.Method, golden.Request, a), golden.Name)
		require.NoError(t, connNeighbour.Invoke(t.Context(), rigServicePath+golden.Method, golden.Request, b), golden.Name)
		hostgraphtest.Mask(a, true)
		hostgraphtest.Mask(b, true)
		assert.True(t, proto.Equal(a, b), "%s: the answer changed with the other plugin's resources\nalone: %s\nwith:  %s", golden.Name, protojson.Format(a), protojson.Format(b))
		assert.Empty(t, leaks(protojson.Format(b)), golden.Name)
	}
	// The walk that reaches both neighbours of the first connection, in whole: the edges that lead out of the plugin's reach are not edges of its answer, and no cut or count says they were.
	around := func(rig *hostGraphRig) sdkgraph.Neighbourhood {
		graph := sdkgraph.NewClient(rig.connect(rig.process))
		got, readErr := graph.Neighbourhood(t.Context(), sdkgraph.NeighbourhoodRequest{
			Target: sdkgraph.Target{PluginID: "", Connection: rigConnection, Reference: rigWidget("w1"), Handle: ""}, Up: 3, Down: 3, Counts: true, Attributes: []string{"size"},
		})
		require.NoError(t, readErr)
		for i := range got.Nodes {
			got.Nodes[i].Resource.Handle = ""
		}
		got.Page.Settled, got.Page.Coverage.HistoryStart = time.Time{}, time.Time{}
		for i := range got.Edges {
			got.Edges[i].From, got.Edges[i].To = time.Time{}, time.Time{}
		}
		return got
	}
	assert.Equal(t, around(alone), around(neighbour))
}

func TestHostGraphAHandleOpensForTheGenerationItWasGivenToAndNobodyElse(t *testing.T) {
	rig := newHostGraphRig(t, true)
	rig.load(hostgraphtest.Standard())
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	ctx := t.Context()
	read := func() sdkgraph.Neighbourhood {
		around, err := graph.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{
			Target: sdkgraph.Target{PluginID: "", Connection: rigConnection, Reference: rigWidget("w1"), Handle: ""}, Down: 1,
		})
		require.NoError(t, err)
		require.Len(t, around.Nodes, 2)
		return around
	}
	first, second := read(), read()
	handle := first.Nodes[1].Resource.Handle
	require.Len(t, first.Nodes, 2, "the widget and the gadget that it still owns")
	require.NotEmpty(t, handle)
	assert.Equal(t, first.Nodes[1].Resource.AddressKey, second.Nodes[1].Resource.AddressKey)
	assert.NotEqual(t, handle, second.Nodes[1].Resource.Handle, "a handle is made afresh for every answer: two of one resource are never equal")

	byHandle := sdkgraph.HistoryRequest{Target: sdkgraph.Target{PluginID: "", Connection: "", Reference: nil, Handle: handle}, Count: true}
	versions, err := graph.History(ctx, byHandle)
	require.NoError(t, err, "a handle opens for the process it was given to")
	require.NotNil(t, versions.Count)

	forged := byHandle
	forged.Target.Handle = "not-a-handle"
	_, refusal := graph.History(ctx, forged)
	require.Error(t, refusal)
	assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(refusal))

	// Another plugin's process, in the same host.
	neighbour := sdkgraph.NewClient(rig.connect(rig.server.Process(rigOtherPlugin, "generation-1")))
	_, err = neighbour.History(ctx, byHandle)
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	assert.Equal(t, sentenceOf(t, refusal), sentenceOf(t, err), "a forged handle and another process's are one answer")

	// The next generation of the same plugin.
	next := sdkgraph.NewClient(rig.connect(rig.server.Process(rigPlugin, "generation-2")))
	_, err = next.History(ctx, byHandle)
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	assert.Equal(t, sentenceOf(t, refusal), sentenceOf(t, err))

	// A generation that is retired answers nothing, and what it was given opens for nobody.
	rig.process.Retire()
	_, err = graph.History(ctx, byHandle)
	require.Error(t, err)
	assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
}

// A generation holds at most the watches of a guest, and ends every one of them when it is retired: the streams end with the end of the file, and no call is admitted afterwards.
func TestHostGraphAGenerationHoldsSixteenWatchesAndEndsThemWhenRetired(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	ctx := t.Context()
	require.Equal(t, sdkgraph.MaxWatches, graphquery.WatchLimit(invocation.KindPlugin), "the SDK and the hub say one number")
	request := sdkgraph.WatchRequest{Connections: []sdkgraph.WatchConnection{{PluginID: "", Connection: rigConnection, Types: []string{"widgets"}, Scope: nil}}, Root: nil, Cursor: ""}
	streams := make([]sdkgraph.Stream, 0, sdkgraph.MaxWatches)
	for range sdkgraph.MaxWatches {
		stream, err := graph.Watch(ctx, request)
		require.NoError(t, err)
		streams = append(streams, stream)
	}
	_, err := graph.Watch(ctx, request)
	require.Error(t, err)
	assert.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "the seventeenth watch of a generation is refused before the stream")

	// Another generation of the plugin holds watches of its own.
	next := sdkgraph.NewClient(rig.connect(rig.server.Process(rigPlugin, "generation-2")))
	other, err := next.Watch(ctx, request)
	require.NoError(t, err)
	defer other.Close()

	rig.process.Retire()
	for _, stream := range streams {
		_, recvErr := stream.Recv()
		assert.ErrorIs(t, recvErr, io.EOF, "a watch of a retired generation ends with the end of the file")
	}
	_, err = graph.Info(ctx, sdkgraph.InfoRequest{PluginID: "", Connection: rigConnection})
	require.Error(t, err)
	assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	_, err = graph.Watch(ctx, request)
	require.Error(t, err)
	assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	driver := &hostGraphDriver{rig: rig, process: rig.process, staged: nil}
	driver.Put(hostgraphtest.Resource{Ref: hostgraphtest.Ref{Connection: rigConnection, Type: "widgets", Name: "w9", Scope: nil}, Labels: nil, Facts: nil, Incarnation: ""})
	driver.Commit()
	delta, err := other.Recv()
	require.NoError(t, err, "a generation that was not retired still hears the change")
	require.Len(t, delta.Nodes, 1)
}

// Every call of the plugin is audited: who made it, what it was and on which connection of the plugin, and how it came out, and nothing of its parameters or of its answer.
func TestHostGraphAuditsEveryCallWithWhoAndWhatAndNeverTheParametersOrTheAnswer(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	ctx := t.Context()
	_, err := graph.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{Target: sdkgraph.Target{PluginID: "", Connection: rigConnection, Reference: rigWidget("w1"), Handle: ""}, Down: 1})
	require.NoError(t, err)
	_, err = graph.Find(ctx, sdkgraph.FindRequest{Target: sdkgraph.Target{PluginID: "", Connection: rigConnection, Reference: nil, Handle: ""}, Type: "widgets", Prefix: "secret-prefix"})
	require.NoError(t, err)
	_, err = graph.Info(ctx, sdkgraph.InfoRequest{PluginID: rigOtherPlugin, Connection: rigOtherConnection})
	require.Error(t, err)
	_, err = graph.Catalog(ctx, sdkgraph.CatalogRequest{Target: sdkgraph.Target{PluginID: "", Connection: "", Reference: nil, Handle: ""}})
	require.NoError(t, err)

	events := rig.events.all()
	require.Len(t, events, 4)
	for _, event := range events {
		assert.Equal(t, rigPlugin, event.PluginID)
		assert.Equal(t, "generation-1", event.Generation)
		assert.False(t, event.At.IsZero())
	}
	assert.Equal(t, []string{"graphquery.Neighbourhood", "graphquery.Find", "graphquery.Info", "graphquery.Catalog"}, []string{events[0].Operation, events[1].Operation, events[2].Operation, events[3].Operation})
	assert.Equal(t, []string{rigConnection, rigConnection, "", ""}, []string{events[0].Connection, events[1].Connection, events[2].Connection, events[3].Connection})
	assert.Equal(t, []string{hostGraphSucceeded, hostGraphSucceeded, hostGraphRefused, hostGraphSucceeded}, []string{events[0].Outcome, events[1].Outcome, events[2].Outcome, events[3].Outcome})
	for _, event := range events {
		assert.NotContains(t, event.Connection+event.Operation+event.Outcome, "secret-prefix", "no parameter is audited")
	}
}

// The calls of one plugin run at the limit of its kind of the pool of calls, and wait behind each other when they meet it: one is refused in the end, and the pool keeps its slots.
func TestHostGraphCallsRunUnderTheCallLimitOfAPlugin(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	clock := &ingestFakeClock{}
	rig.admission.clock = clock
	limit := access.CallLimit(invocation.KindPlugin)
	releases := make([]func(), 0, limit)
	for range limit {
		release, err := rig.admission.calls.Take(t.Context(), rig.process.principal, nil)
		require.NoError(t, err)
		releases = append(releases, release)
	}
	refused := make(chan error, 1)
	go func() {
		_, err := rig.process.Info(t.Context(), sdkgraph.InfoRequest{PluginID: "", Connection: rigConnection})
		refused <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond, "a call over the limit waits behind the calls of its own plugin")
	clock.fire()
	err := <-refused
	require.Error(t, err)
	assert.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
	for _, release := range releases {
		release()
	}
	_, err = rig.process.Info(t.Context(), sdkgraph.InfoRequest{PluginID: "", Connection: rigConnection})
	require.NoError(t, err, "the places are given back")
	assert.Empty(t, rig.admission.slots, "every slot is given back")
}

// A call that the context ends is told as the SDK tells it, and a watch that is closed lets go of its place in the registry.
func TestHostGraphACancelledCallAndAClosedWatchLeaveNothingBehind(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := rig.process.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{Target: sdkgraph.Target{PluginID: "", Connection: rigConnection, Reference: rigWidget("w1"), Handle: ""}})
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.Canceled) || resourcev2.ErrorCode(err) == "CANCELLED", "got %v", err)

	request := sdkgraph.WatchRequest{Connections: []sdkgraph.WatchConnection{{PluginID: "", Connection: rigConnection, Types: nil, Scope: nil}}, Root: nil, Cursor: ""}
	for range 2 * sdkgraph.MaxWatches {
		stream, watchErr := rig.process.Watch(t.Context(), request)
		require.NoError(t, watchErr, "a watch that was closed is let go of, so that the generation can take another")
		require.NoError(t, stream.Close())
	}
}
