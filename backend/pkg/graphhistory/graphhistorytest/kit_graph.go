package graphhistorytest

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// kitOrigin is the origin of the relationships that the sentences of the kit give resources.
const kitOrigin = "kit"

// attempts is how many pages a sentence follows a cursor for, which is more than any list of the kit takes.
const attempts = 40

// The names that the sentences give the types, resources, relationships and labels they record, and the change they look for. The matches
// of a find are named by their scope and their name, which is how matchWebA1 and its like read.
const (
	typeWidgets    = "widgets"
	typeGadgets    = "gadgets"
	nameW0         = "w-0"
	nameW1         = "w-1"
	nameW2         = "w-2"
	nameW3         = "w-3"
	nameG0         = "g-0"
	nameG1         = "g-1"
	nameWeb        = "web"
	nameAPI        = "api"
	relOwns        = "owns"
	relUses        = "uses"
	labelRev       = "rev"
	changeAdded    = "added"
	changeModified = "modified"
	changeRemoved  = "removed"
	linkG0W0       = "g-0->w-0"
	matchWebA1     = "namespace=a|web-1"
	matchWebB1     = "namespace=b|web-1"
	matchWebA10    = "namespace=a|web-10"
	matchW0        = "|w-0"
	matchW1        = "|w-1"
	matchW2        = "|w-2"
	matchW3        = "|w-3"
	// outsideType is the name of the case of a leak that reaches a type that the list does not name.
	outsideType = "a type outside the list"
)

// The depths of the walks and the sizes of the pages that the sentences ask for, which are small so that what a sentence lists takes several
// of them.
const (
	// twoLevels is how deep a walk goes to reach the resources that are two relationships away.
	twoLevels = 2
	// pageOfTwo and pageOfFour are the sizes of the pages that a sentence follows to the last.
	pageOfTwo  = 2
	pageOfFour = 4
	// threeNodes is the bound on the nodes of a walk that a sentence sets below the nodes the walk reaches.
	threeNodes = 3
	// linksOfOwner is how many links the owner of the sentences about the sense of a relationship holds to what it owns.
	linksOfOwner = 2
	// changesPerOwned is the fewest changes that the window of a sentence holds for each of the resources the owner has.
	changesPerOwned = 3
	// fewestPages is the fewest pages in which seven matches come in pages of two.
	fewestPages = 4
	// matchesWithRemoved is how many resources a find that asks for the removed holds.
	matchesWithRemoved = 4
	// widgetsRecorded is how many widgets the sentences about the catalog record, and labelledResources how many resources of the catalog
	// carry the label of a revision.
	widgetsRecorded   = 2
	labelledResources = 3
)

// edgeTo is a relationship that a resource holds, stored from it to the target, that reads in the sense it is given.
func edgeTo(target graphhistory.Ref, relationship string, sense graphhistory.Sense) graphhistory.Edge {
	return graphhistory.Edge{Relationship: relationship, Sense: sense, Label: "", Target: target, Origin: kitOrigin}
}

// edgeFrom is a relationship that a resource holds, stored from it to the target, that an origin declares.
func edgeFrom(origin string, target graphhistory.Ref, relationship string, sense graphhistory.Sense) graphhistory.Edge {
	declared := edgeTo(target, relationship, sense)
	declared.Origin = origin
	return declared
}

// linked is a resource at a revision that holds relationships: a new version when it is not the revision the resource has.
func linked(scope, name, revision string, edges ...graphhistory.Edge) graphhistory.Upsert {
	resource := upsert(scope, name, revision)
	resource.Edges, resource.EdgeOrigins = edges, []string{kitOrigin}
	return resource
}

// declaredBy says which origins a resource declares its relationships from: the edges of those origins that it does not hold close.
func declaredBy(resource graphhistory.Upsert, origins ...string) graphhistory.Upsert {
	resource.EdgeOrigins = origins
	return resource
}

