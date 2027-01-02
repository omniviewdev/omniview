package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the ingest sends of keys: the keys of a type that declares them are read from each member with it, written to the history and to the feed of the live index, counted when they are
// left out, and hashed when their kind is sensitive. The plain value of a key of a sensitive kind goes nowhere.

const (
	groupA = "sg-0123456789abcdef0"
	groupB = "sg-0fedcba9876543210"
	tokenA = "tk-secret-0001"
)

// keyedBody is the body of a member whose spec holds the given text fields and the name of the node it runs on.
func keyedBody(fields map[string]string) map[string]resourcev2.Value {
	spec := map[string]resourcev2.Value{"nodeName": {Kind: "string", String: "node-1"}}
	for name, value := range fields {
		spec[name] = resourcev2.Value{Kind: "string", String: value}
	}
	return map[string]resourcev2.Value{"spec": {Kind: "map", Map: spec}}
}

// ownKind is a kind that the plugin of the rig adds under its own name.
func ownKind(name string) link.KindSpec {
	return link.KindSpec{Name: "p1." + name, Form: link.FormExact, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong}
}

// recordingFeed is the feed of keys, as the live index is told: every call, in order, with copies of what it was given.
type recordingFeed struct {
	mu    sync.Mutex
	calls []feedCall
	// follows are the sources that said they follow a type, in order: the first call of a source, which the calls are not mixed with.
	follows []graphextract.KeySource
}

type feedCall struct {
	kind     string
	source   graphextract.KeySource
	unit     string
	members  []graphextract.KeyMember
	gone     []graphextract.KeyGone
	complete bool
	listed   time.Time
}

func (f *recordingFeed) note(call feedCall) {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
}

func (f *recordingFeed) Follow(source graphextract.KeySource, _ func(scope string) bool) {
	f.mu.Lock()
	f.follows = append(f.follows, source)
	f.mu.Unlock()
}

func (f *recordingFeed) Begin(source graphextract.KeySource, unit string) {
	f.note(feedCall{kind: "begin", source: source, unit: unit})
}

func (f *recordingFeed) Part(source graphextract.KeySource, unit string, members []graphextract.KeyMember) {
	f.note(feedCall{kind: "part", source: source, unit: unit, members: members})
}

func (f *recordingFeed) End(source graphextract.KeySource, whole bool, listed time.Time) {
	f.note(feedCall{kind: "end", source: source, complete: whole, listed: listed})
}

func (f *recordingFeed) Suspend(source graphextract.KeySource) {
	f.note(feedCall{kind: "suspend", source: source})
}

func (f *recordingFeed) Settle(plugin, connection, typ string) {
	f.note(feedCall{kind: "settle", source: graphextract.KeySource{Plugin: plugin, Connection: connection, Type: typ}})
}

func (f *recordingFeed) Update(source graphextract.KeySource, unit string, upserts []graphextract.KeyMember, removes []graphextract.KeyGone) {
	f.note(feedCall{kind: "update", source: source, unit: unit, members: upserts, gone: removes})
}

func (f *recordingFeed) Forget(source graphextract.KeySource) {
	f.note(feedCall{kind: "forget", source: source})
}

// of lists the calls about a type, in order.
func (f *recordingFeed) of(typ string) []feedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var found []feedCall
	for _, call := range f.calls {
		if call.source.Type == typ {
			found = append(found, call)
		}
	}
	return found
}

func (f *recordingFeed) kinds(typ string) []string {
	var kinds []string
	for _, call := range f.of(typ) {
		kinds = append(kinds, call.kind)
	}
	return kinds
}

// fakeKeyHasher is what hashes the values of sensitive kinds: a hash that a test can tell from the value, while it has a key, and none when it has not. It counts the calls of Prepare, which are the calls that reach
// the custody.
type fakeKeyHasher struct {
	mu       sync.Mutex
	ready    bool
	prepares int
	// custody makes the hasher as the real one is: it has a key to hash with only once a call of Prepare found one, and not before.
	custody bool
	held    bool
}

func (h *fakeKeyHasher) Prepare(context.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prepares++
	h.held = h.ready
	return h.ready
}

func (h *fakeKeyHasher) Hash(kind, value string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.ready || (h.custody && !h.held) {
		return "", false
	}
	return fmt.Sprintf("h1:%s:%d", kind, len(value)), true
}

// asked says how many times the custody was asked for the key.
func (h *fakeKeyHasher) asked() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.prepares
}

