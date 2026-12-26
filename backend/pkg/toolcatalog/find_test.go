package toolcatalog

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// usedOn is the access of a caller that is told of every connection and may use an entry on these only.
func usedOn(connections ...string) Access {
	access := open()
	access.Runs = func(_ *Entry, connection string) bool { return slices.Contains(connections, connection) }
	return access
}

// A connection that a policy refuses an entry on (writes off there, reads on) is not one of the entry's.
func TestAConnectionThatAnEntryDoesNotRunOnIsNotOfTheEntry(t *testing.T) {
	snapshot := snapshotOf(widget("a", "fixture-plugin", sdkaction.EffectRead, "c1", "c2"))
	result, err := Search(snapshot, usedOn("c1"), Query{Text: "widget"})
	require.NoError(t, err)
	require.Len(t, result.Rows, 1)
	assert.Equal(t, []string{"c1"}, result.Rows[0].Connections)
	assert.Equal(t, 1, result.Rows[0].ConnectionCount)
	assert.False(t, result.Rows[0].NeedsConnection)
	result, err = Search(snapshot, usedOn("c1"), Query{Text: "conn:c2"})
	require.NoError(t, err)
	assert.Zero(t, result.Total)
	found, ok := Find(snapshot, usedOn("c1"), "a")
	require.True(t, ok)
	assert.Equal(t, "a", found.Entry.ID)
	assert.Equal(t, []string{"c1"}, found.Connections)
}

func TestAnEntryThatRunsNowhereIsUnseen(t *testing.T) {
	connected := widget("a", "fixture-plugin", sdkaction.EffectRead, "c1")
	offline := widget("b", "fixture-plugin", sdkaction.EffectRead)
	offline.offline = []string{"c2"}
	snapshot := snapshotOf(connected, offline)
	for name, one := range map[string]struct {
		access Access
		want   []string
	}{
		"everywhere": {open(), []string{"a", "b"}},
		"nowhere":    {usedOn(), []string{}},
		"connected":  {usedOn("c1"), []string{"a"}},
		"offline":    {usedOn("c2"), []string{"b"}},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := Search(snapshot, one.access, Query{Text: "widget"})
			require.NoError(t, err)
			assert.ElementsMatch(t, one.want, rowIDs(result))
			assert.Equal(t, len(one.want), result.Total)
			overview, err := Search(snapshot, one.access, Query{})
			require.NoError(t, err)
			assert.Equal(t, len(one.want), overview.Overview.Effects[sdkaction.EffectRead])
			for _, id := range []string{"a", "b"} {
				_, ok := Find(snapshot, one.access, id)
				assert.Equal(t, slices.Contains(one.want, id), ok, id)
			}
		})
	}
}

// What is missing of a connection is said to who may be told of it, whether an entry runs there or not.
func TestGapsAreOfTheConnectionsTheCallerIsToldOf(t *testing.T) {
	snapshot := snapshotOf(widget("a", "fixture-plugin", sdkaction.EffectRead, "c1", "c2"))
	snapshot.Gaps = map[Gap]Missing{{Plugin: "fixture-plugin", Connection: "c2"}: MissingEntries}
	result, err := Search(snapshot, usedOn("c1"), Query{Text: "widget"})
	require.NoError(t, err)
	assert.False(t, result.Complete)
	untold := usedOn("c1")
	untold.Connection = func(_, _, connection string) bool { return connection != "c2" }
	result, err = Search(snapshot, untold, Query{Text: "widget"})
	require.NoError(t, err)
	assert.True(t, result.Complete)
}