// incarnate gives a resource the identifier of the object behind its name.
func incarnate(resource graphhistory.Upsert, incarnation string) graphhistory.Upsert {
	resource.Incarnation = incarnation
	return resource
}

// list gives the exhaustive listing of a population: the resources it names, and no other, which a population that was listed before
// loses.
func (k *kit) list(population graphhistory.Population, upserts ...graphhistory.Upsert) {
	k.t.Helper()
	k.must("BeginSnapshot", k.b.BeginSnapshot(population))
	k.must("SnapshotPart", k.b.SnapshotPart(population, upserts))
	k.must("EndSnapshot", k.b.EndSnapshot(population, true))
}

// give records changes of a population: resources that appeared or changed, and resources that went.
func (k *kit) give(population graphhistory.Population, upserts []graphhistory.Upsert, removes ...graphhistory.Remove) {
	k.t.Helper()
	k.must("Update", k.b.Update(population, upserts, removes))
}

// remove is the removal of a resource.
func remove(scope, name string) graphhistory.Remove {
	return graphhistory.Remove{Scope: scope, Name: name, Incarnation: "", EventTime: ""}
}

// settle makes what was given part of the history: time passes so that the next change is stamped apart, and every frame is committed.
func (k *kit) settle() {
	k.t.Helper()
	k.flush()
	k.pass()
}

func (k *kit) neighbourhood(allow []graphhistory.Population, root graphhistory.Ref, up, down int, relationships ...string) graphhistory.NeighbourhoodResult {
	k.t.Helper()
	return k.neighbourhoodAt(allow, root, "", up, down, relationships...)
}

func (k *kit) neighbourhoodAt(
	allow []graphhistory.Population, root graphhistory.Ref, at graphhistory.Instant, up, down int, relationships ...string,
) graphhistory.NeighbourhoodResult {
	k.t.Helper()
	result, err := k.b.Neighbourhood(k.ctx, graphhistory.NeighbourhoodQuery{
		Root: root, At: at, Up: up, Down: down, Relationships: relationships, Links: false, MaxNodes: 0, Allow: allow,
	})
	k.must("Neighbourhood", err)
	return result
}

// reached returns the distance from the root of every resource of a neighbourhood, by name: negative for those that are up, positive for
// those that are down. The sentences name their resources apart, so a name is enough to tell them.
func reached(result graphhistory.NeighbourhoodResult) map[string]int {
	depths := make(map[string]int, len(result.Nodes))
	for _, node := range result.Nodes {
		depths[node.Ref.Name] = node.Depth
	}
	return depths
}

// wantReached says what a neighbourhood must hold: the resources by name, each at its distance, and the root first.
func wantReached(t T, what string, result graphhistory.NeighbourhoodResult, want map[string]int) {
	t.Helper()
	if got := reached(result); !maps.Equal(got, want) {
		t.Errorf("%s: the neighbourhood holds %v, and not %v", what, got, want)
	}
	if len(result.Nodes) > 0 && result.Nodes[0].Depth != 0 {
		t.Errorf("%s: the root is not the first node: %v", what, result.Nodes[0])
	}
	checkLinks(t, what, result)
}

// checkLinks says that every link of a neighbourhood has both of its ends among its nodes.
func checkLinks(t T, what string, result graphhistory.NeighbourhoodResult) {
	t.Helper()
	nodes := make(map[graphhistory.Ref]struct{}, len(result.Nodes))
	for _, node := range result.Nodes {
		nodes[node.Ref] = struct{}{}
	}
	for _, link := range result.Links {
		_, source := nodes[link.Source]
		_, target := nodes[link.Target]
		if !source || !target {
			t.Errorf("%s: a link names a resource that the neighbourhood does not hold: %v", what, link)
		}
	}
}

