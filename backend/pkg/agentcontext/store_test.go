package agentcontext

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// window is an open window, with a scope of its own.
func window(id uint) Window {
	return Window{Name: fmt.Sprintf("w%d", id), Scope: invocation.NewScope(invocation.KindWindow)}
}

func live() bool { return true }

func held(store *Store) int {
	store.mu.Lock()
	defer store.mu.Unlock()
	return len(store.windows)
}

func stamp() time.Time { return time.Date(2026, time.March, 1, 10, 0, 0, 0, time.UTC) }

func sharing(level Sharing) *Store {
	store := NewStore()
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
	return held.Page.Title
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
	closed := window(1)
	require.NoError(t, store.Publish(closed, titled(t, "one"), live))

	store.Retire(closed.Scope)
	holdsNothing(t, store, "w1")

	// A call that was admitted before its window closed arrives after it.
	require.ErrorIs(t, store.Publish(closed, titled(t, "late"), func() bool { return false }), invocation.ErrWindowUnavailable)
	holdsNothing(t, store, "w1")
}

func TestARetirementLeavesTheWindowThatTookTheName(t *testing.T) {
	store := sharing(SharingPage)
	old, next := window(1), window(1)
	require.NoError(t, store.Publish(old, titled(t, "old"), live))
	require.NoError(t, store.Publish(next, titled(t, "next"), live))

	store.Retire(old.Scope)

	assert.Equal(t, "next", title(t, store, "w1"))
}

func TestWindowsOpenedAndClosedLeaveNothing(t *testing.T) {
	store := sharing(SharingPage)
	for id := range uint(100) {
		open := window(id + 1)
		require.NoError(t, store.Publish(open, titled(t, "open"), live))
		require.Equal(t, 1, held(store))
		store.Retire(open.Scope)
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
	store := NewStore()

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
	require.NotNil(t, shown.Selection)
	read := shown

	store.SetSharing(SharingPage)

	shown, ok = store.Get("w1")
	require.True(t, ok)
	assert.Nil(t, shown.Selection)
	assert.NotNil(t, shown.Subject)
	assert.NotNil(t, read.Selection, "a record that was handed out is not changed")

	require.NoError(t, store.Publish(window(1), selecting(t), live))
	shown, _ = store.Get("w1")
	assert.Nil(t, shown.Selection)

	store.SetSharing(SharingSelection)
	shown, _ = store.Get("w1")
	assert.Nil(t, shown.Selection, "what was not kept does not come back")
}

func TestALevelThatIsNotOneSharesNothing(t *testing.T) {
	store := sharing(SharingSelection)
	require.NoError(t, store.Publish(window(1), selecting(t), live))

	store.SetSharing(Sharing("everything"))

	assert.Zero(t, held(store))
	require.NoError(t, store.Publish(window(1), selecting(t), live))
	assert.Zero(t, held(store))
}

// A record that was on its way when sharing was turned off, or narrowed, is from before the person took it back.
func TestARecordSentBeforeSharingWasTakenBackIsNotHeld(t *testing.T) {
	for name, levels := range map[string][]Sharing{
		"turned off":        {SharingOff},
		"turned off and on": {SharingOff, SharingSelection},
	} {
		t.Run(name, func(t *testing.T) {
			store := sharing(SharingSelection)
			taken := store.read(selecting(t))
			for _, level := range levels {
				store.SetSharing(level)
			}

			require.NoError(t, store.hold(window(1), taken, live))

			holdsNothing(t, store, "w1")
		})
	}
}

func TestASelectionSentBeforeTheLevelWasNarrowedIsNotHeld(t *testing.T) {
	store := sharing(SharingSelection)
	taken := store.read(selecting(t))
	store.SetSharing(SharingPage)
	store.SetSharing(SharingSelection)

	require.NoError(t, store.hold(window(1), taken, live))

	kept, ok := store.Get("w1")
	require.True(t, ok, "the page may still be shared")
	assert.Nil(t, kept.Selection)
}

// The relay sets the level at each change of its policy, most of which leave it as it was.
func TestSettingTheSameLevelAgainTakesNothingBack(t *testing.T) {
	store := sharing(SharingSelection)
	taken := store.read(selecting(t))
	store.SetSharing(SharingSelection)

	require.NoError(t, store.hold(window(1), taken, live))

	kept, ok := store.Get("w1")
	require.True(t, ok)
	assert.NotNil(t, kept.Selection)
}

func TestWhetherTheWindowIsOpenIsAskedUnderTheStoresLock(t *testing.T) {
	store := sharing(SharingPage)
	asked := false

	require.NoError(t, store.Publish(window(1), titled(t, "one"), func() bool {
		asked = true
		if store.mu.TryLock() {
			store.mu.Unlock()
			t.Error("asked with no lock: a window that closes now is retired before its record is held")
		}
		return true
	}))

	assert.True(t, asked)
}

// A window that is reloaded keeps its name and its scope: what tells the new page from the old is its document.
func TestAReloadedWindowKeepsNoRecordAndItsOldPageWritesNone(t *testing.T) {
	store := sharing(SharingPage)
	old := window(1)
	old.Document = "first"
	loaded := old
	loaded.Document = "second"
	require.NoError(t, store.Publish(old, titled(t, "one"), live))

	require.NoError(t, store.Arrive(loaded, live))
	holdsNothing(t, store, "w1")

	require.ErrorIs(t, store.Publish(old, titled(t, "late"), live), invocation.ErrWindowUnavailable)
	require.ErrorIs(t, store.Arrive(old, live), invocation.ErrWindowUnavailable)
	holdsNothing(t, store, "w1")

	require.NoError(t, store.Publish(loaded, titled(t, "two"), live))
	require.ErrorIs(t, store.Publish(old, "", live), invocation.ErrWindowUnavailable)
	require.NoError(t, store.Arrive(loaded, live), "the page that is there says so again")
	assert.Equal(t, "two", title(t, store, "w1"))
}

// A page that publishes without having said that it loaded takes the place of the one before all the same.
func TestTheFirstRecordOfANewPageTakesThePlaceOfTheOldOnes(t *testing.T) {
	store := sharing(SharingPage)
	old := window(1)
	old.Document = "first"
	loaded := old
	loaded.Document = "second"
	require.NoError(t, store.Publish(old, titled(t, "one"), live))
	require.NoError(t, store.Publish(loaded, titled(t, "two"), live))

	require.ErrorIs(t, store.Publish(old, titled(t, "late"), live), invocation.ErrWindowUnavailable)

	assert.Equal(t, "two", title(t, store, "w1"))
}

func TestAClosedWindowLeavesNothingOfItsDocuments(t *testing.T) {
	store := sharing(SharingPage)
	for i := range 100 {
		open := window(1)
		open.Document = "first"
		require.NoError(t, store.Publish(open, titled(t, strconv.Itoa(i)), live))
		store.Retire(open.Scope)
	}
	assert.Zero(t, held(store))
	assert.Empty(t, store.documents)
}

func TestAPageThatLoadedLosesWhatItsWindowHeld(t *testing.T) {
	store := sharing(SharingPage)
	open := window(1)
	open.Document = "first"
	require.NoError(t, store.Publish(open, titled(t, "one"), live))
	require.NoError(t, store.Publish(window(2), titled(t, "two"), live))

	store.Unload("w1")

	holdsNothing(t, store, "w1")
	assert.Equal(t, "two", title(t, store, "w2"))
}
