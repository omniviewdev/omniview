package organization

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTwoCallersAndTwoFieldsBothStay(t *testing.T) {
	r := newRig(t)
	r.must("ann", r.sets("c", "owner", "red"))
	seen := r.Snapshot().Revision()
	ann, bob := r.sets("c", "owner", "blue"), r.sets("c", "note", "call Ann")
	for i, step := range []Step{ann, bob} {
		result, err := r.Change(as("x"), Change{Operation: fmt.Sprint("two-", i), Seen: seen, Steps: []Step{step}})
		require.NoError(t, err)
		require.Empty(t, result.Conflicts)
	}
	assert.Equal(t, "blue", r.marks("c").Owner.Value)
	assert.Equal(t, "call Ann", r.marks("c").Note.Value)
}

func TestTwoCallersAndOneFieldAreAConflict(t *testing.T) {
	r := newRig(t)
	r.must("ann", word("prod", "Live", true), word("stage", "Before live", false))
	r.must("ann", r.sets("c", "environment", "prod"), r.sets("c", "note", "one"))
	ann, bob := r.sets("c", "environment", "stage"), r.sets("c", "environment", "prod")
	first := r.must("ann", ann)
	before := asRead(t, r.doc())

	result, err := r.change("bob", Step{Do: AddTag, At: at("c"), Value: raw("late")}, bob)
	require.NoError(t, err)
	require.Len(t, result.Conflicts, 1)
	conflict := result.Conflicts[0]
	assert.Equal(t, 1, conflict.Step)
	assert.JSONEq(t, `"stage"`, string(conflict.Value))
	assert.Equal(t, Actor("ann"), conflict.By)
	assert.Equal(t, first.Revision, conflict.Revision)
	assert.Equal(t, r.marks("c").Environment.Stamp.At, conflict.At)
	assert.Zero(t, result.Revision)
	assert.Equal(t, before, asRead(t, r.doc()), "nothing of the change is made")

	r.must("ann", Step{Do: Clear, At: at("c"), Field: "note", Was: r.was("c", "note")})
	result, err = r.change("bob", Step{Do: Set, At: at("c"), Field: "note", Value: raw("two"), Was: new(uint64(1))})
	require.NoError(t, err)
	require.Len(t, result.Conflicts, 1)
	assert.False(t, result.Conflicts[0].Set, "it was cleared, and that is a change too")

	_, err = r.change("bob", Step{Do: Set, At: at("c"), Field: "note", Value: raw("two")})
	require.ErrorIs(t, err, errMissing)
}

func TestARetryGetsTheFirstAnswer(t *testing.T) {
	r := newRig(t)
	add := Change{Operation: "add", Seen: 0, Steps: []Step{{Do: AddTag, At: at("c"), Value: raw("legacy")}, {Do: CreateGroup, Value: raw(map[string]any{"name": "New"})}}}
	first, err := r.Change(as("ann"), add)
	require.NoError(t, err)
	require.Len(t, first.Made, 2)
	r.must("bob", Step{Do: DropTag, At: at("c"), Value: raw("Legacy")})
	r.restart()

	again, err := r.Change(as("ann"), add)
	require.NoError(t, err)
	assert.True(t, again.Again)
	assert.Equal(t, first.Revision, again.Revision)
	assert.Equal(t, first.Made, again.Made)
	assert.Empty(t, r.marks("c").Tags, "it is not made twice")
	assert.Len(t, r.doc().Groups, 1)

	add.Steps[0].Value = raw("other")
	_, err = r.Change(as("ann"), add)
	require.ErrorIs(t, err, ErrOtherSteps)
}

