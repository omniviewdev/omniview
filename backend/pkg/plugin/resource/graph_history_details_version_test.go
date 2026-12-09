package resource

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// The file of the record has a version. The host reads the one before the current and writes the current one the next time it saves.

// versionOneFile is the file as a host wrote it before it kept clearings: the same document, of version 1, with none of what clearings added.
func versionOneFile(t *testing.T, record *GraphHistoryDetailsRecord) []byte {
	t.Helper()
	record.mu.Lock()
	document := record.documentLocked()
	record.mu.Unlock()
	raw, err := json.Marshal(document)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	for _, added := range []string{"clears", "histories", "overflowed", "unreadableAt", "removed"} {
		delete(fields, added)
	}
	fields["version"] = json.RawMessage("1")
	earlier, err := json.Marshal(fields)
	require.NoError(t, err)
	return earlier
}

// versionTwoFile is the file as a host wrote it before it kept removed connections: the same document, of version 2, with none of them.
func versionTwoFile(t *testing.T, record *GraphHistoryDetailsRecord) []byte {
	t.Helper()
	record.mu.Lock()
	document := record.documentLocked()
	record.mu.Unlock()
	raw, err := json.Marshal(document)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	delete(fields, "removed")
	fields["version"] = json.RawMessage("2")
	earlier, err := json.Marshal(fields)
	require.NoError(t, err)
	return earlier
}

func versionOnDisk(t *testing.T, root *appstate.ScopedRoot) int {
	t.Helper()
	raw, err := root.ReadFile(graphHistoryDetailsFile)
	require.NoError(t, err)
	var document struct {
		Version int `json:"version"`
	}
	require.NoError(t, json.Unmarshal(raw, &document))
	return document.Version
}

func TestAFileOfTheEarlierVersionIsReadAndTheNextWriteIsOfTheCurrentOne(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(-30))
	record.compacted(detailsAt(-20))
	require.NoError(t, root.WriteFile(graphHistoryDetailsFile, versionOneFile(t, record), graphHistoryDetailsMode))
	require.Equal(t, graphHistoryDetailsVersionEarlier, versionOnDisk(t, root))

	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())

	assert.Equal(t, 1, detailsEntryCount(reopened), "the entries of the earlier version are read")
	require.NotNil(t, reopened.olderOf("acme", "east", "secrets"), "and the question about older details with them")
	assert.Empty(t, reopened.clearListing(), "it knows of no clearing and no history a connection recorded into: the earlier version kept none")
	assert.Equal(t, []string{graphHistoryDetailsFile}, detailsFileNames(t, root), "and the file is not set aside")
	assert.Equal(t, graphHistoryDetailsVersionEarlier, versionOnDisk(t, root), "it is not rewritten until the host has something to write")

	recordsInto(reopened, "acme", "west", "env-1", GraphHistoryDetailsRecorded, "secrets")

	assert.Equal(t, graphHistoryDetailsVersion, versionOnDisk(t, root), "the next write is of the current version")
	again := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	assert.Equal(t, 2, detailsEntryCount(again))
	assert.NotNil(t, again.olderOf("acme", "east", "secrets"), "and nothing of what the earlier version held was lost by it")
	assert.Empty(t, again.unreadableSince(), "a file of the earlier version that was read is no record that was lost")
}

func TestAFileOfTheVersionBeforeRemovedConnectionsIsReadWithItsClearingsAndHistoriesAndTheNextWriteIsOfTheCurrentOne(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	require.NoError(t, root.WriteFile(graphHistoryDetailsFile, versionTwoFile(t, record), graphHistoryDetailsMode))
	require.Equal(t, graphHistoryDetailsVersionClears, versionOnDisk(t, root))

	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())

	assert.True(t, reopened.clearingIn("env-1"), "the clearing of the earlier version is read: a clearing that was under way is not lost by the new host")
	assert.Equal(t, []graphhistory.Environment{"env-1"}, historiesKnown(reopened, "acme", "east"), "and the histories a connection recorded into")
	assert.Equal(t, []string{graphHistoryDetailsFile}, detailsFileNames(t, root), "and the file is not set aside")
	assert.Empty(t, reopened.unreadableSince())

	reopened.forget("acme", "east", "East cluster", detailsAt(1))

	assert.Equal(t, graphHistoryDetailsVersion, versionOnDisk(t, root), "the next write is of the current version")
	assert.True(t, clearOfConnection(NewGraphHistoryDetailsRecord(root, logging.NewNop()), "acme", "east").Gone, "which keeps what the earlier version could not")
}

