package organization

import (
	jsonv2 "encoding/json/v2"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v038 "github.com/omniviewdev/omniview/backend/pkg/organization/testdata/v038"
)

func folder(id, name string) Step {
	return Step{Do: CreateGroup, Group: id, Value: raw(map[string]any{"name": name, "folder": true})}
}

func folderIn(id, name, parent string) Step {
	return Step{Do: CreateGroup, Group: id, Value: raw(map[string]any{"name": name, "folder": true, "parent": parent})}
}

func puts(group, connection string) Step {
	return Step{Do: AddMember, Group: group, At: at(connection)}
}

func (r *rig) group(id string) Group {
	return r.doc().Groups[rowKey[string]{ID: id, Source: Person}]
}

// says is a step that sets a field of a folder, as a caller does that read it now.
func (r *rig) says(group, field string, to any) Step {
	row := r.group(group)
	return Step{Do: Set, Group: group, Field: field, Value: raw(to), Was: new(row.field(field).stamp().Rev)}
}

// keeps starts the host with a plugin that keeps the cards of its connections itself.
func (r *rig) keeps(plugin string) {
	r.t.Helper()
	r.keepers = []string{plugin}
	r.restart()
}

func (r *rig) folder(t *testing.T, name string) Folder {
	t.Helper()
	for _, one := range r.Home().Folders {
		if one.Name == name {
			return one
		}
	}
	require.Fail(t, "no such folder", name)
	return Folder{}
}

func (r *rig) folderNames() []string {
	var out []string
	for _, one := range r.Home().Folders {
		out = append(out, one.Name)
	}
	return out
}

// verbs are all the verbs that the code has.
func verbs(t *testing.T) []Verb {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "change.go", nil, 0)
	require.NoError(t, err)
	var out []Verb
	ast.Inspect(file, func(node ast.Node) bool {
		if spec, is := node.(*ast.ValueSpec); is {
			if kind, named := spec.Type.(*ast.Ident); named && kind.Name == "Verb" {
				literal, isText := spec.Values[0].(*ast.BasicLit)
				require.True(t, isText)
				text, unquoteErr := strconv.Unquote(literal.Value)
				require.NoError(t, unquoteErr)
				out = append(out, Verb(text))
			}
		}
		return true
	})
	return out
}

// What passes for a connection whose plugin keeps its cards is its place in a folder, and nothing else. A verb that is new is refused until somebody writes it here.
func TestOnlyTheFoldersTakeAConnectionThatItsPluginKeeps(t *testing.T) {
	kept := &AddressKey{Plugin: "keeper", Connection: "id-k"}
	passes := map[string]Step{
		string(AddMember):  {Do: AddMember, Group: "g", At: kept},
		string(KeepOut):    {Do: KeepOut, Group: "g", At: kept},
		string(DropMember): {Do: DropMember, Group: "g", At: kept},
		string(Move):       {Do: Move, Group: "g", At: kept, BesideAt: at("a"), Value: raw("before")},
	}
	all := verbs(t)
	require.Greater(t, len(all), 14)
	for _, verb := range all {
		for name, step := range map[string]Step{
			"alone":         {Do: verb, At: kept, Value: raw("x"), Was: new(uint64(0))},
			"with a folder": {Do: verb, Group: "g", At: kept, Field: "note", Value: raw("x"), Was: new(uint64(0))},
		} {
			t.Run(string(verb)+" "+name, func(t *testing.T) {
				r := newRig(t)
				r.keeps("keeper")
				r.Listed("keeper", listOf("k"))
				r.must("ann", folder("g", "Mine"), puts("g", "a"))
				if passing, is := passes[string(verb)]; is && name != "alone" {
					r.must("ann", passing)
					return
				}
				before := asRead(t, r.doc())
				_, err := r.change("ann", step)
				var refusal RefusalError
				require.ErrorAs(t, err, &refusal)
				assert.Equal(t, before, asRead(t, r.doc()))
				if _, member := passes[string(verb)]; !member {
					assert.Contains(t, refusal.Error(), "keeper keeps what is said of its connections itself")
				}
			})
		}
	}
}

func TestAFolderHoldsConnectionsOfEveryPlugin(t *testing.T) {
	r := newRig(t)
	r.keeps("keeper")
	listed := func() {
		r.Listed("keeper", listOf("cluster"))
		r.Listed("acme", listOf("account"))
	}
	listed()
	kept := Rows{
		Words: StandardWords(), Marks: map[string]Marks{"id-cluster": {Environment: Field[WordID]{Set: true, Value: "production"}}},
		Folders: []KeptFolder{{Group: Group{Alias: "f", Name: Field[string]{Set: true, Value: "Theirs"}}, Members: []string{"id-cluster"}}},
	}
	r.Lay("keeper", kept, nil)
	theirs := r.folder(t, "Theirs")
	r.must("ann", folder("g", "Payments"), Step{Do: AddMember, Group: "g", At: &AddressKey{Plugin: "keeper", Connection: "id-cluster"}}, puts("g", "id-account"))
	both := func(because string, names ...string) {
		t.Helper()
		home := r.Home()
		assert.Equal(t, names, home.named(r.folder(t, "Payments").Rows), because)
	}
	both("at once", "cluster", "account")
	cluster := r.Home().row(t, "cluster")
	assert.Empty(t, cluster.ID, "nothing is changed of it here")
	assert.Equal(t, "Production", cluster.Word, "its plugin says it")
	assert.Equal(t, theirs, r.folder(t, "Theirs"), "a folder of the plugin is as it was")

	r.restart()
	both("before a plugin runs", "cluster", "account")
	r.Lay("keeper", kept, nil)
	listed()
	both("after a restart", "cluster", "account")

	r.Uninstalled("keeper")
	both("without the plugin", "cluster", "account")
	assert.Equal(t, PlaceAppMissing, r.Home().row(t, "cluster").Place)
	r.restart()
	r.Installed(func(plugin string) bool { return plugin != "keeper" })
	both("after a restart without the plugin", "cluster", "account")

	r.Installing("keeper")
	r.Listed("keeper", listOf("other"))
	both("when it is not listed", "cluster", "account")
	assert.Equal(t, PlaceNotListed, r.Home().row(t, "cluster").Place)
	r.must("ann", Step{Do: DropMember, Group: "g", At: &AddressKey{Plugin: "keeper", Connection: "id-cluster"}})
	both("and it can be taken out", "account")
}