func TestARetryWhoseIdIsForgottenIsNotMade(t *testing.T) {
	r := newRig(t)
	add := Change{Operation: "add", Seen: 0, Steps: []Step{{Do: AddTag, At: at("c"), Value: raw("legacy")}}}
	first, err := r.Change(as("ann"), add)
	require.NoError(t, err)
	r.must("bob", Step{Do: DropTag, At: at("c"), Value: raw("legacy")})
	r.Close()

	// The other changes are written in one go: each would be a file.
	d := *r.doc()
	for i := range keptOperations - len(d.Operations) {
		d.Revision++
		d.Operations = append(slices.Clip(d.Operations), operation{ID: fmt.Sprint("other-", i), Revision: d.Revision, Steps: "", Made: nil, Kept: true, Unknown: nil})
	}
	file, err := encode(&d)
	require.NoError(t, err)
	r.put(FileName, file)
	r.start()
	again, err := r.Change(as("ann"), add)
	require.NoError(t, err)
	require.True(t, again.Again, "the oldest id that is kept")
	require.Equal(t, first.Revision, again.Revision)

	r.must("bob", Step{Do: AddTag, At: at("c"), Value: raw("one more")})
	require.Len(t, r.doc().Operations, keptOperations)
	_, err = r.Change(as("ann"), add)
	require.ErrorIs(t, err, ErrReadAgain)
	assert.NotContains(t, r.marks("c").Tags, "legacy")
	r.restart()
	_, err = r.Change(as("ann"), add)
	require.ErrorIs(t, err, ErrReadAgain, "after a restart too")
	add.Seen = r.Snapshot().Revision()
	_, err = r.Change(as("ann"), add)
	require.NoError(t, err, "a caller that has read since knows that it is not there")
}

func TestAChangeSaysWhoMakesIt(t *testing.T) {
	r := newRig(t)
	_, err := r.Change(context.Background(), Change{Operation: "x", Seen: 0, Steps: []Step{{Do: AddTag, At: at("c"), Value: raw("x")}}})
	require.ErrorIs(t, err, errActor)
	ended, end := context.WithCancel(as("ann"))
	end()
	_, err = r.Change(ended, Change{Operation: "x", Seen: 0, Steps: []Step{{Do: AddTag, At: at("c"), Value: raw("x")}}})
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, r.doc().Things)
}

func TestWhatIsRefusedIsNotWritten(t *testing.T) {
	r := fullRig(t)
	before := asRead(t, r.doc())
	r.restart() // The copy of the day is written.
	files := r.names()
	long := strings.Repeat("x", maxTextBytes+1)
	var links, tags []Step
	for i := range maxLinks {
		links = append(links, Step{Do: PutLink, At: at("a"), Field: fmt.Sprint("l", i), Value: raw(map[string]string{"title": "x", "address": "https://x"})})
	}
	for i := range maxTags {
		tags = append(tags, Step{Do: AddTag, At: at("a"), Value: raw(fmt.Sprint("t", i))})
	}
	link := func(address string) []Step {
		return []Step{{Do: PutLink, At: at("a"), Value: raw(map[string]string{"title": "x", "address": address})}}
	}
	for name, steps := range map[string][]Step{
		"no step":                       {},
		"too many steps":                make([]Step, maxSteps+1),
		"a verb that is none":           {{Do: "explode", At: at("a")}},
		"a field that is none":          {{Do: Set, At: at("a"), Field: "readOnly", Value: raw(true), Was: new(uint64(0))}},
		"the rule of a group":           {{Do: Set, Group: "eu", Field: "rule", Value: raw([]Test{}), Was: new(uint64(0))}},
		"a thing that is not there":     {{Do: AddTag, Thing: "c_none", Value: raw("x")}},
		"an address of nothing":         {{Do: AddTag, At: &AddressKey{Plugin: "", Connection: "x"}, Value: raw("x")}},
		"a plugin with a slash":         {{Do: AddTag, At: &AddressKey{Plugin: "a/b", Connection: "x"}, Value: raw("x")}},
		"an id of no text":              {{Do: AddTag, At: &AddressKey{Plugin: "a", Connection: "\xff"}, Value: raw("x")}},
		"a blank name":                  {r.sets("a", "owner", "  ")},
		"a name that is too long":       {r.sets("a", "owner", long)},
		"a note that is too long":       {r.sets("a", "note", strings.Repeat("x", maxNoteBytes+1))},
		"a word that nobody made":       {r.sets("a", "environment", "nowhere")},
		"a criticality that is none":    {r.sets("a", "criticality", "high")},
		"a favourite in a place":        {r.sets("a", "favourite", "V0000")},
		"a value of another type":       {r.sets("a", "owner", 7)},
		"no value":                      {{Do: Set, At: at("a"), Field: "owner", Was: r.was("a", "owner")}},
		"a tag that is too long":        {{Do: AddTag, At: at("a"), Value: raw(strings.Repeat("é", maxTagRunes+1))}},
		"a tag too many":                tags,
		"a link too many":               links,
		"a script for a link":           link("javascript:alert(1)"),
		"a file for a link":             link("file:///etc/passwd"),
		"a link to nowhere":             link("https://"),
		"a link id with a slash":        {{Do: PutLink, At: at("a"), Field: "a/b", Value: raw(map[string]string{"title": "x", "address": "https://x"})}},
		"a group without a name":        {{Do: CreateGroup, Value: raw(map[string]any{"name": " "})}},
		"a group that is there":         {{Do: CreateGroup, Group: "eu", Value: raw(map[string]any{"name": "x"})}},
		"a member of no group":          {{Do: AddMember, Group: "us", At: at("a")}},
		"a word that is used":           {{Do: DropWord, Field: "prod"}},
		"a view of no group":            {{Do: PutView, Value: raw(ViewValue{Name: "x", Group: "us"}), Was: new(uint64(0))}},
		"a view with a test of nothing": {{Do: PutView, Value: raw(ViewValue{Name: "x", Tests: []Test{{}}}), Was: new(uint64(0))}},
		"a move to no side":             {{Do: Move, Group: "eu", Beside: "x", Value: raw("up")}},
	} {
		result, err := r.change("ann", steps...)
		var refusal RefusalError
		require.ErrorAs(t, err, &refusal, name)
		assert.Zero(t, result.Revision, name)
	}
	assert.Equal(t, before, asRead(t, r.doc()))
	r.Close()
	assert.Subset(t, r.names(), files)
	assert.Equal(t, before, string(r.read(FileName)))
}

