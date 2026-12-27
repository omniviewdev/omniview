package extplace

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
)

// The cases of the host's bindings are the window's too (packages/omniviewdev-runtime/src/ui/extensions/hostBindings.cases.json, read by wire.test.ts): a manifest that
// the window's decoder refuses and Go admits reaches the window and is refused there, with a sentence that is not Go's, and one that Go refuses and the window admits never
// reaches it. Each case here is decided as the decoder decides it, and a refusal says what the decoder says: which member of which offer.
func TestTheCasesOfHostBindingsAreDecidedAsTheWindowDecidesThem(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "omniviewdev-runtime", "src", "ui", "extensions", "hostBindings.cases.json"))
	require.NoError(t, err)
	var cases []struct {
		Name     string          `json:"name"`
		Manifest json.RawMessage `json:"manifest"`
		Refused  string          `json:"refused"`
		Words    string          `json:"words"`
	}
	require.NoError(t, json.Unmarshal(data, &cases))
	require.NotEmpty(t, cases)

	refused := 0
	for _, c := range cases {
		checked := CheckHostBindings(c.Manifest)
		if c.Refused == "" {
			require.NoError(t, checked, c.Name)
			continue
		}
		refused++
		var refusal *HostBindingError
		require.ErrorAs(t, checked, &refusal, c.Name)
		require.Contains(t, checked.Error(), "Extension manifest "+c.Refused+": expected "+c.Words, c.Name)
	}
	require.NotZero(t, refused, "no case is refused: the check is not tried")
}

// CheckHostBindings is what Read says first of a manifest that the host's own rules refuse a part of, or all of; nothing where it has no rule against it, or cannot read it.
func CheckHostBindings(manifest []byte) error {
	_, unread, err := Read(manifest)
	var unreadable *extmanifest.Error
	switch {
	case errors.As(err, &unreadable):
		return nil
	case err != nil:
		return err
	case len(unread) > 0 && errors.As(unread[0].Err, &unreadable):
		return nil
	case len(unread) > 0:
		return unread[0].Err
	}
	return nil
}

// typeTest is a test of the type, which every column makes.
func typeTest() map[string]any {
	return map[string]any{testType: []any{map[string]any{"provider": "acme", "type": "widgets:/cogs"}}}
}

// cellValue is a value from the first source the point takes, which is a label of the row.
func cellValue(cell *Cell) map[string]any {
	return map[string]any{cell.Sources[0]: "tier"}
}

// manifestAt is a manifest that offers one item to a host point, as the catalogue lets it, with what a test changes of the offer and of its binding.
func manifestAt(t *testing.T, entry Entry, offer map[string]any, binding map[string]any) []byte {
	t.Helper()
	want := map[string]any{"id": "cost", "label": "Cost", "kind": entry.Kind, "protocol": entry.HostPoint.Protocol, "requests": append([]string{}, slices.Sorted(maps.Keys(entry.Facts))...)}
	// A menu item says what it does, and no other offer must.
	if entry.Kind == KindMenu {
		want["action"] = map[string]any{"kind": ActionInfo}
	}
	for member, value := range offer {
		if value == nil {
			delete(want, member)
		} else {
			want[member] = value
		}
	}
	edge := map[string]any{"offer": "cost", "target": HostOwner + "/" + entry.HostPoint.ID}
	if entry.Cell != nil {
		if _, said := offer["value"]; !said {
			want["value"] = cellValue(entry.Cell)
		}
		edge["when"] = []any{typeTest()}
	}
	if entry.Panel != nil {
		if _, said := offer["size"]; !said {
			want["size"] = entry.Panel.Sizes[0]
		}
		if entry.Names != "" {
			edge["when"] = []any{typeTest()}
		} else {
			edge["when"] = []any{map[string]any{"serves": typeTest()[testType]}}
		}
	}
	for member, value := range binding {
		edge[member] = value
	}
	data, err := json.Marshal(map[string]any{"schemaVersion": 2, "id": "peer", "points": []any{}, "offers": []any{want}, "bindings": []any{edge}})
	require.NoError(t, err)
	return data
}

func hostPoints(t *testing.T) []Entry {
	t.Helper()
	var points []Entry
	for _, entry := range All() {
		if entry.HostPoint != nil {
			points = append(points, entry)
		}
	}
	require.NotEmpty(t, points, "the catalogue declares no host point: nothing is held to its rules")
	return points
}

