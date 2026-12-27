package extplace

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// catalogueFile is the path of the one data file the table is generated from, as the tests of this package read it.
const catalogueFile = "../../../../packages/omniviewdev-runtime/src/ui/extensions/placements.v2.json"

type documentMember struct {
	Type       string `json:"type"`
	Vocabulary string `json:"vocabulary"`
	Min        int    `json:"min"`
	Max        int    `json:"max"`
	Optional   bool   `json:"optional"`
}

type documentEntry struct {
	Placement string `json:"placement"`
	Kind      string `json:"kind"`
	HostPoint *struct {
		ID       string `json:"id"`
		Protocol string `json:"protocol"`
	} `json:"hostPoint"`
	Facts    map[string]string `json:"facts"`
	Optional []string          `json:"optional"`
	Result   *struct {
		Name    string                    `json:"name"`
		Members map[string]documentMember `json:"members"`
	} `json:"result"`
	Cell *struct {
		Label   int      `json:"label"`
		Sources []string `json:"sources"`
		Widths  []string `json:"widths"`
	} `json:"cell"`
	Panel *struct {
		Label int      `json:"label"`
		Sizes []string `json:"sizes"`
	} `json:"panel"`
	Actions []string `json:"actions"`
	Linked  *bool    `json:"linked"`
	Scoped  *bool    `json:"scoped"`
	// Names and Connection are left out where an outlet has no resource and no connection.
	Names      string `json:"names"`
	Connection bool   `json:"connection"`
	Caps       struct {
		Surface     int `json:"surface"`
		Contributor int `json:"contributor"`
		EdgeWindow  int `json:"edgeWindow"`
	} `json:"caps"`
	Load      string `json:"load"`
	Orderable bool   `json:"orderable"`
	Hideable  bool   `json:"hideable"`
}

type catalogueDocument struct {
	SchemaVersion  int      `json:"schemaVersion"`
	ReservedOwners []string `json:"reservedOwners"`
	OfferOrder     struct {
		Min     int `json:"min"`
		Max     int `json:"max"`
		Default int `json:"default"`
	} `json:"offerOrder"`
	Placements []documentEntry `json:"placements"`
}

// readDocument decodes the catalogue file the table is generated from. A member the table does not carry is a change the generator has not been taught.
func readDocument(t *testing.T) catalogueDocument {
	t.Helper()
	data, err := os.ReadFile(catalogueFile)
	require.NoError(t, err)
	var decoded catalogueDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	require.NoError(t, decoder.Decode(&decoded))
	require.Equal(t, 2, decoded.SchemaVersion)
	return decoded
}

// The catalogue file is the one source of the placements: placements_gen.go is written from it by scripts/gen-placements.mjs. A placement
// added to the file, or a limit changed in it, without regenerating leaves the table behind, and this test fails. So does a placement
// that was added without the facts of what its offers may carry (actions), whether they may read links (linked) and whether an outlet
// there has a scope key (scoped): a member the file lacks decodes to nothing here, and nothing is not a fact. A host point is held to
// everything it has besides: the protocol it publishes, the facts it supplies and which of them may be absent, and the result it validates.
func TestTheGeneratedTableIsTheCatalogueFile(t *testing.T) {
	document := readDocument(t)
	table := All()
	require.Len(t, table, len(document.Placements))
	for i, want := range document.Placements {
		got := table[i]
		require.Equal(t, want.Placement, got.Placement)
		require.Equal(t, want.Kind, got.Kind, want.Placement)
		require.NotNil(t, want.Actions, "%s has no actions member", want.Placement)
		require.NotNil(t, want.Linked, "%s has no linked member", want.Placement)
		require.NotNil(t, want.Scoped, "%s has no scoped member", want.Placement)
		require.Equal(t, want.Actions, got.Actions, want.Placement)
		require.Equal(t, *want.Linked, got.Linked, want.Placement)
		require.Equal(t, *want.Scoped, got.Scoped, want.Placement)
		require.Equal(t, want.Names, got.Names, want.Placement)
		require.Equal(t, want.Connection, got.Connection, want.Placement)
		// An entry takes the actions the file lists and no other.
		for _, action := range []string{ActionInfo, ActionOpenView, ActionCommand, ActionAction, "", "Command", "run"} {
			require.Equal(t, slices.Contains(want.Actions, action), got.Takes(action), "%s takes %q", want.Placement, action)
		}
		require.Equal(t, Caps{Surface: want.Caps.Surface, Contributor: want.Caps.Contributor, EdgeWindow: want.Caps.EdgeWindow}, got.Caps, want.Placement)
		require.Equal(t, want.Load, got.Load, want.Placement)
		require.Equal(t, want.Orderable, got.Orderable, want.Placement)
		require.Equal(t, want.Hideable, got.Hideable, want.Placement)
		requireHostMembers(t, want, got)
	}
}