// A connection that nobody can name is a row of its own in the folder of the person, so that they can take it out. One that is about to be named is counted until then, and a folder of a plugin counts as before.
func TestAMemberWithoutANameIsARowOfItsFolder(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("g", "Mine"), puts("g", "never"), puts("g", "id-a"), Step{Do: AddMember, Group: "g", At: &AddressKey{Plugin: "gone", Connection: "x"}}, r.sets("never", "favourite", true))
	assert.Equal(t, Shelf{Rows: []int{}, Waiting: 3}, r.folder(t, "Mine").Shelf)

	r.Listed("acme", listOf("a"))
	r.Lay("other", Rows{Folders: []KeptFolder{{Group: Group{Alias: "f", Name: Field[string]{Set: true, Value: "Theirs"}}, Members: []string{"y"}}}}, nil)
	r.must("ann", Step{Do: AddMember, Group: "g", At: &AddressKey{Plugin: "other", Connection: "y"}})
	r.Listed("other", nil)
	assert.Equal(t, 1, r.folder(t, "Mine").Waiting, "an app that said nothing may still be starting")
	r.Settled()
	home := r.Home()
	mine := r.folder(t, "Mine")
	places := map[string]Place{}
	for _, at := range mine.Rows {
		places[home.Rows[at].Key] = home.Rows[at].Place
	}
	assert.Equal(t, PlaceNotListed, places["never"])
	assert.Equal(t, PlaceNotListed, places["y"])
	assert.Equal(t, PlaceNotListed, places["x"], "of an app that nobody ever heard of")
	assert.Equal(t, PlaceListed, places["id-a"])
	assert.Equal(t, 1, home.Favourites.Unlisted, "everywhere else it is counted")
	assert.Empty(t, home.Favourites.Rows)
	assert.Equal(t, Shelf{Rows: []int{}, Unlisted: 1}, r.folder(t, "Theirs").Shelf)
	r.must("ann", Step{Do: DropMember, Group: "g", At: at("never")})
	assert.Len(t, r.folder(t, "Mine").Rows, len(mine.Rows)-1)
	require.NoError(t, r.PutAway(as("ann"), "gone", "x", true))
	assert.Len(t, r.folder(t, "Mine").Rows, len(mine.Rows)-2, "one that was taken off Home is not there")
}

// A folder that was moved here from a plugin is the plugin's as long as it keeps its own: a person who went back to an older plugin has it once.
func TestAMovedFolderIsNotShownBesideTheOneOfItsPlugin(t *testing.T) {
	r := newRig(t)
	r.keeps("keeper")
	r.Listed("keeper", listOf("k"))
	r.must("ann", folder("whole", "Moved"), Step{Do: AddMember, Group: "whole", At: &AddressKey{Plugin: "keeper", Connection: "id-k"}},
		folder("mixed", "Mixed"), Step{Do: AddMember, Group: "mixed", At: &AddressKey{Plugin: "keeper", Connection: "id-k"}}, puts("mixed", "a"))
	r.plants(func(d *document) {
		for key, group := range d.Groups {
			group.From = "keeper"
			d.Groups[key] = group
		}
	})
	assert.Equal(t, []string{"Moved", "Mixed"}, r.folderNames())
	r.Lay("keeper", Rows{}, nil)
	assert.Equal(t, []string{"Mixed"}, r.folderNames())
	assert.Equal(t, Shelf{Rows: []int{}, Waiting: 1}, r.folder(t, "Mixed").Shelf)
}

// plants has the next start read a document that another build changed.
func (r *rig) plants(change func(*document)) {
	r.t.Helper()
	r.Close()
	d := r.doc().draftOf()
	change(d)
	file, err := encode(d)
	require.NoError(r.t, err)
	r.put(FileName, file)
	r.start()
	require.Equal(r.t, StateSound, r.Opening().State)
}

func (r *rig) shownIn() map[string]string {
	out := map[string]string{}
	for _, one := range r.Home().Folders {
		out[one.Key] = one.Parent
	}
	return out
}

func TestTheParentOfAFolderIsReadWhateverIsStored(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("a", "A"), folder("b", "B"), folder("c", "C"), folder("d", "D"), folder("e", "E"), Step{Do: CreateGroup, Group: "n", Value: raw(map[string]any{"name": "no folder"})})
	for name, c := range map[string]struct{ stored, shown map[string]string }{
		"three levels":                  {map[string]string{"b": "a", "c": "b"}, map[string]string{"b": "a", "c": "b"}},
		"one that is not there":         {map[string]string{"a": "gone"}, nil},
		"one that is no folder":         {map[string]string{"a": "n"}, nil},
		"itself":                        {map[string]string{"a": "a"}, nil},
		"a circle, and one below it":    {map[string]string{"a": "b", "b": "c", "c": "a", "d": "a"}, map[string]string{"d": "a"}},
		"five levels stand under two":   {map[string]string{"b": "a", "c": "b", "d": "c", "e": "d"}, map[string]string{"b": "a", "c": "b", "d": "b", "e": "b"}},
		"the levels below a circle too": {map[string]string{"a": "a", "b": "a", "c": "b", "d": "c"}, map[string]string{"b": "a", "c": "b", "d": "b"}},
	} {
		t.Run(name, func(t *testing.T) {
			r.plants(func(d *document) {
				for key, group := range d.Groups {
					parent, is := c.stored[key.ID]
					group.Parent = Field[string]{Set: is, Value: parent}
					d.Groups[key] = group
				}
			})
			want := map[string]string{"a": "", "b": "", "c": "", "d": "", "e": ""}
			for id, parent := range c.shown {
				want[id] = parent
			}
			assert.Equal(t, want, r.shownIn())
		})
	}
}

func TestAFolderStandsInAnotherThreeLevelsDeep(t *testing.T) {
	const deep = "Folders can be three levels deep."
	r := newRig(t)
	r.must("ann", folder("a", "A"), folderIn("b", "B", "a"), folderIn("c", "C", "b"), folder("x", "X"))
	refuses := func(sentence string, step Step) {
		t.Helper()
		before := asRead(t, r.doc())
		_, err := r.change("ann", step)
		require.EqualError(t, err, sentence)
		assert.Equal(t, before, asRead(t, r.doc()))
	}
	refuses(deep, folderIn("d", "D", "c"))
	refuses(deep, r.says("a", "parent", "x"))
	refuses("A folder cannot stand in itself.", r.says("a", "parent", "a"))
	refuses("A folder cannot stand in itself.", r.says("a", "parent", "c"))
	refuses(errGroup.Error(), r.says("x", "parent", "gone"))
	r.must("ann", r.says("b", "parent", "x"))
	assert.Equal(t, map[string]string{"a": "", "b": "x", "c": "b", "x": ""}, r.shownIn())
	r.must("ann", Step{Do: Clear, Group: "b", Field: "parent", Was: new(r.group("b").Parent.Stamp.Rev)}, r.says("x", "parent", "a"))
	assert.Equal(t, map[string]string{"a": "", "b": "", "c": "b", "x": "a"}, r.shownIn())
}

