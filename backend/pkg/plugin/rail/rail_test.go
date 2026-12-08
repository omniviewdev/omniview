package rail

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
)

// at is a day of March 2026, a number of days from its first.
func at(days int) time.Time { return time.Date(2026, time.March, 1+days, 12, 0, 0, 0, time.UTC) }

func ids(layout Layout) []string {
	out := make([]string, 0, len(layout.Entries))
	for _, entry := range layout.Entries {
		out = append(out, entry.ID)
	}
	return out
}

func hidden(layout Layout) []string {
	out := make([]string, 0)
	for _, entry := range layout.Entries {
		if entry.Hidden {
			out = append(out, entry.ID)
		}
	}
	return out
}

func newStore(t testing.TB) (*Store, *appstate.Service) {
	t.Helper()
	svc := appstate.NewTestService(t)
	return NewStore(svc.RootDir(), nil), svc
}

// permutations calls visit with every order the items can be listed in.
func permutations[T any](items []T, visit func([]T)) {
	var walk func(int)
	listed := slices.Clone(items)
	walk = func(from int) {
		if from == len(listed) {
			visit(slices.Clone(listed))
			return
		}
		for i := from; i < len(listed); i++ {
			listed[from], listed[i] = listed[i], listed[from]
			walk(from + 1)
			listed[from], listed[i] = listed[i], listed[from]
		}
	}
	walk(0)
}

func TestLayoutPlacesNewPluginsInTheOrderTheyWereInstalledIn(t *testing.T) {
	store, _ := newStore(t)
	layout, changed, err := store.Layout([]Candidate{
		{ID: "vault", InstalledAt: at(3)},
		{ID: "aws", InstalledAt: at(5)},
		{ID: "legacy", InstalledAt: time.Time{}},
		{ID: "containers", InstalledAt: at(3)},
		{ID: "docs", InstalledAt: at(1)},
	})
	require.NoError(t, err)
	assert.True(t, changed)
	// No known time first, then by time, equal times by id.
	assert.Equal(t, []string{"legacy", "docs", "containers", "vault", "aws"}, ids(layout))
	assert.Empty(t, hidden(layout))
}

func TestLayoutIsTheSameWhicheverWayThePluginsAreListed(t *testing.T) {
	candidates := []Candidate{
		{ID: "d", InstalledAt: at(2)},
		{ID: "b", InstalledAt: at(2)},
		{ID: "a", InstalledAt: at(9)},
		{ID: "c", InstalledAt: time.Time{}},
	}
	want := []string{"c", "b", "d", "a"}
	permutations(candidates, func(listed []Candidate) {
		store, _ := newStore(t)
		layout, _, err := store.Layout(listed)
		require.NoError(t, err)
		assert.Equal(t, want, ids(layout), "listed as %v", listed)
	})
}

func TestLayoutHoldsAPluginInstalledLaterAfterTheOnesTheOrderHolds(t *testing.T) {
	store, _ := newStore(t)
	_, _, err := store.Layout([]Candidate{{ID: "a", InstalledAt: at(1)}, {ID: "b", InstalledAt: at(2)}, {ID: "c", InstalledAt: at(3)}})
	require.NoError(t, err)
	_, _, err = store.Move("c", "a")
	require.NoError(t, err)

	// A plugin that was installed before every other, and one with no time: both are new to the order, so both come after it.
	layout, changed, err := store.Layout([]Candidate{
		{ID: "a", InstalledAt: at(1)}, {ID: "b", InstalledAt: at(2)}, {ID: "c", InstalledAt: at(3)},
		{ID: "z", InstalledAt: at(0)}, {ID: "y", InstalledAt: time.Time{}},
	})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, []string{"c", "a", "b", "y", "z"}, ids(layout))

	again, changed, err := store.Layout([]Candidate{{ID: "z", InstalledAt: at(0)}, {ID: "b", InstalledAt: at(2)}})
	require.NoError(t, err)
	assert.False(t, changed, "nothing is new: nothing is written")
	assert.Equal(t, ids(layout), ids(again))
}

