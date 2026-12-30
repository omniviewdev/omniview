package organization

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

func listOf(names ...string) []Listed {
	out := make([]Listed, len(names))
	for i, name := range names {
		out[i] = Listed{Connection: "id-" + name, Name: name}
	}
	return out
}

func (h *Home) named(rows []int) []string {
	out := make([]string, len(rows))
	for i, at := range rows {
		out[i] = h.Rows[at].Name
	}
	return out
}

func (h *Home) row(t *testing.T, name string) Row {
	t.Helper()
	for _, row := range h.Rows {
		if row.Name == name {
			return row
		}
	}
	require.Fail(t, "no such row", name)
	return Row{}
}

func opens(t *testing.T, r *rig, plugin string, names ...string) {
	t.Helper()
	for _, name := range names {
		require.NoError(t, r.Opened(as("person"), plugin, "id-"+name))
	}
}

func TestWithOneConnectionAndNothingSaidHomeHasItAlone(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("solo"))
	opens(t, r, "acme", "solo")

	home := r.Home()
	assert.Len(t, home.Rows, 1)
	assert.Equal(t, []App{{Shelf: Shelf{Rows: []int{0}}, Plugin: "acme", Name: "acme", Last: "id-solo"}}, home.Apps)
	assert.Empty(t, home.Favourites.Rows)
	assert.Empty(t, home.Folders)
	assert.Empty(t, home.Recents.Rows, "it was not opened after another")
	assert.Empty(t, home.Asks)
	assert.Empty(t, home.Unread)
}

func TestHomeShowsWhatThePersonSaid(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("b", "a", "C"))
	r.must("ann",
		word("prod", "Live", true),
		r.sets("id-a", "environment", "prod"),
		r.sets("id-a", "favourite", true), r.sets("id-b", "favourite", true),
		Step{Do: CreateGroup, Group: "g", Value: raw(map[string]any{"name": "Europe", "folder": true})},
		Step{Do: AddMember, Group: "g", At: at("id-C")}, Step{Do: AddMember, Group: "g", At: at("id-a")},
	)
	home := r.Home()
	require.Len(t, home.Apps, 1)
	assert.Equal(t, []string{"a", "b", "C"}, home.named(home.Apps[0].Rows), "by name, whatever its case")
	assert.Equal(t, []string{"a", "b"}, home.named(home.Favourites.Rows))
	require.Len(t, home.Folders, 1)
	assert.Equal(t, "Europe", home.Folders[0].Name)
	assert.Equal(t, []string{"C", "a"}, home.named(home.Folders[0].Rows), "in the order in which they were put there")
	a := home.row(t, "a")
	assert.Equal(t, Row{ID: a.ID, Plugin: "acme", Key: "id-a", Name: "a", Word: "Live", Production: new(true), Place: PlaceListed}, a)
	assert.NotEmpty(t, a.ID)
	assert.Len(t, home.Rows, 3, "a connection is one row, however many blocks name it")
}

func TestHomeIsWholeBeforeAPluginListsAndSaysWhatIsGone(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("kept", "leaves"))
	r.must("ann", r.sets("id-leaves", "favourite", true), r.sets("id-never", "favourite", true))
	opens(t, r, "acme", "leaves", "kept")
	r.restart()

	home := r.Home()
	assert.Equal(t, []string{"kept", "leaves"}, home.named(home.Apps[0].Rows))
	assert.Equal(t, []string{"kept", "leaves"}, home.named(home.Recents.Rows), "the recents survive a restart")
	leaves := home.row(t, "leaves")
	assert.Equal(t, PlaceStarting, leaves.Place)
	assert.WithinDuration(t, time.Now(), leaves.AsOf, time.Minute)
	assert.Equal(t, Shelf{Rows: home.Favourites.Rows, Waiting: 1}, home.Favourites, "one that nobody can name yet is counted")

	r.Listed("acme", listOf("kept", "new"))
	home = r.Home()
	assert.Equal(t, []string{"kept", "new", "leaves"}, home.named(home.Apps[0].Rows), "one that is marked stays, after those that are listed")
	assert.Equal(t, 1, home.Apps[0].Unlisted)
	assert.Equal(t, []string{"leaves"}, home.named(home.Favourites.Rows))
	assert.Equal(t, 1, home.Favourites.Unlisted)
	assert.Equal(t, PlaceNotListed, home.row(t, "leaves").Place)
	assert.Equal(t, []string{"kept"}, home.named(home.Recents.Rows), "one that is gone cannot be opened")

	r.Uninstalled("acme")
	home = r.Home()
	assert.Equal(t, []string{"leaves"}, home.named(home.Apps[0].Rows))
	assert.Equal(t, PlaceAppMissing, home.row(t, "leaves").Place)
}

