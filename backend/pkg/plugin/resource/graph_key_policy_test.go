package resource

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// One policy says which kinds are sensitive and what hashes them, for the keys of the resources of a connection, for the keys of its members that a live walk reads, and for the keys of the connection itself. What
// asks the custody for its key, and when, is the policy's too: only a plan, a pass or a walk that holds a sensitive kind asks, and none waits for the custody longer than [graphKeyPrepareBound].

const (
	// keyGuard is how long a test waits for something it expects the code to end by itself, before it fails. It decides no outcome.
	keyGuard = 10 * time.Second
	// keyCluster is a key of a connection that is no secret and of a kind that no host lists.
	keyCluster = "7d1e1a54-8bb3-4b1a-9f4a-0b6f5c2d3e10"
)

// hostListed is the list of the host: the one kind of the plugin of the rig that it stores as a hash.
func hostListed(kind string) bool { return kind == "p1.token" }

// hashedToken is what the hasher of the tests makes of the token that the keys of the tests hold.
func hashedToken() string { return fmt.Sprintf("h1:p1.token:%d", len(tokenA)) }

// blockedKeyHasher is a hasher whose custody another call holds, as the login keychain is while a person answers its dialog: Prepare waits until the test lets it go, and ends with its context, as a keystore does that
// gives the context's error as soon as the context is done. Once it is let go it is a hasher that has its key.
type blockedKeyHasher struct {
	*fakeKeyHasher
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	// ended counts the calls that the context ended: the ones that were still waiting when the caller gave up.
	ended atomic.Int32
}

func newBlockedKeyHasher() *blockedKeyHasher {
	return &blockedKeyHasher{fakeKeyHasher: &fakeKeyHasher{ready: true, custody: true}, entered: make(chan struct{}, 64), release: make(chan struct{}), once: sync.Once{}, ended: atomic.Int32{}}
}

func (h *blockedKeyHasher) Prepare(ctx context.Context) bool {
	h.entered <- struct{}{}
	select {
	case <-h.release:
		return h.fakeKeyHasher.Prepare(ctx)
	case <-ctx.Done():
		h.ended.Add(1)
		return false
	}
}

// let ends the wait of every call, and of every call that comes.
func (h *blockedKeyHasher) let() { h.once.Do(func() { close(h.release) }) }

// waitEntered waits until a call of Prepare is waiting for the custody.
func (h *blockedKeyHasher) waitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-h.entered:
	case <-time.After(keyGuard):
		require.FailNow(t, "nothing asked the custody for its key")
	}
}

// liveRequestOf names the walk around a member of the connection of the rig, and the member the walk holds keys of.
func liveRequestOf(t *testing.T, rig *ingestRig, typ, name, incarnation string) (graphquery.LiveRequest, graphhistory.Ref) {
	t.Helper()
	target := admittedReadTarget(t, rig.ctrl, "p1", "conn-1", typ)
	root := sourceTestRecord(target.Target, name, incarnation).Reference
	return graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &root},
		Up: 0, Down: 1, Relationships: nil, MaxNodes: graphquery.MaxNeighbourhoodNodes, Admit: nil,
	}, refOf(root.Address)
}

// walkAround makes the walk of the request and reads it, and ends it with its error. The walk it returns is the caller's to close.
func walkAround(ctx context.Context, live *GraphLive, request graphquery.LiveRequest) (*liveWalk, error) {
	walk, err := live.newWalk(ctx, request)
	if err != nil {
		return nil, err
	}
	if _, err = walk.run(ctx); err != nil {
		walk.close()
		return nil, err
	}
	return walk, nil
}

