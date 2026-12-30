package organization

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (p *PinnedSet) keys() []string {
	out := make([]string, len(p.In))
	for i, one := range p.In {
		out[i] = one.Key.Plugin + "/" + one.Key.Connection
	}
	return out
}

func (r *rig) pins(selection Selection) PinnedSet {
	r.t.Helper()
	set, err := r.Pin(as("ann"), selection)
	require.NoError(r.t, err)
	return set
}

func TestAPinHoldsTheConnectionsThatWereChosen(t *testing.T) {
	r := newRig(t)
	r.keeps("keeper")
	r.Listed("acme", listOf("a", "b"))
	r.Listed("keeper", listOf("b"))
	set := r.pins(Selection{Keys: []AddressKey{*at("id-b"), {Plugin: "keeper", Connection: "id-b"}, *at("id-b"), *at("never")}})
	assert.Equal(t, []string{"acme/id-b", "keeper/id-b", "acme/never"}, set.keys(), "by plugin and key, each once, also where nothing is stored of it")
	assert.Equal(t, Pinned{Key: *at("id-b"), Name: "b", Place: PlaceListed}, set.In[0])
	assert.Equal(t, Pinned{Key: *at("never"), Name: "", Place: PlaceNotListed}, set.In[2], "one that is not there is said, not dropped")
}

func TestAPinOfAFolderHasTheMembersOfTheFoldersInIt(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a", "b", "c", "d"))
	r.must("ann", folder("g", "Payments"), folderIn("h", "EU", "g"), folder("k", "Other"), puts("g", "id-a"), puts("h", "id-b"), puts("h", "id-a"), puts("k", "id-c"))
	set := r.pins(Selection{Folder: "g"})
	assert.Equal(t, []string{"acme/id-a", "acme/id-b"}, set.keys())
	assert.Equal(t, "Payments", set.Name)
}

// The folder of a plugin has those that its rule adds, and says when that is not known.
func TestAPinOfAKeptFolderHasWhatItsRuleAdds(t *testing.T) {
	r := newRig(t)
	r.keeps("keeper")
	r.Listed("keeper", listOf("east", "west"))
	r.Lay("keeper", Rows{Marks: map[string]Marks{}, Folders: []KeptFolder{{Group: Group{
		Alias: "f", Name: Field[string]{Set: true, Value: "East"},
		Rule: Field[[]Test]{Set: true, Value: []Test{{Key: "name", Op: "contains", Values: []string{"eas"}}}},
	}}}}, nil)
	assert.Equal(t, RuleUnknown, r.pins(Selection{Folder: "keeper/f"}).Rule, "the windows have no list yet")
	r.Shows(func(string) []Shown {
		return []Shown{{Connection: "id-east", Name: "east"}, {Connection: "id-west", Name: "west"}}
	})
	r.ShownAgain("keeper")
	set := r.pins(Selection{Folder: "keeper/f"})
	assert.Equal(t, []string{"keeper/id-east"}, set.keys())
	assert.Empty(t, set.Rule)
}

func TestAPinIsFixedAndEnds(t *testing.T) {
	r := newRig(t)
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	r.Listed("acme", listOf("a", "b"))
	r.must("ann", folder("g", "Mine"), puts("g", "id-a"))
	set := r.pins(Selection{Folder: "g"})
	r.must("ann", puts("g", "id-b"))
	assert.Equal(t, []string{"acme/id-a"}, set.keys(), "who joins later is not in it")
	assert.True(t, set.Holds(now.Add(PinLifetime-time.Second)))
	assert.False(t, set.Holds(now.Add(PinLifetime)))
	var none PinnedSet
	assert.False(t, none.Holds(now), "no pin holds nothing")
}

func TestAPinIsRefusedForWhatNamesNoSet(t *testing.T) {
	r := newRig(t)
	for name, selection := range map[string]Selection{
		"nothing":           {},
		"a folder and keys": {Folder: "g", Keys: []AddressKey{*at("a")}},
		"half a key":        {Keys: []AddressKey{{Plugin: "acme"}}},
	} {
		_, err := r.Pin(as("ann"), selection)
		require.ErrorIs(t, err, ErrSelection, name)
	}
	_, err := r.Pin(as("ann"), Selection{Folder: "gone"})
	require.ErrorIs(t, err, ErrNoFolder)
}