func TestALimitBindsTheWriteOnly(t *testing.T) {
	r := newRig(t)
	r.must("ann", r.sets("c", "note", "x"), Step{Do: AddTag, At: at("c"), Value: raw("x")})
	r.Close()
	d := *r.doc()
	d.Marks = map[rowKey[ThingID]]Marks{}
	key := rowKey[ThingID]{ID: r.thing("c"), Source: Person}
	marks := r.marks("c")
	marks.Note.Value = strings.Repeat("x", 2*maxNoteBytes)
	marks.Tags = map[string]Tag{}
	for i := range 70 {
		marks.Tags[fmt.Sprint("t", i)] = Tag{Text: fmt.Sprint("t", i), Stamp: marks.Note.Stamp, Unknown: nil}
	}
	d.Marks[key] = marks
	file, err := encode(&d)
	require.NoError(t, err)
	r.put(FileName, file)
	r.start()
	require.Equal(t, StateSound, r.Opening().State, "a larger old value is read")

	r.must("ann", Step{Do: DropTag, At: at("c"), Value: raw("t1")})
	_, err = r.change("ann", Step{Do: AddTag, At: at("c"), Value: raw("new")})
	require.Error(t, err)
	r.must("ann", r.sets("c", "owner", "red"))
	r.must("ann", r.sets("c", "note", strings.Repeat("x", 2*maxNoteBytes-1)))
	_, err = r.change("ann", r.sets("c", "note", strings.Repeat("x", 2*maxNoteBytes)))
	require.Error(t, err)
}

func TestTheCountOfFoldersIsBoundedForAnUndoToo(t *testing.T) {
	r := newRig(t)
	steps := make([]Step, maxGroups)
	for i := range steps {
		steps[i] = Step{Do: CreateGroup, Group: fmt.Sprint("g", i), Value: raw(map[string]any{"name": "x"})}
	}
	r.must("ann", steps...)
	one := Step{Do: CreateGroup, Value: raw(map[string]any{"name": "x"})}
	_, err := r.change("ann", one)
	require.EqualError(t, err, "You can have at most 200 folders.")
	deleted := r.must("ann", Step{Do: DeleteGroup, Group: "g0"})
	r.must("ann", one)
	require.EqualError(t, r.undoes("ann", deleted.Revision), "You can have at most 200 folders.")
	assert.Len(t, r.doc().Groups, maxGroups)
}