func TestAMarkedConnectionThatIsGoneStaysUnderItsAppUntilItIsPutAway(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a", "marked", "plain"))
	r.Listed("other", listOf("x"))
	r.must("ann", r.sets("id-marked", "owner", "red"))
	opens(t, r, "acme", "marked")
	r.Listed("acme", nil)

	home := r.Home()
	require.Len(t, home.Apps, 2)
	assert.Equal(t, []string{"marked"}, home.named(home.Apps[0].Rows), "in no folder and no favourite, and there")
	assert.Equal(t, PlaceNotListed, home.row(t, "marked").Place)
	assert.Empty(t, home.Recents.Rows, "it cannot be opened, and one connection is left")

	r.Lay("other", Rows{Marks: map[string]Marks{"id-old": {Owner: Field[string]{Set: true, Value: "red"}}, "id-x": {}}}, nil)
	assert.Equal(t, 1, r.Home().Apps[1].Unlisted, "one that a plugin marked and nobody can name is counted")

	require.NoError(t, r.Removed("acme", "id-marked")())
	assert.Len(t, r.Home().Apps, 1)
}

func TestWhatAPluginKeepsIsShownAndCannotBeChangedHere(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a", "b"))
	r.must("ann", r.sets("id-a", "owner", "red"), r.sets("id-a", "favourite", true))
	kept := Rows{
		Words: append(StandardWords(), Word{ID: "edge", Label: "Edge"}), Favourites: []string{"id-b"},
		Marks:   map[string]Marks{"id-b": {Environment: Field[WordID]{Set: true, Value: "production"}}},
		Folders: []KeptFolder{{Group: Group{Alias: "f", Name: Field[string]{Set: true, Value: "Mine"}, Rule: Field[[]Test]{Set: true, Value: make([]Test, 1)}}, Members: []string{"id-a", "id-gone"}}},
	}
	report := Report{
		{Name: KindFolders, Read: 3, Taken: 1, Left: []Left{{Why: "x", Count: 2}}}, {Name: KindFavourites, Read: 2, Taken: 1, Left: []Left{{Why: WhyTwice, Count: 1}}},
		{Name: "views", Read: 1, Left: []Left{{Why: "x", Count: 1}}},
	}
	r.Lay("acme", kept, report)
	opens(t, r, "acme", "a", "b")
	time.Sleep(2 * openedStep) // The second opening may be a step after the clock.
	kept.Opened = map[string]time.Time{"id-a": time.Now(), "id-b": time.Now().Add(time.Hour)}
	r.Lay("acme", kept, report)

	home := r.Home()
	a, b := home.row(t, "a"), home.row(t, "b")
	assert.True(t, a.Opened.Equal(kept.Opened["id-a"]))
	a.Opened, b.Opened = time.Time{}, time.Time{}
	assert.Equal(t, Row{Plugin: "acme", Key: "id-a", Name: "a", Place: PlaceListed}, a, "its plugin alone says what it is marked with, and it has no id")
	assert.Equal(t, Row{Plugin: "acme", Key: "id-b", Name: "b", Word: "Production", Production: counts(true), Place: PlaceListed}, b)
	assert.Equal(t, []string{"b"}, home.named(home.Favourites.Rows))
	require.Len(t, home.Folders, 1)
	assert.Equal(t, Folder{Shelf: Shelf{Rows: home.Apps[0].Rows[:1], Unlisted: 1}, Key: "acme/f", Name: "Mine", Keeper: "acme", Count: new(1), Ruled: true, Rule: RuleUnreadable}, home.Folders[0])
	assert.Equal(t, []string{"a", "b"}, home.named(home.Recents.Rows), "one open that both record is one row, with the newer time, and a time to come is none")
	assert.Equal(t, "id-a", home.Apps[0].Last)
	assert.Equal(t, []Unread{{Plugin: "acme", Kind: KindFolders, Count: 2}}, home.Unread)

	r.Uninstalled("acme")
	assert.Empty(t, r.Home().Folders, "what a plugin kept goes with it")
}

