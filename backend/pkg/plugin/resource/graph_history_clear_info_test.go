package resource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// What Info says of a connection while a history it records into is being cleared: it says that it is cleared only when it has no history to read.

func TestAConnectionWithTwoHistoriesOfWhichAnotherConnectionClearsOneIsReadFromTheOtherAndIsNotSaidToBeCleared(t *testing.T) {
	rig := ingestDetailsRig(t)
	details := rig.ingest.details
	key := ingestConnectionKey{pluginID: "p1", connection: "conn-1"}
	held := rig.ingest.newConnection(key)
	held.mu.Lock()
	held.plan = ingestPlan{revision: "", types: []ingestType{{typ: "pods"}, {typ: "nodes"}}, skipped: nil, unrecorded: nil, names: nil}
	held.handles = map[string]graphhistory.Environment{"pods": "env-1", "nodes": "env-2"}
	held.mu.Unlock()
	rig.ingest.mu.Lock()
	rig.ingest.connections[key] = held
	rig.ingest.mu.Unlock()
	// conn-1 records the pods into env-1 and the nodes into env-2. conn-2 shares env-1, and conn-3 shares env-2.
	recordsInto(details, "p1", "conn-1", "env-1", GraphHistoryDetailsRecorded, "pods")
	recordsInto(details, "p1", "conn-1", "env-2", GraphHistoryDetailsRecorded, "nodes")
	recordsInto(details, "p1", "conn-2", "env-1", GraphHistoryDetailsRecorded, "pods")
	recordsInto(details, "p1", "conn-3", "env-2", GraphHistoryDetailsRecorded, "nodes")

	require.NoError(t, details.claimClear("p1", "conn-2", coversOf("p1/conn-1"), detailsAt(0)))

	one := rig.ingest.recording("p1", "conn-1")
	assert.True(t, one.Environment, "it has a history that is open, and a page reads it")
	assert.False(t, one.Clearing, "so it is not said to be cleared: a page would read nothing from it for as long as the clearing of the other history lasts, which a paused one never ends")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(0)), one.Cleared, "and the instant of the choice is told as it always was, for a page to drop what it holds of the history")

	require.NoError(t, details.claimClear("p1", "conn-3", coversOf("p1/conn-1"), detailsAt(1)))

	both := rig.ingest.recording("p1", "conn-1")
	assert.False(t, both.Environment, "the control: with both of its histories being cleared it has none to read")
	assert.True(t, both.Clearing, "and is said to be cleared, not to be starting")
}
