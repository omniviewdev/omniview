package graphquery

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdklink "github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// The estate proof of the links: the keys that two plugins declare join the resources of one synthetic estate through the hub. Nothing here is written by hand but the estate's own few additions and the
// list of what must be linked: the keys are read by the host's reader (graphextract) from the declarations that the replay script captured from the plugins (testdata/estate-eks-small-links), the rules are
// those that the host derives from the same declarations (the golden that the ingest's own test keeps), and the bodies are the objects of the fixture of the estate and what the plugin that was started listed. The names
// of the plugins, and the form of each one's declarations, are read from the manifest of the captures: the data is the one place they appear.

const estateLinksDir = "testdata/estate-eks-small-links"

// estateLinks are the links the estate must make, and the references it must leave without a holder, as the captures' links.json says them.
type estateLinks struct {
	Links []struct {
		From         string `json:"from"`
		To           string `json:"to"`
		Kind         string `json:"kind"`
		Relationship string `json:"relationship"`
		Sense        string `json:"sense"`
		Strength     string `json:"strength"`
		Phase        string `json:"phase"`
		Plan         string `json:"plan"`
	} `json:"links"`
	Unresolved []struct {
		From  string `json:"from"`
		Kind  string `json:"kind"`
		Count int    `json:"count"`
		Why   string `json:"why"`
	} `json:"unresolved"`
	Dangling []struct {
		From  string `json:"from"`
		Kind  string `json:"kind"`
		Value string `json:"value"`
		Rule  string `json:"rule"`
		Why   string `json:"why"`
	} `json:"dangling"`
	NotLinked []struct {
		From string `json:"from"`
		To   string `json:"to"`
		Why  string `json:"why"`
	} `json:"notLinked"`
}

// estateProof is the estate with the keys of its resources read, and the rules that join them.
type estateProof struct {
	estate    *graphhistorytest.Estate
	rules     []linktest.Rule
	resources []linktest.Resource
	// left counts, by resource, the values that its fields hold and no kind accepts.
	left     map[string]map[string]int
	expected estateLinks
	// recorded says, for each mode of recording, which plugins are recorded.
	plugins []string
	// bodies are the plugins whose bodies the captures hold in place of the fixture's.
	captured map[string]bool
}

func readEstateFile(t *testing.T, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(estateLinksDir, name))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, into), name)
}

// mergePatch applies a JSON merge patch (RFC 7386) to a document.
func mergePatch(document, patch any) any {
	patchMap, isObject := patch.(map[string]any)
	if !isObject {
		return patch
	}
	documentMap, isDocumentObject := document.(map[string]any)
	if !isDocumentObject {
		documentMap = map[string]any{}
	}
	for key, value := range patchMap {
		if value == nil {
			delete(documentMap, key)
			continue
		}
		documentMap[key] = mergePatch(documentMap[key], value)
	}
	return documentMap
}

// estatePlugin is what the manifest of the captures says of one plugin: where its declarations are and in which form, and where its bodies are and of which types, when the captures hold them.
type estatePlugin struct {
	Declarations string   `json:"declarations"`
	Form         string   `json:"form"`
	Bodies       string   `json:"bodies"`
	Types        []string `json:"types"`
}

// keyReadersOf makes the reader of the keys of each type that a plugin declares keys on, from the declarations of the captures.
func keyReadersOf(t *testing.T, plugin string, declared estatePlugin) map[string]*graphextract.KeyReader {
	t.Helper()
	var kinds []sdklink.KindSpec
	fields := make(map[string][]sdklink.KeyField)
	switch declared.Form {
	case "catalog":
		var catalog struct {
			KeyKinds []sdklink.KindSpec `json:"keyKinds"`
			Types    []struct {
				Type string             `json:"type"`
				Keys []sdklink.KeyField `json:"keys"`
			} `json:"types"`
		}
		readEstateFile(t, declared.Declarations, &catalog)
		kinds = catalog.KeyKinds
		for _, typ := range catalog.Types {
			fields[typ.Type] = typ.Keys
		}
	case "table":
		var table struct {
			Types map[string][]sdklink.KeyField `json:"types"`
		}
		readEstateFile(t, declared.Declarations, &table)
		fields = table.Types
	default:
		require.Failf(t, "unknown form", "%s declares its keys in the form %q", plugin, declared.Form)
	}
	table, err := sdklink.Declarations{Owner: plugin, Kinds: kinds}.Table()
	require.NoError(t, err)
	readers := make(map[string]*graphextract.KeyReader, len(fields))
	for typ, typeFields := range fields {
		reader, readerErr := graphextract.NewKeyReader(table, typeFields, nil, nil)
		require.NoError(t, readerErr, "%s of %s", typ, plugin)
		readers[typ] = reader
	}
	return readers
}