func TestHomeIsTheSameUntilSomethingInItChanges(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a", "b"))
	home := r.Home()
	r.must("ann", r.sets("id-a", "owner", "nobody sees this on Home"))
	assert.NotSame(t, home, r.Home(), "the connection has a card now")
	home = r.Home()
	r.must("ann", r.sets("id-a", "owner", "nor this"))
	assert.Equal(t, home.Rows, r.Home().Rows)
	assert.NotSame(t, home, r.Home(), "it can be undone")
	home = r.Home()
	before := r.Snapshot().Revision()
	r.SystemSeen("acme", "id-a", []link.ConnectionKey{cluster("u1")})
	require.Greater(t, r.Snapshot().Revision(), before)
	assert.Same(t, home, r.Home())

	told := make(chan Version, 10)
	defer r.Subscribe(func(v Version) { told <- v })()
	opens(t, r, "acme", "a")
	for late := time.After(5 * time.Second); ; {
		select {
		case v := <-told:
			if v.Epoch == home.Version.Epoch {
				continue // Of the change before, which Home does not show.
			}
			assert.Greater(t, v.Epoch, home.Version.Epoch)
			assert.Equal(t, r.Snapshot().Revision(), v.Revision, "nothing was stored in the document")
			return
		case <-late:
			require.Fail(t, "the followers are told of an opening")
		}
	}
}

func TestAnOpeningIsNotedOnceAMinuteAndMovesToTheFront(t *testing.T) {
	r := newRig(t)
	var passed atomic.Int64
	start := time.Now()
	r.Close()
	r.now = func() time.Time { return start.Add(time.Duration(passed.Load())) }
	r.start()
	r.Listed("acme", listOf("a", "b"))
	opens(t, r, "acme", "a")
	first := r.around.Load()
	passed.Add(int64(openedEvery - time.Second))
	opens(t, r, "acme", "a")
	assert.Same(t, first, r.around.Load(), "it is the last one that was opened")
	opens(t, r, "acme", "b", "a")
	home := r.Home()
	assert.Equal(t, []string{"a", "b"}, home.named(home.Recents.Rows))

	passed.Add(-int64(time.Hour))
	opens(t, r, "acme", "b")
	home = r.Home()
	assert.Equal(t, []string{"b", "a"}, home.named(home.Recents.Rows), "the clock was set back")

	before := r.around.Load()
	opens(t, r, "acme", "unheard-of")
	assert.Same(t, before, r.around.Load())
	assert.Error(t, r.Opened(t.Context(), "acme", "id-a"), "somebody says who opens it")
}

func TestALostCacheIsAnEmptyOneAndANewerOneStays(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a"))
	r.Close()
	require.FileExists(t, r.path(CacheName))
	for _, text := range []string{"", "{", `{"format":2,"later":true}`} {
		r.put(CacheName, []byte(text))
		r.start()
		assert.Empty(t, r.Home().Apps, text)
		r.Listed("acme", listOf("a"))
		assert.Len(t, r.Home().Apps, 1, text)
		r.Close()
	}
	assert.JSONEq(t, `{"format":2,"later":true}`, string(r.read(CacheName)))
	r.start()
}

