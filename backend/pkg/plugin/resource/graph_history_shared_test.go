package resource

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// sharedHistory is a history that every connection to one environment shares: it keeps what the ingest of any of them writes, and
// answers every read from the populations of the allow list alone, as the seam says an implementation does. It writes down the
// allow list each read came with and how many reads reached it, so that a test says what the host asked and what it was
// answered. The frames are held to the bounds of the seam by the sink it keeps them in.
type sharedHistory struct {
	graphhistory.Backend
	sink   *ingestSink
	mu     sync.Mutex
	nodes  map[graphhistory.Ref]graphhistory.Upsert
	links  []sharedLink
	allows map[string][][]graphhistory.Population
	reads  int
	// gates hold the snapshots of a type until the test that set them lets them through.
	gates map[string]chan struct{}
	// lax makes the history answer what it holds whatever the allow list says, as an implementation that did not honour it would:
	// a refusal that follows is the host's.
	lax bool
}

// sharedLink is a relationship of the history, as the resource that holds it recorded it.
type sharedLink struct {
	holder, target graphhistory.Ref
	relationship   string
	sense          graphhistory.Sense
	label          string
}

func newSharedHistory() *sharedHistory {
	return &sharedHistory{
		Backend: graphhistory.NewUnavailable(graphhistory.ReasonFile), sink: newIngestSink(),
		nodes: make(map[graphhistory.Ref]graphhistory.Upsert), allows: make(map[string][][]graphhistory.Population), gates: make(map[string]chan struct{}),
	}
}

func (h *sharedHistory) EnsureEnvironment(ctx context.Context, spec graphhistory.EnvironmentSpec) (graphhistory.Environment, error) {
	return h.sink.EnsureEnvironment(ctx, spec)
}

func (h *sharedHistory) SetCap(ctx context.Context, request graphhistory.CapRequest) error {
	return h.sink.SetCap(ctx, request)
}

// hold makes the snapshots of a type wait until the function it returns is called: a listing that began is then not taken by the history.
func (h *sharedHistory) hold(typ string) func() {
	gate := make(chan struct{})
	h.mu.Lock()
	h.gates[typ] = gate
	h.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.gates, typ)
			h.mu.Unlock()
			close(gate)
		})
	}
}

func (h *sharedHistory) BeginSnapshot(population graphhistory.Population) error {
	h.mu.Lock()
	gate := h.gates[population.Type]
	h.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return h.sink.BeginSnapshot(population)
}

func (h *sharedHistory) SnapshotPart(population graphhistory.Population, upserts []graphhistory.Upsert) error {
	h.keep(population, upserts, nil)
	return h.sink.SnapshotPart(population, upserts)
}

func (h *sharedHistory) EndSnapshot(population graphhistory.Population, complete bool) error {
	return h.sink.EndSnapshot(population, complete)
}

func (h *sharedHistory) Update(population graphhistory.Population, upserts []graphhistory.Upsert, removes []graphhistory.Remove) error {
	h.keep(population, upserts, removes)
	return h.sink.Update(population, upserts, removes)
}

func (h *sharedHistory) Reset(population graphhistory.Population, reason graphhistory.ResetReason) error {
	return h.sink.Reset(population, reason)
}

func (h *sharedHistory) SetEventHandler(handler func(graphhistory.Event)) {
	h.sink.SetEventHandler(handler)
}
func (h *sharedHistory) Flush(context.Context) error  { return nil }
func (h *sharedHistory) Resume(context.Context) error { return nil }
func (h *sharedHistory) Close(context.Context) error  { return nil }

// keep records what a frame says: each resource with its content and the relationships it holds, and the ones that went.
func (h *sharedHistory) keep(population graphhistory.Population, upserts []graphhistory.Upsert, removes []graphhistory.Remove) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, upsert := range upserts {
		holder := graphhistory.Ref{Environment: population.Environment, Type: population.Type, Scope: upsert.Scope, Name: upsert.Name}
		h.nodes[holder] = upsert
		h.links = slices.DeleteFunc(h.links, func(link sharedLink) bool { return link.holder == holder })
		for _, edge := range upsert.Edges {
			h.links = append(h.links, sharedLink{holder: holder, target: edge.Target, relationship: edge.Relationship, sense: edge.Sense, label: edge.Label})
		}
	}
	for _, remove := range removes {
		delete(h.nodes, graphhistory.Ref{Environment: population.Environment, Type: population.Type, Scope: remove.Scope, Name: remove.Name})
	}
}

// read says that a read reached the history with an allow list, and returns whether the list holds a resource.
func (h *sharedHistory) read(operation string, allow []graphhistory.Population) func(graphhistory.Ref) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reads++
	h.allows[operation] = append(h.allows[operation], slices.Clone(allow))
	return func(ref graphhistory.Ref) bool {
		return h.lax || slices.ContainsFunc(allow, func(population graphhistory.Population) bool { return population.Covers(ref) })
	}
}

// readCount is how many reads reached the history.
func (h *sharedHistory) readCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reads
}