func TestAPluginThatLeavesAndReturnsIsWhereItWas(t *testing.T) {
	store, _ := newStore(t)
	all := []Candidate{{ID: "a", InstalledAt: at(1)}, {ID: "b", InstalledAt: at(2)}, {ID: "c", InstalledAt: at(3)}}
	_, _, err := store.Layout(all)
	require.NoError(t, err)
	_, _, err = store.Move("b", "")
	require.NoError(t, err)
	_, _, err = store.SetHidden("b", true)
	require.NoError(t, err)

	// While it is updated the host does not list it.
	during, _, err := store.Layout([]Candidate{all[0], all[2]})
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "c", "b"}, ids(during))
	assert.Equal(t, []string{"b"}, hidden(during))

	// It comes back, with a new time: it is not new.
	after, changed, err := store.Layout([]Candidate{all[0], all[2], {ID: "b", InstalledAt: at(40)}})
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, []string{"a", "c", "b"}, ids(after))
	assert.Equal(t, []string{"b"}, hidden(after))
}

func TestMove(t *testing.T) {
	start := func(t *testing.T) *Store {
		t.Helper()
		store, _ := newStore(t)
		_, _, err := store.Layout([]Candidate{{ID: "a", InstalledAt: at(1)}, {ID: "b", InstalledAt: at(2)}, {ID: "c", InstalledAt: at(3)}, {ID: "d", InstalledAt: at(4)}})
		require.NoError(t, err)
		return store
	}
	cases := []struct {
		name    string
		id      string
		before  string
		want    []string
		changed bool
	}{
		{name: "up", id: "c", before: "a", want: []string{"c", "a", "b", "d"}, changed: true},
		{name: "down", id: "a", before: "d", want: []string{"b", "c", "a", "d"}, changed: true},
		{name: "to the end", id: "a", before: "", want: []string{"b", "c", "d", "a"}, changed: true},
		{name: "already last", id: "d", before: "", want: []string{"a", "b", "c", "d"}, changed: false},
		{name: "before its own next", id: "b", before: "c", want: []string{"a", "b", "c", "d"}, changed: false},
		{name: "before itself", id: "b", before: "b", want: []string{"a", "b", "c", "d"}, changed: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := start(t)
			layout, changed, err := store.Move(tc.id, tc.before)
			require.NoError(t, err)
			assert.Equal(t, tc.want, ids(layout))
			assert.Equal(t, tc.changed, changed)
		})
	}

	t.Run("refuses a plugin it does not hold", func(t *testing.T) {
		store := start(t)
		for _, pair := range [][2]string{{"nope", "a"}, {"a", "nope"}, {"", "a"}} {
			layout, changed, err := store.Move(pair[0], pair[1])
			require.ErrorIs(t, err, ErrUnknown)
			assert.False(t, changed)
			assert.Equal(t, []string{"a", "b", "c", "d"}, ids(layout), "an order that was refused is the order as it was")
		}
	})

	t.Run("keeps the plugins that are gone where they were", func(t *testing.T) {
		store := start(t)
		_, _, err := store.Layout([]Candidate{{ID: "a"}, {ID: "c"}, {ID: "d"}})
		require.NoError(t, err)
		layout, _, err := store.Move("d", "a")
		require.NoError(t, err)
		// b is not installed: it stays after a, and the others move round it.
		assert.Equal(t, []string{"d", "a", "b", "c"}, ids(layout))
	})
}

func TestSetHidden(t *testing.T) {
	store, _ := newStore(t)
	_, _, err := store.Layout([]Candidate{{ID: "a", InstalledAt: at(1)}, {ID: "b", InstalledAt: at(2)}, {ID: "c", InstalledAt: at(3)}})
	require.NoError(t, err)

	layout, changed, err := store.SetHidden("b", true)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, []string{"b"}, hidden(layout))
	assert.Equal(t, []string{"a", "b", "c"}, ids(layout), "a plugin that is off the rail keeps its place")

	_, changed, err = store.SetHidden("b", true)
	require.NoError(t, err)
	assert.False(t, changed)

	layout, _, err = store.Move("b", "a")
	require.NoError(t, err)
	assert.Equal(t, []string{"b"}, hidden(layout), "moving keeps what the person chose of it")

	layout, changed, err = store.SetHidden("b", false)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Empty(t, hidden(layout))

	_, _, err = store.SetHidden("nope", true)
	require.ErrorIs(t, err, ErrUnknown)
}