// add reads the keys of a resource with the reader of its type, and keeps what it left out, by kind and reason.
func (p *estateProof) add(readers map[string]map[string]*graphextract.KeyReader, plugin, typ, scope, name string, body json.RawMessage) {
	id := plugin + "/" + typ + "/" + name
	resource := linktest.Resource{ID: id, Plugin: plugin, Environment: plugin + "-environment", Type: typ, Scope: scope, Name: name}
	if reader := readers[plugin][typ]; reader != nil {
		var marks graphextract.KeyMarks
		for _, key := range reader.Read(body, nil, &marks) {
			resource.Keys = append(resource.Keys, linktest.Key{Key: sdklink.Key{Kind: key.Kind, Value: key.Value, Relationship: key.Relationship}})
		}
		for _, count := range marks.Counts() {
			if p.left[id] == nil {
				p.left[id] = make(map[string]int)
			}
			p.left[id][count.Kind+" "+string(count.Reason)] += count.Count
		}
	}
	p.resources = append(p.resources, resource)
}

// estateOverlay is what the estate's Kubernetes objects are given beyond the fixture's: merge patches of objects it holds, and objects of its own.
type estateOverlay struct {
	Patches []struct {
		ID    string         `json:"id"`
		Merge map[string]any `json:"merge"`
	} `json:"patches"`
	Additions []struct {
		Plugin string            `json:"plugin"`
		Type   string            `json:"type"`
		Name   string            `json:"name"`
		Scope  map[string]string `json:"scope"`
		Body   json.RawMessage   `json:"body"`
	} `json:"additions"`
}

// patched is the body of a resource of the fixture with the patches that name it applied, and says which patches did.
func (o estateOverlay) patched(t *testing.T, id string, body json.RawMessage, applied map[string]bool) json.RawMessage {
	t.Helper()
	for _, patch := range o.Patches {
		if patch.ID != id {
			continue
		}
		var document any
		require.NoError(t, json.Unmarshal(body, &document))
		merged, err := json.Marshal(mergePatch(document, patch.Merge))
		require.NoError(t, err)
		body, applied[patch.ID] = merged, true
	}
	return body
}

// scopeWord names a scope of the scenario by its values.
func scopeWord(scope map[string]string) string {
	return strings.Join(slices.Sorted(maps.Values(scope)), "/")
}

// loadEstateProof reads the estate, its captured declarations and the rules, and reads the keys of every resource.
func loadEstateProof(t *testing.T) *estateProof {
	t.Helper()
	estate, err := graphhistorytest.LoadEstate()
	require.NoError(t, err)
	proof := &estateProof{estate: estate, left: make(map[string]map[string]int), captured: make(map[string]bool)}

	var manifest struct {
		Plugins map[string]estatePlugin `json:"plugins"`
	}
	readEstateFile(t, "manifest.json", &manifest)
	require.Len(t, manifest.Plugins, 2, "the estate is seen by two plugins")
	proof.plugins = slices.Sorted(maps.Keys(manifest.Plugins))

	var rules []graphhistory.KeyLinkRule
	readEstateFile(t, "rules.json", &rules)
	for _, rule := range rules {
		proof.rules = append(proof.rules, linktest.Rule{
			Name: rule.Name, Join: linktest.RuleJoin(rule.Join), Kind: rule.Kind, With: rule.With, Agree: rule.Agree, Relationship: rule.Relationship,
			Sense: linktest.Sense(rule.Sense), Strength: sdklink.Strength(rule.Strength),
		})
	}
	readEstateFile(t, "links.json", &proof.expected)

	readers := make(map[string]map[string]*graphextract.KeyReader)
	for _, plugin := range proof.plugins {
		readers[plugin] = keyReadersOf(t, plugin, manifest.Plugins[plugin])
		proof.captured[plugin] = manifest.Plugins[plugin].Bodies != ""
	}

	// The objects of the plugins whose bodies the captures do not hold are the fixture's, with the additions of the overlay.
	var overlay estateOverlay
	readEstateFile(t, "overlay.json", &overlay)
	applied := make(map[string]bool)
	for _, resource := range estate.Resources {
		if !proof.captured[resource.Plugin] {
			proof.add(readers, resource.Plugin, resource.Type, resource.Scope, resource.Name, overlay.patched(t, resource.ID(), resource.Body, applied))
		}
	}
	for _, patch := range overlay.Patches {
		require.True(t, applied[patch.ID], "the overlay patches %s, which the fixture does not hold", patch.ID)
	}
	for _, addition := range overlay.Additions {
		proof.add(readers, addition.Plugin, addition.Type, scopeWord(addition.Scope), addition.Name, addition.Body)
	}

	// The bodies of a plugin whose captures hold them are what the plugin listed of each type.
	for _, plugin := range proof.plugins {
		for _, typ := range manifest.Plugins[plugin].Types {
			var listed struct {
				Records []struct {
					ID    string            `json:"id"`
					Scope map[string]string `json:"scope"`
					Body  json.RawMessage   `json:"body"`
				} `json:"records"`
			}
			readEstateFile(t, path.Join(manifest.Plugins[plugin].Bodies, strings.ReplaceAll(typ, "::", ".")+".json"), &listed)
			for _, record := range listed.Records {
				proof.add(readers, plugin, typ, scopeWord(record.Scope), record.ID, record.Body)
			}
		}
	}
	return proof
}