func TestAFolderIsCheckedAsItsFieldsAre(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("g", "Mine"))
	made := func(member string, to any) Step {
		value := map[string]any{"name": "New", "folder": true}
		value[member] = to
		return Step{Do: CreateGroup, Value: raw(value)}
	}
	for name, step := range map[string]func(field string, to any) Step{
		"a new one": made, "one that is there": func(field string, to any) Step { return r.says("g", field, to) },
	} {
		for field, texts := range map[string][]any{
			"name": {"", " ", "a\nb", "a\u200bb", "\u2800", strings.Repeat("x", maxTextBytes+1), 7}, "colour": {"pink", "Blue", 7}, "icon": {"a b", "A", "<svg>", strings.Repeat("x", 65), 7},
		} {
			for _, text := range texts {
				_, err := r.change("ann", step(field, text))
				var refusal RefusalError
				require.ErrorAs(t, err, &refusal, "%s: %s %q", name, field, text)
			}
		}
		r.must("ann", step("colour", "purple"))
	}
	assert.Len(t, r.doc().Groups, 2)
	r.must("ann", r.says("g", "icon", "flask-conical"), r.says("g", "owner", "Team Red"), r.says("g", "note", "one\ntwo"))
	r.must("ann", Step{Do: CreateGroup, Group: "all", Value: raw(map[string]any{"name": " All ", "folder": true, "colour": "red", "icon": "shield", "parent": "g"})})
	all := r.folder(t, "All")
	assert.Equal(t, Folder{Shelf: Shelf{Rows: []int{}}, Key: "all", Name: "All", Colour: "red", Icon: "shield", Parent: "g"}, all)
	assert.True(t, r.folder(t, "Mine").Noted)
}

// taken is the folder that had the name. Nothing was written.
func (r *rig) taken(t *testing.T, steps ...Step) string {
	t.Helper()
	before := asRead(t, r.doc())
	result, err := r.change("ann", steps...)
	require.NoError(t, err)
	assert.Equal(t, before, asRead(t, r.doc()))
	require.Len(t, result.Conflicts, 1)
	return result.Conflicts[0].Taken
}

func TestTwoFoldersSideBySideHaveTwoNames(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("p", "Payments"), folder("l", "Lab"), folderIn("in", "Payments", "l"))
	for _, name := range []string{"Payments", " PAYMENTS ", "Pay\u200dments"} {
		assert.Equal(t, "p", r.taken(t, folder("new", name)), name)
		assert.Equal(t, "p", r.taken(t, r.says("l", "name", name)), name)
	}
	assert.Equal(t, "in", r.taken(t, folderIn("new", "payments", "l")))
	assert.Equal(t, "in", r.taken(t, r.says("p", "parent", "l")), "a folder that comes to stand beside it")
	assert.Equal(t, "p", r.taken(t, Step{Do: Clear, Group: "in", Field: "parent", Was: new(r.group("in").Parent.Stamp.Rev)}))
	r.must("ann", r.says("p", "name", "PAYMENTS"))
	r.must("ann", Step{Do: CreateGroup, Group: "n", Value: raw(map[string]any{"name": "Lab"})})
}

func TestAFolderThatIsPutBesideItsNameIsRefusedAlsoWhenItsOldPlaceGoes(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("p", "P"), folder("q", "Q"), folderIn("c", "Same", "p"), folderIn("z", "Same", "q"))
	assert.Equal(t, "z", r.taken(t, r.says("c", "parent", "q"), Step{Do: DeleteGroup, Group: "p"}))
	assert.Equal(t, "z", r.taken(t, r.clears("p", "place"), r.says("c", "parent", "q")))
	assert.Equal(t, "z", r.taken(t, Step{Do: DeleteGroup, Group: "c"}, folderIn("c", "Same", "q")), "one that is made anew")
}

// What another window changed is asked first: with that step not made, nobody knows where the folders will stand.
func TestAConflictIsSaidBeforeWhatWouldComeOfIt(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("y", "Y"), folderIn("x", "X", "y"))
	result, err := r.change("ann", Step{Do: Clear, Group: "x", Field: "parent", Was: new(uint64(0))}, r.says("y", "parent", "x"))
	require.NoError(t, err)
	require.Len(t, result.Conflicts, 1)
	assert.Equal(t, 0, result.Conflicts[0].Step)
	assert.Empty(t, result.Conflicts[0].Taken)
}

// An undo that would bring a circle back is refused for a change that has to do with it, and not for the newest of all.
func TestAnUndoNamesTheChangeThatIsInItsWay(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("y", "Y"), folderIn("x", "X", "y"), folder("far", "Far"), folder("away", "Away"))
	opened := r.must("ann", r.clears("x", "parent"))
	r.must("bob", r.says("y", "parent", "x"))
	r.must("eve", r.says("far", "parent", "away"))
	require.ErrorContains(t, r.undoes("ann", opened.Revision), "bob changed this again today ")

	r = newRig(t)
	r.must("ann", folder("a", "A"), folder("b", "B"), folder("far", "Far"), folder("away", "Away"))
	r.plants(func(d *document) {
		for id, parent := range map[string]string{"a": "b", "b": "a"} {
			key := rowKey[string]{ID: id, Source: Person}
			row := d.Groups[key]
			row.Parent = Field[string]{Set: true, Value: parent, Stamp: row.Name.Stamp}
			d.Groups[key] = row
		}
	})
	opened = r.must("ann", r.clears("a", "parent"))
	r.must("eve", r.says("far", "parent", "away"))
	require.NoError(t, r.undoes("ann", opened.Revision), "it was so before, whatever became of others")
}

// A link can have the name of a field for its id. What a newer build said in the link is lost by an undo of the link alone.
func TestAnUndoOfAFieldLooksAtNoLinkOfItsName(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("a", "A"))
	coloured := r.must("ann", r.says("a", "colour", "red"))
	linked := r.must("ann", Step{Do: PutLink, Group: "a", Field: "colour", Value: raw(map[string]string{"title": "x", "address": "https://x.example"})})
	r.plants(func(d *document) {
		key := rowKey[string]{ID: "a", Source: Person}
		link := d.Groups[key].Links["colour"]
		link.Unknown = Unknown{"newer": raw(true)}
		d.Groups[key].Links["colour"] = link
	})
	require.ErrorIs(t, r.undoes("ann", linked.Revision), errForeign)
	require.NoError(t, r.undoes("ann", coloured.Revision))
	assert.False(t, r.group("a").Colour.Set)
}