func (h *fakeKeyHasher) become(ready bool) {
	h.mu.Lock()
	h.ready = ready
	h.mu.Unlock()
}

// keysOf is what the history was given as the keys of the members the sink saw, by name.
func keysOf(frames []ingestFrame) map[string][]graphhistory.Key {
	keys := make(map[string][]graphhistory.Key)
	for _, frame := range frames {
		for _, upsert := range frame.upserts {
			keys[upsert.Name] = upsert.Keys
		}
	}
	return keys
}

func TestIngestKeysAreReadFromEachMemberAndWrittenWithIt(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"},
		{Kind: "p1.serial", Path: "spec.serial", Split: "", Relationship: ""},
	}}, []link.KindSpec{ownKind("serial")}, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")

	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"groups": groupA + ", " + groupB, "serial": "sn-0001"}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})

	listed := keysOf(rig.sink.of("part", "pods"))["pod-1"]
	assert.Equal(t, []graphhistory.Key{
		{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"},
		{Kind: link.KindAWSVPCID, Value: groupB, Relationship: "uses"},
		{Kind: "p1.serial", Value: "sn-0001", Relationship: ""},
	}, listed, "a comma list is split, a reference names its relationship, and a key that the member holds names none")
	assert.Empty(t, keysOf(rig.sink.of("part", "nodes"))["node-1"], "a type that declares no key sends none")

	// A change of keys alone is sent: the history tells it as a change of keys, and it opens no version of the member.
	before := rig.sink.versions("pods", "pod-1")
	next := ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"groups": groupB, "serial": "sn-0001"}), nil)
	sourceSend(pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &next}}}})
	rig.waitFrames(t, "the update", func(sink *ingestSink) bool { return len(sink.of("update", "pods")) == 1 })

	assert.Equal(t, []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupB, Relationship: "uses"}, {Kind: "p1.serial", Value: "sn-0001", Relationship: ""}},
		keysOf(rig.sink.of("update", "pods"))["pod-1"], "the set is the complete set: the key that went is not in it")
	assert.Equal(t, before, rig.sink.versions("pods", "pod-1"), "the keys are no part of a version")

	// A member that carries the keys it carried is sent no more: the one that follows it in the same pass is the only member the next update holds.
	again := ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"groups": groupB, "serial": "sn-0001"}), nil)
	sentinel := ingestObservation(pods, "pod-2", "uid-2", keyedBody(map[string]string{"groups": groupA}), nil)
	sourceSend(pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
		{Kind: resourcev2.SourceChangeUpsert, Observation: &again}, {Kind: resourcev2.SourceChangeUpsert, Observation: &sentinel},
	}}})
	rig.waitFrames(t, "the second update", func(sink *ingestSink) bool { return len(sink.of("update", "pods")) == 2 })
	require.Len(t, rig.sink.of("update", "pods")[1].upserts, 1)
	assert.Equal(t, "pod-2", rig.sink.of("update", "pods")[1].upserts[0].Name, "a member whose keys are as they were is a repeat, and the history already holds it")
}

func TestIngestKeysCountWhatIsLeftOutAndTheCoverageSaysSoWithoutAValue(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"},
		{Kind: "p1.serial", Path: "spec.serial", Split: "", Relationship: ""},
	}}, []link.KindSpec{ownKind("serial")}, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	tooLong := strings.Repeat("x", graphhistory.MaxKeyValueBytes+1)

	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted,
		ingestObservation(pods, "pod-1", "", keyedBody(map[string]string{"groups": groupA + ", web-group", "serial": tooLong}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})

	assert.Equal(t, []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}, keysOf(rig.sink.of("part", "pods"))["pod-1"])
	require.Eventually(t, func() bool { return rig.ingest.KeyCoverage("p1", "conn-1").Left != nil }, 10*time.Second, time.Millisecond, "the pass says what it left out")
	coverage := rig.ingest.KeyCoverage("p1", "conn-1")
	assert.False(t, coverage.Withheld)
	assert.Equal(t, []GraphKeyLeft{{Kind: link.KindAWSVPCID, Reason: "unresolved", Count: 1}, {Kind: "p1.serial", Reason: "tooLong", Count: 1}}, coverage.Left,
		"values that are no keys are counted by kind and reason")
	logged := fmt.Sprint(rig.logs.Records())
	assert.Contains(t, logged, "graph history left out values that a plugin declares as keys")
	assert.NotContains(t, logged, "web-group", "no value is logged")
	assert.NotContains(t, logged, tooLong)
	assert.Empty(t, rig.ingest.KeyCoverage("p1", "no-such-connection").Left)

	source := graphLinkSource{ingest: rig.ingest}
	assert.True(t, source.LeavesOut("p1", "conn-1", "p1.serial"), "a holder may have the value that was left out")
	assert.False(t, source.LeavesOut("p1", "conn-1", link.KindAWSVPCID), "no type holds the kind, and what names nothing is no value of it")
}