// allowOf is the allow list the last read of an operation came with.
func (h *sharedHistory) allowOf(operation string) []graphhistory.Population {
	h.mu.Lock()
	defer h.mu.Unlock()
	asked := h.allows[operation]
	if len(asked) == 0 {
		return nil
	}
	return asked[len(asked)-1]
}

// refs lists the resources the history holds that the list holds, in order.
func (h *sharedHistory) refs(held func(graphhistory.Ref) bool) []graphhistory.Ref {
	h.mu.Lock()
	defer h.mu.Unlock()
	var refs []graphhistory.Ref
	for ref := range h.nodes {
		if held(ref) {
			refs = append(refs, ref)
		}
	}
	slices.SortFunc(refs, func(a, b graphhistory.Ref) int {
		return strings.Compare(a.Type+"\x00"+a.Scope+"\x00"+a.Name, b.Type+"\x00"+b.Scope+"\x00"+b.Name)
	})
	return refs
}

// around lists the relationships of a resource whose two ends the list holds.
func (h *sharedHistory) around(root graphhistory.Ref, held func(graphhistory.Ref) bool) []sharedLink {
	h.mu.Lock()
	defer h.mu.Unlock()
	var around []sharedLink
	for _, link := range h.links {
		if (link.holder == root || link.target == root) && held(link.holder) && held(link.target) {
			around = append(around, link)
		}
	}
	return around
}

func (h *sharedHistory) upsertOf(ref graphhistory.Ref) (graphhistory.Upsert, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	upsert, found := h.nodes[ref]
	return upsert, found
}

func (h *sharedHistory) Info(context.Context) (graphhistory.Info, error) {
	return graphhistory.Info{
		Available: true, Version: "shared", Usage: graphhistory.Usage{UsedBytes: 4096, HistoryStart: "1700000000000000"},
		Horizons: []graphhistory.Horizon{{Environment: "env-1", HistoryStart: "1700000000000000"}}, Settings: []graphhistory.Setting{},
	}, nil
}

func (h *sharedHistory) Find(_ context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error) {
	held := h.read("find", query.Allow)
	if !h.lax && !findable(query) {
		return graphhistory.FindResult{}, graphhistory.ErrNotFound
	}
	var matches []graphhistory.Match
	for _, ref := range h.refs(held) {
		if ref.Environment == query.Environment && ref.Type == query.Type && (query.Scope == "" || ref.Scope == query.Scope) && strings.HasPrefix(ref.Name, query.Prefix) {
			matches = append(matches, graphhistory.Match{Ref: ref, State: graphhistory.NodeLive})
		}
	}
	return graphhistory.FindResult{Matches: matches}, nil
}

// findable says whether the allow list admits what a find names: the scope it names, or some scope of the type when it names none.
func findable(query graphhistory.FindQuery) bool {
	if query.Scope != "" {
		return graphhistory.Unit{Type: query.Type, Scope: query.Scope}.Within(query.Environment, query.Allow)
	}
	return slices.ContainsFunc(query.Allow, func(population graphhistory.Population) bool {
		return population.Environment == query.Environment && population.Type == query.Type
	})
}

func (h *sharedHistory) History(_ context.Context, query graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
	held := h.read("history", query.Allow)
	upsert, found := h.upsertOf(query.Node)
	if !found || !held(query.Node) {
		return graphhistory.HistoryResult{}, graphhistory.ErrNotFound
	}
	return graphhistory.HistoryResult{Versions: []graphhistory.Version{{From: "1700000000000001", Incarnation: upsert.Incarnation, Labels: upsert.Labels, Attributes: upsert.Attributes}}}, nil
}

// ActionRuns answers a page of no runs for a resource the history holds, as it does for the populations of the allow list.
func (h *sharedHistory) ActionRuns(_ context.Context, query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
	held := h.read("action runs", query.Allow)
	if _, found := h.upsertOf(query.Node); !found || !held(query.Node) {
		return graphhistory.ActionRunsResult{}, graphhistory.ErrNotFound
	}
	return graphhistory.ActionRunsResult{}, nil
}

func (h *sharedHistory) Neighbourhood(_ context.Context, query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	held := h.read("neighbourhood", query.Allow)
	root, found := h.upsertOf(query.Root)
	if !found || !held(query.Root) {
		return graphhistory.NeighbourhoodResult{}, graphhistory.ErrNotFound
	}
	result := graphhistory.NeighbourhoodResult{Nodes: []graphhistory.Node{{Ref: query.Root, Depth: 0, State: graphhistory.NodeLive, Incarnation: root.Incarnation}}}
	for _, link := range h.around(query.Root, held) {
		far, depth := link.target, 1
		if link.target == query.Root {
			far, depth = link.holder, -1
		}
		upsert, exists := h.upsertOf(far)
		if !exists {
			continue
		}
		result.Nodes = append(result.Nodes, graphhistory.Node{Ref: far, Depth: depth, State: graphhistory.NodeLive, Incarnation: upsert.Incarnation})
		result.Links = append(result.Links, graphhistory.Link{Source: link.holder, Target: link.target, Relationship: link.relationship, Sense: link.sense, Label: link.label, From: "1700000000000001"})
	}
	return result, nil
}