func TestAFieldOfACardIsNotTheLinkOfItsName(t *testing.T) {
	r := newRig(t)
	r.must("ann", r.sets("c", "note", "x"))
	owned := r.must("ann", r.sets("c", "owner", "Ann"))
	r.must("ann", Step{Do: PutLink, At: at("c"), Field: "owner", Value: raw(map[string]string{"title": "x", "address": "https://x.example"})})
	result, err := r.change("bob", Step{Do: Set, At: at("c"), Field: "owner", Value: raw("Bob"), Was: new(uint64(0))})
	require.NoError(t, err)
	require.Len(t, result.Conflicts, 1)
	assert.JSONEq(t, `"Ann"`, string(result.Conflicts[0].Value))
	r.plants(func(d *document) {
		for _, marks := range d.Marks {
			link := marks.Links["owner"]
			link.Unknown = Unknown{"newer": raw(true)}
			marks.Links["owner"] = link
		}
	})
	require.NoError(t, r.undoes("ann", owned.Revision))
}

func TestTheFoldersInADeletedOneMoveUp(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("a", "Payments"), folderIn("b", "B", "a"), folderIn("c1", "One", "b"), folderIn("c2", "Two", "b"), puts("b", "x"))
	r.must("ann", Step{Do: Move, Group: "c2", Beside: "c1", Value: raw("before")})
	before := r.shownIn()

	deleted := r.must("ann", Step{Do: DeleteGroup, Group: "b"})
	assert.Equal(t, map[string]string{"a": "", "c1": "a", "c2": "a"}, r.shownIn())
	assert.Equal(t, []string{"Payments", "Two", "One"}, r.folderNames(), "in their order")
	r.restart()
	require.NoError(t, r.undoes("ann", deleted.Revision))
	assert.Equal(t, before, r.shownIn())
	assert.Equal(t, 1, r.folder(t, "B").Waiting)

	// A parent that goes may leave two of one name side by side. Nobody is stopped by that.
	r.must("ann", r.says("c1", "name", "Payments"))
	r.must("ann", Step{Do: DeleteGroup, Group: "b"})
	r.must("ann", Step{Do: DeleteGroup, Group: "a"})
	assert.Equal(t, []string{"Two", "Payments"}, r.folderNames())
	r.must("ann", folder("a2", "Other"), puts("c1", "y"), r.says("c1", "colour", "red"))
	r.must("ann", folderIn("twin", "Payments", "c2"))
	r.must("ann", Step{Do: DeleteGroup, Group: "c2"})
	assert.Equal(t, []string{"Payments", "Other", "Payments"}, r.folderNames())
	r.must("ann", r.says("a2", "name", "Another"), r.says("c1", "colour", "blue"), r.says("c1", "name", "PAYMENTS"))
}

func TestAConnectionMovesInAFolderByItsAddress(t *testing.T) {
	r := newRig(t)
	r.keeps("keeper")
	r.Listed("keeper", listOf("k"))
	r.Listed("acme", listOf("a", "b"))
	k := &AddressKey{Plugin: "keeper", Connection: "id-k"}
	r.must("ann", folder("g", "Mine"), puts("g", "id-a"), puts("g", "id-b"), Step{Do: AddMember, Group: "g", At: k})
	names := func() []string { return r.Home().named(r.folder(t, "Mine").Rows) }
	r.must("ann", Step{Do: Move, Group: "g", At: k, BesideAt: at("id-a"), Value: raw("before")})
	assert.Equal(t, []string{"k", "a", "b"}, names())
	r.must("ann", Step{Do: Move, Group: "g", Thing: r.thing("id-a"), BesideAt: at("id-b"), Value: raw("after")})
	assert.Equal(t, []string{"k", "b", "a"}, names())
	r.must("ann", Step{Do: Move, Group: "g", At: at("never"), BesideAt: at("id-b"), Value: raw("after")})
	_, made := r.Snapshot().At("acme", "never")
	assert.False(t, made)
}

func TestWhatIsNotInAFolderIsTakenOutWithoutATrace(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("g", "Mine"))
	things := len(r.doc().Things)
	r.must("ann", Step{Do: DropMember, Group: "g", At: at("never")})
	assert.Len(t, r.doc().Things, things)
	assert.Equal(t, "created", r.Home().Last.Verb, "it did nothing that can be taken back")
}

// Two windows put one connection into one folder. What the second one did is nothing, so it has nothing to undo, and the first one can still take back what it did.
func TestWhatIsInAFolderIsNotPutThereAgain(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("g", "Mine"))
	first := r.must("ann", puts("g", "a"))
	assert.False(t, first.Nothing)
	assert.Equal(t, 1, first.Count)
	change := Change{Operation: "again", Seen: r.doc().Revision, Steps: []Step{puts("g", "a")}}
	for _, again := range []bool{false, true} {
		second, err := r.Change(as("bob"), change)
		require.NoError(t, err)
		assert.True(t, second.Nothing)
		assert.Equal(t, again, second.Again)
		require.Error(t, r.undoes("bob", second.Revision))
		r.restart()
	}
	both := r.must("bob", puts("g", "a"), puts("g", "b"))
	assert.Equal(t, 1, both.Count)
	require.NoError(t, r.undoes("bob", both.Revision))
	require.NoError(t, r.undoes("ann", first.Revision))
	assert.Empty(t, r.doc().Members)

	out := Step{Do: KeepOut, Group: "g", At: at("a")}
	assert.False(t, r.must("ann", out).Nothing)
	assert.True(t, r.must("ann", out).Nothing)
	assert.False(t, r.must("ann", puts("g", "a")).Nothing)
}

// A connection that was once in a folder used up a card for good.
func TestAConnectionOfWhichNothingIsSaidHasNoCard(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("g", "Mine"))
	listed := make([]Listed, maxCards+1)
	for i := range listed {
		listed[i] = Listed{Connection: fmt.Sprint("c", i)}
	}
	r.Listed("acme", listed)
	in := func(do Verb, from, to int) {
		t.Helper()
		steps := make([]Step, 0, to-from)
		for i := from; i < to; i++ {
			steps = append(steps, Step{Do: do, Group: "g", At: at(fmt.Sprint("c", i))})
		}
		r.must("ann", steps...)
	}
	for from := 0; from < maxCards; from += 2 * keptOperations {
		to := min(from+2*keptOperations, maxCards)
		in(AddMember, from, to)
	}
	_, err := r.change("ann", puts("g", fmt.Sprint("c", maxCards)))
	require.EqualError(t, err, "Your folders can hold at most 4096 connections in all.")
	in(KeepOut, 0, 10)
	in(AddMember, maxCards, maxCards+1)
	in(DropMember, 0, 1024)
	r.must("ann", Step{Do: AddTag, At: at("c0"), Value: raw("x")})
}