// A field with a condition is read for the members that meet it. The history and the feed of the live index are told the same keys, and a member that does not meet the condition of a field gives no key of it and
// leaves nothing out: the coverage of the connection counts the one value of a member that meets it that no key is made of, and not the same value of the members that do not.
func TestIngestKeysAFieldWithAConditionIsReadForTheMembersThatMeetItAndLeavesNothingOutForTheOthers(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	feed := new(recordingFeed)
	rig.ingest.SetKeyFeed(feed)
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses", When: &link.KeyCondition{Path: "spec.mode", Values: []string{"balanced"}, Prefix: false}},
		{Kind: "p1.serial", Path: "spec.serial", Split: "", Relationship: ""},
	}}, []link.KindSpec{ownKind("serial")}, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")

	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted,
		ingestObservation(pods, "pod-1", "", keyedBody(map[string]string{"mode": "balanced", "groups": groupA + ", web-group", "serial": "sn-0001"}), nil),
		ingestObservation(pods, "pod-2", "", keyedBody(map[string]string{"mode": "plain", "groups": groupA + ", web-group", "serial": "sn-0002"}), nil),
		ingestObservation(pods, "pod-3", "", keyedBody(map[string]string{"groups": groupB, "serial": "sn-0003"}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})

	written := keysOf(rig.sink.of("part", "pods"))
	assert.Equal(t, map[string][]graphhistory.Key{
		"pod-1": {{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}, {Kind: "p1.serial", Value: "sn-0001", Relationship: ""}},
		"pod-2": {{Kind: "p1.serial", Value: "sn-0002", Relationship: ""}},
		"pod-3": {{Kind: "p1.serial", Value: "sn-0003", Relationship: ""}},
	}, written, "the group of a member is a key when the member meets the condition of its field, and the serial, which has none, is a key of all of them")
	require.Eventually(t, func() bool { return len(feed.kinds("pods")) >= 3 }, 10*time.Second, time.Millisecond)
	told := make(map[string][]graphhistory.Key)
	for _, member := range feed.of("pods")[1].members {
		told[member.Name] = member.Keys
	}
	assert.Equal(t, written, told, "the feed of the live index is told what the history is told")

	require.Eventually(t, func() bool { return rig.ingest.KeyCoverage("p1", "conn-1").Left != nil }, 10*time.Second, time.Millisecond, "the pass says what it left out")
	assert.Equal(t, []GraphKeyLeft{{Kind: link.KindAWSVPCID, Reason: "unresolved", Count: 1}}, rig.ingest.KeyCoverage("p1", "conn-1").Left,
		"the name that the member that meets the condition holds is counted once: the name that two members that do not hold is not read")
}