// inMode lays the estate out for a mode of recording: the resources of the plugins that the mode records are recorded, and those of the others are live only.
func (p *estateProof) inMode(t *testing.T, mode string) []linktest.Resource {
	t.Helper()
	index := slices.IndexFunc(p.estate.Relationships.Modes, func(candidate graphhistorytest.EstateMode) bool { return candidate.Name == mode })
	require.GreaterOrEqual(t, index, 0, "the estate has no mode %q", mode)
	recorded := p.estate.Relationships.Modes[index].Recorded
	resources := slices.Clone(p.resources)
	for i := range resources {
		resources[i].Live = !slices.Contains(recorded, resources[i].Plugin)
	}
	return resources
}

// observedLink is a link of an answer in the words of the expectations.
type observedLink struct{ from, to, kind, rule, relationship, sense, strength string }

func (l observedLink) String() string {
	return fmt.Sprintf("%s -> %s | %s | %s | %s | %s | %s", l.from, l.to, l.kind, l.rule, l.relationship, l.sense, l.strength)
}

// ordered writes a link that reads both ways in the order of its ends, so that a link is one however a read came to it.
func ordered(link observedLink) observedLink {
	if link.sense == string(linktest.SenseSymmetric) && link.from > link.to {
		link.from, link.to = link.to, link.from
	}
	return link
}

func (p *estateProof) expectedLinks() []string {
	var expected []string
	for _, link := range p.expected.Links {
		expected = append(expected, ordered(observedLink{from: link.From, to: link.To, kind: link.Kind, rule: link.Relationship + " " + link.Kind, relationship: link.Relationship, sense: link.Sense, strength: link.Strength}).String())
	}
	slices.Sort(expected)
	return expected
}

func observedLinks(result linktest.Result) []string {
	var observed []string
	for _, link := range result.Links {
		observed = append(observed, ordered(observedLink{
			from: link.From, to: link.To, kind: link.Via.Kind, rule: link.Via.Rule, relationship: link.Relationship, sense: string(link.Sense), strength: string(link.Via.Strength),
		}).String())
	}
	slices.Sort(observed)
	return observed
}

// readEveryResource reads the neighbourhood of every resource of the world as a person's window, following the links of the mode, and gathers the links of the answers, once each.
func readEveryResource(t *testing.T, w *hubWorld, resources []linktest.Resource, mode LinkMode) (linktest.Result, map[string]Neighbourhood) {
	t.Helper()
	result := linktest.Result{BeyondLinks: map[string][]linktest.BeyondLink{}}
	seen := make(map[string]bool)
	hoods := make(map[string]Neighbourhood, len(resources))
	for _, resource := range resources {
		hood, err := w.read(invocation.NewScope(invocation.KindWindow), resource.ID, NeighbourhoodRequest{Up: 1, Down: 1, Links: mode})
		require.NoError(t, err, resource.ID)
		w.collect(&result, &hood, &linktest.Case{}, seen)
		hoods[resource.ID] = hood
	}
	return result, hoods
}