func TestTheOrderSurvivesARestart(t *testing.T) {
	svc := appstate.NewTestService(t)
	first := NewStore(svc.RootDir(), nil)
	_, _, err := first.Layout([]Candidate{{ID: "a", InstalledAt: at(1)}, {ID: "b", InstalledAt: at(2)}, {ID: "c", InstalledAt: at(3)}})
	require.NoError(t, err)
	_, _, err = first.Move("c", "a")
	require.NoError(t, err)
	_, _, err = first.SetHidden("b", true)
	require.NoError(t, err)

	second := NewStore(svc.RootDir(), nil)
	layout, err := second.Current()
	require.NoError(t, err)
	assert.Equal(t, []string{"c", "a", "b"}, ids(layout))
	assert.Equal(t, []string{"b"}, hidden(layout))

	data, err := svc.RootDir().ReadFile(FileName)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"version": 1`)
	_, statErr := svc.RootDir().Stat(FileName + ".tmp")
	assert.ErrorIs(t, statErr, fs.ErrNotExist, "the file written beside it is renamed over it, never left")
}

func TestCurrentPlacesNothing(t *testing.T) {
	store, _ := newStore(t)
	layout, err := store.Current()
	require.NoError(t, err)
	assert.NotNil(t, layout.Entries, "a window reads an empty list, not none")
	assert.Empty(t, layout.Entries)
}

func TestAFileThatCannotBeReadIsKeptAsideAndTheRailStartsOver(t *testing.T) {
	for name, content := range map[string]string{
		"not json":        "{{{",
		"another version": `{"version": 2, "entries": [{"id": "a", "hidden": false}]}`,
		"no version":      `{"entries": [{"id": "a", "hidden": false}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			svc := appstate.NewTestService(t)
			require.NoError(t, svc.RootDir().WriteFile(FileName, []byte(content), fileMode))
			var told []error
			store := NewStore(svc.RootDir(), func(err error) { told = append(told, err) })

			layout, changed, err := store.Layout([]Candidate{{ID: "b", InstalledAt: at(1)}})
			require.NoError(t, err)
			assert.True(t, changed)
			assert.Equal(t, []string{"b"}, ids(layout))
			require.Len(t, told, 1)

			kept, err := svc.RootDir().ReadFile(FileName + damagedSuffix)
			require.NoError(t, err)
			assert.Equal(t, content, string(kept), "the text is kept exactly")
			written, err := NewStore(svc.RootDir(), nil).Current()
			require.NoError(t, err)
			assert.Equal(t, []string{"b"}, ids(written))
		})
	}
}

func TestAFileEditedByHandIsRepaired(t *testing.T) {
	svc := appstate.NewTestService(t)
	text := `{"version": 1, "entries": [{"id": "a", "hidden": true}, {"id": ""}, {"id": "b"}, {"id": "a"}]}`
	require.NoError(t, svc.RootDir().WriteFile(FileName, []byte(text), fileMode))
	layout, err := NewStore(svc.RootDir(), nil).Current()
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, ids(layout))
	assert.Equal(t, []string{"a"}, hidden(layout), "the first place of a plugin is the one that stands")
}

