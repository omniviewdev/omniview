package organization

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnUndoThatALaterChangeNeedsIsRefused(t *testing.T) {
	prod := word("prod", "Production", true)
	folder := Step{Do: CreateGroup, Group: "eu", Value: raw(map[string]any{"name": "Europe", "folder": true})}
	member := Step{Do: AddMember, Group: "eu", At: at("c")}
	tag := Step{Do: AddTag, At: at("c"), Value: raw("legacy")}
	for name, c := range map[string]struct {
		before       []Step
		first, later func(r *rig) Step
	}{
		"A colours a new card, B marks it production": {
			before: []Step{prod},
			first:  func(r *rig) Step { return r.sets("c", "colour", "red") },
			later:  func(r *rig) Step { return r.sets("c", "environment", "prod") },
		},
		"A makes a folder, B puts a connection in": {
			before: []Step{prod},
			first:  func(*rig) Step { return folder },
			later:  func(*rig) Step { return member },
		},
		"A makes a folder, B makes a view of it": {
			before: []Step{prod},
			first:  func(*rig) Step { return folder },
			later: func(*rig) Step {
				return Step{Do: PutView, Value: raw(ViewValue{Name: "x", Group: "eu"}), Was: new(uint64(0))}
			},
		},
		"A makes a card, B puts it in a folder": {
			before: []Step{folder},
			first:  func(*rig) Step { return tag },
			later:  func(*rig) Step { return member },
		},
		"A makes a word, B uses it": {
			before: []Step{{Do: AddTag, At: at("c"), Value: raw("x")}},
			first:  func(*rig) Step { return prod },
			later:  func(r *rig) Step { return r.sets("c", "environment", "prod") },
		},
		"B says the same value again": {
			before: []Step{prod},
			first:  func(r *rig) Step { return r.sets("c", "environment", "prod") },
			later:  func(r *rig) Step { return r.sets("c", "environment", "prod") },
		},
		"B says the same tag again": {
			before: []Step{prod},
			first:  func(*rig) Step { return tag },
			later:  func(*rig) Step { return tag },
		},
		"B makes the folder of A a group": {
			before: []Step{prod},
			first:  func(*rig) Step { return folder },
			later: func(r *rig) Step {
				return Step{Do: Clear, Group: "eu", Field: "place", Was: new(r.doc().Groups[rowKey[string]{ID: "eu", Source: Person}].Place.Stamp.Rev)}
			},
		},
		"B clears what A coloured": {
			before: []Step{prod},
			first:  func(r *rig) Step { return r.sets("c", "colour", "red") },
			later:  func(r *rig) Step { return Step{Do: Clear, At: at("c"), Field: "colour", Was: r.was("c", "colour")} },
		},
		"A takes a connection out of a folder, B deletes the folder": {
			before: []Step{folder, member},
			first:  func(*rig) Step { return Step{Do: DropMember, Group: "eu", At: at("c")} },
			later:  func(*rig) Step { return Step{Do: DeleteGroup, Group: "eu"} },
		},
		"A clears a word of a card, B takes the word away": {
			before: []Step{prod, {Do: Set, At: at("c"), Field: "environment", Value: raw("prod"), Was: new(uint64(0))}},
			first: func(r *rig) Step {
				return Step{Do: Clear, At: at("c"), Field: "environment", Was: r.was("c", "environment")}
			},
			later: func(*rig) Step { return Step{Do: DropWord, Field: "prod"} },
		},
		"B takes the tag off": {
			before: []Step{prod},
			first:  func(*rig) Step { return tag },
			later:  func(*rig) Step { return Step{Do: DropTag, At: at("c"), Value: raw("legacy")} },
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.must("zoe", c.before...)
			first := r.must("ann", c.first(r))
			later := r.must("bob", c.later(r))
			before := asRead(t, r.doc())

			err := r.undoes("ann", first.Revision)

			var refusal RefusalError
			require.ErrorAs(t, err, &refusal)
			assert.Contains(t, refusal.Error(), "by bob at "+r.now().UTC().Format("2006-01-02"))
			assert.Contains(t, refusal.Error(), fmt.Sprintf("(change %d)", later.Revision))
			assert.Equal(t, before, asRead(t, r.doc()))
			r.restart()
			assert.Equal(t, StateSound, r.Opening().State)
			require.NoError(t, r.undoes("bob", later.Revision), "the later one can be undone")
			require.NoError(t, r.undoes("ann", first.Revision), "and then the first one can")
			r.restart()
			assert.Equal(t, StateSound, r.Opening().State)
		})
	}
}