// linksTouching are the expected links that have a resource at one end.
func (p *estateProof) linksTouching(id string) []string {
	var touching []string
	for _, link := range p.expected.Links {
		if link.From == id || link.To == id {
			touching = append(touching, ordered(observedLink{from: link.From, to: link.To, kind: link.Kind, rule: link.Relationship + " " + link.Kind, relationship: link.Relationship, sense: link.Sense, strength: link.Strength}).String())
		}
	}
	slices.Sort(touching)
	return touching
}

// The estate makes the links its plugins' declarations say it makes, and no other, however the far plugin's end is held: recorded in the history beside the near plugin's, or live only in the index.
func TestEveryExpectedLinkOfTheEstateIsMadeAndNoOtherThroughBothJoins(t *testing.T) {
	proof := loadEstateProof(t)
	for _, mode := range proof.estate.Relationships.Modes {
		t.Run(mode.Name, func(t *testing.T) {
			resources := proof.inMode(t, mode.Name)
			w := newHubWorld(t, proof.rules, nil, resources, 1)

			// Every link is followed, the weak ones too: a link that the estate does not expect fails, whatever its strength.
			result, _ := readEveryResource(t, w, resources, LinksAll)

			assert.Equal(t, proof.expectedLinks(), observedLinks(result), "the links of the estate: each pair once, by the kind that joins it, with the relationship, the sense and the strength the rule gives it")
			assert.Empty(t, result.BeyondLinks, "no link goes to a resource the caller may not read")
		})
	}
}

// referenceOf is a reference of a resource of the estate: the key it holds that names a value, with the rule that joins it.
type referenceOf struct{ from, rule, kind, value string }

func (r referenceOf) String() string {
	return strings.Join([]string{r.from, r.rule, r.kind, r.value}, " | ")
}

// unheldReferences are the references of the estate that no resource of it holds the value of, read from the keys alone: a value is held when a resource carries it under no relationship.
func (p *estateProof) unheldReferences() []string {
	held := make(map[string]bool)
	for i := range p.resources {
		for _, key := range p.resources[i].Keys {
			if key.Relationship == "" {
				held[key.Kind+"\x00"+key.Value] = true
			}
		}
	}
	var unheld []string
	for i := range p.resources {
		for _, key := range p.resources[i].Keys {
			if key.Relationship != "" && !held[key.Kind+"\x00"+key.Value] {
				unheld = append(unheld, referenceOf{p.resources[i].ID, key.Relationship + " " + key.Kind, key.Kind, key.Value}.String())
			}
		}
	}
	slices.Sort(unheld)
	return unheld
}

// Every reference that nothing in the estate holds is explained, and the hub counts them as the keys say. The hub counts the references of a resource that it walks live: a recorded resource's references are
// the history's, and its read withholds the aggregate.
func TestTheReferencesThatNothingInTheEstateHoldsAreCountedAndEachIsExplained(t *testing.T) {
	proof := loadEstateProof(t)
	var explained []string
	perRoot := make(map[string]map[string]int)
	for _, row := range proof.expected.Dangling {
		assert.NotEmpty(t, row.Why, "%s | %s is left without a holder, and the reason is not said", row.From, row.Value)
		explained = append(explained, referenceOf{row.From, row.Rule, row.Kind, row.Value}.String())
		if perRoot[row.From] == nil {
			perRoot[row.From] = make(map[string]int)
		}
		perRoot[row.From][row.Rule]++
	}
	slices.Sort(explained)
	assert.Equal(t, explained, proof.unheldReferences(), "the references that nothing holds are the ones the estate explains: a new reference with no holder, or a holder that is gone, is seen here")

	// Every resource live: the hub walks each, and counts its references that no resource it may read holds, by rule.
	resources := slices.Clone(proof.resources)
	for i := range resources {
		resources[i].Live = true
	}
	w := newHubWorld(t, proof.rules, nil, resources, 1)
	counted := make(map[string]map[string]int)
	for _, resource := range resources {
		hood, err := w.read(invocation.NewScope(invocation.KindWindow), resource.ID, NeighbourhoodRequest{Links: LinksStrong})
		require.NoError(t, err, resource.ID)
		for _, dangling := range hood.Coverage.Dangling {
			if counted[resource.ID] == nil {
				counted[resource.ID] = make(map[string]int)
			}
			counted[resource.ID][dangling.Rule] += dangling.Count
		}
	}
	assert.Equal(t, perRoot, counted, "the hub counts, for each resource, the references of each rule that no holder answers")

	for _, mode := range proof.estate.Relationships.Modes {
		recorded := newHubWorld(t, proof.rules, nil, proof.inMode(t, mode.Name), 1)
		for _, resource := range recorded.resources {
			if resource.Live {
				continue
			}
			hood, err := recorded.read(invocation.NewScope(invocation.KindWindow), resource.ID, NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksStrong})
			require.NoError(t, err)
			assert.Empty(t, hood.Coverage.Dangling, "%s: a recorded read withholds the aggregate that the history holds (%s)", resource.ID, mode.Name)
		}
	}
}