func TestAStoreWithFiveHundredConnectionsAnswersHomeAtOnce(t *testing.T) {
	r := newRig(t)
	names := make([]string, 500)
	for i := range names {
		names[i] = fmt.Sprintf("cluster-%03d", i)
	}
	r.Listed("acme", listOf(names...))
	r.restart()

	home := r.Home()
	require.Len(t, home.Apps, 1)
	assert.Len(t, home.Apps[0].Rows, 500, "no plugin has listed anything in this run")
	rows, pages := 0, home.Page(0).Pages
	assert.Greater(t, pages, 1)
	for page := range pages {
		one := home.Page(page)
		assert.Equal(t, page == 0, one.Blocks != nil)
		assert.Equal(t, home.Version, one.Version)
		out, err := json.Marshal(one)
		require.NoError(t, err)
		assert.Less(t, len(out), 64<<10, "a window is told no more at once")
		rows += len(one.Rows)
	}
	assert.Equal(t, 500, rows)
	assert.Empty(t, home.Page(pages).Rows)
}

func TestANameOfAPluginIsCutAndIsText(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "long", Name: strings.Repeat("ü", 1000)}, {Connection: "bad", Name: "a\xffb"}})
	home := r.Home()
	assert.Equal(t, []string{"a\uFFFDb", strings.Repeat("ü", maxNameRunes)}, home.named(home.Apps[0].Rows))
}

func TestAPluginIsNamedByTheHostOnceItKnowsWhichThereAre(t *testing.T) {
	dir, ready := t.TempDir(), false
	start := func() *Service {
		service, err := Open(Options{Dir: dir, Logger: logging.NewNop(), AppName: func(plugin string) string {
			assert.True(t, ready, "the host has no plugins yet")
			return "The " + plugin
		}, ConnectionName: func(_, _, source string) string { return source + " (mine)" }})
		require.NoError(t, err)
		return service
	}
	service := start()
	service.Listed("acme", listOf("a"))
	assert.Equal(t, "acme", service.Home().Apps[0].Name)
	service.mu.Lock()
	ready = true
	service.mu.Unlock()
	service.Installed(func(string) bool { return true })
	assert.Equal(t, "The acme", service.Home().Apps[0].Name)
	service.Close()

	ready = false
	service = start()
	defer service.Close()
	service.Lay("other", Rows{}, nil)
	service.tidyCache(true)
	assert.Equal(t, "The acme", service.Home().Apps[0].Name)
	assert.Equal(t, "a (mine)", service.Home().Rows[0].Name)
}

func TestALossIsAskedAboutUntilThePersonKnows(t *testing.T) {
	r := newRig(t)
	r.must("ann", r.sets("a", "owner", "red"))
	r.must("ann", r.sets("a", "owner", "blue"))
	r.Close()
	require.NoError(t, os.Truncate(r.path(FileName), 10))
	r.start()
	asks := r.Home().Asks
	require.Len(t, asks, 1)
	assert.Equal(t, StateRecovered, asks[0].State)
	assert.False(t, asks[0].AsOf.IsZero())
	require.NoError(t, r.Confirm(as("ann"), asks[0].Noted))
	assert.Empty(t, r.Home().Asks)
}

func owner(value string) Marks { return Marks{Owner: Field[string]{Set: true, Value: value}} }

