package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func boundedSourceViewFixture(t *testing.T, bodyBytes, count int) *sourceView {
	t.Helper()
	ctrl, _, _, target := sourceTestFixture(t)
	representation := canonicalTestRepresentation()
	s := &sourceSession{
		coordinator:      ctrl.sources,
		pluginGeneration: &pluginState{generationID: "generation"},
		target:           target.Target,
		ctx:              context.WithValue(context.Background(), sourceBindingKey{}, sourceBinding{Representation: representation}),
		hasSnapshot:      true,
		members:          make(map[string]sourceMember),
	}
	for i := range count {
		r := sourceTestRecord(target.Target, fmt.Sprint(i), "")
		r.Representation = representation
		if bodyBytes != 0 {
			r.Body.Map["large"] = resourcev2.Value{Kind: "string", String: strings.Repeat("x", bodyBytes)}
		}
		member, _, err := makeTestSourceMember(resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(r)}, defaultSourceStagingBytes)
		require.NoError(t, err)
		s.members[fmt.Sprint(i)] = member
	}
	// The owner reads the session through the view, so the host is asked about it when the view retries; and these tests drive the view directly, as the critical section
	// of a session that the host admitted its owner in would.
	reader := &sourceInterest{owner: "owner", ctx: invocation.HostContext(context.Background())}
	s.addOwnerLocked(reader)
	s.addViewLocked(reader)
	s.ticket.admitted.add("owner")
	return newSourceView(s, "view", "owner", "target")
}

func TestSourceViewSnapshotByteChunksAndSequence(t *testing.T) {
	v := boundedSourceViewFixture(t, 1<<20, 8)
	v.syncLocked("")
	require.True(t, v.synced)
	require.Greater(t, len(v.snapshotChunks), 1)
	require.Len(t, v.snapshot, 8)
	start := 0
	for i, chunk := range v.snapshotChunks {
		end := chunk.end
		records := make([]viewdata.ViewRecord, 0, end-start)
		item := queuedSourceViewEvent{generation: v.snapshotGeneration, target: v.snapshotTarget, projection: v.projection}
		for _, member := range v.snapshot[start:end] {
			observation, err := materializeSourceMember(member)
			require.NoError(t, err)
			r := observation.Record
			record, err := item.viewRecord(v.owner, v.targetID, member, resourcev2.Record{Reference: r.Reference, Body: r.Body, Representation: v.snapshotBinding, Coverage: r.Coverage, SourceRevision: r.SourceRevision})
			require.NoError(t, err)
			records = append(records, record)
		}
		event := viewdata.Event{ViewID: v.id, ViewGeneration: v.generation, Sequence: strconv.Itoa(i + 1), Kind: "snapshot", Records: records}
		encoded, err := json.Marshal(event)
		require.NoError(t, err)
		require.LessOrEqual(t, len(encoded), viewdata.BatchBytes)
		for _, record := range event.Records {
			require.Len(t, viewdatatest.Exact(record.Record).Map["large"].String, 1<<20)
		}
		start = end
	}
	require.Equal(t, len(v.snapshot), start)
	endSequence := len(v.snapshotChunks) + 1
	v.statusLocked()
	require.Len(t, v.queue, 1)
	require.Equal(t, fmt.Sprint(endSequence+1), v.queue[0].event.Sequence)
	require.Equal(t, v.generation, v.queue[0].event.ViewGeneration)
}

// A chunk is charged for the largest of its records and for the bytes of all of them, and ends before the record that would take it over the window's scratch.
func TestSourceViewSnapshotTransientChunkBoundary(t *testing.T) {
	arrayCost := 256 + 2*(int(unsafe.Sizeof(sourceMember{}))+32)
	budget := maxSourceTransientBytes - arrayCost
	chunksOf := func(t *testing.T, decode int) (*sourceView, []sourceSnapshotChunk) {
		v := boundedSourceViewFixture(t, 0, 2)
		t.Cleanup(v.close)
		for key, member := range v.session.members {
			member.transient = decode
			v.session.members[key] = member
		}
		v.syncLocked("")
		require.True(t, v.synced)
		require.Equal(t, arrayCost, v.snapshotArrayBytes)
		return v, v.snapshotChunks
	}
	_, both := chunksOf(t, 1<<20)
	require.Len(t, both, 1)
	require.Equal(t, 1<<20+deliveryCopies*both[0].bytes, both[0].transient)
	for extra, ends := range [][]int{{2}, {1, 2}} {
		t.Run(fmt.Sprintf("over-by-%d", extra), func(t *testing.T) {
			v, chunks := chunksOf(t, budget-deliveryCopies*both[0].bytes+extra)
			got := make([]int, len(chunks))
			for i, chunk := range chunks {
				got[i] = chunk.end
				require.LessOrEqual(t, chunk.transient, budget)
				require.True(t, v.transientLedger.reserve(chunk.transient))
				v.transientLedger.release(chunk.transient)
			}
			require.Equal(t, ends, got)
		})
	}
}