// A value that no kind accepts is counted where it is read and joins nothing, and each pair that the estate holds no link for says why.
func TestAValueThatNoKindAcceptsIsCountedAndAPairWithNoKeyIsNeverLinked(t *testing.T) {
	proof := loadEstateProof(t)
	type unresolved struct {
		from, kind string
		count      int
	}
	var read, explained []unresolved
	for id, marks := range proof.left {
		for mark, count := range marks {
			kind, reason, _ := strings.Cut(mark, " ")
			assert.Equal(t, string(graphextract.KeyUnresolved), reason, "%s leaves a value out for a reason that the estate does not explain", id)
			read = append(read, unresolved{id, kind, count})
		}
	}
	for _, row := range proof.expected.Unresolved {
		assert.NotEmpty(t, row.Why)
		explained = append(explained, unresolved{row.From, row.Kind, row.Count})
	}
	byName := func(a, b unresolved) int { return strings.Compare(a.from+a.kind, b.from+b.kind) }
	slices.SortFunc(read, byName)
	slices.SortFunc(explained, byName)
	assert.Equal(t, explained, read)

	// A pair is "not linked" only when both its ends are in the answers that were read: a pair with a missing end would pass whatever the plugins declare.
	exists := make(map[string]bool, len(proof.resources))
	for i := range proof.resources {
		exists[proof.resources[i].ID] = true
	}
	for _, row := range proof.expected.NotLinked {
		assert.NotEmpty(t, row.Why)
		require.True(t, exists[row.From], "%s is no resource of the estate", row.From)
		require.True(t, exists[row.To], "%s is no resource of the estate", row.To)
	}
	for _, mode := range proof.estate.Relationships.Modes {
		resources := proof.inMode(t, mode.Name)
		w := newHubWorld(t, proof.rules, nil, resources, 1)
		result, hoods := readEveryResource(t, w, resources, LinksAll)
		linked := make(map[string]bool)
		for _, link := range result.Links {
			linked[link.From+"\x00"+link.To], linked[link.To+"\x00"+link.From] = true, true
		}
		for _, row := range proof.expected.NotLinked {
			for _, end := range []string{row.From, row.To} {
				hood, read := hoods[end]
				require.True(t, read, "%s: %s was read in no answer", mode.Name, end)
				require.NotEmpty(t, hood.Nodes, "%s: the answer for %s holds no node", mode.Name, end)
			}
			assert.False(t, linked[row.From+"\x00"+row.To], "%s: %s and %s are linked: %s", mode.Name, row.From, row.To, row.Why)
			assert.NotContains(t, nodeIDs(w, hoods[row.From]), row.To, "%s: the answer for %s holds %s: %s", mode.Name, row.From, row.To, row.Why)
		}
	}
}

// nodeIDs names the nodes of an answer as the resources of the estate they are.
func nodeIDs(w *hubWorld, hood Neighbourhood) []string {
	ids := make([]string, 0, len(hood.Nodes))
	for i := range hood.Nodes {
		if id, named := w.idOf(&hood.Nodes[i]); named {
			ids = append(ids, id)
		}
	}
	return ids
}

// The Relationships of a resource are its links, at depth one with the strong links the default asks for: the five resources that the estate names show every link that touches them and no other, and each
// end of those links is the resource of the other plugin, whether it is recorded or held in the live index.
func TestTheRelationshipsOfTheFiveResourcesAreTheirExpectedLinksInBothModes(t *testing.T) {
	proof := loadEstateProof(t)
	require.Len(t, proof.estate.Relationships.Resources, 5)
	for _, mode := range proof.estate.Relationships.Modes {
		t.Run(mode.Name, func(t *testing.T) {
			resources := proof.inMode(t, mode.Name)
			w := newHubWorld(t, proof.rules, nil, resources, 1)
			for _, id := range proof.estate.Relationships.Resources {
				proof.requireRelationshipsOf(t, w, id)
			}
		})
	}
}