func TestAnUndoneClearBringsBackWhenItWasSaid(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "c", Target: "t1"}})
	r.must("ann", word("prod", "Production", true))
	said := r.must("ann", r.sets("c", "environment", "prod"))
	stamp := r.marks("c").Environment.Stamp
	require.Equal(t, said.Revision, stamp.Said)
	r.Listed("acme", []Listed{{Connection: "c", Target: "t2"}})
	cleared := r.must("bob", Step{Do: Clear, At: at("c"), Field: "environment", Was: r.was("c", "environment")})
	require.False(t, r.marks("c").Environment.Set)

	require.NoError(t, r.undoes("bob", cleared.Revision))

	back := r.marks("c").Environment
	assert.Equal(t, WordID("prod"), back.Value)
	assert.Equal(t, said.Revision, back.Stamp.Said, "it is about the system that was there when it was said")
	assert.Greater(t, back.Stamp.Rev, cleared.Revision, "it was written now: who read it before the undo has to read again")
	assert.Equal(t, stamp.By, back.Stamp.By)
	assert.Equal(t, stamp.At, back.Stamp.At)
	result, err := r.change("zoe", Step{Do: Clear, At: at("c"), Field: "environment", Was: &said.Revision})
	require.NoError(t, err)
	assert.Len(t, result.Conflicts, 1)
}

func TestAnUndoTakesBackEverythingAndCanBeUndone(t *testing.T) {
	r := fullRig(t)
	was := asPerson(r)
	changed := r.must("ann",
		r.sets("a", "name", "other"), Step{Do: Clear, At: at("a"), Field: "note", Was: r.was("a", "note")},
		Step{Do: DropTag, At: at("a"), Value: raw("team red")}, Step{Do: AddTag, At: at("a"), Value: raw("blue")},
		Step{Do: DropLink, At: at("a"), Field: "wiki"}, Step{Do: DropMember, Group: "eu", At: at("b")},
		Step{Do: DropView, View: "v"}, Step{Do: CreateGroup, Group: "us", Value: raw(map[string]any{"name": "US"})},
		Step{Do: AddMember, Group: "us", At: at("new")}, Step{Do: AddTag, At: at("new"), Value: raw("x")})
	then := asPerson(r)
	require.NotEqual(t, was, then)
	r.restart()

	require.NoError(t, r.undoes("ann", changed.Revision))
	assert.Equal(t, was, asPerson(r))
	_, there := r.Snapshot().At("acme", "new")
	assert.False(t, there, "the card that the change made is gone")
	undone := r.Snapshot().Revision()
	r.restart()
	require.NoError(t, r.undoes("ann", undone))
	assert.Equal(t, then, asPerson(r))
	r.restart()
	assert.Equal(t, StateSound, r.Opening().State)
}

// asPerson is what a person sees of the document: its values, and none of its revisions.
func asPerson(r *rig) map[string]string {
	out := map[string]string{}
	for key, marks := range r.doc().Marks {
		thing := r.doc().Things[key.ID]
		for _, name := range markFields() {
			if field := marks.field(name); field.set() {
				value, _ := field.said()
				out["mark "+thing.Connection+" "+name] = string(value)
			}
		}
		for _, tag := range marks.Tags {
			out["tag "+thing.Connection+" "+tag.Text] = ""
		}
		for id, link := range marks.Links {
			out["link "+thing.Connection+" "+id] = link.Address
		}
	}
	for key, group := range r.doc().Groups {
		out["group "+key.ID] = group.Name.Value
	}
	for key, member := range r.doc().Members {
		out["member "+key.Group+" "+r.doc().Things[key.Thing].Connection] = fmt.Sprint(member.In, member.Order)
	}
	for key, view := range r.doc().Views {
		out["view "+key.ID] = view.Name
	}
	return out
}