func refusedAs(t *testing.T, manifest []byte, where string) {
	t.Helper()
	var refusal *HostBindingError
	require.ErrorAs(t, CheckHostBindings(manifest), &refusal)
	require.Equal(t, where, refusal.Where)
}

// What the catalogue says of a host point is held for every one of them: a point added to the file is checked without a test written for it.
func TestAnOfferIsAdmittedAtEveryHostPointAsTheCatalogueSaysAndNowhereElse(t *testing.T) {
	for _, entry := range hostPoints(t) {
		t.Run(entry.Placement, func(t *testing.T) {
			admittedAt(t, entry)
			refusedAt(t, entry)
			notBoundTo(t, entry)
		})
	}
}

// admittedAt holds that an offer the catalogue allows is admitted: any order of its range and any action the placement takes.
func admittedAt(t *testing.T, entry Entry) {
	t.Helper()
	require.NoError(t, CheckHostBindings(manifestAt(t, entry, nil, nil)))
	for _, order := range []int{OfferOrderMin, OfferOrderDefault, OfferOrderMax} {
		require.NoError(t, CheckHostBindings(manifestAt(t, entry, map[string]any{"order": order}, nil)))
	}
	for _, action := range entry.Actions {
		require.NoError(t, CheckHostBindings(manifestAt(t, entry, map[string]any{"action": map[string]any{"kind": action}}, nil)))
	}
}

// refusedAt holds that an offer is refused for each member it may not have, or has wrongly.
func refusedAt(t *testing.T, entry Entry) {
	t.Helper()
	own := `offer "cost"`
	links := map[string]any{"kinds": []string{"widgets"}}
	for member, value := range map[string]any{"fields": map[string]any{}, "optional": []any{}, "schema": map[string]any{}} {
		refusedAs(t, manifestAt(t, entry, map[string]any{member: value}, nil), member+" of "+own)
	}
	if entry.Linked {
		require.NoError(t, CheckHostBindings(manifestAt(t, entry, map[string]any{"linked": links}, nil)))
	} else {
		refusedAs(t, manifestAt(t, entry, map[string]any{"linked": links}, nil), "linked of "+own)
	}
	refusedAs(t, manifestAt(t, entry, map[string]any{"requests": []string{"absent"}}, nil), "requests of "+own)
	// A cell is given no fact: the host reads what it names.
	facts := slices.Sorted(maps.Keys(entry.Facts))
	require.Equal(t, entry.Cell == nil, len(facts) > 0, entry.Placement)
	if len(facts) > 0 {
		refusedAs(t, manifestAt(t, entry, map[string]any{"requests": []string{facts[0], facts[0]}}, nil), "requests of "+own)
	}
	for _, order := range []any{OfferOrderMin - 1, OfferOrderMax + 1, 1.5, "10", []any{}, map[string]any{}} {
		refusedAs(t, manifestAt(t, entry, map[string]any{"order": order}, nil), "order of "+own)
	}
	for _, action := range []string{ActionInfo, ActionOpenView, ActionCommand, ActionAction} {
		if !entry.Takes(action) {
			refusedAs(t, manifestAt(t, entry, map[string]any{"action": map[string]any{"kind": action}}, nil), "action of "+own)
		}
	}
	if len(entry.Actions) > 0 {
		refusedAs(t, manifestAt(t, entry, map[string]any{"action": map[string]any{"kind": "execute"}}, nil), "action.kind of "+own)
	}
	refusedAs(t, manifestAt(t, entry, map[string]any{"protocol": entry.HostPoint.Protocol + "0"}, nil), "protocol of "+own)
	other := KindMenu
	if entry.Kind == KindMenu {
		other = KindView
	}
	refusedAs(t, manifestAt(t, entry, map[string]any{"kind": other}, nil), "kind of "+own)
}

// notBoundTo holds that an offer of a host point is bound to that point, and to no other target: not to a point the plugin has not declared, to one the host does not
// declare, to a bare ID, or to the point of another host entry.
func notBoundTo(t *testing.T, entry Entry) {
	t.Helper()
	targets := []string{"absent/point", HostOwner + "/absent", entry.HostPoint.ID}
	for _, other := range hostPoints(t) {
		if other.Placement != entry.Placement {
			targets = append(targets, HostOwner+"/"+other.HostPoint.ID)
		}
	}
	for _, target := range targets {
		refusedAs(t, manifestAt(t, entry, nil, map[string]any{"target": target}), `target of the binding of offer "cost"`)
	}
}