// changeNames lists what a page of changes holds, one text for each entry, so that two pages can be compared as lists.
func changeNames(result graphhistory.ChangesResult) []string {
	names := make([]string, 0, len(result.Nodes)+len(result.Links))
	for _, change := range result.Nodes {
		names = append(names, fmt.Sprintf("node %s %s %s/%s %s", change.Kind, change.At, change.Ref.Type, change.Ref.Name, change.Incarnation))
	}
	for _, change := range result.Links {
		names = append(names, fmt.Sprintf("link %s %s %s/%s -%s-> %s/%s %s", change.Kind, change.At, change.Link.Source.Type, change.Link.Source.Name,
			change.Link.Relationship, change.Link.Target.Type, change.Link.Target.Name, change.Link.Sense))
	}
	return names
}

func (k *kit) changes(allow []graphhistory.Population, root graphhistory.Ref, up, down int, from, to graphhistory.Instant, limit int, cursor string) graphhistory.ChangesResult {
	k.t.Helper()
	result, err := k.b.Changes(k.ctx, graphhistory.ChangesQuery{
		Root: root, Up: up, Down: down, Relationships: nil, Links: false, From: from, To: to, Limit: limit, Cursor: cursor, Allow: allow,
	})
	k.must("Changes", err)
	return result
}

// everyChange follows the cursor of a read of changes to its end, with the page size given, and returns the pages.
func (k *kit) everyChange(allow []graphhistory.Population, root graphhistory.Ref, up, down int, from, to graphhistory.Instant, limit int) []graphhistory.ChangesResult {
	k.t.Helper()
	var pages []graphhistory.ChangesResult
	cursor := ""
	for range attempts {
		page := k.changes(allow, root, up, down, from, to, limit, cursor)
		pages = append(pages, page)
		if page.Next == "" {
			return pages
		}
		cursor = page.Next
	}
	k.t.Fatalf("a read of changes did not end in %d pages", attempts)
	return pages
}

func (k *kit) find(allow []graphhistory.Population, query graphhistory.FindQuery) graphhistory.FindResult {
	k.t.Helper()
	query.Environment, query.Allow = k.env, allow
	result, err := k.b.Find(k.ctx, query)
	k.must("Find", err)
	return result
}

// noKey is the key of a find that names none.
func noKey() graphhistory.Key { return graphhistory.Key{Kind: "", Value: "", Relationship: ""} }

// find is a query of a find of one type of the environment of the kit.
func findOf(typ, prefix string) graphhistory.FindQuery {
	return graphhistory.FindQuery{
		Environment: "", Type: typ, Scope: "", Prefix: prefix, Name: "", Labels: nil, Key: graphhistory.Key{Kind: "", Value: "", Relationship: ""}, At: "", Limit: 0,
		Cursor: "", Allow: nil,
		IncludeRemoved: false,
	}
}

// matchNames lists the resources of a find as scope and name, in the order the find gave them.
func matchNames(matches []graphhistory.Match) []string {
	names := make([]string, len(matches))
	for i, match := range matches {
		names[i] = match.Ref.Scope + "|" + match.Ref.Name
	}
	return names
}

// wantList says that two lists are the same, in the same order.
func wantList(t T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %q, want %q", what, got, want)
	}
}

// scope is the scope key of a namespace.
func scopeOf(namespace string) string {
	return graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: namespace}})
}

// statement runs a statement over the list, which is all that says which environment it reads.
func (k *kit) statement(allow []graphhistory.Population, text string, maxRows int) (graphhistory.StatementResult, error) {
	k.t.Helper()
	return k.b.Statement(k.ctx, graphhistory.StatementQuery{Text: text, Params: nil, At: "", Links: false, Explain: false, MaxRows: maxRows, Allow: allow})
}

// stamped is the instants of a node or of a relationship of the envelope of a statement, and the gaps that qualify them: the gap of an instant
// is the start of the one it fell in, and is absent for an instant that the history saw as it happened.
type stamped struct {
	ValidFrom    string `json:"valid_from"`
	ValidTo      string `json:"valid_to"`
	ValidFromGap string `json:"valid_from_gap"`
	ValidToGap   string `json:"valid_to_gap"`
}

