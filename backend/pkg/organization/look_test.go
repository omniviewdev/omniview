package organization

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func numbered(prefix string, count int) []Listed {
	names := make([]string, count)
	for i := range names {
		names[i] = fmt.Sprintf("%s%02d", prefix, i)
	}
	return listOf(names...)
}

func closes(heading string, closed bool) Look {
	return Look{Folds: []Fold{{Heading: heading, Closed: closed}}}
}

func (r *rig) looks(look Look) {
	r.t.Helper()
	require.NoError(r.t, r.SetLook(as("person"), look))
}

func TestWhatIsInNoFolderIsAListOfItsOwn(t *testing.T) {
	r := newRig(t)
	r.Listed("beta", listOf("z", "y"))
	r.Listed("acme", listOf("a", "b", "c"))
	assert.Equal(t, []string{"a", "b", "c", "y", "z"}, r.Home().named(r.Home().Loose.Rows), "by app, and by name")
	r.must("ann", folder("g", "One"), folder("h", "Two"), puts("g", "id-a"), puts("h", "id-a"), puts("h", "id-b"))
	home := r.Home()
	assert.Equal(t, []string{"c", "y", "z"}, home.named(home.Loose.Rows))
	assert.Equal(t, []string{"a"}, home.named(r.folder(t, "One").Rows))
	assert.Equal(t, []string{"a", "b"}, home.named(r.folder(t, "Two").Rows), "one that stands in two is one row")
	assert.Len(t, home.Rows, 5)

	r.Lay("beta", Rows{Folders: []KeptFolder{{Group: Group{Alias: "f", Name: Field[string]{Set: true, Value: "Theirs"}}, Members: []string{"id-y"}}}}, nil)
	assert.Equal(t, []string{"c", "z"}, r.Home().named(r.Home().Loose.Rows), "one that a plugin keeps counts")
}

func TestHomeOpensGroupedByFolderWhereThereIsOneAndElseByApp(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", numbered("a", 6))
	assert.Equal(t, ByNone, r.Home().By, "a few need no heading")
	r.Listed("acme", numbered("a", 7))
	assert.Equal(t, ByApp, r.Home().By)
	r.must("ann", folder("g", "Mine"))
	assert.Equal(t, ByFolder, r.Home().By)

	r.looks(Look{By: ByNone})
	assert.Equal(t, ByNone, r.Home().By)
	r.must("ann", folder("h", "Other"))
	assert.Equal(t, ByNone, r.Home().By, "a choice stays")
	require.ErrorIs(t, r.SetLook(as("person"), Look{By: "color"}), errLook)
	assert.Error(t, r.SetLook(t.Context(), Look{By: ByApp}), "somebody says who does it")
}

func TestHomeOpensWithClosedHeadingsAboveThirtyButForOneThatHoldsMost(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", numbered("a", 15))
	r.Listed("beta", numbered("b", 15))
	closed := func() map[string]bool {
		home := r.Home()
		out := map[string]bool{"loose": home.Loose.Closed, "favorites": home.Favourites.Closed}
		for i := range home.Apps {
			out[home.Apps[i].Plugin] = home.Apps[i].Closed
		}
		for i := range home.Folders {
			out[home.Folders[i].Name] = home.Folders[i].Closed
		}
		return out
	}
	assert.Equal(t, map[string]bool{"loose": false, "favorites": false, "acme": false, "beta": false}, closed())
	r.Listed("beta", numbered("b", 16))
	r.must("ann", folder("g", "Mine"), puts("g", "id-a00"))
	assert.Equal(t, map[string]bool{"loose": false, "favorites": false, "acme": true, "beta": true, "Mine": true}, closed(), "no folder holds most of them")

	r.looks(closes("folder:g", false))
	r.looks(Look{Folds: []Fold{{Heading: "app:acme"}, {Heading: HeadingLoose, Closed: true}}})
	r.looks(closes(HeadingFavourites, true))
	assert.Equal(t, map[string]bool{"loose": true, "favorites": true, "acme": false, "beta": true, "Mine": false}, closed())
	for _, heading := range []string{"folder", "x:y", "app:", strings.Repeat("a", 2000)} {
		require.ErrorIs(t, r.SetLook(as("person"), closes(heading, true)), errLook, heading)
	}
}

func TestAStartLooksAsHomeDidWhenEveryPluginHadSaidWhatItHas(t *testing.T) {
	r := newRig(t)
	r.keepers = []string{"laid"}
	r.restart()
	stand := StandingRunning
	stands := func() { r.Stand(func(string) Standing { return stand }) }
	theirs := Rows{Folders: []KeptFolder{{Group: Group{Alias: "f", Name: Field[string]{Set: true, Value: "Theirs"}}, Members: []string{"id-z"}}}}
	r.Listed("acme", numbered("a", 20))
	r.Listed("beta", numbered("b", 20))
	r.Listed("laid", listOf("z"))
	r.Lay("laid", theirs, nil)
	r.Settled()
	stands()
	home := r.Home()
	assert.Equal(t, ByFolder, home.By)
	assert.True(t, home.Apps[0].Closed)
	assert.Empty(t, home.Look, "no person said anything")

	r.restart()
	stand = StandingStarting
	stands()
	home = r.Home()
	assert.Equal(t, ByFolder, home.By, "the folders of a plugin come late, and the list is not grouped anew for them")
	assert.True(t, home.Apps[0].Closed)
	r.Listed("new", numbered("n", 5))
	r.Listed("huge", numbered("h", openConnections+1))
	home = r.Home()
	closed := map[string]bool{}
	for i := range home.Apps {
		closed[home.Apps[i].Plugin] = home.Apps[i].Closed
	}
	assert.Equal(t, map[string]bool{"acme": true, "beta": true, "laid": true, "new": false, "huge": true}, closed, "one that is new is open or closed by its own size")

	r.restart()
	stand = StandingStarting
	stands()
	assert.Equal(t, ByFolder, r.Home().By, "a run that ended before all had said it changed nothing")
}