func TestAnUndoNeverFailsForTheRecordOfAConnection(t *testing.T) {
	tag := Step{Do: AddTag, At: at("c"), Value: raw("legacy")}
	for name, steps := range map[string][2]Step{
		"put in a folder, then tagged":              {puts("f", "c"), tag},
		"put in a folder, then in a second one":     {puts("f", "c"), puts("g", "c")},
		"tagged, then put in a folder":              {tag, puts("f", "c")},
		"given an owner, then marked as production": {{Do: Set, At: at("c"), Field: "owner", Value: raw("red"), Was: new(uint64(0))}, {Do: Set, At: at("c"), Field: "environment", Value: raw("production"), Was: new(uint64(0))}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.must("zoe", folder("f", "Payments"), folder("g", "Lab"))
			was := asPerson(r)
			first := r.must("ann", steps[0])
			one := asPerson(r)
			second := r.must("bob", steps[1])
			require.NoError(t, r.undoes("ann", first.Revision))
			now := asPerson(r)
			for key := range one {
				if _, before := was[key]; !before {
					assert.NotContains(t, now, key)
				}
			}
			assert.Len(t, now, len(was)+1, "the later one stays")
			r.restart()
			require.NoError(t, r.undoes("bob", second.Revision))
			assert.Equal(t, was, asPerson(r))
			r.restart()
			assert.Equal(t, StateSound, r.Opening().State)
		})
	}
}

// A was put on the card, then in a folder and out again. The first undo leaves nothing that is said, and the second one still needs the record.
func TestARecordStaysWhileAnUndoNeedsIt(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("f", "Payments"))
	tagged := r.must("ann", Step{Do: AddTag, At: at("c"), Value: raw("x")})
	r.must("ann", puts("f", "c"))
	out := r.must("ann", Step{Do: DropMember, Group: "f", At: at("c")})
	require.NoError(t, r.undoes("ann", tagged.Revision))
	r.must("ann", Step{Do: AddTag, At: at("c"), Value: raw("y")})
	require.NoError(t, r.undoes("ann", out.Revision))
	assert.Equal(t, 1, r.folder(t, "Payments").Waiting)
}

func TestAnUndoMakesNoCircleAndNoFourthLevel(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("a", "A"), folder("b", "B"), folder("c", "C"), folder("d", "D"), r.says0("b", "a"))
	out := r.must("ann", Step{Do: Clear, Group: "b", Field: "parent", Was: new(r.group("b").Parent.Stamp.Rev)})
	circle := r.must("bob", r.says("a", "parent", "b"))
	err := r.undoes("ann", out.Revision)
	require.ErrorContains(t, err, "bob changed this again today ")
	require.NoError(t, r.undoes("bob", circle.Revision))
	deep := r.must("bob", r.says("c", "parent", "b"), r.says("d", "parent", "c"))
	require.ErrorContains(t, r.undoes("ann", out.Revision), "bob changed this again today ")
	require.NoError(t, r.undoes("bob", deep.Revision))
	require.NoError(t, r.undoes("ann", out.Revision))
	assert.Equal(t, "a", r.shownIn()["b"])
}

func (r *rig) says0(group, parent string) Step {
	return Step{Do: Set, Group: group, Field: "parent", Value: raw(parent), Was: new(uint64(0))}
}

// A group that is taken out of the list of folders keeps its parent and the folders in it. What was put elsewhere meanwhile is judged when it is a folder again, by a change and by an undo.
func TestAGroupThatIsAFolderAgainIsJudgedWhereItStands(t *testing.T) {
	again := func(r *rig) (Result, error) { return r.change("ann", r.says("a", "place", true)) }
	made := func(t *testing.T) (*rig, uint64) {
		t.Helper()
		r := newRig(t)
		r.must("ann", folder("a", "A"), folderIn("c", "C", "a"))
		return r, r.must("ann", Step{Do: Clear, Group: "a", Field: "place", Was: new(r.group("a").Place.Stamp.Rev)}).Revision
	}

	t.Run("in a folder that is in it", func(t *testing.T) {
		r, cleared := made(t)
		r.must("bob", r.says("a", "parent", "c"))
		_, err := again(r)
		require.EqualError(t, err, "A folder cannot stand in itself.")
		require.ErrorContains(t, r.undoes("ann", cleared), "bob changed this again today ")
		assert.False(t, r.group("a").Place.Set)
	})
	t.Run("above folders that would be on a fourth level", func(t *testing.T) {
		r, cleared := made(t)
		r.must("bob", folderIn("d", "D", "c"), folderIn("e", "E", "d"))
		_, err := again(r)
		require.ErrorIs(t, err, errLevels)
		require.ErrorContains(t, r.undoes("ann", cleared), "bob changed this again today ")
	})
	t.Run("beside one that took its name", func(t *testing.T) {
		r, _ := made(t)
		r.must("bob", folder("b", "A"))
		result, err := again(r)
		require.NoError(t, err)
		require.Len(t, result.Conflicts, 1)
		assert.Equal(t, "b", result.Conflicts[0].Taken)
	})
	t.Run("where nothing is in its way", func(t *testing.T) {
		r, _ := made(t)
		_, err := again(r)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"a": "", "c": "a"}, r.shownIn())
	})
	t.Run("and an undo of its order is no such change", func(t *testing.T) {
		r := newRig(t)
		r.must("ann", folder("a", "A"), folder("b", "B"), folder("x", "X"), folderIn("c", "C", "a"), folderIn("d", "D", "c"))
		moved := r.must("ann", Step{Do: Move, Group: "a", Beside: "b", Value: raw("after")})
		r.plants(func(d *document) {
			key := rowKey[string]{ID: "e", Source: Person}
			e := d.Groups[rowKey[string]{ID: "d", Source: Person}]
			e.ID, e.Name.Value, e.Parent.Value = "e", "E", "d" // Another build stored a fourth level.
			d.Groups[key] = e
		})
		r.must("bob", r.says("x", "parent", "b"))
		require.NoError(t, r.undoes("ann", moved.Revision))
	})
	t.Run("with a parent that is no folder", func(t *testing.T) {
		r := newRig(t)
		r.must("ann", folder("p", "P"), folderIn("a", "A", "p"))
		for _, id := range []string{"a", "p"} {
			r.must("ann", Step{Do: Clear, Group: id, Field: "place", Was: new(r.group(id).Place.Stamp.Rev)})
		}
		_, err := again(r)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"a": ""}, r.shownIn(), "it stands at the top")
	})
}

func (r *rig) clears(group, field string) Step {
	row := r.group(group)
	return Step{Do: Clear, Group: group, Field: field, Was: new(row.field(field).stamp().Rev)}
}

func TestAnUndoMakesNoCircleOutOfWhatAPlaceMadeAFolderAgain(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("y", "Y"), folderIn("x", "X", "y"))
	r.must("ann", r.clears("y", "place"))
	r.must("ann", r.says("y", "parent", "x"))
	cleared := r.must("ann", r.clears("x", "parent"))
	r.must("bob", r.says("y", "place", true))
	before := asRead(t, r.doc())
	require.ErrorContains(t, r.undoes("ann", cleared.Revision), "bob changed this again today ")
	assert.Equal(t, before, asRead(t, r.doc()))
}