func TestSourceViewSnapshotSingleRecordExceedsTransientBudget(t *testing.T) {
	for _, action := range []string{"close", "retry", "access loss"} {
		t.Run(action, func(t *testing.T) {
			v := boundedSourceViewFixture(t, 0, 1)
			t.Cleanup(v.close)
			emitter := newRecordingEmitter()
			v.ctrl.emitter = emitter
			tellViewsTo(v.session.coordinator, emitter)
			s := v.session
			s.mode = resourcev2.SourceModeSnapshotAndUpdates
			s.status = viewdata.HostSourceStatus{State: sourceStateFollowing, Mode: s.mode}
			arrayCost := 256 + int(unsafe.Sizeof(sourceMember{})) + 32
			member := s.members["0"]
			oversized := member
			oversized.transient = maxSourceTransientBytes - arrayCost + 1
			s.members["0"] = oversized

			v.syncLocked("")
			require.False(t, v.synced)
			require.Empty(t, v.snapshot)
			require.Zero(t, v.snapshotArrayBytes)
			wantCode := "RESOURCE_LIMIT"
			switch action {
			case "close":
				v.close()
			case "retry":
				s.members["0"] = member
				v.syncLocked("resync")
			case "access loss":
				wantCode = errorCodeForbidden
				member.release()
				s.members = nil
				s.status = viewdata.HostSourceStatus{
					State: sourceStateFailed, Mode: s.mode, Count: resourcev2.Count{Kind: sourceCountUnknown},
					Error: &resourcev2.ResourceOperationError{Code: wantCode, Message: "Source access was lost."},
				}
				v.syncLocked("")
			}

			const topic = "view"
			go v.emitLoop()
			end := waitSourceView(t, emitter, topic, func(event viewdata.Event) bool {
				return event.Kind == "snapshotEnd" || event.Reset != nil && event.Reset.Reason == "closed"
			})
			if action == "close" {
				require.Equal(t, "reset", end.Kind)
				require.Equal(t, "closed", end.Reset.Reason)
				require.Equal(t, "2", end.Sequence)
				require.Nil(t, end.Status, "a local failure is not a denial and must not survive closure")
				require.Zero(t, sourceViewEventCount(emitter, topic, "snapshotEnd"))
				return
			}
			require.Equal(t, "snapshotEnd", end.Kind)
			require.Equal(t, "1", end.Sequence)
			require.Empty(t, end.Records)
			require.NotNil(t, end.Status)
			require.Equal(t, sourceStateFailed, end.Status.State)
			require.Equal(t, sourceCountUnknown, end.Status.Count.Kind)
			require.NotNil(t, end.Status.Error)
			require.Equal(t, wantCode, end.Status.Error.Code)

			payload, err := json.Marshal(end)
			require.NoError(t, err)
			var boundary struct {
				ViewSyncFailed bool `json:"viewSyncFailed"`
			}
			require.NoError(t, json.Unmarshal(payload, &boundary))
			require.Equal(t, action != "access loss", boundary.ViewSyncFailed)

			if action == "retry" {
				recovered := waitSourceView(t, emitter, topic, func(event viewdata.Event) bool {
					return event.Kind == "snapshotEnd" && event.ViewGeneration != end.ViewGeneration
				})
				require.NotNil(t, recovered.Status)
				require.Equal(t, sourceStateFollowing, recovered.Status.State)
				require.False(t, recovered.ViewSyncFailed)
			}
		})
	}
}

func TestSourceViewOversizedSnapshotDoesNotResync(t *testing.T) {
	v := boundedSourceViewFixture(t, 6<<20, 1)
	v.syncLocked("")
	require.False(t, v.synced)
	require.NotNil(t, v.snapshotStatus)
	require.Equal(t, "failed", v.snapshotStatus.State)
	require.Equal(t, "RESOURCE_LIMIT", v.snapshotStatus.Error.Code)
	require.Empty(t, v.snapshot)
	generation := v.generation
	v.changesLocked(nil, nil)
	require.Equal(t, generation, v.generation)
	require.Empty(t, v.queue)
}

func TestSourceViewChangesOverflowResnapshots(t *testing.T) {
	v := boundedSourceViewFixture(t, 0, 1)
	v.syncLocked("")
	oldGeneration := v.generation
	observation, err := materializeSourceMember(v.session.members["0"])
	require.NoError(t, err)
	record := fullTestSourceRecord(observation.Record)
	record.Body = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"large": {Kind: "string", String: strings.Repeat("x", 96<<10)}}}
	member, _, err := makeTestSourceMember(resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}, defaultSourceStagingBytes)
	require.NoError(t, err)
	members := make([]sourceMember, 64)
	for i := range members {
		members[i] = member
	}
	v.changesLocked(members, nil)
	require.NotEqual(t, oldGeneration, v.generation)
	require.True(t, v.synced)
	require.NotNil(t, v.control)
	require.Equal(t, "overflow", v.control.Reset.Reason)
	require.Empty(t, v.queue)
	require.Len(t, v.snapshot, 1)
}