func TestAPluginThatStartsAgainChangesNothingOfTheLook(t *testing.T) {
	r := newRig(t)
	stand := StandingRunning
	stands := func(as Standing) {
		stand = as
		r.Stand(func(string) Standing { return stand })
	}
	r.Listed("acme", numbered("a", 3))
	r.Settled()
	stands(StandingRunning)
	require.Equal(t, ByNone, r.Home().By)
	r.restart()
	r.Listed("acme", numbered("a", 40))
	r.Settled()
	stands(StandingRunning)
	require.Equal(t, ByApp, r.Home().By)
	stands(StandingStarting)
	assert.Equal(t, ByApp, r.Home().By, "as it was last, and not as at the start")

	r.must("ann", folder("g", "Mine"))
	assert.Equal(t, ByFolder, r.Home().By, "the first folder of the person is shown at once")
	stands(StandingRunning)
	require.Equal(t, ByFolder, r.Home().By)
	stands(StandingStarting)
	assert.Equal(t, ByFolder, r.Home().By)
	r.restart()
	stands(StandingStarting)
	assert.Equal(t, ByFolder, r.Home().By, "also when it was written while a plugin started")
}

func TestTheLookOfHomeIsKeptInTheCacheAndIsNoChange(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", numbered("a", 8))
	r.must("ann", folder("g", "Mine"))
	before := asRead(t, r.doc())
	r.looks(Look{By: ByApp})
	r.looks(closes("app:acme", true))
	known := r.around.Load()
	r.looks(closes("app:acme", true))
	r.looks(Look{By: ByApp})
	assert.Same(t, known, r.around.Load(), "what is so already is nothing new")
	assert.Equal(t, before, asRead(t, r.doc()))

	r.restart()
	r.Listed("acme", numbered("a", 8))
	home := r.Home()
	assert.Equal(t, ByApp, home.By)
	assert.True(t, home.Apps[0].Closed)

	r.Close()
	r.put(CacheName, []byte(strings.Replace(string(r.read(CacheName)), `"by":"app"`, `"by":"color"`, 1)))
	r.start()
	r.Listed("acme", numbered("a", 8))
	assert.Equal(t, ByFolder, r.Home().By, "a word of another build reads as no choice")
	r.Close()
	assert.Contains(t, string(r.read(CacheName)), `"by":"color"`, "and stays")
	r.start()
}

func TestAFoldOfAFolderThatIsGoneIsForgotten(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a"))
	for i := range maxFolds + 5 {
		r.looks(closes(fmt.Sprintf("folder:gone-%d", i), true))
	}
	r.must("ann", folder("g", "Mine"))
	r.looks(closes("folder:g", true))
	assert.True(t, r.folder(t, "Mine").Closed)
	assert.LessOrEqual(t, len(r.around.Load().look.folds), maxFolds+1, "those that are gone, and the one that is there")
	r.restart()
	assert.True(t, r.folder(t, "Mine").Closed)
}

func TestAFoldThatAPersonSetStaysHoweverManyOtherHeadingsAreFolded(t *testing.T) {
	r := newRig(t)
	const count = maxFolds + 100
	listed := make([]Listed, 0, 2*count)
	for i := range count {
		account := fmt.Sprintf("%05d", i)
		listed = append(listed, placed("a"+account, "aws", account, ""), placed("b"+account, "aws", account, ""))
	}
	r.Listed("acme", listed)
	r.must("ann", folder("g", "Mine"), puts("g", "id-a00000"))
	require.True(t, r.folder(t, "Mine").Closed, "by itself, where there are so many")
	r.looks(closes("folder:g", false))
	r.looks(closes("folder:later", false))
	all := Look{Folds: make([]Fold, count)}
	for i := range all.Folds {
		all.Folds[i] = Fold{Heading: fmt.Sprintf("account:aws/%05d", i), Closed: false}
	}
	r.looks(all)
	check := func() {
		assert.False(t, r.folder(t, "Mine").Closed)
		for _, one := range r.Home().Headings {
			if one.By == ByAccount {
				assert.False(t, one.Closed, one.ID)
			}
		}
	}
	check()
	assert.Contains(t, r.around.Load().look.folds, Fold{Heading: "folder:later", Closed: false}, "its plugin has not said its folders again")
	r.restart()
	r.Listed("acme", listed)
	check()
}

func TestARowSaysWhenAPersonOpenedItLast(t *testing.T) {
	r := newRig(t)
	at := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	r.Close()
	r.now = func() time.Time { return at }
	r.start()
	r.Listed("acme", listOf("a", "b"))
	r.Listed("laid", listOf("c"))
	r.Lay("laid", Rows{Opened: map[string]time.Time{"id-c": at.Add(-time.Hour)}}, nil)
	opens(t, r, "acme", "a")
	home := r.Home()
	assert.Equal(t, at, home.row(t, "a").Opened)
	assert.True(t, home.row(t, "b").Opened.IsZero())
	assert.Equal(t, at.Add(-time.Hour), home.row(t, "c").Opened, "also one that its plugin noted")
}