func TestAFolderKeepsAName(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("a", "A"))
	_, err := r.change("ann", r.clears("a", "name"))
	require.EqualError(t, err, "A folder needs a name.")
	r.must("ann", r.clears("a", "name"), Step{Do: Set, Group: "a", Field: "name", Value: raw("B"), Was: new(r.group("a").Name.Stamp.Rev)})
	assert.Equal(t, []string{"B"}, r.folderNames(), "what stands at the end counts")
}

func TestAGroupThatAChangeMadeAndDeletedLeavesNothingInAnUndo(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("b", "B"))
	both := r.must("ann", folder("a", "A"), Step{Do: Clear, Group: "a", Field: "place", Was: new(uint64(0))}, Step{Do: DeleteGroup, Group: "a"})
	require.NoError(t, r.undoes("ann", both.Revision))
	require.NoError(t, r.undoes("ann", both.Revision+1))
	assert.Len(t, r.doc().Groups, 1)
}

// Another build may have stored what this one refuses. Each part of it can be changed and put right, one after the other, and is only not made worse.
func TestADamagedTreeOfFoldersCanBeRepaired(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("a", "A"), folder("b", "B"), folder("c", "C"), folder("d", "D"), folder("e", "E"))
	r.plants(func(d *document) {
		for id, parent := range map[string]string{"a": "b", "b": "a", "c": "b", "d": "c", "e": "gone"} {
			key := rowKey[string]{ID: id, Source: Person}
			row := d.Groups[key]
			row.Parent = Field[string]{Set: true, Value: parent, Stamp: row.Name.Stamp}
			if id == "d" {
				row.Name = Field[string]{}
			}
			d.Groups[key] = row
		}
	})
	r.must("ann", r.says("a", "colour", "red"), r.says("d", "colour", "red"), r.says("e", "name", "Other"), r.says("b", "name", "Bee"))
	_, err := r.change("ann", folderIn("f", "F", "a"))
	require.EqualError(t, err, "A folder cannot stand in itself.", "nothing more goes in a circle")
	opened := r.must("ann", r.clears("a", "parent"))
	assert.Equal(t, map[string]string{"a": "", "b": "a", "c": "b", "d": "b", "e": ""}, r.shownIn())
	_, err = r.change("ann", folderIn("f", "F", "d"))
	require.ErrorIs(t, err, errLevels)
	require.NoError(t, r.undoes("ann", opened.Revision), "it was so before")
	assert.Equal(t, "b", r.group("a").Parent.Value)
	r.must("ann", r.clears("a", "parent"))
	r.must("ann", r.says("d", "parent", "b"), r.says("d", "name", "D"))
	assert.Equal(t, map[string]string{"a": "", "b": "a", "c": "b", "d": "b", "e": ""}, r.shownIn())
}

// Whatever is changed, undone and undone again, in whatever order: the folders of a sound document stay sound.
func TestNoOrderOfChangesDamagesTheTreeOfFolders(t *testing.T) {
	for seed := range uint64(4) {
		r, random := newRig(t), rand.New(rand.NewPCG(seed, 5))
		var made []uint64
		for range 250 {
			before := twinsOf(r.doc())
			result, lifts, err := r.wanders(random, made)
			if err != nil {
				var refusal RefusalError
				require.ErrorAs(t, err, &refusal)
				continue
			}
			if len(result.Conflicts) == 0 && !result.Nothing {
				made = append(made, result.Revision)
			}
			r.isSound(t)
			if !lifts {
				require.Subset(t, before, twinsOf(r.doc()), "seed %d", seed)
			}
		}
		require.Greater(t, len(made), 20, "it is no walk of refusals alone")
	}
}

// wanders makes a change of one to three steps, or undoes one of the last. lifts says that it may leave two of one name side by side: folders move up, or a name comes back.
func (r *rig) wanders(random *rand.Rand, made []uint64) (Result, bool, error) {
	pick := func(of ...string) string { return of[random.IntN(len(of))] }
	id := func() string { return pick("a", "b", "c", "d", "e") }
	name := func() string { return pick("One", "one", "Two", "Three", "Four") }
	if len(made) != 0 && random.IntN(4) == 0 {
		r.ids++
		result, err := r.Undo(as("ann"), fmt.Sprint("op-", r.ids), made[max(0, len(made)-1-random.IntN(5))])
		return result, true, err
	}
	lifts, steps := false, make([]Step, 1+random.IntN(3))
	for i := range steps {
		of := id()
		steps[i] = []Step{
			folder(of, name()), folderIn(of, name(), id()), {Do: DeleteGroup, Group: of}, r.says(of, "parent", id()), r.clears(of, "parent"),
			r.says(of, "place", true), r.clears(of, "place"), r.says(of, "name", name()), r.clears(of, "name"), {Do: Move, Group: of, Beside: id(), Value: raw("after")},
		}[random.IntN(10)]
		lifts = lifts || steps[i].Do == DeleteGroup || steps[i].Do == Clear && steps[i].Field == "place"
	}
	result, err := r.change("ann", steps...)
	return result, lifts, err
}

// isSound reads the groups as they are stored: each has a name and a parent that is there, and none stands in itself or below a third level.
func (r *rig) isSound(t *testing.T) {
	t.Helper()
	groups := r.doc().Groups
	for key, at := range groups {
		require.NotEmpty(t, at.Name.Value)
		for levels := 1; at.Place.Set && at.Parent.Set; levels++ {
			above, there := groups[rowKey[string]{ID: at.Parent.Value, Source: Person}]
			require.True(t, there, key.ID)
			require.True(t, !above.Place.Set || levels < 3, key.ID)
			at = above
		}
	}
}

// twinsOf are the pairs of folders of one name that stand side by side.
func twinsOf(d *document) map[[2]string]bool {
	out, shown := map[[2]string]bool{}, d.shownParents()
	for a, one := range d.Groups {
		for b, other := range d.Groups {
			if a.ID < b.ID && one.Place.Set && other.Place.Set && shown[a.ID] == shown[b.ID] && folderName(&one) == folderName(&other) {
				out[[2]string{a.ID, b.ID}] = true
			}
		}
	}
	return out
}

func TestAFolderThatALaterChangePutFoldersInIsNotUndone(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("b", "B"))
	made := r.must("ann", folder("a", "A"))
	r.must("bob", r.says("b", "parent", "a"))
	require.ErrorContains(t, r.undoes("ann", made.Revision), "bob changed this again today ")
	r.must("ann", Step{Do: Clear, Group: "b", Field: "parent", Was: new(r.group("b").Parent.Stamp.Rev)})
	cleared := r.doc().Revision
	r.must("bob", Step{Do: DeleteGroup, Group: "a"})
	require.ErrorContains(t, r.undoes("ann", cleared), "bob changed this again today ", "the folder that it would stand in is gone")
}