func TestARecordThatCannotBeReadIsMovedAsideAndTheNewOneSaysWhenItWasFoundAndKeepsSaying(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	require.NoError(t, root.WriteFile(graphHistoryDetailsFile, []byte(`{"version":1,`), graphHistoryDetailsMode))
	before := time.Now()

	record := NewGraphHistoryDetailsRecord(root, logging.NewNop())

	lost := record.unreadableSince()
	require.NotEmpty(t, lost)
	when, err := lost.Time()
	require.NoError(t, err)
	assert.WithinDuration(t, before, when, 10*time.Second, "it is when the host found the file unreadable")
	require.Len(t, detailsMovedAside(t, root), 1)
	assert.Equal(t, graphHistoryDetailsVersion, versionOnDisk(t, root), "the new record is on disk, with the mark")
	assert.False(t, record.clearingIn("env-1"), "no history is held closed on the chance that it was being cleared: reads are not blocked")
	assert.Empty(t, record.clearListing())

	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	assert.Equal(t, lost, reopened.unreadableSince(), "a restart keeps it: it is the instant the host found out, and not the instant it started")
	clean, _ := newDetails(t)
	assert.Empty(t, clean.unreadableSince(), "the control: a record that was read says nothing")
	assert.Len(t, detailsMovedAside(t, root), 1, "and the file that was moved aside once is not moved aside again")
}

func TestAFileThatIsOfAVersionTheHostDoesNotReadOrHoldsWhatItsVersionCouldNotIsMovedAside(t *testing.T) {
	for name, build := range map[string]func(*detailsDocument){
		"a later version":                  func(d *detailsDocument) { d.Version = graphHistoryDetailsVersion + 1 },
		"a version before the earlier one": func(d *detailsDocument) { d.Version = 0 },
		"the earlier version with a clearing": func(d *detailsDocument) {
			d.Version, d.Clears = 1, []detailsClear{{Environment: "env-1", State: GraphHistoryClearing, Decided: "1700000000000000"}}
		},
		"the earlier version with a history": func(d *detailsDocument) {
			d.Version, d.Histories = 1, []detailsHistory{{Plugin: "acme", Connection: "east", Environment: "env-1"}}
		},
		"the earlier version with an overflow":                    func(d *detailsDocument) { d.Version, d.Overflowed = 1, []graphhistory.Environment{"env-1"} },
		"the earlier version with an instant the record was lost": func(d *detailsDocument) { d.Version, d.UnreadableAt = 1, "1700000000000000" },
		"the version before removed connections with a removed connection": func(d *detailsDocument) {
			d.Version, d.Removed = graphHistoryDetailsVersionClears, []detailsRemoved{{Plugin: "acme", Connection: "east", Name: "East", At: "1700000000000000"}}
		},
		"the earlier version with a removed connection": func(d *detailsDocument) {
			d.Version, d.Removed = graphHistoryDetailsVersionEarlier, []detailsRemoved{{Plugin: "acme", Connection: "east", Name: "East", At: "1700000000000000"}}
		},
		"a removed connection whose name is longer than a name may be": func(d *detailsDocument) {
			d.Removed = []detailsRemoved{{Plugin: "acme", Connection: "east", Name: strings.Repeat("n", graphhistory.MaxNameBytes+1), At: "1700000000000000"}}
		},
		"a removed connection that is listed twice": func(d *detailsDocument) {
			one := detailsRemoved{Plugin: "acme", Connection: "east", Name: "East", At: "1700000000000000"}
			d.Removed = []detailsRemoved{one, one}
		},
		"a removed connection with no instant": func(d *detailsDocument) {
			d.Removed = []detailsRemoved{{Plugin: "acme", Connection: "east", Name: "East", At: ""}}
		},
	} {
		record, root := newDetails(t)
		recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
		record.mu.Lock()
		document := record.documentLocked()
		record.mu.Unlock()
		build(&document)
		raw, err := json.Marshal(document)
		require.NoError(t, err)
		require.NoError(t, root.WriteFile(graphHistoryDetailsFile, raw, graphHistoryDetailsMode))

		reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())

		assert.Zero(t, detailsEntryCount(reopened), name+": the record is not read, and the host starts without one")
		assert.Len(t, detailsMovedAside(t, root), 1, name+": the file is moved aside, never copied")
	}
}