// A row says that actions are unlisted only to a caller that may use an action of its type there: to any other, the type
// answers as one that has none.
func TestActionsUnlistedIsOfActionsTheCallerMayUse(t *testing.T) {
	row := widget("a", "fixture-plugin", sdkaction.EffectRead, "c1")
	snapshot := snapshotOf(row)
	snapshot.Gaps = map[Gap]Missing{{Plugin: "fixture-plugin", Connection: "c1", Type: "t:apps/widgets"}: MissingActions}
	action := func(e *Entry) bool {
		return e.Lane == LaneAction && e.Plugin == "fixture-plugin" && e.Resource != nil && e.Resource.Type == "t:apps/widgets"
	}
	actionsOff, actionsHidden := open(), open()
	actionsOff.Runs = func(e *Entry, _ string) bool { return !action(e) }
	actionsHidden.Entry = func(e *Entry) bool { return !action(e) }
	// A rule that blocks by policy key blocks the actions that are not there as it blocks those that are.
	keyBlocked := open()
	keyBlocked.Entry = func(e *Entry) bool { return e.PolicyKey != "fixture-plugin/resource/action" }
	for name, one := range map[string]struct {
		access Access
		want   bool
	}{
		"allowed": {open(), true}, "refused on the connection": {actionsOff, false}, "no such tool": {actionsHidden, false},
		"its key is blocked": {keyBlocked, false},
	} {
		result, err := Search(snapshot, one.access, Query{Text: "widget"})
		require.NoError(t, err)
		require.Len(t, result.Rows, 1, name)
		assert.Equal(t, one.want, result.Rows[0].ActionsUnlisted, name)
	}
}

func TestALaneThatIsNotKnownIsUnseen(t *testing.T) {
	entry := widget("a", "fixture-plugin", sdkaction.EffectRead, "c1")
	entry.Lane = "other"
	snapshot := snapshotOf(entry)
	result, err := Search(snapshot, open(), Query{Text: "widget"})
	require.NoError(t, err)
	assert.Zero(t, result.Total)
	_, ok := Find(snapshot, open(), "a")
	assert.False(t, ok)
}

// A limit that is written down: ids are made of what every connection declares, a blocked one too. Where one declares an
// action otherwise, the allowed entry's id takes its digest, and loses it when that connection is gone: an id that was found
// is then a miss, as an unknown one is, and a caller searches again.
func TestTheIDOfAnEntryMovesWithADeclarationThatTheCallerIsNotToldOf(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
	other := resourceAction("check")
	other.Description = "Checks another way."
	source.typeActions["fixture-plugin/c2/widgets"] = []sdkaction.Descriptor{other}
	b := newBuilder(t, source)
	release := held(t, b)
	defer release()
	access := only("c1")
	check := func() []string {
		result, err := Search(b.Snapshot(), access, Query{Text: "check"})
		require.NoError(t, err)
		return rowIDs(result)
	}

	before := check()
	require.Len(t, before, 1)
	assert.True(t, strings.HasPrefix(before[0], "fixture-plugin/action/widgets/check@"), before[0])

	source.mu.Lock()
	source.inventory.Configured[fixturePlugin], source.inventory.Connected[fixturePlugin] = []string{"c1"}, []string{"c1"}
	source.mu.Unlock()
	b.Build(t.Context())
	b.Wait()
	assert.Equal(t, []string{"fixture-plugin/action/widgets/check"}, check())
	_, found := Find(b.Snapshot(), access, before[0])
	assert.False(t, found)
}

// A connection that may not be named is in no row, no filter and no Found: the entry still says that a call names one.
func TestAConnectionThatIsNotNamedIsInNoReply(t *testing.T) {
	snapshot := snapshotOf(widget("a", "fixture-plugin", sdkaction.EffectRead, "c1", "c2"))
	for name, one := range map[string]struct {
		named        []string
		needs, least bool
	}{
		"both":    {[]string{"c1", "c2"}, true, false},
		"one":     {[]string{"c1"}, false, true},
		"neither": {[]string{}, true, true},
	} {
		access := open()
		access.Named = func(_, _, connection string) bool { return slices.Contains(one.named, connection) }
		result, err := Search(snapshot, access, Query{Text: "widget"})
		require.NoError(t, err)
		require.Len(t, result.Rows, 1, name)
		row := result.Rows[0]
		assert.Equal(t, one.named, row.Connections, name)
		assert.Equal(t, len(one.named), row.ConnectionCount, name)
		assert.Equal(t, one.needs, row.NeedsConnection, name)
		assert.Equal(t, one.least, row.ConnectionCountAtLeast, name)
		found, ok := Find(snapshot, access, "a")
		require.True(t, ok, name)
		assert.ElementsMatch(t, one.named, found.Connections, name)
		for _, connection := range []string{"c1", "c2"} {
			result, err = Search(snapshot, access, Query{Text: "widget", Connection: connection})
			require.NoError(t, err)
			assert.Equal(t, slices.Contains(one.named, connection), result.Total == 1, "%s: conn %s", name, connection)
		}
	}
}