func TestHomeSaysWhatTheNextUndoTakesBack(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("one", "two"))
	assert.Nil(t, r.Home().Last)
	last := func(verb string, count int, name, called string) uint64 {
		t.Helper()
		is := r.Home().Last
		require.NotNil(t, is)
		assert.Equal(t, []any{verb, count, name, called}, []any{is.Verb, is.Count, is.Name, is.Called})
		return is.Revision
	}
	r.must("person", folder("f", "Payments"))
	last("created", 0, "Payments", "")
	r.must("person", folder("g", "Lab"), puts("g", "id-one"), puts("g", "id-two"))
	last("added", 2, "Lab", "")
	r.must("person", puts("f", "id-one"))
	last("added", 1, "Payments", "one")
	assert.Equal(t, "id-one", r.Home().Last.Key)
	r.must("person", Step{Do: DropMember, Group: "g", At: at("id-one")})
	last("removed", 1, "Lab", "one")
	r.must("person", r.says("f", "name", "Pay"))
	last("renamed", 0, "Pay", "")
	r.must("person", r.says("f", "name", "Payments"), r.says("f", "colour", "red"))
	last("changed", 0, "Payments", "")
	r.must("person", Step{Do: Move, Group: "f", Beside: "g", Value: raw("after")})
	last("moved", 0, "Payments", "")
	r.must("person", r.sets("id-two", "owner", "red"), Step{Do: AddTag, At: at("id-two"), Value: raw("x")})
	last("details", 1, "", "two")
	r.must("person", r.sets("id-two", "favourite", true))
	last("favourite", 1, "", "two")
	require.NoError(t, r.PutAway(as("person"), "acme", "gone", true))
	r.must("person", r.sets("id-one", "note", "x"), r.sets("id-two", "favourite", true))
	last("", 0, "", "")
	r.must("person", Step{Do: DeleteGroup, Group: "g"})
	last("deleted", 1, "Lab", "")

	// Three in a row, each the one before, with a restart between.
	require.NoError(t, r.undoes("person", last("deleted", 1, "Lab", "")))
	r.restart()
	r.Listed("acme", listOf("one", "two"))
	require.NoError(t, r.undoes("person", last("", 0, "", "")))
	require.NoError(t, r.undoes("person", last("favourite", 1, "", "two")))
	last("details", 1, "", "two")
	assert.Contains(t, r.folderNames(), "Lab")
	for r.Home().Last != nil {
		require.NoError(t, r.undoes("person", r.Home().Last.Revision))
	}
	assert.Empty(t, r.folderNames())
	assert.NotContains(t, string(raw(didsOf(r))), "Payments", "no name is noted")
}

// 0.38 kept an undo of a change that did nothing, such as of a tag that another window had dropped before. After an upgrade it is not offered, and what was done before it is.
func TestTheLastChangePassesOverOneOf038ThatDidNothing(t *testing.T) {
	r := newRig(t)
	made := r.must("ann", folder("g", "Lab"), Step{Do: AddTag, At: at("a"), Value: raw("y")})
	nothing := r.must("ann", Step{Do: DropTag, At: at("a"), Value: raw("x")})
	r.plants(func(d *document) {
		d.Undo = append(d.Undo, undoable{Revision: nothing.Revision, At: d.Undo[0].At, By: d.Undo[0].By, Cells: []cell{}})
		d.Undo[0].Did = did{} // 0.38 noted nothing of what a change did.
	})
	r.Close()
	written, err := v038.Carry(r.read(FileName))
	require.NoError(t, err)
	r.put(FileName, written)
	r.start()
	require.Len(t, r.doc().Undo, 2)
	assert.Equal(t, made.Revision, r.Home().Last.Revision)
	require.NoError(t, r.undoes("ann", made.Revision))
	assert.Nil(t, r.Home().Last)
}

func didsOf(r *rig) []did {
	var out []did
	for i := range r.doc().Undo {
		out = append(out, r.doc().Undo[i].Did)
	}
	return out
}

func TestTheCardOfAFolderSaysEachFieldWithWhoAndWhen(t *testing.T) {
	r := newRig(t)
	assert.True(t, r.Folder("g").Gone)
	first := r.must("ann", Step{Do: CreateGroup, Group: "g", Value: raw(map[string]any{"name": "Mine", "folder": true, "colour": "red"})},
		Step{Do: PutLink, Group: "g", Field: "wiki", Value: raw(map[string]string{"title": "Wiki", "address": "https://wiki.example"})})
	second := r.must("bob", r.says("g", "note", "call Ann"), r.says("g", "owner", "Ann"), puts("g", "a"))
	card := r.Folder("g")
	assert.Equal(t, second.Revision, card.Revision)
	assert.Equal(t, CardField{Set: true, Value: "red", Revision: first.Revision, By: "ann", At: r.group("g").Colour.Stamp.At}, card.Colour)
	assert.Equal(t, Actor("bob"), card.Note.By)
	assert.False(t, card.Parent.Set)
	assert.False(t, card.Final)
	require.Len(t, card.Links, 1)
	assert.Equal(t, first.Revision, card.Links[0].Revision)

	result, err := r.change("zoe", Step{Do: DropLink, Group: "g", Field: "wiki", Was: new(uint64(0))})
	require.NoError(t, err)
	require.Len(t, result.Conflicts, 1)
	dropped := r.must("zoe", Step{Do: DropLink, Group: "g", Field: "wiki", Was: new(first.Revision)})
	assert.Empty(t, r.Folder("g").Links)
	require.NoError(t, r.undoes("zoe", dropped.Revision))
	assert.Len(t, r.Folder("g").Links, 1)
	_, err = r.change("ann", Step{Do: PutLink, Group: "g", Value: raw(map[string]string{"title": "x", "address": "javascript:x"})})
	require.Error(t, err)

	// A window is told it in one answer.
	for i := range maxLinks {
		_, _ = r.change("ann", Step{Do: PutLink, Group: "g", Field: fmt.Sprint("l", i), Value: raw(map[string]string{"title": strings.Repeat("\"", maxTextBytes), "address": "https://x.example/" + strings.Repeat("a", 2000)})})
	}
	told, err := jsonv2.Marshal(r.Folder("g"))
	require.NoError(t, err)
	assert.LessOrEqual(t, len(told), folderBytes+1024)
	assert.Greater(t, len(told), folderBytes/2)
	r.must("ann", r.says("g", "name", "Other"))
}