// A batch of changes that one event cannot hold is told in several, in order. It says nothing about how fast the reader is, so it is no overflow.
func TestSourceViewChangesLargerThanABatchAreSplit(t *testing.T) {
	v := boundedSourceViewFixture(t, 0, 1)
	defer v.close()
	v.syncLocked("")
	observation, err := materializeSourceMember(v.session.members["0"])
	require.NoError(t, err)
	record := fullTestSourceRecord(observation.Record)
	gone := record.Reference
	record.Body = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"large": {Kind: "string", String: strings.Repeat("x", 96<<10)}}}
	members, want := make([]sourceMember, 20), []string(nil)
	for i := range members {
		record.Reference.Address.ID = fmt.Sprintf("pod-%02d", i)
		member, _, memberErr := makeTestSourceMember(resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}, defaultSourceStagingBytes)
		require.NoError(t, memberErr)
		members[i], want = member, append(want, record.Reference.Address.ID)
	}
	generation := v.generation
	v.changesLocked(members, []resourcev2.ResourceReference{gone})
	require.Nil(t, v.control)
	require.Equal(t, generation, v.generation)
	require.Greater(t, len(v.queue), 1)
	var told []string
	for i, queued := range v.queue {
		require.LessOrEqual(t, queued.bytes, viewdata.BatchBytes)
		event, materializeErr := queued.materialize(v.ctrl, v.session.pluginID, v.owner, v.targetID)
		require.NoError(t, materializeErr)
		require.Equal(t, i == 0, len(event.Removes) == 1, "the removal goes with the first event")
		for _, upsert := range event.Upserts {
			told = append(told, upsert.Record.Reference.Address.ID)
		}
	}
	require.Equal(t, want, told)
}

func TestSourceViewChangesDeferBodiesUntilDelivery(t *testing.T) {
	v := boundedSourceViewFixture(t, 32<<10, 1)
	defer v.close()
	v.syncLocked("")
	require.True(t, v.synced)
	observation, err := materializeSourceMember(v.session.members["0"])
	require.NoError(t, err)
	record := fullTestSourceRecord(observation.Record)
	members := make([]sourceMember, 16)
	for i := range members {
		record.Reference.Address.ID = fmt.Sprintf("pod-%d", i)
		member, _, err := makeTestSourceMember(resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}, defaultSourceStagingBytes)
		require.NoError(t, err)
		members[i] = member
	}
	v.changesLocked(members, nil)
	require.True(t, v.synced)
	require.Nil(t, v.control)
	require.Len(t, v.queue, 1)
	require.Empty(t, v.queue[0].event.Upserts, "the locked queue stores only immutable member handles")
	require.Len(t, v.queue[0].members, len(members))
	event, err := v.queue[0].materialize(v.ctrl, v.session.pluginID, v.owner, v.targetID)
	require.NoError(t, err)
	require.Len(t, event.Upserts, len(members))
	for _, upsert := range event.Upserts {
		require.Equal(t, record.Body, viewdatatest.Exact(upsert.Record))
		require.Equal(t, record.Representation, upsert.Record.Representation)
	}
}

func TestSourceViewSizeIncludesTaggedNestedValues(t *testing.T) {
	value := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"escaped\nkey": {Kind: "list", List: []resourcev2.Value{
			{Kind: "string", String: strings.Repeat("\x00\"\\<", 4096)},
			{Kind: "map", Map: map[string]resourcev2.Value{
				"nested": {Kind: "string", String: strings.Repeat("\n", 4096)},
			}},
		}},
	}}
	size, ok := sourceViewSize(value, sourceViewQueueBytes)
	require.True(t, ok)
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	require.GreaterOrEqual(t, size, len(encoded))

	value.Map["large"] = resourcev2.Value{Kind: "string", String: strings.Repeat("\x00", sourceViewQueueBytes/6)}
	_, ok = sourceViewSize(value, sourceViewQueueBytes)
	require.False(t, ok)
}

