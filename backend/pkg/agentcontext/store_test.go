package agentcontext

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// numbered is a window of which only the number is read: the identity of a window is its type and its ID.
type numbered struct {
	application.Window
	id uint
}

func (n numbered) ID() uint { return n.id }

func window(id uint) Window {
	return Window{ID: invocation.IdentityOf(numbered{id: id}), Name: fmt.Sprintf("w%d", id)}
}

func live() bool { return true }

func held(store *Store) int {
	store.mu.Lock()
	defer store.mu.Unlock()
	return len(store.windows)
}

func stamp() time.Time { return time.Date(2026, time.March, 1, 10, 0, 0, 0, time.UTC) }

func sharing(level Sharing) *Store {
	store := NewStore(stamp)
	store.SetSharing(level)
	return store
}

func selecting(t testing.TB) string {
	tree := detail()
	tree["selection"] = members{"count": 2, "subjects": repeated(resourceSubject("picked"), 1)}
	return encode(t, tree)
}

func titled(t testing.TB, title string) string {
	tree := detail()
	at(tree, "page")["title"] = title
	return encode(t, tree)
}

func title(t testing.TB, store *Store, name string) string {
	t.Helper()
	held, ok := store.Get(name)
	require.True(t, ok, "%s holds no record", name)
	return held.Record.Page.Title
}

func holdsNothing(t testing.TB, store *Store, name string) {
	t.Helper()
	_, ok := store.Get(name)
	assert.False(t, ok, "%s holds a record", name)
}

func TestTheStoreKeepsTheLastRecordOfEachWindow(t *testing.T) {
	store := sharing(SharingPage)
	require.NoError(t, store.Publish(window(1), titled(t, "one"), live))
	require.NoError(t, store.Publish(window(2), titled(t, "two"), live))
	require.NoError(t, store.Publish(window(1), titled(t, "three"), live))

	assert.Equal(t, "three", title(t, store, "w1"))
	assert.Equal(t, "two", title(t, store, "w2"))
	first, _ := store.Get("w1")
	assert.Equal(t, stamp(), first.At)

	require.NoError(t, store.Publish(window(1), "", live))
	holdsNothing(t, store, "w1")
	assert.Equal(t, "two", title(t, store, "w2"))
}

func TestARefusedRecordDropsTheOneThatTheWindowHad(t *testing.T) {
	store := sharing(SharingPage)
	require.NoError(t, store.Publish(window(1), titled(t, "one"), live))
	require.NoError(t, store.Publish(window(2), titled(t, "two"), live))

	require.ErrorIs(t, store.Publish(window(1), "{}", live), ErrInvalid)

	holdsNothing(t, store, "w1")
	assert.Equal(t, "two", title(t, store, "w2"))
}

func TestARetiredWindowsRecordIsDropped(t *testing.T) {
	store := sharing(SharingPage)
	require.NoError(t, store.Publish(window(1), titled(t, "one"), live))

	store.Retire(window(1).ID)
	holdsNothing(t, store, "w1")

	// A call that was admitted before its window closed arrives after it.
	require.ErrorIs(t, store.Publish(window(1), titled(t, "late"), func() bool { return false }), invocation.ErrWindowUnavailable)
	holdsNothing(t, store, "w1")
}

func TestARetirementLeavesTheWindowThatTookTheName(t *testing.T) {
	store := sharing(SharingPage)
	old, next := window(1), Window{ID: window(2).ID, Name: "w1"}
	require.NoError(t, store.Publish(old, titled(t, "old"), live))
	require.NoError(t, store.Publish(next, titled(t, "next"), live))

	store.Retire(old.ID)

	assert.Equal(t, "next", title(t, store, "w1"))
}

func TestWindowsOpenedAndClosedLeaveNothing(t *testing.T) {
	store := sharing(SharingPage)
	for id := range uint(100) {
		require.NoError(t, store.Publish(window(id+1), titled(t, "open"), live))
		require.Equal(t, 1, held(store))
		store.Retire(window(id + 1).ID)
	}
	assert.Zero(t, held(store))
}

func TestTheSixtyFifthWindowIsNotHeldAndNothingIsRefused(t *testing.T) {
	store := sharing(SharingPage)
	for id := range uint(MaxWindows) {
		require.NoError(t, store.Publish(window(id+1), titled(t, "open"), live))
	}

	require.NoError(t, store.Publish(window(MaxWindows+1), titled(t, "more"), live))

	holdsNothing(t, store, window(MaxWindows+1).Name)
	assert.Equal(t, MaxWindows, held(store))
	require.NoError(t, store.Publish(window(1), titled(t, "still"), live))
	assert.Equal(t, "still", title(t, store, "w1"))
}

func TestANewStoreSharesNothing(t *testing.T) {
	store := NewStore(stamp)

	require.NoError(t, store.Publish(window(1), titled(t, "one"), live))

	holdsNothing(t, store, "w1")
}

func TestSharingOffPurgesAndTakesNothing(t *testing.T) {
	store := sharing(SharingSelection)
	require.NoError(t, store.Publish(window(1), titled(t, "one"), live))
	require.NoError(t, store.Publish(window(2), titled(t, "two"), live))

	store.SetSharing(SharingOff)

	assert.Zero(t, held(store))
	require.NoError(t, store.Publish(window(1), titled(t, "one"), live))
	require.NoError(t, store.Publish(window(1), "not read while off", live))
	assert.Zero(t, held(store))

	store.SetSharing(SharingPage)
	assert.Zero(t, held(store), "nothing comes back until a window publishes again")
}

func TestSharingOfThePageHoldsNoSelection(t *testing.T) {
	store := sharing(SharingSelection)
	require.NoError(t, store.Publish(window(1), selecting(t), live))
	shown, ok := store.Get("w1")
	require.True(t, ok)
	require.NotNil(t, shown.Record.Selection)
	read := shown.Record

	store.SetSharing(SharingPage)

	shown, ok = store.Get("w1")
	require.True(t, ok)
	assert.Nil(t, shown.Record.Selection)
	assert.NotNil(t, shown.Record.Subject)
	assert.NotNil(t, read.Selection, "a record that was handed out is not changed")

	require.NoError(t, store.Publish(window(1), selecting(t), live))
	shown, _ = store.Get("w1")
	assert.Nil(t, shown.Record.Selection)

	store.SetSharing(SharingSelection)
	shown, _ = store.Get("w1")
	assert.Nil(t, shown.Record.Selection, "what was not kept does not come back")
}

func TestALevelThatIsNotOneSharesNothing(t *testing.T) {
	store := sharing(SharingSelection)
	require.NoError(t, store.Publish(window(1), selecting(t), live))

	store.SetSharing(Sharing("everything"))

	assert.Zero(t, held(store))
	require.NoError(t, store.Publish(window(1), selecting(t), live))
	assert.Zero(t, held(store))
}