// A plan holds what a type declares as data and is compared with the one before it to decide whether a source goes on. A catalog that is read again says the same conditions in other values, and is the same plan; a
// condition that changed is another plan, so that the source of the type starts again and reads its members with the new one.
func TestIngestKeysPlanIsTheSameForAConditionThatIsReadAgainAndAnotherForOneThatChanged(t *testing.T) {
	planOf := func(when link.KeyCondition) ingestPlan {
		catalog := resourcev2.Catalog{Revision: "r1", Provider: "p1", Types: []resourcev2.ResourceType{ingestTestType("pods", "namespace"), ingestTestType("nodes")}}
		catalog.Types[0].Keys = []link.KeyField{{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses", When: &when}}
		declared := map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))}}
		plan := planIngest(catalog, declared, maxGraphIngestTypes)
		keys, contribution, err := ingestKeysOf("p1", catalog, nil)
		require.NoError(t, err)
		plan.bearKeys(catalog, keys, contribution, maxGraphIngestTypes)
		return plan
	}
	typeOf := func(plan ingestPlan, token string) ingestType {
		return plan.types[slices.IndexFunc(plan.types, func(held ingestType) bool { return held.typ == token })]
	}

	first := planOf(link.KeyCondition{Path: "spec.mode", Values: []string{"balanced"}, Prefix: false})
	again := planOf(link.KeyCondition{Path: "spec.mode", Values: []string{"balanced"}, Prefix: false})

	assert.True(t, reflect.DeepEqual(typeOf(first, "pods"), typeOf(again, "pods")), "a condition that a catalog says again is the one it said, though it is another value")
	for name, changed := range map[string]link.KeyCondition{
		"its path":       {Path: "spec.other", Values: []string{"balanced"}, Prefix: false},
		"its values":     {Path: "spec.mode", Values: []string{"balanced", "plain"}, Prefix: false},
		"its comparison": {Path: "spec.mode", Values: []string{"balanced"}, Prefix: true},
	} {
		assert.False(t, reflect.DeepEqual(typeOf(first, "pods"), typeOf(planOf(changed), "pods")), "a source goes on with a reader that reads %s as it was", name)
	}
	assert.True(t, reflect.DeepEqual(typeOf(first, "nodes"), typeOf(planOf(link.KeyCondition{Path: "spec.other", Values: []string{"plain"}, Prefix: true}), "nodes")), "a type that declares none is the same whatever another declares")

	reader, err := typeOf(first, "pods").keys.reader(nil)
	require.NoError(t, err)
	assert.Len(t, reader.Read([]byte(`{"spec":{"mode":"balanced","groups":"`+groupA+`"}}`), nil, nil), 1, "the source makes the reader from the plan, and the reader holds the condition")
	assert.Empty(t, reader.Read([]byte(`{"spec":{"mode":"plain","groups":"`+groupA+`"}}`), nil, nil))
}

func TestIngestKeysOfASensitiveKindAreStoredAsTheHashAndNeverAsThePlainValue(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	hasher := &fakeKeyHasher{ready: true}
	rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(hasher, func(kind string) bool { return kind == "p1.token" }))
	feed := new(recordingFeed)
	rig.ingest.SetKeyFeed(feed)
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {
		{Kind: "p1.token", Path: "spec.token", Split: "", Relationship: ""},
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"},
	}}, []link.KindSpec{ownKind("token")}, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")

	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "", keyedBody(map[string]string{"token": tokenA, "groups": groupA}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})

	want := []graphhistory.Key{
		{Kind: "p1.token", Value: fmt.Sprintf("h1:p1.token:%d", len(tokenA)), Relationship: ""},
		{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"},
	}
	assert.Equal(t, want, keysOf(rig.sink.of("part", "pods"))["pod-1"], "the value of a sensitive kind is the hash; a kind that is not sensitive is as it was")
	require.Eventually(t, func() bool { return len(feed.of("pods")) >= 3 }, 10*time.Second, time.Millisecond)
	assert.Equal(t, want, feed.of("pods")[1].members[0].Keys, "the feed is told the hash too")

	// The leak test: the plain value is in no frame the history was given, no call the feed was given, no line that was logged and no coverage that was told.
	requireNoLeak(t, tokenA, rig.sink.all(), feed.of("pods"), rig.logs.Records(), rig.ingest.KeyCoverage("p1", "conn-1"))
}

// requireNoLeak fails when a text is in what the parts print, or in the encoding of what the history was given: every field, the unexported ones too.
func requireNoLeak(t *testing.T, needle string, parts ...any) {
	t.Helper()
	for _, part := range parts {
		assert.NotContains(t, fmt.Sprintf("%+v", part), needle, "the plain value of a sensitive kind never leaves the call that hashes it")
		assert.NotContains(t, fmt.Sprintf("%#v", part), needle)
		if frames, isFrames := part.([]ingestFrame); isFrames {
			for _, frame := range frames {
				encoded, err := json.Marshal(frame.upserts)
				require.NoError(t, err)
				assert.NotContains(t, string(encoded), needle)
			}
		}
	}
}