func TestTheSizeCountedForABodyIsNeverLessThanTheBodyAndItsKinds(t *testing.T) {
	list := make([]resourcev2.Value, 0, 1000)
	names := make(map[string]resourcev2.Value, 1000)
	for i := range 1000 {
		list = append(list, resourcev2.Value{Kind: "uint64", Uint: strconv.Itoa(i)})
		names[fmt.Sprintf("<%d>\u2028\"&\n", i)] = resourcev2.Value{Kind: "int64", Int: "-9223372036854775808"}
	}
	body := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"list": {Kind: "list", List: list}, "names": {Kind: "map", Map: names},
		"at":     {Kind: "timestamp", Timestamp: "9999-12-31T23:59:59.999999999Z"},
		"whole":  {Kind: "double", Double: -math.MaxFloat64},
		"small":  {Kind: "double", Double: -math.SmallestNonzeroFloat64},
		"hidden": {Kind: "uint64", Uint: "7"},
	}}
	wire, err := resourcev2.ToProtoValue(body)
	require.NoError(t, err)
	packed, err := proto.Marshal(wire)
	require.NoError(t, err)
	for _, pointers := range [][]string{nil, {"/list", "/names", "/at", "/whole", "/small"}, {"/list/999"}, {"/list/*"}, {"/at"}} {
		mask := sourceFields(viewdata.Projection{Fields: pointers})
		cut, decodeErr := decodeSourceBody(sourceMember{body: packed}, mask)
		require.NoError(t, decodeErr)
		plain, plainErr := viewdata.NewPlainRecord(resourcev2.Record{Body: cut})
		require.NoError(t, plainErr)
		if pointers != nil {
			require.NotContains(t, string(plain.Body)+string(plain.BodyKinds), "hidden", "a member that a reader does not name is in neither")
		}
		told, sizeErr := sourceJSONSize([]json.RawMessage{plain.Body, plain.BodyKinds})
		require.NoError(t, sizeErr)
		bound, ok := mask.projectedBound(packed, 0)
		require.True(t, ok)
		require.GreaterOrEqual(t, bound, told, pointers)
	}
}

func TestSourceViewDepth64SnapshotAndChanges(t *testing.T) {
	v := boundedSourceViewFixture(t, 0, 1)
	observation, err := materializeSourceMember(v.session.members["0"])
	require.NoError(t, err)
	observation.Record.Body = nestedAccountingValue(resourcev2.MaxValueDepth)
	member, _, err := makeTestSourceMember(observation, defaultSourceStagingBytes)
	require.NoError(t, err)
	v.session.members["0"] = member
	require.NoError(t, resourcev2.ValidateValue(observation.Record.Body))

	v.syncLocked("")
	require.True(t, v.synced)
	require.Len(t, v.snapshot, 1)
	require.Len(t, v.snapshotChunks, 1)
	generation := v.generation

	v.changesLocked([]sourceMember{member}, nil)
	require.True(t, v.synced)
	require.Equal(t, generation, v.generation)
	require.Nil(t, v.control)
	require.Len(t, v.queue, 1)
	event, err := v.queue[0].materialize(v.ctrl, v.session.pluginID, v.owner, v.targetID)
	require.NoError(t, err)
	require.Len(t, event.Upserts, 1)
	size, ok := sourceViewSize(event, sourceViewQueueBytes)
	require.True(t, ok)
	encoded, err := json.Marshal(event)
	require.NoError(t, err)
	require.GreaterOrEqual(t, size, len(encoded))
}

func TestSourceViewSizeRejectsRecursiveValues(t *testing.T) {
	value := map[string]any{}
	value["self"] = value
	_, ok := sourceViewSize(value, sourceViewQueueBytes)
	require.False(t, ok)
}

func TestAViewThatAsksIsToldNoFieldThatMayBeSecret(t *testing.T) {
	v := boundedSourceViewFixture(t, 32<<10, 1)
	defer v.close()
	v.syncLocked("")
	observation, err := materializeSourceMember(v.session.members["0"])
	require.NoError(t, err)
	record := fullTestSourceRecord(observation.Record)
	record.Body.Map["name"] = resourcev2.Value{Kind: "string", String: "DB_PASSWORD"}
	record.Body.Map["value"] = resourcev2.Value{Kind: "string", String: "hunter2"}
	member, _, err := makeTestSourceMember(resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}, defaultSourceStagingBytes)
	require.NoError(t, err)
	v.changesLocked([]sourceMember{member}, nil)
	require.Len(t, v.queue, 1)
	queued := v.queue[0]
	queued.projection = viewdata.Projection{Fields: []string{"/value"}, NoBody: true, Conceal: true}
	queued.fields = sourceFields(queued.projection)
	event, err := queued.materialize(v.ctrl, v.session.pluginID, v.owner, v.targetID)
	require.NoError(t, err)
	require.Len(t, event.Upserts, 1)
	require.Equal(t, []string{"/value"}, event.Upserts[0].Covered)
	encoded, err := json.Marshal(event.Upserts[0].Record.Body)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "hunter2")
	require.NotContains(t, string(encoded), "DB_PASSWORD", "what the value was judged by is not told either")
}