// document is the part of the envelope of a statement that the sentences read.
type document struct {
	Columns []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"columns"`
	Rows  [][]map[string]json.RawMessage `json:"rows"`
	Graph struct {
		Nodes []struct {
			Ref    map[string]string `json:"ref"`
			Labels map[string]string `json:"labels"`
			stamped
		} `json:"nodes"`
		Edges []struct {
			Type    string            `json:"type"`
			Inverse bool              `json:"inverse"`
			Sense   string            `json:"sense"`
			Via     *documentVia      `json:"via"`
			SrcRef  map[string]string `json:"src_ref"`
			DstRef  map[string]string `json:"dst_ref"`
			stamped
			documentAttributes
		} `json:"edges"`
	} `json:"graph"`
	Meta struct {
		Complete        bool                `json:"complete"`
		Partial         bool                `json:"partial"`
		Truncated       []string            `json:"truncated"`
		Unobserved      []map[string]string `json:"unobserved"`
		UnobservedTotal int                 `json:"unobserved_total"`
	} `json:"meta"`
}

// documentVia is what the envelope of a statement says joined the ends of a relationship that keys made.
type documentVia struct {
	Kind     string       `json:"kind"`
	Value    string       `json:"value"`
	Rule     string       `json:"rule"`
	Strength string       `json:"strength"`
	With     *documentKey `json:"with"`
}

// documentKey is the second key that the envelope of a statement says a relationship that a pair of keys made rests on.
type documentKey struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// node returns the instants of the node of the graph that a name names, and whether the graph holds one.
func (d document) node(name string) (stamped, bool) {
	for _, node := range d.Graph.Nodes {
		if node.Ref["name"] == name {
			return node.stamped, true
		}
	}
	return stamped{ValidFrom: "", ValidTo: "", ValidFromGap: "", ValidToGap: ""}, false
}

// read returns the envelope of an answer to a statement, as far as the sentences read it.
func (k *kit) read(result graphhistory.StatementResult) document {
	k.t.Helper()
	var doc document
	k.must("read the envelope", json.Unmarshal(result.Envelope, &doc))
	return doc
}

// column returns the text of the cells of one column of the rows of a statement.
func (d document) column(position int) []string {
	cells := make([]string, 0, len(d.Rows))
	for _, row := range d.Rows {
		var text string
		if err := json.Unmarshal(row[position]["string"], &text); err == nil {
			cells = append(cells, text)
		}
	}
	return cells
}

// trace reports whether the text of an answer holds the marker of what lies outside the list of the call, which an answer may not hold. The answer is
// read as the JSON it encodes to, so that a marker that the encoding spells with escapes is found as the text it is, in a string or in the name of a member.
func trace(answer any) bool {
	encoded, err := json.Marshal(answer)
	if err != nil {
		return true
	}
	var decoded any
	if err = json.Unmarshal(encoded, &decoded); err != nil {
		return true
	}
	return marked(decoded)
}

// marked reports whether a value that was decoded from JSON holds the marker in a string, or in the name of a member of an object.
func marked(value any) bool {
	switch decoded := value.(type) {
	case string:
		return strings.Contains(decoded, leak)
	case []any:
		return slices.ContainsFunc(decoded, marked)
	case map[string]any:
		for name, member := range decoded {
			if strings.Contains(name, leak) || marked(member) {
				return true
			}
		}
	}
	return false
}

// notFound reports whether an error says that a resource, a type or an environment is not recorded or may not be read.
func notFound(err error) bool { return errors.Is(err, graphhistory.ErrNotFound) }

// numbered names the resources of a world: a prefix and a number.
func numbered(prefix string, n int) string { return prefix + "-" + strconv.Itoa(n) }