func TestAConnectionThatWasPutAwayIsInNoBlockUntilItIsListedAgain(t *testing.T) {
	r := newRig(t)
	both := func() {
		r.Listed("acme", listOf("a", "goes"))
		r.Listed("laid", listOf("a", "goes"))
	}
	both()
	r.must("ann", r.sets("id-goes", "favourite", true),
		Step{Do: CreateGroup, Group: "g", Value: raw(map[string]any{"name": "Europe", "folder": true})}, Step{Do: AddMember, Group: "g", At: at("id-goes")})
	r.Lay("laid", Rows{
		Marks: map[string]Marks{"id-goes": owner("red")}, Favourites: []string{"id-goes"},
		Folders: []KeptFolder{{Group: Group{Alias: "f", Name: Field[string]{Set: true, Value: "Mine"}}, Members: []string{"id-a", "id-goes"}}},
	}, nil)
	opens(t, r, "acme", "goes")
	rows := func() int {
		home, n := r.Home(), 0
		for _, row := range home.Rows {
			if row.Name == "goes" {
				n++
			}
		}
		for _, shelf := range append([]Shelf{home.Favourites, home.Recents, home.Apps[0].Shelf, home.Apps[1].Shelf}, home.Folders[0].Shelf, home.Folders[1].Shelf) {
			assert.Zero(t, shelf.Unlisted+shelf.Waiting)
		}
		return n
	}
	require.Equal(t, 2, rows())

	require.NoError(t, r.Removed("acme", "id-goes")())
	assert.Equal(t, 1, rows(), "before the plugin lists the others")
	require.NoError(t, r.Removed("laid", "id-goes")())
	assert.Zero(t, rows())
	r.Listed("acme", listOf("a"))
	r.Listed("laid", listOf("a"))
	assert.Zero(t, rows())
	r.restart()
	r.Lay("laid", Rows{Marks: map[string]Marks{"id-goes": owner("red")}, Favourites: []string{"id-goes"}, Folders: []KeptFolder{{Group: Group{Alias: "f"}, Members: []string{"id-goes"}}}}, nil)
	assert.Zero(t, rows())
	both()
	assert.Equal(t, 2, rows())
}

func TestAPersonTakesAConnectionOffHomeAndBringsItBack(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a", "old"))
	r.Lay("acme", Rows{Marks: map[string]Marks{"id-old": owner("red"), "id-a": owner("blue")}}, nil)
	r.Listed("acme", listOf("a"))
	require.Equal(t, PlaceNotListed, r.Home().row(t, "old").Place)

	away := func(connection string, away bool) []string {
		require.NoError(t, r.PutAway(as("ann"), "acme", connection, away))
		home := r.Home()
		return home.named(home.Apps[0].Rows)
	}
	assert.Equal(t, []string{"a"}, away("id-old", true))
	assert.Equal(t, []string{"a", "old"}, away("id-old", false))
	require.ErrorIs(t, r.PutAway(as("ann"), "acme", "id-a", true), ErrListed)
	assert.Error(t, r.PutAway(t.Context(), "acme", "id-old", true), "somebody says who does it")
}

func TestAConnectionStandsWhereItsPluginDoes(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a"))
	r.Listed("other", listOf("b"))
	stands := func(standing Standing) Place {
		r.Stand(func(plugin string) Standing {
			if plugin == "other" {
				return StandingRunning
			}
			return standing
		})
		home := r.Home()
		assert.Equal(t, PlaceListed, home.row(t, "b").Place, "the others stand where they stood")
		a := home.row(t, "a")
		assert.Equal(t, a.Place == PlaceListed, a.AsOf.IsZero(), "with its age, when it is not of now")
		return a.Place
	}
	assert.Equal(t, PlaceListed, stands(StandingRunning))
	assert.Equal(t, PlaceTurnedOff, stands(StandingOff))
	assert.Equal(t, PlaceStarting, stands(StandingStarting))
	r.Listed("acme", listOf("a"))
	assert.Equal(t, PlaceListed, stands(StandingRunning), "turned on again")
	assert.Equal(t, PlaceUnreadable, stands(StandingFailed))
	r.Unread("acme")
	assert.Equal(t, PlaceUnreadable, stands(StandingRunning), "it runs, and could not say them")
	r.Listed("acme", listOf("a"))
	assert.Equal(t, PlaceListed, stands(StandingRunning))

	r.restart()
	r.Listed("other", listOf("b"))
	assert.Equal(t, PlaceReading, stands(StandingRunning))
	assert.Equal(t, PlaceTurnedOff, stands(StandingOff))
	assert.Equal(t, PlaceStarting, stands(StandingNone), "the host has not started all of them")
	r.Settled()
	assert.Equal(t, PlaceNotStarted, stands(StandingNone))
	assert.Equal(t, PlaceStarting, stands(StandingStarting))
}

func (r *rig) runs(steps []func(*rig)) {
	for _, step := range steps {
		step(r)
	}
}