// requireRelationshipsOf asks for the neighbourhood of a resource at depth one with the strong links, and holds it to the links of the estate that touch the resource.
func (p *estateProof) requireRelationshipsOf(t *testing.T, w *hubWorld, id string) {
	t.Helper()
	hood, err := w.read(invocation.NewScope(invocation.KindWindow), id, NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksStrong})
	require.NoError(t, err, id)
	result := linktest.Result{BeyondLinks: map[string][]linktest.BeyondLink{}}
	w.collect(&result, &hood, &linktest.Case{}, make(map[string]bool))

	// The links of the resource are those that have it at an end. The history's join also lists, in the same answer, the links between two of its neighbours; each of those is a link of the estate.
	var atRoot, between linktest.Result
	ends := map[string]bool{id: true}
	for _, link := range result.Links {
		ends[link.From], ends[link.To] = true, true
		if link.From == id || link.To == id {
			atRoot.Links = append(atRoot.Links, link)
		} else {
			between.Links = append(between.Links, link)
		}
	}
	touching := p.linksTouching(id)
	assert.NotEmpty(t, touching, "%s is one of the resources the estate links", id)
	assert.Equal(t, touching, observedLinks(atRoot), "%s: its Relationships section", id)
	assert.Subset(t, p.expectedLinks(), observedLinks(between), "%s: a link between two of its neighbours is a link of the estate", id)

	var nodes []string
	for i := range hood.Nodes {
		node, named := w.idOf(&hood.Nodes[i])
		require.True(t, named, "%s: a node of the answer is a resource of the estate", id)
		nodes = append(nodes, node)
	}
	assert.ElementsMatch(t, slices.Collect(maps.Keys(ends)), nodes, "%s: its neighbours are the ends of its links and no other", id)
	assert.Equal(t, id, nodes[0], "the resource that was asked about comes first")
	for i := range hood.Edges {
		assert.Equal(t, OriginKeys, hood.Edges[i].Origin, "no resource of the estate declares an edge: every edge of %s is a link of keys", id)
	}
}

// With the far plugin's end held in the live index alone, a read of another instant cannot follow the link to it, and says which of its types it left out; with it recorded, the same read follows the link and leaves
// none out. The changes of the first of the five resources say the same.
func TestAReadOfAnotherInstantNamesTheEndThatIsNotRecordedAndNoEndThatIs(t *testing.T) {
	proof := loadEstateProof(t)
	root := proof.estate.Relationships.Resources[0]
	for _, mode := range proof.estate.Relationships.Modes {
		t.Run(mode.Name, func(t *testing.T) {
			resources := proof.inMode(t, mode.Name)
			w := newHubWorld(t, proof.rules, nil, resources, 1)
			var left []LeftOut
			for i := range resources {
				connection := w.connectionOf(&resources[i])
				entry := LeftOut{Plugin: resources[i].Plugin, Connection: connection, Type: resources[i].Type}
				if resources[i].Live && !slices.Contains(left, entry) {
					left = append(left, entry)
				}
			}

			earlier, err := w.read(invocation.NewScope(invocation.KindWindow), root, NeighbourhoodRequest{At: Instant(w.ref.Clock()), Up: 1, Down: 1, Links: LinksStrong})
			require.NoError(t, err)
			result := linktest.Result{BeyondLinks: map[string][]linktest.BeyondLink{}}
			w.collect(&result, &earlier, &linktest.Case{}, make(map[string]bool))
			if len(left) == 0 {
				assert.Equal(t, proof.linksTouching(root), observedLinks(result), "a recorded end is followed at another instant")
				assert.Empty(t, earlier.Coverage.Left)
			} else {
				assert.Empty(t, result.Links, "a live end is not followed at another instant: the index holds what is now")
				assert.ElementsMatch(t, left, earlier.Coverage.Left, "and the types that were left out are named")
			}

			principal, ctx := w.callerFor(OperationChanges, invocation.NewScope(invocation.KindWindow), w.byID(root))
			changes, err := w.hub.Changes(ctx, principal, ChangesRequest{Target: w.target(w.byID(root)), Up: 1, Down: 1}, WithPerson())
			require.NoError(t, err)
			assert.ElementsMatch(t, left, changes.Coverage.Left, "the changes of the Node say which end is not recorded")
		})
	}
}