func (h *sharedHistory) Changes(_ context.Context, query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	held := h.read("changes", query.Allow)
	if _, found := h.upsertOf(query.Root); !found || !held(query.Root) {
		return graphhistory.ChangesResult{}, graphhistory.ErrNotFound
	}
	result := graphhistory.ChangesResult{Nodes: []graphhistory.NodeChange{{Kind: graphhistory.ChangeAdded, At: "1700000000000001", Ref: query.Root}}}
	for _, link := range h.around(query.Root, held) {
		far := link.target
		if link.target == query.Root {
			far = link.holder
		}
		result.Nodes = append(result.Nodes, graphhistory.NodeChange{Kind: graphhistory.ChangeAdded, At: "1700000000000001", Ref: far})
		result.Links = append(result.Links, graphhistory.LinkChange{
			Kind: graphhistory.ChangeAdded, At: "1700000000000001",
			Link: graphhistory.Link{Source: link.holder, Target: link.target, Relationship: link.relationship, Sense: link.sense, Label: link.label, From: "1700000000000001"},
		})
	}
	return result, nil
}

// PopulationChanges answers a window with no change, and says what the history is complete up to.
func (h *sharedHistory) PopulationChanges(_ context.Context, query graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
	h.read("population changes", query.Allow)
	return graphhistory.ChangesResult{Settled: "1700000000000009"}, nil
}

// PopulationActionRuns answers a window with no run: the runs that a read of changes merges in.
func (h *sharedHistory) PopulationActionRuns(_ context.Context, query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
	h.read("population action runs", query.Allow)
	return graphhistory.PopulationActionRunsResult{Settled: "1700000000000009"}, nil
}

func (h *sharedHistory) Coverage(_ context.Context, query graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
	held := h.read("coverage", query.Allow)
	var populations []graphhistory.Population
	if len(query.Units) > 0 {
		for _, unit := range query.Units {
			if !unit.Within(query.Environment, query.Allow) {
				return graphhistory.CoverageResult{}, graphhistory.ErrNotFound
			}
			populations = append(populations, graphhistory.Population{Environment: query.Environment, Type: unit.Type, Scope: unit.Scope})
		}
	} else {
		populations = slices.Clone(query.Allow)
	}
	var result graphhistory.CoverageResult
	for _, population := range populations {
		if len(h.refs(func(ref graphhistory.Ref) bool { return held(ref) && population.Covers(ref) })) > 0 {
			result.Populations = append(result.Populations, graphhistory.PopulationCoverage{Population: population, FirstObserved: "1700000000000001", ObservedSince: "1700000000000001"})
		}
	}
	return result, nil
}

// Statement plans a page that fits every caller's budget. Only a run reads the resources in reach, one row each.
func (h *sharedHistory) Statement(_ context.Context, query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	held := h.read("statement", query.Allow)
	limit := graphquery.GuestStatementRows
	if query.MaxRows > 0 {
		limit = min(limit, query.MaxRows)
	}
	var refs []graphhistory.Ref
	if !query.Explain {
		refs = h.refs(held)
		refs = refs[:min(len(refs), limit)]
	}
	rows := make([][]map[string]string, 0, len(refs))
	nodes := make([]map[string]any, 0, len(refs))
	for _, ref := range refs {
		upsert, _ := h.upsertOf(ref)
		rows = append(rows, []map[string]string{{"string": ref.Type + "/" + ref.Name}})
		nodes = append(nodes, map[string]any{"ref": map[string]string{"env": string(ref.Environment), "kind": ref.Type, "scope": ref.Scope, "name": ref.Name}, "labels": upsert.Labels})
	}
	envelope, err := json.Marshal(map[string]any{
		"version": graphhistory.StatementEnvelopeVersion, "columns": []map[string]string{{"name": "n", "type": graphhistory.ColumnString}}, "rows": rows,
		"graph": map[string]any{"nodes": nodes, "edges": []any{}}, "meta": map[string]any{"complete": true},
	})
	return graphhistory.StatementResult{
		EnvelopeVersion: graphhistory.StatementEnvelopeVersion, Envelope: envelope, Cost: graphhistory.StatementCost{Rounds: 1, Operations: 1, Anchors: 1, Rows: limit},
	}, err
}

func (h *sharedHistory) Catalog(_ context.Context, query graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
	held := h.read("catalog", query.Allow)
	types, keys := make(map[string]int), make(map[string]int)
	for _, ref := range h.refs(held) {
		types[ref.Type]++
		upsert, _ := h.upsertOf(ref)
		for key := range upsert.Labels {
			keys[key]++
		}
	}
	var result graphhistory.CatalogResult
	for _, name := range slices.Sorted(maps.Keys(types)) {
		result.Types = append(result.Types, graphhistory.CatalogEntry{Name: name, Count: types[name]})
	}
	for _, name := range slices.Sorted(maps.Keys(keys)) {
		result.LabelKeys = append(result.LabelKeys, graphhistory.CatalogEntry{Name: name, Count: keys[name]})
	}
	return result, nil
}