// requireHostMembers holds an entry to what the file says of a host point, and to nothing of one for a placement that is not.
func requireHostMembers(t *testing.T, want documentEntry, got Entry) {
	t.Helper()
	if want.HostPoint == nil {
		require.Nil(t, got.HostPoint, want.Placement)
		require.Nil(t, got.Facts, want.Placement)
		require.Nil(t, got.Optional, want.Placement)
		require.Nil(t, got.Result, want.Placement)
		require.Nil(t, got.Cell, want.Placement)
		require.Nil(t, got.Panel, want.Placement)
		return
	}
	if want.Panel == nil {
		require.Nil(t, got.Panel, want.Placement)
	} else {
		require.Equal(t, &Panel{Label: want.Panel.Label, Sizes: want.Panel.Sizes}, got.Panel, want.Placement)
	}
	require.NotNil(t, got.HostPoint, want.Placement)
	require.Equal(t, HostPoint{ID: want.HostPoint.ID, Protocol: want.HostPoint.Protocol}, *got.HostPoint, want.Placement)
	require.Equal(t, want.Facts, got.Facts, want.Placement)
	require.Equal(t, want.Optional, got.Optional, want.Placement)
	// A cell says what its offers may name, and only an item answers a result.
	if want.Cell == nil {
		require.Nil(t, got.Cell, want.Placement)
	} else {
		require.Equal(t, &Cell{Label: want.Cell.Label, Sources: want.Cell.Sources, Widths: want.Cell.Widths}, got.Cell, want.Placement)
	}
	if want.Result == nil {
		require.Nil(t, got.Result, want.Placement)
		return
	}
	require.NotNil(t, got.Result, want.Placement)
	require.Equal(t, want.Result.Name, got.Result.Name, want.Placement)
	require.Len(t, got.Result.Members, len(want.Result.Members), want.Placement)
	for _, member := range got.Result.Members {
		spec, ok := want.Result.Members[member.Name]
		require.True(t, ok, "%s has a member %q the file does not", want.Placement, member.Name)
		require.Equal(t, ResultMember{Name: member.Name, Type: spec.Type, Vocabulary: spec.Vocabulary, Min: spec.Min, Max: spec.Max, Optional: spec.Optional}, member, "%s.%s", want.Placement, member.Name)
	}
}

func TestTheOwnersTheHostReservesAndTheRangeOfAnOrderAreTheCatalogueFiles(t *testing.T) {
	document := readDocument(t)
	for _, owner := range document.ReservedOwners {
		require.True(t, ReservedOwner(owner), owner)
	}
	require.True(t, ReservedOwner(HostOwner))
	for _, owner := range []string{"", "Host", "host/", "kubernetes", "host ", "aws"} {
		require.False(t, ReservedOwner(owner), owner)
	}
	require.Equal(t, OfferOrderMin, document.OfferOrder.Min)
	require.Equal(t, OfferOrderMax, document.OfferOrder.Max)
	require.Equal(t, OfferOrderDefault, document.OfferOrder.Default)
}

func TestAPlacementIsLookedUpByItsIDAndNothingElseIsOne(t *testing.T) {
	for _, entry := range All() {
		found, ok := Lookup(entry.Placement)
		require.True(t, ok, entry.Placement)
		require.Equal(t, entry, found)
	}
	for _, name := range []string{"", "Context-Menu", "menu", "context-menu ", "host/status-bar"} {
		_, ok := Lookup(name)
		require.False(t, ok, name)
	}
}