func TestPlacesOfPluginsThatAreGoneAreKeptUpToALimit(t *testing.T) {
	store, _ := newStore(t)
	var all []Candidate
	for i := range MaxRemembered + 10 {
		all = append(all, Candidate{ID: fmt.Sprintf("p%03d", i), InstalledAt: at(i)})
	}
	_, _, err := store.Layout(all)
	require.NoError(t, err)

	// Two stay installed, among the earliest of the order: they are never forgotten.
	stay := []Candidate{all[0], all[1]}
	layout, changed, err := store.Layout(stay)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Len(t, layout.Entries, 2+MaxRemembered)
	assert.Equal(t, []string{"p000", "p001"}, ids(layout)[:2])
	assert.Equal(t, "p010", ids(layout)[2], "the eight earliest of the others (p002 to p009) went first")
	assert.Equal(t, fmt.Sprintf("p%03d", MaxRemembered+9), ids(layout)[len(layout.Entries)-1])
}

// brokenRoot is a state root whose writes fail.
type brokenRoot struct{ Root }

func (brokenRoot) OpenFile(string, int, fs.FileMode) (*os.File, error) {
	return nil, errors.New("read-only")
}

func TestAWriteThatFailsChangesNothing(t *testing.T) {
	svc := appstate.NewTestService(t)
	good := NewStore(svc.RootDir(), nil)
	_, _, err := good.Layout([]Candidate{{ID: "a", InstalledAt: at(1)}, {ID: "b", InstalledAt: at(2)}})
	require.NoError(t, err)

	store := NewStore(brokenRoot{Root: svc.RootDir()}, nil)
	layout, changed, err := store.Move("b", "a")
	require.Error(t, err)
	assert.False(t, changed)
	assert.Equal(t, []string{"a", "b"}, ids(layout), "the answer is the order as it was kept")
	layout, _, err = store.SetHidden("a", true)
	require.Error(t, err)
	assert.Empty(t, hidden(layout))

	// A place made for a new plugin is answered all the same, and kept in the order until it can be written (the tests below).
	var told []error
	store = NewStore(brokenRoot{Root: svc.RootDir()}, func(err error) { told = append(told, err) })
	layout, changed, err = store.Layout([]Candidate{{ID: "a"}, {ID: "b"}, {ID: "c", InstalledAt: at(3)}})
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, []string{"a", "b", "c"}, ids(layout))
	assert.Len(t, told, 1)
	data, readErr := svc.RootDir().ReadFile(FileName)
	require.NoError(t, readErr)
	assert.NotContains(t, string(data), `"c"`)
}

// flakyRoot is a state root whose writes fail for as long as broken is set: a disk that is full, until it is not.
type flakyRoot struct {
	Root
	broken bool
}

func (r *flakyRoot) OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error) {
	if r.broken {
		return nil, errors.New("no space left on device")
	}
	return r.Root.OpenFile(name, flag, perm)
}

func TestAPlaceThatCouldNotBeWrittenIsKeptSoThePluginCanBeMovedOnceItCan(t *testing.T) {
	svc := appstate.NewTestService(t)
	root := &flakyRoot{Root: svc.RootDir(), broken: true}
	var told []error
	store := NewStore(root, func(err error) { told = append(told, err) })

	layout, changed, err := store.Layout([]Candidate{{ID: "a", InstalledAt: at(1)}, {ID: "b", InstalledAt: at(2)}})
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, []string{"a", "b"}, ids(layout))
	require.Len(t, told, 1)

	// The disk has room again. The plugin that was placed while it had none is in the order, so the person can move it.
	root.broken = false
	layout, changed, err = store.Move("b", "a")
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, []string{"b", "a"}, ids(layout))

	// What the file holds is the whole order, and not only the move.
	restarted, err := NewStore(svc.RootDir(), nil).Current()
	require.NoError(t, err)
	assert.Equal(t, []string{"b", "a"}, ids(restarted))
}