func TestCardsOfListedConnectionsAreBounded(t *testing.T) {
	r := newRig(t)
	listed := make([]Listed, maxCards+1)
	for i := range listed {
		listed[i] = Listed{Connection: fmt.Sprint("c", i)}
	}
	tags := func(from, to int) []Step {
		steps := make([]Step, 0, to-from)
		for i := from; i < to; i++ {
			steps = append(steps, Step{Do: AddTag, At: at(fmt.Sprint("c", i)), Value: raw("x")})
		}
		return steps
	}
	for from := 0; from < maxCards; from += maxSteps {
		r.must("ann", tags(from, min(from+maxSteps, maxCards))...)
	}
	r.must("ann", Step{Do: AddTag, At: at("never-listed"), Value: raw("x")})
	r.Listed("acme", listed)
	_, err := r.change("ann", tags(maxCards, maxCards+1)...)
	require.EqualError(t, err, "You can have at most 4096 cards.")
	r.must("ann", Step{Do: AddTag, At: at("not-listed-either"), Value: raw("x")})
}

func TestADeletedFolderKeepsItsConnections(t *testing.T) {
	r := fullRig(t)
	deleted := r.must("ann", Step{Do: DeleteGroup, Group: "eu"})
	assert.Empty(t, r.doc().Members)
	assert.Empty(t, r.doc().Views, "a view of it ends with it")
	assert.Len(t, r.doc().Things, 2)
	r.restart()
	require.NoError(t, r.undoes("ann", deleted.Revision))
	assert.Len(t, r.doc().Members, 2)
	assert.Len(t, r.doc().Views, 1)
	assert.Equal(t, "Europe", r.doc().Groups[rowKey[string]{ID: "eu", Source: Person}].Name.Value)
}

func TestAnItemMovesPastTheNeighbourThatThePersonSaw(t *testing.T) {
	r := newRig(t)
	order := func() string {
		d := newDraft(r.doc(), 0, "", r.now())
		names := map[string]string{}
		for _, name := range []string{"a", "b", "c", "d"} {
			names[string(r.thing(name))] = name
		}
		var out strings.Builder
		for _, item := range d.favourites() {
			out.WriteString(names[item.id])
		}
		return out.String()
	}
	for _, name := range []string{"a", "b", "c", "d"} {
		r.must("ann", r.sets(name, "favourite", true))
	}
	require.Equal(t, "abcd", order())
	move := func(item, side, beside string) string {
		r.must("ann", Step{Do: Move, Thing: r.thing(item), Beside: string(r.thing(beside)), Value: raw(side)})
		return order()
	}
	assert.Equal(t, "bacd", move("a", "after", "b"))
	assert.Equal(t, "bacd", move("a", "after", "b"), "two people who make one move make it once")
	assert.Equal(t, "dbac", move("d", "before", "b"))
	assert.Equal(t, "dbca", move("a", "after", "c"))
	assert.Equal(t, "cdba", move("c", "before", "d"))
	before := r.marks("b").Favourite.Stamp
	assert.Equal(t, "dcba", move("c", "after", "d"))
	assert.Equal(t, before, r.marks("b").Favourite.Stamp, "no other item is written")
	r.must("ann", r.sets("d", "favourite", true))
	assert.Equal(t, "dcba", order(), "a favourite that is one stays where it is")
	r.must("ann", Step{Do: Move, Thing: r.thing("a"), Beside: "c_gone", Value: raw("before")})
	assert.Equal(t, "dcba", order())
}