func TestIngestKeysOfASensitiveKindAreWithheldWhileTheCustodyHasNoKeyAndSentOnceItDoes(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	hasher := &fakeKeyHasher{ready: false}
	rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(hasher, func(kind string) bool { return kind == "p1.token" }))
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {
		{Kind: "p1.token", Path: "spec.token", Split: "", Relationship: ""},
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"},
	}}, []link.KindSpec{ownKind("token")}, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")

	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "", keyedBody(map[string]string{"token": tokenA, "groups": groupA}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})

	assert.Equal(t, []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}, keysOf(rig.sink.of("part", "pods"))["pod-1"],
		"a sensitive kind produces no key while there is no key to hash with: the host sends no plain value")
	require.Eventually(t, func() bool { return rig.ingest.KeyCoverage("p1", "conn-1").Withheld }, 10*time.Second, time.Millisecond, "the coverage says why")
	assert.Equal(t, []GraphKeyLeft{{Kind: "p1.token", Reason: "withheld", Count: 1}}, rig.ingest.KeyCoverage("p1", "conn-1").Left)
	assert.Positive(t, hasher.prepares, "the custody was asked for its key, and was asked without waiting for a person")

	// The custody opens: the next pass hashes, and the member that was sent without the key is sent with it.
	hasher.become(true)
	next := ingestObservation(pods, "pod-1", "", keyedBody(map[string]string{"token": tokenA, "groups": groupA}), nil)
	sourceSend(pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &next}}}})
	rig.waitFrames(t, "the update", func(sink *ingestSink) bool { return len(sink.of("update", "pods")) == 1 })
	assert.Equal(t, fmt.Sprintf("h1:p1.token:%d", len(tokenA)), keysOf(rig.sink.of("update", "pods"))["pod-1"][0].Value)

	requireNoLeak(t, tokenA, rig.sink.all(), rig.logs.Records(), rig.ingest.KeyCoverage("p1", "conn-1"))
}

func TestIngestKeysOfATypeThatIsNotRecordedGoToTheFeedWhileRecordingIsOff(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	feed := new(recordingFeed)
	rig.ingest.SetKeyFeed(feed)
	rig.settings.enabled.Store(false)
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"}}}, nil, nil)

	rig.ingest.connectionReady("p1", "conn-1")
	pods := rig.open(t, "pods")
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "", keyedBody(map[string]string{"groups": groupA}), map[string]string{"app": "web"}))

	require.Eventually(t, func() bool { return len(feed.kinds("pods")) >= 3 }, 10*time.Second, time.Millisecond, "a type that bears keys is followed for them while its recording is off")
	assert.Equal(t, []string{"begin", "part", "end"}, feed.kinds("pods")[:3])
	part := feed.of("pods")[1]
	assert.Equal(t, graphextract.KeySource{Plugin: "p1", Connection: "conn-1", Type: "pods", Session: part.source.Session, Polled: false}, part.source)
	assert.NotZero(t, part.source.Session, "a source numbers itself, so that a feed can tell it from the one it replaced")
	assert.Equal(t, []graphextract.KeyMember{{Scope: "", Name: "pod-1", Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}}}, part.members)
	assert.False(t, feed.of("pods")[2].listed.IsZero(), "the feed is told when the list was made, by the clock of the host")
	assert.Empty(t, rig.sink.all(), "nothing is written to the history, and no environment is named")
	assert.Empty(t, rig.sink.ensured)
	select {
	case open := <-rig.provider.opens:
		t.Fatalf("a session of %q was opened for a type that bears no key while recording is off", open.request.Target.Type)
	default:
	}
	observed, _ := rig.ingest.connection("p1", "conn-1").running()[0].observing()
	assert.Empty(t, observed, "a type that is followed for its keys alone is no history for the connection to read")

	// Recording is turned on: the same type is recorded, and its source writes to both.
	rig.settings.enabled.Store(true)
	rig.ingest.SettingsChanged()
	pods = rig.open(t, "pods")
	nodes := rig.open(t, "nodes")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "", keyedBody(map[string]string{"groups": groupA}), map[string]string{"app": "web"}))
	rig.waitFrames(t, "the pods are recorded", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })
	assert.Equal(t, []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}, keysOf(rig.sink.of("part", "pods"))["pod-1"])
	assert.Equal(t, map[string]string{"app": "web"}, rig.sink.of("part", "pods")[0].upserts[0].Labels, "a type that is recorded records its labels")
	require.Eventually(t, func() bool {
		kinds := feed.kinds("pods")
		return len(kinds) > 3 && slices.Equal(kinds[len(kinds)-3:], []string{"begin", "part", "end"})
	}, 10*time.Second, time.Millisecond, "and the feed goes on: the source that records lists again, and tells it as it tells the history")

	// Recording is turned off again: what was written ends as stopped, and the feed is told the type is followed no more only when the source ends.
	rig.settings.enabled.Store(false)
	rig.ingest.SettingsChanged()
	rig.waitFrames(t, "the reset", func(sink *ingestSink) bool { return len(sink.of("reset", "pods")) == 1 })
	assert.Equal(t, graphhistory.ResetStopped, rig.sink.of("reset", "pods")[0].reason)
}