func TestKeyPolicyOneListOfSensitiveKindsServesTheIngestTheLiveWalkAndTheKeysOfAConnection(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	hasher := &fakeKeyHasher{ready: true, custody: true}
	feed := new(recordingFeed)
	policy := NewGraphKeyPolicy(hasher, hostListed)
	rig.ingest.SetKeyPolicy(policy)
	rig.ingest.SetKeyFeed(feed)
	live := NewGraphLive(rig.ctrl, nil)
	live.SetKeyPolicy(policy)
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {
		{Kind: "p1.token", Path: "spec.token", Split: "", Relationship: ""},
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"},
	}}, []link.KindSpec{ownKind("token")}, []link.ConnectionKey{{Kind: "p1.token", Value: tokenA}, {Kind: link.KindK8sCluster, Value: keyCluster}})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"token": tokenA, "groups": groupA}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})
	request, member := liveRequestOf(t, rig, "pods", "pod-1", "uid-1")

	written := keysOf(rig.sink.of("part", "pods"))["pod-1"]
	connection, withheld := rig.ingest.identityOf("p1", "conn-1")
	walk, err := walkAround(testInvocationContext(), live, request)
	require.NoError(t, err)
	t.Cleanup(walk.close)

	assert.Equal(t, []graphhistory.Key{{Kind: "p1.token", Value: hashedToken(), Relationship: ""}, {Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}, written,
		"a kind that the host lists is stored as the hash by the ingest")
	assert.Equal(t, written, walk.keys[member], "and by the live walk, which reads the same keys of the same member")
	assert.Equal(t, []graphhistory.Key{{Kind: "p1.token", Value: hashedToken(), Relationship: ""}, {Kind: link.KindK8sCluster, Value: keyCluster, Relationship: ""}}, connection,
		"and by the keys of the connection, so that the node of the connection and the resources that hold the same value join")
	assert.Zero(t, withheld)
	assert.Positive(t, hasher.asked(), "each of them asked the custody for its key before it hashed: the hasher hashes only once it was asked")

	// The leak test: the plain value is in no frame the history was given, no call the feed was given, no key a node or a walk holds, no line that was logged and no coverage that was told.
	requireNoLeak(t, tokenA, rig.sink.all(), feed.of("pods"), rig.logs.Records(), connection, walk.keys, rig.ingest.KeyCoverage("p1", "conn-1"))
}

func TestKeyPolicyNothingAsksTheCustodyForAKeyWhileNoKindThatIsHeldIsSensitive(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	hasher := &fakeKeyHasher{ready: true, custody: true}
	policy := NewGraphKeyPolicy(hasher, hostListed)
	rig.ingest.SetKeyPolicy(policy)
	live := NewGraphLive(rig.ctrl, nil)
	live.SetKeyPolicy(policy)
	// The host lists a kind, and the catalog holds none of it: the keys of its connection and of its types are of kinds that nobody stores as a hash.
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"},
		{Kind: "p1.serial", Path: "spec.serial", Split: "", Relationship: ""},
	}}, []link.KindSpec{ownKind("serial")}, []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: keyCluster}, {Kind: "p1.serial", Value: "sn-0001"}})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"groups": groupA, "serial": "sn-0001"}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})
	request, member := liveRequestOf(t, rig, "pods", "pod-1", "uid-1")

	walk, err := walkAround(testInvocationContext(), live, request)
	require.NoError(t, err)
	t.Cleanup(walk.close)

	assert.Zero(t, hasher.asked(), "the plan of the connection, the pass of its type and the walk held no kind that is sensitive, and none asked the custody for a key: it was never touched")
	written := keysOf(rig.sink.of("part", "pods"))["pod-1"]
	assert.Equal(t, []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}, {Kind: "p1.serial", Value: "sn-0001", Relationship: ""}}, written)
	assert.Equal(t, written, walk.keys[member])
	connection, withheld := rig.ingest.identityOf("p1", "conn-1")
	assert.Equal(t, []graphhistory.Key{{Kind: link.KindK8sCluster, Value: keyCluster, Relationship: ""}, {Kind: "p1.serial", Value: "sn-0001", Relationship: ""}}, connection)
	assert.Zero(t, withheld)
}

func TestKeyPolicyAWalkGoesOnWhenTheCustodyDoesNotAnswerWithinTheBoundAndWithholdsTheValuesThatNeedItsKey(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(&fakeKeyHasher{ready: true, custody: true}, hostListed))
	blocked := newBlockedKeyHasher()
	live := NewGraphLive(rig.ctrl, nil)
	live.clock = rig.clock
	live.SetKeyPolicy(NewGraphKeyPolicy(blocked, hostListed))
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {
		{Kind: "p1.token", Path: "spec.token", Split: "", Relationship: ""},
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"},
	}}, []link.KindSpec{ownKind("token")}, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"token": tokenA, "groups": groupA}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})
	request, member := liveRequestOf(t, rig, "pods", "pod-1", "uid-1")
	type walked struct {
		walk *liveWalk
		err  error
	}
	answer := make(chan walked, 1)
	walkInTheBackground := func() {
		walk, err := walkAround(testInvocationContext(), live, request)
		answer <- walked{walk: walk, err: err}
	}

	go walkInTheBackground()
	blocked.waitEntered(t)
	rig.clock.fire()

	var first walked
	select {
	case first = <-answer:
	case <-time.After(keyGuard):
		require.FailNow(t, "the walk waited for a custody that does not answer, longer than the bound")
	}
	require.NoError(t, first.err)
	t.Cleanup(first.walk.close)
	assert.Equal(t, []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}, first.walk.keys[member],
		"the walk goes on without the key: the value of the sensitive kind is left out, and no plain value is sent in its place")
	requireNoLeak(t, tokenA, first.walk.keys)
	require.Eventually(t, func() bool { return blocked.ended.Load() == 1 }, keyGuard, time.Millisecond, "the call that was given up on is ended with the context it was given, and holds the custody no longer")

	// The custody answers: the next walk asks again, and hashes.
	blocked.let()
	go walkInTheBackground()
	var second walked
	select {
	case second = <-answer:
	case <-time.After(keyGuard):
		require.FailNow(t, "the walk did not go on once the custody answered")
	}
	require.NoError(t, second.err)
	t.Cleanup(second.walk.close)
	assert.Equal(t, []graphhistory.Key{{Kind: "p1.token", Value: hashedToken(), Relationship: ""}, {Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}, second.walk.keys[member],
		"a custody that answers later is asked again by the next walk: nothing is retried on a timer")
}