// saysWord has a person say the word of the connection c, or its plugin, which keeps it itself.
func (r *rig) saysWord(word WordID, laid bool) {
	if laid {
		r.Lay("acme", Rows{Words: []Word{{ID: word, Label: string(word)}}, Marks: map[string]Marks{"c": {Environment: Field[WordID]{Set: true, Value: word}}}}, nil)
		return
	}
	r.must("ann", wordOf(word), r.sets("c", "environment", string(word)))
}

func TestAWordSaysWhenItMayNotBeOfTheSystemThatIsThereNow(t *testing.T) {
	cluster := func(id string) []link.ConnectionKey {
		return []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: id}}
	}
	var last Listed
	// lists is a listing of the connection: its target, its address and what vouches for it.
	lists := func(target, host, authority string) func(*rig) {
		one := Listed{Connection: "c", Name: "prod", Target: target}
		if host != "" {
			one.Keys = append(one.Keys, link.ConnectionKey{Kind: link.KindHTTPOrigin, Value: "https://" + host + ".example.com"})
		}
		if authority != "" {
			one.Keys = append(one.Keys, spki(authority))
		}
		return func(r *rig) {
			last = one
			r.Listed("acme", []Listed{one})
		}
	}
	signsIn := func(id string) func(*rig) { return func(r *rig) { r.SystemSeen("acme", "c", cluster(id)) } }
	first := lists("t1", "a", spkiOne)
	renamed := func(r *rig) {
		last.Name = "other"
		r.Listed("acme", []Listed{last})
	}
	for name, test := range map[string]struct {
		before, after []func(*rig)
		doubt         Doubt
	}{
		"another cluster behind the name":          {nil, []func(*rig){lists("t2", "b", spkiTwo)}, DoubtReplaced},
		"another one, and the first one again":     {nil, []func(*rig){lists("t2", "b", spkiTwo), first}, ""},
		"another address of the same one":          {nil, []func(*rig){lists("t2", "b", spkiOne)}, ""},
		"its authority was rotated":                {nil, []func(*rig){lists("t2", "a", spkiTwo)}, ""},
		"moved, and then its authority rotated":    {nil, []func(*rig){lists("t2", "b", spkiOne), lists("t3", "b", spkiTwo)}, DoubtUnconfirmed},
		"moved, rotated, and then another cluster": {nil, []func(*rig){lists("t2", "b", spkiOne), lists("t3", "b", spkiTwo), lists("t4", "z", spkiThree)}, DoubtReplaced},
		"nothing vouches for it":                   {nil, []func(*rig){lists("t2", "", "")}, DoubtUnconfirmed},
		"another target and address, no authority": {[]func(*rig){lists("t1", "a", "")}, []func(*rig){lists("t2", "b", "")}, DoubtUnconfirmed},
		"the same target without its keys":         {nil, []func(*rig){lists("t1", "", "")}, ""},
		"a rename":                                 {nil, []func(*rig){renamed}, ""},
		"signed in again":                          {[]func(*rig){signsIn("u1")}, []func(*rig){signsIn("u1")}, ""},
		"rebuilt at the same address":              {[]func(*rig){signsIn("u1")}, []func(*rig){signsIn("u2")}, DoubtReplaced},
		"rebuilt under the same authority":         {[]func(*rig){signsIn("u1")}, []func(*rig){lists("t2", "b", spkiOne), signsIn("u2")}, DoubtReplaced},
		"all is new but its id":                    {[]func(*rig){signsIn("u1")}, []func(*rig){lists("t2", "b", spkiTwo), signsIn("u1")}, ""},
		"moved, rotated, and its id is the same":   {[]func(*rig){signsIn("u1")}, []func(*rig){lists("t2", "b", spkiOne), lists("t3", "b", spkiTwo), signsIn("u1")}, ""},
		"its id is read for the first time":        {nil, []func(*rig){signsIn("u1")}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			for _, laid := range []bool{false, true} {
				r := newRig(t)
				first(r)
				r.runs(test.before)
				says := func(word WordID) { r.saysWord(word, laid) }
				says("prod")
				doubt := func() Doubt { return r.Home().Rows[0].Doubt }
				require.Empty(t, doubt())
				r.runs(test.after)
				assert.Equal(t, test.doubt, doubt(), laid)
				r.Close()
				require.NoError(t, os.Remove(r.path(CacheName)))
				r.start()
				if laid {
					r.Lay("acme", Rows{}, Report{{Name: KindCards, Refused: "unreadable"}}) // Nothing of it is forgotten for that.
					says("prod")
				}
				r.Listed("acme", []Listed{last})
				assert.Equal(t, test.doubt, doubt(), "after a restart without the cache")
				says("test")
				assert.Empty(t, doubt(), "it is said of the one that is there now")
			}
		})
	}
}