func TestIngestKeysTheFeedAndTheHistoryAreToldTheSameFramesOfARecordedType(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	feed := new(recordingFeed)
	rig.ingest.SetKeyFeed(feed)
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"}}}, nil, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")

	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "", keyedBody(map[string]string{"groups": groupA}), nil))
	rig.waitFrames(t, "both listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })
	next := ingestObservation(pods, "pod-2", "uid-2", keyedBody(map[string]string{"groups": groupB}), nil)
	gone := sourceTestRecord(pods.request.Target, "pod-1", "").Reference
	sourceSend(pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
		{Kind: resourcev2.SourceChangeUpsert, Observation: &next}, {Kind: resourcev2.SourceChangeRemove, Reference: &gone},
	}}})
	rig.waitFrames(t, "the update", func(sink *ingestSink) bool { return len(sink.of("update", "pods")) == 1 })

	require.Eventually(t, func() bool { return len(feed.kinds("pods")) >= 4 }, 10*time.Second, time.Millisecond)
	assert.Equal(t, []string{"begin", "part", "end", "update"}, feed.kinds("pods")[:4])
	update := feed.of("pods")[3]
	assert.Equal(t, []graphextract.KeyMember{{Scope: "", Name: "pod-2", Incarnation: "uid-2", Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupB, Relationship: "uses"}}}}, update.members)
	assert.Equal(t, []graphextract.KeyGone{{Scope: "", Name: "pod-1"}}, update.gone)
	assert.True(t, feed.of("pods")[2].complete, "an exhaustive listing is complete for the feed as it is for the history")
	assert.Empty(t, feed.of("nodes"), "a type that declares no key tells the feed nothing")

	rig.ingest.connectionStopped("p1", "conn-1")
	require.Eventually(t, func() bool { return slices.Contains(feed.kinds("pods"), "forget") }, 10*time.Second, time.Millisecond, "a source that ends tells the feed")
}

func TestIngestKeysRulesAreSentWhenAConnectionPlansAndTakenBackWhenItStops(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"}}}, nil, nil)

	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted)
	rig.waitFrames(t, "listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })

	calls := rig.sink.ruleCalls()
	require.Len(t, calls, 1, "the rules are sent when the first connection plans")
	require.Len(t, calls[0], 1)
	assert.Equal(t, "uses aws.vpc.id", calls[0][0].Name)
	assert.Equal(t, graphhistory.JoinReference, calls[0][0].Join)

	rig.ingest.connectionStopped("p1", "conn-1")
	require.Eventually(t, func() bool { return len(rig.sink.ruleCalls()) == 2 }, 10*time.Second, time.Millisecond, "a connection that is not connected declares nothing: its rules go with it")
	assert.Empty(t, rig.sink.ruleCalls()[1], "no connection declares a reference: the history keeps no rule")
}

func TestIngestKeysRulesAreSentOnlyWhenTheSetIsNotTheOneInForce(t *testing.T) {
	sink := newIngestSink()
	catalog := newGraphKeyCatalog(sink, logging.NewNop())
	first, second := ingestConnectionKey{pluginID: "p1", connection: "conn-1"}, ingestConnectionKey{pluginID: "p1", connection: "conn-2"}
	uses := contributionOf(t, "p1", keysCatalog("p1", map[string][]link.KeyField{"widgets": {refers("uses", link.KindAWSVPCID)}}))
	more := contributionOf(t, "p1", keysCatalog("p1", map[string][]link.KeyField{"widgets": {refers("uses", link.KindAWSVPCID), refers("uses", link.KindAWSARN)}}))
	ctx := context.Background()

	catalog.send(ctx)
	assert.Empty(t, sink.ruleCalls(), "a host with no connection that declares a key never touches the rules a history keeps")

	catalog.set(first, &uses)
	catalog.send(ctx)
	require.Len(t, sink.ruleCalls(), 1)
	assert.Equal(t, []string{"uses aws.vpc.id"}, ruleNames(sink.ruleCalls()[0]))

	catalog.set(second, &uses)
	catalog.send(ctx)
	catalog.send(ctx)
	assert.Len(t, sink.ruleCalls(), 1, "a second connection that declares the same changes nothing, and tells no one")

	catalog.set(first, &more)
	catalog.send(ctx)
	require.Len(t, sink.ruleCalls(), 2, "a connection that declares more changes the set, and the set is sent")
	assert.Equal(t, []string{"uses aws.arn", "uses aws.vpc.id"}, ruleNames(sink.ruleCalls()[1]))

	catalog.drop(second)
	catalog.send(ctx)
	assert.Len(t, sink.ruleCalls(), 2, "the connection that is left declares what the set holds")

	catalog.drop(first)
	catalog.send(ctx)
	require.Len(t, sink.ruleCalls(), 3)
	assert.Empty(t, sink.ruleCalls()[2], "no connection declares a key: the history is given an empty set, and keeps no rule")
	catalog.send(ctx)
	assert.Len(t, sink.ruleCalls(), 3)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	catalog.set(first, &uses)
	catalog.send(cancelled)
	assert.Len(t, sink.ruleCalls(), 3, "a host that is shutting down tells the history nothing")
	assert.Empty(t, sink.violations())
}