func TestTheSameOfferBoundTwiceToAHostPointIsRefused(t *testing.T) {
	for _, entry := range hostPoints(t) {
		var manifest map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(manifestAt(t, entry, nil, nil), &manifest))
		var bindings []json.RawMessage
		require.NoError(t, json.Unmarshal(manifest["bindings"], &bindings))
		twice, err := json.Marshal(append(bindings, bindings...))
		require.NoError(t, err)
		manifest["bindings"] = twice
		data, err := json.Marshal(manifest)
		require.NoError(t, err)
		refusedAs(t, data, `binding of offer "cost" to `+HostOwner+"/"+entry.HostPoint.ID)
	}
}

// What is not an offer of the host's is kept from the points of the host, and the owners the host reserves are no plugin's to declare a point or a protocol under.
func TestWhatAPluginDefinesIsKeptFromTheHostAndFromItsOwners(t *testing.T) {
	for _, entry := range hostPoints(t) {
		for _, kind := range []string{KindMenu, KindView, KindSection} {
			schema := ""
			if kind == KindSection {
				schema = `,"schema":{"label":"string","value":"string"}`
			}
			offer := `{"id":"tool","label":"Tool","kind":"` + kind + `","protocol":"peer/tools@1","fields":{},"requests":[]` + schema + `}`
			manifest := `{"schemaVersion":2,"id":"peer","points":[],"offers":[` + offer + `],"bindings":[{"offer":"tool","target":"` + HostOwner + "/" + entry.HostPoint.ID + `"}]}`
			refusedAs(t, []byte(manifest), `target of the binding of offer "tool"`)
		}
		point := `{"id":"bar","label":"Bar","kind":"` + entry.Kind + `","protocol":"` + entry.HostPoint.Protocol + `","placement":"` + entry.Placement + `"}`
		refusedAs(t, []byte(`{"schemaVersion":2,"id":"peer","points":[`+point+`],"offers":[],"bindings":[]}`), `protocol of point "bar"`)
	}
	for _, owner := range reservedOwners {
		point := `{"id":"bar","label":"Bar","protocol":"` + owner + `/mine@1"}`
		refusedAs(t, []byte(`{"schemaVersion":2,"id":"peer","points":[`+point+`],"offers":[],"bindings":[]}`), `protocol of point "bar"`)
		offer := `{"id":"mine","label":"Mine","kind":"section","protocol":"` + owner + `/mine@1","fields":{},"requests":[]}`
		refusedAs(t, []byte(`{"schemaVersion":2,"id":"peer","points":[],"offers":[`+offer+`],"bindings":[]}`), `protocol of offer "mine"`)
	}
}

// A sentence prints what a decoder would take as a segment and nothing that a manifest can make it print otherwise: an id that is not one is named by its place.
func TestARefusalNamesAnOfferThatIsNoSegmentByItsPlace(t *testing.T) {
	entry := hostPoints(t)[0]
	for _, id := range []string{"cost\nline", "", "\u202eevil", "a b", strings.Repeat("x", idLimit-1) + " "} {
		manifest := manifestAt(t, entry, map[string]any{"id": id, "order": -1}, map[string]any{"offer": id})
		refusedAs(t, manifest, "order of offers[0]")
	}
	require.Equal(t, `offer "cost"`, named("offer", 3, "cost"))
	require.Equal(t, "offers["+strconv.Itoa(3)+"]", named("offer", 3, "no good"))
}

// What the check cannot read is not its to refuse: the window's decoder refuses it, in its own words, and decides every rule that is not a host point's.
func TestWhatIsNotAManifestOfHostBindingsIsLeftToTheWindow(t *testing.T) {
	for _, manifest := range []string{
		``, `not json`, `[]`, `{"offers":"cost"}`, `{"points":{"id":"x"}}`, `{"offers":[{"id":"cost","requests":"plugin"}]}`,
		`{"schemaVersion":2,"id":"peer","points":[],"offers":[],"bindings":[]}`,
		// An id over the schema's bound is no manifest's: the offer it names is not read.
		`{"offers":[{"id":"` + strings.Repeat("x", idLimit+1) + `","protocol":"peer/tools@1","order":1}]}`,
	} {
		require.NoError(t, CheckHostBindings([]byte(manifest)), manifest)
	}
}