func TestKeyPolicyAPlanGoesOnWhenTheCustodyDoesNotAnswerWithinTheBoundAndCountsTheKeysOfTheConnectionItWithholds(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	blocked := newBlockedKeyHasher()
	rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(blocked, hostListed))
	rig.provider.declareKeys("r1", nil, []link.KindSpec{ownKind("token")}, []link.ConnectionKey{{Kind: "p1.token", Value: tokenA}, {Kind: link.KindK8sCluster, Value: keyCluster}})

	rig.ingest.connectionReady("p1", "conn-1")
	blocked.waitEntered(t)
	rig.clock.fire()

	// The sources of the plan are opened once it is made: a plan that waited for a custody that does not answer would follow nothing of the connection.
	rig.open(t, "nodes")
	keys, withheld := rig.ingest.identityOf("p1", "conn-1")
	assert.Equal(t, []graphhistory.Key{{Kind: link.KindK8sCluster, Value: keyCluster, Relationship: ""}}, keys, "the key that needs no hash is kept, and the one that needs the key of the custody is left out")
	assert.Equal(t, 1, withheld, "and counted, for the status to show")
	requireNoLeak(t, tokenA, keys, rig.sink.all(), rig.logs.Records())
	require.Eventually(t, func() bool { return blocked.ended.Load() == 1 }, keyGuard, time.Millisecond, "the call that was given up on is ended with the context it was given")
}

func TestKeyPolicyAPassGoesOnWhenTheCustodyDoesNotAnswerWithinTheBoundAndSaysThatItWithheldTheValues(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	blocked := newBlockedKeyHasher()
	rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(blocked, hostListed))
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {
		{Kind: "p1.token", Path: "spec.token", Split: "", Relationship: ""},
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"},
	}}, []link.KindSpec{ownKind("token")}, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "", keyedBody(map[string]string{"token": tokenA, "groups": groupA}), nil))

	// Every pass asks the custody again, and waits for it no longer than the bound: the clock ends each wait the pass has.
	blocked.waitEntered(t)
	require.Eventually(t, func() bool {
		rig.clock.fire()
		return len(rig.sink.of("end", "nodes")) == 1 && len(rig.sink.of("end", "pods")) == 1
	}, keyGuard, time.Millisecond, "the pass of the type waited for a custody that does not answer, longer than the bound: nothing of the type is recorded")

	assert.Equal(t, []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}, keysOf(rig.sink.of("part", "pods"))["pod-1"], "the list is written without the values that need the key of the custody")
	require.Eventually(t, func() bool { return rig.ingest.KeyCoverage("p1", "conn-1").Withheld }, keyGuard, time.Millisecond, "and the coverage says why")
	assert.Equal(t, []GraphKeyLeft{{Kind: "p1.token", Reason: "withheld", Count: 1}}, rig.ingest.KeyCoverage("p1", "conn-1").Left)
	requireNoLeak(t, tokenA, rig.sink.all(), rig.logs.Records(), rig.ingest.KeyCoverage("p1", "conn-1"))

	// The custody answers: the next pass asks again, and the member is sent with the hash.
	blocked.let()
	next := ingestObservation(pods, "pod-1", "", keyedBody(map[string]string{"token": tokenA, "groups": groupA}), nil)
	sourceSend(pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &next}}}})
	rig.waitFrames(t, "the update", func(sink *ingestSink) bool { return len(sink.of("update", "pods")) == 1 })
	assert.Equal(t, hashedToken(), keysOf(rig.sink.of("update", "pods"))["pod-1"][0].Value)
}