func TestIngestKeysSendNoRuleToAHistoryWhileNoPluginDeclaresAKey(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	ingestBaselineOfBoth(t, rig)

	assert.Empty(t, rig.sink.ruleCalls(), "a host with no plugin that declares a key never touches the rules a history keeps")
}

func TestIngestKeysPlanIsTheSameForTheSameCatalogSoNoSourceStartsAgain(t *testing.T) {
	kinds := []link.KindSpec{ownKind("token")}
	catalog := resourcev2.Catalog{Revision: "r1", Provider: "p1", KeyKinds: kinds, Types: []resourcev2.ResourceType{ingestTestType("pods", "namespace"), ingestTestType("nodes")}}
	catalog.Types[0].Keys = []link.KeyField{{Kind: "p1.token", Path: "spec.token", Split: "", Relationship: ""}, {Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"}}
	declared := map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))}}
	planOf := func() ingestPlan {
		plan := planIngest(catalog, declared, maxGraphIngestTypes)
		keys, contribution, err := ingestKeysOf("p1", catalog, NewGraphKeyPolicy(nil, func(kind string) bool { return kind == "p1.token" }))
		require.NoError(t, err)
		plan.bearKeys(catalog, keys, contribution, maxGraphIngestTypes)
		return plan
	}

	first, second := planOf(), planOf()

	require.Len(t, first.types, 2)
	for i := range first.types {
		assert.True(t, reflect.DeepEqual(first.types[i], second.types[i]), "a plan holds data and no reader: a source goes on while its type is the one the plan describes")
	}
	pods := first.types[slices.IndexFunc(first.types, func(held ingestType) bool { return held.typ == "pods" })]
	assert.Equal(t, []string{"p1.token"}, pods.keys.sensitive, "the kinds the host stores as a hash are part of what a plan says")
	assert.Equal(t, kinds, pods.keys.kinds)
	assert.Equal(t, "p1", pods.keys.owner)
}

func TestIngestKeysPlanFollowsTheTypesThatBearKeysAfterTheRecordedOnesWithinTheLimit(t *testing.T) {
	catalog := resourcev2.Catalog{Revision: "r1", Provider: "p1", Types: []resourcev2.ResourceType{
		ingestTestType("pods", "namespace"), ingestTestType("nodes"), ingestTestType("gizmos"), ingestTestType("gadgets"), ingestTestType("widgets"),
	}}
	holding := []link.KeyField{{Kind: link.KindAWSVPCID, Path: "id", Split: "", Relationship: ""}}
	for i := range catalog.Types {
		catalog.Types[i].Keys = holding
	}
	declared := map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))}}

	plan := planIngest(catalog, declared, 4)
	keys, contribution, err := ingestKeysOf("p1", catalog, nil)
	require.NoError(t, err)
	plan.bearKeys(catalog, keys, contribution, 4)

	assert.Equal(t, []string{"nodes", "pods"}, ingestTypeTokens(plan), "the types that are recorded come first, and bear their keys")
	for _, recorded := range plan.types {
		assert.True(t, recorded.keys.declared())
		assert.True(t, recorded.recorded())
	}
	require.Len(t, plan.keyOnly, 2, "the types that bear keys and are not recorded fill the room that is left, by name")
	assert.Equal(t, "gadgets", plan.keyOnly[0].typ)
	assert.Equal(t, "gizmos", plan.keyOnly[1].typ)
	assert.False(t, plan.keyOnly[0].recorded())
	assert.Empty(t, plan.keyOnly[0].facts, "a type that is followed for its keys alone holds no label and no fact")
	assert.Equal(t, []ingestSkip{{typ: "widgets", state: GraphHistoryTypeOverLimit, keysOnly: true}}, plan.skipped, "a type that does not fit is left out, and the cut is reported as every other")

	indexing, recording := plan.running(true, true), plan.running(true, false)
	assert.Len(t, indexing.keyOnly, 2)
	assert.Empty(t, recording.keyOnly, "nothing takes the keys of a type that is not recorded while nothing is told of them")
	assert.Empty(t, recording.skipped, "and its cut is no cut of the recording")
	idle := plan.running(false, true)
	assert.Empty(t, idle.types, "a connection that does not record follows no recorded type as one")
	assert.Equal(t, []string{"gadgets", "gizmos", "nodes", "pods"}, func() []string {
		var tokens []string
		for _, t := range idle.keyOnly {
			tokens = append(tokens, t.typ)
		}
		return tokens
	}(), "the recorded types that bear keys are followed for them alone")
}