// A newer build says something of a row that this one made, in members that no stamp of this build tells of.
func TestAnUndoTakesAwayNothingThatANewerBuildSaid(t *testing.T) {
	later := Unknown{"readOnly": raw(true)}
	key := func(r *rig) rowKey[ThingID] { return rowKey[ThingID]{ID: r.thing("c"), Source: Person} }
	for name, add := range map[string]func(r *rig, d *document){
		"nothing": func(*rig, *document) {},
		"on the thing": func(r *rig, d *document) {
			thing := d.Things[r.thing("c")]
			thing.Unknown = later
			d.Things[thing.ID] = thing
		},
		"on the card": func(r *rig, d *document) {
			marks := d.Marks[key(r)]
			marks.Unknown = later
			d.Marks[key(r)] = marks
		},
		"on a tag": func(r *rig, d *document) {
			marks := d.Marks[key(r)]
			marks.Tags = map[string]Tag{"x": {Text: "x", Stamp: marks.Tags["x"].Stamp, Unknown: later}}
			d.Marks[key(r)] = marks
		},
		"on a member": func(r *rig, d *document) {
			at := memberKey{Group: "eu", Thing: r.thing("c"), Source: Person}
			member := d.Members[at]
			member.Unknown = later
			d.Members[at] = member
		},
		"in a field of a group": func(_ *rig, d *document) {
			group := d.Groups[rowKey[string]{ID: "eu", Source: Person}]
			group.Name.Unknown = later
			d.Groups[rowKey[string]{ID: "eu", Source: Person}] = group
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			made := r.must("ann", Step{Do: CreateGroup, Group: "eu", Value: raw(map[string]any{"name": "Europe"})},
				Step{Do: AddTag, At: at("c"), Value: raw("x")}, Step{Do: AddMember, Group: "eu", At: at("c")})
			r.Close()
			d := r.doc().draftOf()
			add(r, d)
			file, err := encode(d)
			require.NoError(t, err)
			r.put(FileName, file)
			r.start()
			err = r.undoes("ann", made.Revision)
			if name == "nothing" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errForeign)
			assert.Len(t, r.doc().Things, 1)
		})
	}
}

func TestAnUndoIsMadeOnce(t *testing.T) {
	r := newRig(t)
	first := r.must("ann", r.sets("c", "note", "one"))
	second := r.must("ann", r.sets("c", "note", "two"))
	result, err := r.Undo(as("ann"), "undo", second.Revision)
	require.NoError(t, err)
	require.False(t, result.Again)
	again, err := r.Undo(as("ann"), "undo", second.Revision)
	require.NoError(t, err)
	assert.True(t, again.Again)
	assert.Equal(t, "one", r.marks("c").Note.Value)
	_, err = r.Undo(as("ann"), "undo", first.Revision)
	require.ErrorIs(t, err, ErrOtherSteps)
	require.Error(t, r.undoes("ann", 999))
}

func TestAChangeThatIsTooLargeToKeepSaysSo(t *testing.T) {
	r := newRig(t)
	small := r.must("ann", r.sets("c", "colour", "red"))
	steps := func(text string) []Step {
		out := make([]Step, 300)
		for i := range out {
			out[i] = r.sets(fmt.Sprint("n", i), "note", strings.Repeat(text, maxNoteBytes))
		}
		return out
	}
	assert.False(t, r.must("ann", steps("a")...).Final, "it wrote over nothing")
	large := r.must("ann", steps("b")...)
	assert.True(t, large.Final)
	require.EqualError(t, r.undoes("ann", large.Revision), "This change can no longer be undone.")
	require.NoError(t, r.undoes("ann", small.Revision), "the others can")
}

func TestTheUndoLogIsBounded(t *testing.T) {
	small := undoable{Cells: []cell{{Before: raw("x")}}}
	many := make([]undoable, keptUndo+7)
	for i := range many {
		many[i] = small
		many[i].Revision = uint64(i + 1)
	}
	kept := trimUndo(many)
	assert.Len(t, kept, keptUndo)
	assert.Equal(t, uint64(8), kept[0].Revision)
	half := raw(strings.Repeat("x", keptUndoBytes/2-100))
	large := make([]undoable, 5)
	for i := range large {
		large[i] = undoable{Revision: uint64(i + 1), Cells: []cell{{Before: half}}}
	}
	kept = trimUndo(large)
	assert.Len(t, kept, 2)
	assert.Equal(t, uint64(5), kept[1].Revision)
}