func TestARowSaysOfTheEnvironmentWhatItsCardSays(t *testing.T) {
	r := newRig(t)
	r.keepers = []string{"laid"}
	r.restart()
	r.Listed("laid", listOf("c"))
	r.Listed("acme", listOf("a", "b"))
	same := func(want KeptWord) {
		t.Helper()
		row := r.Home().row(t, "c")
		assert.Equal(t, want, KeptWord{Word: row.Word, Production: row.Production, Doubt: row.Doubt, Unread: row.Unread})
		assert.Equal(t, want, *r.Card("laid", "id-c").Says)
	}
	same(KeptWord{Unread: true})
	marks := map[string]Marks{"id-c": {Environment: Field[WordID]{Set: true, Value: "production"}}}
	r.Lay("laid", Rows{Words: StandardWords(), Marks: marks}, nil)
	same(KeptWord{Word: "Production", Production: new(true)})
	r.Lay("laid", Rows{}, Report{{Name: KindCards, Refused: "unreadable"}})
	same(KeptWord{Word: "Production", Production: new(true), Unread: true})

	for connection, id := range map[string]WordID{"a": "production", "b": "staging"} {
		r.must("ann", Step{Do: Set, At: &AddressKey{Plugin: "acme", Connection: "id-" + connection}, Field: fieldEnvironment, Value: raw(id), Was: new(uint64(0))})
	}
	assert.Equal(t, new(true), r.Home().row(t, "a").Production)
	assert.Equal(t, new(false), r.Home().row(t, "b").Production)
	assert.False(t, r.Home().row(t, "a").Unread)
}

func TestATargetThatIsStatedForTheFirstTimeAsksNothing(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "c", Name: "prod"}})
	r.saysWord("prod", false)
	r.Listed("acme", []Listed{{Connection: "c", Name: "prod", Target: "t2"}})
	assert.Empty(t, r.Home().Rows[0].Doubt)
}

func wordOf(id WordID) Step { return word(string(id), string(id), false) }

func TestFiveConnectionsAreRecent(t *testing.T) {
	r := newRig(t)
	names := []string{"a", "b", "c", "d", "e", "f", "g"}
	r.Listed("acme", listOf(names...))
	opens(t, r, "acme", names...)
	home := r.Home()
	assert.Equal(t, []string{"g", "f", "e", "d", "c"}, home.named(home.Recents.Rows))
}

func TestARenamedConnectionTakesItsPlaceByName(t *testing.T) {
	r := newRig(t)
	var given atomic.Bool
	r.Close()
	r.connectionName = func(_, connection, source string) string {
		if connection == "id-a" && given.Load() {
			return "z"
		}
		return source
	}
	r.start()
	r.Listed("acme", listOf("a", "b"))
	home := r.Home()
	require.Equal(t, []string{"a", "b"}, home.named(home.Apps[0].Rows))
	given.Store(true)
	r.Renamed("acme")
	home = r.Home()
	assert.Equal(t, []string{"b", "z"}, home.named(home.Apps[0].Rows))
}

func TestTheNamesOfAPluginAreCachedAtItsFirstListing(t *testing.T) {
	r := newRig(t)
	r.Listed("first", listOf("a"))
	r.Listed("acme", listOf("b"))
	assert.Eventually(t, func() bool {
		held, err := r.files.readCache()
		return err == nil && len(held.apps["first"].connections) == 1 && len(held.apps["acme"].connections) == 1
	}, 5*time.Second, time.Millisecond, "a host that is killed in its first minute keeps them")
}