func TestThereIsAlwaysAPlaceBetweenTwoOthers(t *testing.T) {
	places := []Order{orderAfter("")}
	for i := range 3000 {
		n := i * 7919 % (len(places) + 1)
		var at Order
		switch n {
		case 0:
			at = orderBefore(places[0])
		case len(places):
			at = orderAfter(places[len(places)-1])
		default:
			at = orderBetween(places[n-1], places[n])
		}
		if n > 0 {
			require.Less(t, places[n-1], at)
		}
		if n < len(places) {
			require.Less(t, at, places[n])
		}
		places = slices.Insert(places, n, at)
	}
	for at, i := Order("00002"), 0; i < 20; i++ {
		next := orderBefore(at)
		require.Less(t, next, at)
		at = next
	}
	for at, i := Order("zzzzy"), 0; i < 20; i++ {
		next := orderAfter(at)
		require.Greater(t, next, at)
		at = next
	}
}

func TestAChangeThatCouldNotBeWrittenIsNotMade(t *testing.T) {
	r := newRig(t)
	r.must("ann", r.sets("c", "note", "one"))
	before := asRead(t, r.doc())
	full := errors.New("no space left")
	r.flushes(func(*os.File) error { return full })
	add := Change{Operation: "retry", Seen: r.Snapshot().Revision(), Steps: []Step{r.sets("c", "note", "two")}}
	_, err := r.Change(as("ann"), add)
	require.ErrorIs(t, err, full)
	assert.Equal(t, before, asRead(t, r.doc()))
	r.flushes(memoryOnly)
	result, err := r.Change(as("ann"), add)
	require.NoError(t, err)
	assert.False(t, result.Again)
	r.restart()
	assert.Equal(t, "two", r.marks("c").Note.Value)
}

// The file is in its place, and a loss of power may still take it back: the caller is not told that it is saved until it is.
func TestAChangeWhoseFolderIsNotFlushedIsNotToldAsSaved(t *testing.T) {
	r := newRig(t)
	broken := errors.New("the folder cannot be flushed")
	r.flushes(func(f *os.File) error {
		if info, err := f.Stat(); err == nil && info.IsDir() {
			return broken
		}
		return nil
	})
	set := Change{Operation: "retry", Seen: 0, Steps: []Step{r.sets("c", "note", "one")}}
	_, err := r.Change(as("ann"), set)
	require.ErrorIs(t, err, broken)
	assert.Equal(t, "one", r.marks("c").Note.Value, "memory is what the file is")
	_, err = r.Change(as("ann"), set)
	require.ErrorIs(t, err, broken, "still")
	r.flushes(memoryOnly)
	result, err := r.Change(as("ann"), set)
	require.NoError(t, err)
	assert.True(t, result.Again)
}

func TestNothingChangesAfterTheEnd(t *testing.T) {
	r := newRig(t)
	r.Close()
	_, err := r.change("ann", Step{Do: AddTag, At: at("c"), Value: raw("x")})
	require.ErrorIs(t, err, ErrClosed)
	r.Listed("acme", []Listed{{Connection: "c", Target: "t1"}})
	assert.Empty(t, r.doc().Addresses)
	assert.Empty(t, r.names())
}

func TestAReadAllocatesNothing(t *testing.T) {
	r := fullRig(t)
	total := 0
	allocations := testing.AllocsPerRun(100, func() {
		snapshot := r.Snapshot()
		id, _ := snapshot.At("acme", "a")
		thing, _ := snapshot.Thing(id)
		marks, _ := snapshot.Marks(id)
		total += len(marks.Tags) + len(thing.Plugin) + int(snapshot.Revision())
	})
	assert.Zero(t, allocations)
	assert.NotZero(t, total)
}

func TestASubscriberIsToldOfEachChangeAndMayRead(t *testing.T) {
	r := newRig(t)
	told := make(chan uint64, 16)
	end := r.Subscribe(func(v Version) {
		if v.Revision <= r.Snapshot().Revision() {
			told <- v.Revision
		}
	})
	first := r.must("ann", Step{Do: AddTag, At: at("c"), Value: raw("x")})
	assert.Equal(t, first.Revision, <-told)
	r.Listed("acme", []Listed{{Connection: "c", Target: "t1"}})
	assert.Equal(t, first.Revision+1, <-told)
	end()
	r.must("ann", Step{Do: AddTag, At: at("c"), Value: raw("y")})
	r.Close()
	assert.Empty(t, told)
}