// randomView is a snapshot of eight entries and a rule that hides some of them and refuses some connections of each.
func randomView(random *rand.Rand) (Snapshot, Access) {
	connections := []string{"c1", "c2", "c3"}
	some := func() []string {
		var out []string
		for _, connection := range connections {
			if random.IntN(3) == 0 {
				out = append(out, connection)
			}
		}
		return out
	}
	lanes := []Lane{LaneOp, LaneAction, LaneConnectionAction, LanePluginAction, LaneHost}
	var entries []*Entry
	hidden, refused := map[string]bool{}, map[string]bool{}
	for i := range 8 {
		entry := widget("e"+strconv.Itoa(i), "fixture-plugin", sdkaction.EffectRead, some()...)
		entry.Lane, entry.offline = lanes[random.IntN(len(lanes))], some()
		entries = append(entries, entry)
		hidden[entry.ID] = random.IntN(4) == 0
		for _, connection := range connections {
			refused[entry.ID+"/"+connection] = random.IntN(2) == 0
		}
	}
	snapshot := snapshotOf(entries...)
	snapshot.Gaps = map[Gap]Missing{}
	untold := connections[random.IntN(len(connections))]
	for _, connection := range connections {
		if random.IntN(3) == 0 {
			snapshot.Gaps[Gap{Plugin: "fixture-plugin", Connection: connection, Type: "t:apps/widgets"}] = MissingActions | MissingConnections
		}
	}
	return snapshot, Access{
		Entry:      func(e *Entry) bool { return !hidden[e.ID] },
		Runs:       func(e *Entry, connection string) bool { return !refused[e.ID+"/"+connection] },
		Named:      func(_, _, connection string) bool { return connection != untold },
		Connection: func(_, _, connection string) bool { return connection != untold },
	}
}

// Find is true exactly of what Search could list, on the connections that a row of it would have.
func TestFindAndSearchAgree(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		snapshot, access := randomView(random)
		result, err := Search(snapshot, access, Query{Text: "widget", Limit: 20})
		require.NoError(t, err)
		rows := map[string][]string{}
		for _, row := range result.Rows {
			rows[row.ID] = row.Connections
		}
		for _, entry := range snapshot.Entries {
			found, ok := Find(snapshot, access, entry.ID)
			row, listed := rows[entry.ID]
			require.Equal(t, listed, ok, "%s of %+v", entry.ID, entry)
			if ok {
				assert.ElementsMatch(t, row, found.Connections, entry.ID)
			} else {
				assert.Zero(t, found, entry.ID)
			}
		}
	}
}

func TestFindHoldsNoOtherEntry(t *testing.T) {
	long := widget(strings.Repeat("i", maxRowBytes), "fixture-plugin", sdkaction.EffectRead, "c1")
	snapshot := snapshotOf(long, widget("a", "fixture-plugin", sdkaction.EffectRead, "c1"))
	for _, id := range []string{long.ID, "", "A", "a ", "b"} {
		found, ok := Find(snapshot, open(), id)
		assert.False(t, ok, "%q", id)
		assert.Zero(t, found)
	}
	// The connections are a copy: what a caller does with them changes no entry.
	found, ok := Find(snapshot, open(), "a")
	require.True(t, ok)
	found.Connections[0] = "changed"
	assert.Equal(t, []string{"c1"}, found.Entry.Connections)
}

func TestFindNeedsAWholeView(t *testing.T) {
	snapshot := snapshotOf(widget("a", "fixture-plugin", sdkaction.EffectRead, "c1"))
	for name, strip := range map[string]func(*Access){
		"Entry":      func(a *Access) { a.Entry = nil },
		"Runs":       func(a *Access) { a.Runs = nil },
		"Connection": func(a *Access) { a.Connection = nil },
		"Named":      func(a *Access) { a.Named = nil },
	} {
		access := open()
		strip(&access)
		_, ok := Find(snapshot, access, "a")
		assert.False(t, ok, name)
		_, err := Search(snapshot, access, Query{Text: "widget"})
		require.ErrorIs(t, err, ErrNoView, name)
	}
}