func TestIngestKeysPlanSaysWhyATypeThatBearsKeysIsNotFollowed(t *testing.T) {
	unscoped := ingestTestType("gizmos")
	unscoped.Environment = nil
	many := ingestTestType("gadgets")
	many.Capabilities = append(many.Capabilities, many.Capabilities[0])
	catalog := resourcev2.Catalog{Revision: "r1", Provider: "p1", Types: []resourcev2.ResourceType{unscoped, many, ingestTestType("widgets")}}
	holding := []link.KeyField{{Kind: link.KindAWSVPCID, Path: "id", Split: "", Relationship: ""}}
	for i := range catalog.Types {
		catalog.Types[i].Keys = holding
	}

	plan := planIngest(catalog, nil, maxGraphIngestTypes)
	keys, contribution, err := ingestKeysOf("p1", catalog, nil)
	require.NoError(t, err)
	plan.bearKeys(catalog, keys, contribution, maxGraphIngestTypes)

	assert.Equal(t, []ingestSkip{
		{typ: "gadgets", state: GraphHistoryTypeUnsupportedScope, keysOnly: true},
		{typ: "gizmos", state: GraphHistoryTypeNoEnvironment, keysOnly: true},
	}, plan.skipped, "a type that advertises several sources of updates, and one that has no identity that outlives the connection, are not followed, and say why")
	require.Len(t, plan.keyOnly, 1)
	assert.Equal(t, "widgets", plan.keyOnly[0].typ)
}

func TestIngestKeysContributionNamesWhatAPluginReferencesAndHoldsAndNothingElse(t *testing.T) {
	catalog := resourcev2.Catalog{Provider: "p1", Revision: "r1", KeyKinds: []link.KindSpec{ownKind("serial")}, Types: []resourcev2.ResourceType{
		{Type: "pods", Keys: []link.KeyField{{Kind: link.KindAWSVPCID, Path: "a", Split: ",", Relationship: "uses"}, {Kind: "p1.serial", Path: "b", Split: "", Relationship: ""}}},
		{Type: "nodes"},
	}, ConnectionKeys: []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: "0a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9"}}}

	keys, contribution, err := ingestKeysOf("p1", catalog, nil)

	require.NoError(t, err)
	assert.Equal(t, keyContribution{
		plugin: "p1",
		specs:  map[string]link.KindSpec{"p1.serial": ownKind("serial")},
		kinds: []keyKind{
			{name: link.KindAWSVPCID, cardinality: link.Exclusive, strength: link.Strong}, {name: link.KindK8sCluster, cardinality: link.Exclusive, strength: link.Strong},
			{name: "p1.serial", cardinality: link.Exclusive, strength: link.Strong},
		},
		references: []keyReference{{kind: link.KindAWSVPCID, relationship: "uses"}},
		holders:    []keyHolder{{name: "p1/", connection: true, kinds: []string{link.KindK8sCluster}}, {name: "p1/pods", connection: false, kinds: []string{"p1.serial"}}},
	}, contribution, "a contribution holds no value and no path")
	assert.Len(t, keys, 1)
	assert.NotContains(t, fmt.Sprintf("%v", contribution), "0a1b2c3d", "no value of a connection key is in it")

	none, noContribution, err := ingestKeysOf("p1", resourcev2.Catalog{Provider: "p1", Types: []resourcev2.ResourceType{{Type: "pods"}}}, nil)
	require.NoError(t, err)
	assert.Nil(t, none)
	assert.True(t, noContribution.empty(), "a catalog that declares no key adds nothing")
}