// A host point is found by the target a binding names, which is the owner of the host, a slash and its own id, and by the protocol it publishes: by nothing else.
func TestAHostPointIsLookedUpByItsTargetAndByItsProtocol(t *testing.T) {
	hosts := 0
	for _, entry := range All() {
		if entry.HostPoint == nil {
			for _, name := range []string{entry.Placement, HostOwner + "/" + entry.Placement} {
				_, ok := LookupHostPoint(name)
				require.False(t, ok, "%s is no host point", name)
			}
			continue
		}
		hosts++
		found, ok := LookupHostPoint(HostOwner + "/" + entry.HostPoint.ID)
		require.True(t, ok, entry.Placement)
		require.Equal(t, entry, found)
		found, ok = LookupProtocol(entry.HostPoint.Protocol)
		require.True(t, ok, entry.Placement)
		require.Equal(t, entry, found)
		for _, name := range []string{entry.HostPoint.ID, "other/" + entry.HostPoint.ID, HostOwner + "/" + entry.HostPoint.ID + "/", HostOwner + "/" + entry.HostPoint.ID + " "} {
			_, ok = LookupHostPoint(name)
			require.False(t, ok, name)
		}
		for _, name := range []string{"", entry.HostPoint.ID, entry.HostPoint.Protocol + "0", entry.HostPoint.Protocol[:len(entry.HostPoint.Protocol)-1] + "2"} {
			_, ok = LookupProtocol(name)
			require.False(t, ok, name)
		}
	}
	require.NotZero(t, hosts, "the catalogue declares no host point: nothing is tried")
}

func TestChangingWhatAllReturnsDoesNotChangeTheCatalogue(t *testing.T) {
	first := All()
	require.NotEmpty(t, first)
	original := first[0]
	first[0].Caps.Surface++
	first[0].Placement = "changed"

	found, ok := Lookup(original.Placement)
	require.True(t, ok)
	require.Equal(t, original, found)
	require.Equal(t, original, All()[0])
}

// An entry holds slices, a map and pointers, and a copy of a struct shares them: what a caller does to what it was given is not done to the catalogue, whichever lookup gave it.
func TestChangingWhatAnEntryHoldsDoesNotChangeTheCatalogue(t *testing.T) {
	want := All()
	held := 0
	damage := func(entry Entry) {
		for i := range entry.Actions {
			entry.Actions[i] = "changed"
		}
		for i := range entry.Optional {
			entry.Optional[i] = "changed"
		}
		for name := range entry.Facts {
			entry.Facts[name] = "changed"
		}
		if entry.HostPoint != nil {
			entry.HostPoint.ID = "changed"
			entry.HostPoint.Protocol = "changed"
		}
		if entry.Panel != nil {
			entry.Panel.Label++
			for i := range entry.Panel.Sizes {
				entry.Panel.Sizes[i] = "changed"
			}
		}
		if entry.Cell != nil {
			entry.Cell.Label++
			for i := range entry.Cell.Sources {
				entry.Cell.Sources[i] = "changed"
			}
			for i := range entry.Cell.Widths {
				entry.Cell.Widths[i] = "changed"
			}
		}
		if entry.Result != nil {
			entry.Result.Name = "changed"
			for i := range entry.Result.Members {
				entry.Result.Members[i].Max++
				entry.Result.Members[i].Name = "changed"
			}
		}
	}
	for _, entry := range want {
		held += len(entry.Actions) + len(entry.Optional) + len(entry.Facts)
		if entry.Result != nil {
			held += len(entry.Result.Members)
		}
	}
	require.NotZero(t, held, "no placement holds anything to share: the copy is not tried")

	for _, entry := range All() {
		damage(entry)
	}
	for _, entry := range want {
		found, ok := Lookup(entry.Placement)
		require.True(t, ok)
		damage(found)
		if entry.HostPoint != nil {
			found, ok = LookupHostPoint(HostOwner + "/" + entry.HostPoint.ID)
			require.True(t, ok)
			damage(found)
			found, ok = LookupProtocol(entry.HostPoint.Protocol)
			require.True(t, ok)
			damage(found)
		}
	}
	require.Equal(t, want, All())
}