func TestADeletionThatIsTooLargeToUndoIsSaidBefore(t *testing.T) {
	r := newRig(t)
	r.must("ann", folder("g", "Mine"), puts("g", "a"))
	r.plants(func(d *document) {
		group := d.Groups[rowKey[string]{ID: "g", Source: Person}]
		group.Note = Field[string]{Set: true, Value: strings.Repeat("x", keptUndoBytes)}
		d.Groups[rowKey[string]{ID: "g", Source: Person}] = group
	})
	assert.True(t, r.Folder("g").Final)
	assert.True(t, r.must("ann", Step{Do: DeleteGroup, Group: "g"}).Final)
}

// A person who goes back to 0.38 opens what this build wrote, and finds all of it when they return.
func TestVersion038ReadsWhatThisBuildWritesAndCarriesIt(t *testing.T) {
	r := newRig(t)
	r.keeps("keeper")
	r.Listed("keeper", listOf("k"))
	r.must("person", folder("a", "Payments"), folderIn("b", "Lab", "a"), r.sets("c", "environment", "staging"),
		Step{Do: AddMember, Group: "b", At: &AddressKey{Plugin: "keeper", Connection: "id-k"}}, puts("b", "c"), Step{Do: KeepOut, Group: "a", At: at("c")},
		Step{Do: PutLink, Group: "b", Value: raw(map[string]string{"title": "x", "address": "https://x.example"})})
	r.must("person", r.says("b", "note", "x"), r.says("b", "owner", "x"), r.says("b", "colour", "red"), r.says("b", "icon", "shield"),
		Step{Do: PutView, View: "v", Was: new(uint64(0)), Value: raw(ViewValue{Name: "V", Group: "b"})})
	gone := r.must("person", Step{Do: DeleteGroup, Group: "a"})
	require.NoError(t, r.undoes("person", gone.Revision))
	r.must("person", Step{Do: DeleteGroup, Group: "b"})
	r.must("person", folderIn("e", "E", "a"), Step{Do: PutView, View: "w", Was: new(uint64(0)), Value: raw(ViewValue{Name: "W", Group: "e"})})
	r.plants(func(d *document) {
		key := rowKey[string]{ID: "e", Source: Person}
		group := d.Groups[key]
		group.From, group.Alias = "keeper", "f1"
		d.Groups[key] = group
	})
	r.Close()

	written := r.read(FileName)
	carried, err := v038.Carry(written)
	require.NoError(t, err)
	before, _ := bodyOf(written)
	after, sound := bodyOf(carried)
	require.True(t, sound)
	for _, member := range []string{`"parent"`, `"note"`, `"owner"`, `"links"`, `"from"`, `"did"`, `"undoes"`} {
		assert.Contains(t, string(before), member)
	}
	assert.JSONEq(t, string(before), string(after))
	r.put(FileName, carried)
	r.start()
	assert.Equal(t, StateSound, r.Opening().State)
	assert.Equal(t, "a", r.shownIn()["e"])
	assert.WithinDuration(t, time.Now(), r.group("e").Name.Stamp.At, time.Minute)
}

func TestAConnectionGoesFromOneFolderToAPlaceInAnotherInOneChange(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a", "b", "x"))
	r.must("ann",
		Step{Do: CreateGroup, Group: "one", Value: raw(map[string]any{"name": "One", "folder": true})},
		Step{Do: CreateGroup, Group: "two", Value: raw(map[string]any{"name": "Two", "folder": true})},
		Step{Do: AddMember, Group: "one", At: at("id-x")},
		Step{Do: AddMember, Group: "two", At: at("id-a")}, Step{Do: AddMember, Group: "two", At: at("id-b")},
	)
	in := func() [][]string {
		home := r.Home()
		return [][]string{home.named(home.Folders[0].Rows), home.named(home.Folders[1].Rows)}
	}
	before := in()
	moved := r.must("ann",
		Step{Do: AddMember, Group: "two", At: at("id-x")},
		Step{Do: Move, Group: "two", At: at("id-x"), BesideAt: at("id-b"), Value: raw("before")},
		Step{Do: DropMember, Group: "one", At: at("id-x")},
	)
	assert.Equal(t, [][]string{{}, {"a", "x", "b"}}, in())
	require.NoError(t, r.undoes("ann", moved.Revision))
	assert.Equal(t, before, in())
}

// Another window may take a connection out of a folder before it is moved out of it.
func TestAMoveOfWhatHasLeftAlreadyIsAnAddition(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a", "b"))
	r.must("person", folder("g", "From"), puts("g", "a"))
	r.must("person", folder("h", "To"))
	over := func(name string) []Step {
		return []Step{puts("h", name), {Do: DropMember, Group: "g", At: at(name)}}
	}
	r.must("person", over("b")...)
	assert.Equal(t, did{Verb: didAdd, Count: 1, Group: "h"}, didsOf(r)[len(didsOf(r))-1])
	r.must("person", over("a")...)
	assert.Equal(t, did{Verb: didRefile, Count: 1, Group: "h"}, didsOf(r)[len(didsOf(r))-1])
}

func TestAllThatFoldersCanHoldMovesInOneChangeWithOneUndo(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: as many connections as folders can hold, three changes of all")
	}
	const many = maxMembers
	r := newRig(t)
	r.Listed("acme", numbered("a", many))
	in, over, out := []Step{folder("g", "From")}, []Step{folder("h", "To")}, []Step{}
	for i := range many {
		id := fmt.Sprintf("id-a%02d", i)
		in = append(in, puts("g", id))
		over = append(over, puts("h", id))
		out = append(out, Step{Do: DropMember, Group: "g", At: puts("g", id).At})
	}
	added := r.must("ann", in...)
	moved := r.must("ann", append(over, out...)...)
	assert.False(t, moved.Final)
	assert.Equal(t, did{Verb: didRefile, Count: many, Group: "h"}, didsOf(r)[len(didsOf(r))-1])
	require.Len(t, r.folder(t, "To").Rows, many)
	require.Empty(t, r.folder(t, "From").Rows)
	_, err := r.Undo(as("ann"), "back", moved.Revision)
	require.NoError(t, err)
	assert.Len(t, r.folder(t, "From").Rows, many)
	_, err = r.Undo(as("ann"), "and back", added.Revision)
	require.NoError(t, err, "the one before it can be taken back too")
}

func TestNothingIsOfferedToUndoBehindAChangeThatHasNoUndo(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a"))
	r.must("person", folder("g", "Small"))
	require.NotNil(t, r.Home().Last)
	doc := r.doc()
	last := doc.Operations[len(doc.Operations)-1]
	last.ID, last.Revision, last.Kept = "large", last.Revision+1, false
	doc.Operations = append(doc.Operations, last)
	m := making{Home: new(Home), doc: doc}
	assert.Nil(t, m.last(), "what is offered would be refused: it was changed since")
}