func TestHomeStaysSmallWhateverAPluginKeeps(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a"))
	folders := make([]KeptFolder, 5000)
	for i := range folders {
		folders[i] = KeptFolder{Group: Group{Alias: strconv.Itoa(i), Name: Field[string]{Set: true, Value: strings.Repeat("x", 5000)}}}
	}
	r.Lay("acme", Rows{
		Folders: folders, Words: []Word{{ID: "w", Label: strings.Repeat("w", 100)}}, Marks: map[string]Marks{"id-a": {Environment: Field[WordID]{Set: true, Value: "w"}}},
	}, Report{{Name: KindFolders, Read: 5000, Taken: 5000}})
	home := r.Home()
	assert.Equal(t, strings.Repeat("w", maxWordRunes-1)+"…", home.Rows[0].Word)
	assert.Len(t, home.Folders[0].Name, maxNameRunes)
	require.Len(t, home.Unread, 1)
	assert.Equal(t, 5000, len(home.Folders)+home.Unread[0].Count, "what is not told is counted")
	first := home.Page(0)
	assert.Empty(t, first.Rows, "the blocks are too much for a row beside them")
	assert.Len(t, home.Page(1).Rows, 1)
	assert.Equal(t, 2, first.Pages)
	out, err := json.Marshal(first)
	require.NoError(t, err)
	assert.Less(t, len(out), 2<<20)
}

func counts(production bool) *bool { return &production }

func TestAWordSaysWhetherItIsProductionWhereSomebodyDid(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a", "b", "c"))
	marked := func(word WordID) Marks { return Marks{Environment: Field[WordID]{Set: true, Value: word}} }
	r.Lay("acme", Rows{
		Words: append(StandardWords(), Word{ID: "edge", Label: "Edge"}),
		Marks: map[string]Marks{"id-a": marked("production"), "id-b": marked("staging"), "id-c": marked("edge")},
	}, nil)
	home := r.Home()
	assert.Equal(t, counts(true), home.row(t, "a").Production)
	assert.Equal(t, counts(false), home.row(t, "b").Production)
	assert.Nil(t, home.row(t, "c").Production, "a word of the plugin's own that nobody classified")
	assert.Equal(t, "Edge", home.row(t, "c").Word)
}

func TestACardThatItsPluginKeepsSaysTheWordWhereverTheConnectionIs(t *testing.T) {
	r := newRig(t)
	r.options.Keepers = []string{"acme"}
	assert.Equal(t, &KeptWord{Unread: true}, r.Card("acme", "id-a").Says, "nothing was read of it so far")

	marked := func(word WordID) Marks { return Marks{Environment: Field[WordID]{Set: true, Value: word}} }
	words := append(StandardWords(), Word{ID: "edge", Label: "Edge"})
	r.Lay("acme", Rows{Words: words, Marks: map[string]Marks{"id-a": marked("production"), "id-c": marked("edge")}}, Report{{Name: KindCards, Read: 2, Taken: 2}})
	assert.Equal(t, &KeptWord{Word: "Production", Production: counts(true)}, r.Card("acme", "id-a").Says, "it is not listed, and on no page of Home")
	assert.Equal(t, &KeptWord{}, r.Card("acme", "id-b").Says, "nobody marked it")
	assert.Equal(t, &KeptWord{Word: "Edge"}, r.Card("acme", "id-c").Says)

	r.Listed("acme", listOf("a", "b"))
	r.Lay("acme", Rows{Words: StandardWords()}, Report{{Name: KindCards, Refused: "x"}})
	assert.Equal(t, &KeptWord{Word: "Production", Production: counts(true), Unread: true}, r.Card("acme", "id-a").Says, "the last that was read stays, and says so")
	assert.Equal(t, &KeptWord{Unread: true}, r.Card("acme", "id-b").Says, "it may have been marked since")
	assert.Equal(t, "Production", r.Home().row(t, "a").Word)

	r.Lay("acme", Rows{Words: words}, Report{{Name: KindCards}})
	assert.Equal(t, &KeptWord{}, r.Card("acme", "id-a").Says, "a good read that has none takes it away")
}