func TestAPlaceThatCouldNotBeWrittenIsWrittenByTheNextCall(t *testing.T) {
	svc := appstate.NewTestService(t)
	root := &flakyRoot{Root: svc.RootDir(), broken: true}
	store := NewStore(root, nil)
	candidates := []Candidate{{ID: "a", InstalledAt: at(1)}, {ID: "b", InstalledAt: at(2)}}
	_, changed, err := store.Layout(candidates)
	require.NoError(t, err)
	assert.False(t, changed)

	root.broken = false
	layout, changed, err := store.Layout(candidates)
	require.NoError(t, err)
	assert.True(t, changed, "nothing is new to the order, but it is not in the file")
	assert.Equal(t, []string{"a", "b"}, ids(layout))
	data, readErr := svc.RootDir().ReadFile(FileName)
	require.NoError(t, readErr)
	assert.Contains(t, string(data), `"b"`)

	// Written, it is not written again.
	_, changed, err = store.Layout(candidates)
	require.NoError(t, err)
	assert.False(t, changed)
}

func TestWhatIsAnsweredIsACopy(t *testing.T) {
	store, _ := newStore(t)
	layout, _, err := store.Layout([]Candidate{{ID: "a", InstalledAt: at(1)}, {ID: "b", InstalledAt: at(2)}})
	require.NoError(t, err)
	layout.Entries[0].ID = "changed"
	again, err := store.Current()
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, ids(again))
}

func TestCallsFromManyWindowsAtOnceLeaveOneWholeOrder(t *testing.T) {
	store, svc := newStore(t)
	candidates := make([]Candidate, 0, 8)
	for i := range 8 {
		candidates = append(candidates, Candidate{ID: fmt.Sprintf("p%d", i), InstalledAt: at(i)})
	}
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for round := range 25 {
				id := fmt.Sprintf("p%d", (worker+round)%8)
				before := fmt.Sprintf("p%d", (worker*3+round)%8)
				_, _, _ = store.Layout(candidates)
				_, _, _ = store.Move(id, before)
				_, _, _ = store.SetHidden(id, round%2 == 0)
			}
		}()
	}
	wg.Wait()

	layout, err := store.Current()
	require.NoError(t, err)
	got := ids(layout)
	assert.Len(t, got, 8)
	slices.Sort(got)
	assert.Equal(t, []string{"p0", "p1", "p2", "p3", "p4", "p5", "p6", "p7"}, got, "every plugin once")

	onDisk, err := NewStore(svc.RootDir(), nil).Current()
	require.NoError(t, err)
	assert.Equal(t, layout, onDisk, "the file holds the order the last call left")
}

func TestAStoreWithNoRootKeepsTheOrderInMemory(t *testing.T) {
	store := NewStore(nil, nil)
	_, _, err := store.Layout([]Candidate{{ID: "a", InstalledAt: at(1)}, {ID: "b", InstalledAt: at(2)}})
	require.NoError(t, err)
	layout, changed, err := store.Move("b", "a")
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, []string{"b", "a"}, ids(layout))
}

// BenchmarkLayoutSteady is the read the window makes when it starts and after each change: every plugin is placed already, so nothing is written.
func BenchmarkLayoutSteady(b *testing.B) {
	for _, size := range []int{10, 100} {
		b.Run(fmt.Sprintf("%d plugins", size), func(b *testing.B) {
			store, _ := newStore(b)
			candidates := make([]Candidate, size)
			for i := range candidates {
				candidates[i] = Candidate{ID: fmt.Sprintf("plugin-%03d", i), InstalledAt: at(i)}
			}
			if _, _, err := store.Layout(candidates); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := store.Layout(candidates); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkMove is a drop: the order is changed in memory and written whole, to a file of its own, then renamed over the old one.
func BenchmarkMove(b *testing.B) {
	store, _ := newStore(b)
	candidates := make([]Candidate, 20)
	for i := range candidates {
		candidates[i] = Candidate{ID: fmt.Sprintf("plugin-%03d", i), InstalledAt: at(i)}
	}
	if _, _, err := store.Layout(candidates); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		// The last entry goes before the first, then the first before the last: the order changes every time.
		before := "plugin-000"
		id := "plugin-019"
		if i%2 == 1 {
			before, id = "", "plugin-019"
		}
		if _, _, err := store.Move(id, before); err != nil {
			b.Fatal(err)
		}
	}
}
