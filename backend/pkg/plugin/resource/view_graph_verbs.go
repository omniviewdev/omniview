package resource

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"hash"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The verbs of the graph arm. A graph binding names a verb of the hub and the hub's own request value for it, and the arm serves it as one row of this table: what the request names
// (which the host admits for the reader before it is read), what the hub is asked to follow for it, how it is read, and how it is told:
//
//	verb           hub call        follows                                                                         told
//	neighbourhood  Neighbourhood   the neighbourhood of the root and the connections its links reach, and the        the whole answer, again when it changes
//	                               record of its connection; all of its connection when it follows weak links
//	find           Find            the connection, narrowed to the type, and its record                             the whole answer, again when it changes
//	coverage       Coverage        the connection, narrowed to the types it names, and its record                  the whole answer, again when it changes
//	info           Info            the record of the connection, which is whether it records                        the whole answer, again when it changes
//	path           Path            the connection and its record                                                    the whole answer, again when it changes
//	explain        Explain         the connection and its record                                                    the whole answer, again when it changes
//	diff           Diff            the connection and its record                                                    the whole answer, again when it changes
//	changes        Changes         the named connections, or the root's neighbourhood and the connections it reaches  the first page, then each delta of the watch
//	history        History         the root alone                                                                   the first page, then each delta of the watch
//
// A read of the instant that the request names (an `at`, or the `to` of a window) is of what is already recorded and no later change can alter it: it is read once, and followed by nothing.
// The changes of a read that follows the weak links are told as an answer, read again, and not as deltas, because the watch of the hub follows the strong links alone. A read that G4 or
// G5b adds to the hub is one row more. A verb that is not here is refused as unsupported, with the field named. The runs of an action are not here: a view carries no detail of an action
// run (see [graphquery.DetailFull]).

// graphVerb is one row of the table.
type graphVerb struct {
	// operation is the operation of the hub's read, which the host admits and records the upstream's reads under.
	operation string
	// decode reads the request of the binding as the hub defines it, and refuses what the hub cannot hold the read to.
	decode func(viewdata.GraphBinding) (graphRead, error)
}

// graphRead is one read of the hub that a binding names, decoded.
type graphRead interface {
	// targets are what the request names. It names at least one: a read that names no connection names the empty target, as a watch of the state of every history does.
	targets() []graphquery.Target
	// validate refuses a request whose targets are not the kind the read is about, before the host is asked anything of them, as the service that reads the graph does.
	validate() error
	// feed says that the read is told as a feed: the first page, and then each delta of the watch, in order. The others are told as an answer that is read again when the hub says that
	// what it depends on changed.
	feed() bool
	// fixed says that the request names the instant it reads as of, so that nothing recorded later can change the answer: it is read once, and no watch follows it.
	fixed() bool
	// follow is what the hub is asked to tell the arm of. extra are the connections that the links of the last answer reach, which a read that follows links names after its own.
	follow(extra []graphquery.WatchConnection) graphquery.WatchRequest
	// smaller is the same read with the page the hub gives half as large, and false for a read that has none to give: an answer that is too large for a window is read again smaller, and the hub
	// says in its own truncation that it was cut.
	smaller() (graphRead, bool)
	// read makes the read for the principal, with as much as detail allows it to tell.
	read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, detail graphquery.Detail) (graphAnswer, error)
}

// graphAnswer is what one read gave: the answer as the hub writes it, and what the arm reads of it.
type graphAnswer struct {
	// value is the hub's answer as a window is told it: without the cursor of its next page, which is the hub's and sealed for the holder that read it.
	value any
	// identity is the answer as the arm compares it with the last: without that cursor, and without the instant the hub settled it at, which moves with every commit of the history and
	// says no more than how recently the answer was confirmed. That is the state's asOf (see [viewdata.StateOfGraph]), and no part of what the answer says.
	identity any
	// observed is what the answer says of how far to trust it, in the words of [viewdata.StateOfGraph]: its coverage, its truncation, the instant it settled at, and whether it says the history
	// cannot be served.
	observed viewdata.GraphObservation
	// linked are the connections that the links of the answer reach, which the watch of the read names too.
	linked []graphquery.WatchConnection
	// far is independent of the watch limit. A fixed or unwatched answer still discloses every connection it names.
	far graphDisclosures
	// notice is the change an all-connections info counts, subject to a final check at hand-off.
	notice *graphStateNotice
	// badges names just the positive projections to recheck before handing the encoded answer to a window.
	badges []graphBadgeGrant
	// roots are the resources that the reader was admitted to and the answer is about, each held to its permission again before the answer is handed over.
	roots []graphquery.Target
}

// graphVerbOf is the row of the verb, and false for a verb that the arm does not serve.
// Find, path, explain and diff must record far resources and coverage for readmission and watch the linked connections before they can follow links.
func graphVerbOf(read string) (graphVerb, bool) {
	switch read {
	case "neighbourhood":
		return graphVerb{operation: graphquery.OperationNeighbourhood, decode: func(b viewdata.GraphBinding) (graphRead, error) {
			return decodeGraphRead(b, func(r graphquery.NeighbourhoodRequest) (graphRead, error) {
				return neighbourhoodRead{request: r, unwatched: false, page: false}, nil
			})
		}}, true
	case "find":
		return graphVerb{operation: graphquery.OperationFind, decode: func(b viewdata.GraphBinding) (graphRead, error) {
			return decodeGraphRead(b, func(r graphquery.FindRequest) (graphRead, error) {
				r.Links = graphquery.LinksOff
				return findRead{request: r}, nil
			})
		}}, true
	case "linked":
		return graphVerb{operation: graphquery.OperationLinked, decode: func(b viewdata.GraphBinding) (graphRead, error) {
			return decodeGraphRead(b, func(r graphquery.LinkedRequest) (graphRead, error) { return linkedRead{request: r}, nil })
		}}, true
	case "coverage":
		return graphVerb{operation: graphquery.OperationCoverage, decode: func(b viewdata.GraphBinding) (graphRead, error) {
			return decodeGraphRead(b, func(r graphquery.CoverageRequest) (graphRead, error) { return coverageRead{request: r}, nil })
		}}, true
	case "info":
		return graphVerb{operation: graphquery.OperationInfo, decode: func(b viewdata.GraphBinding) (graphRead, error) {
			return decodeGraphRead(b, func(r graphquery.InfoRequest) (graphRead, error) { return infoRead{request: r, page: false}, nil })
		}}, true
	case "path":
		return graphVerb{operation: graphquery.OperationPath, decode: func(b viewdata.GraphBinding) (graphRead, error) {
			return decodeGraphRead(b, func(r graphquery.PathRequest) (graphRead, error) {
				if err := cmp.Or(refuseIncarnation("request.from", r.From), refuseIncarnation("request.to", r.To)); err != nil {
					return nil, err
				}
				r.Links = graphquery.LinksOff
				return pathRead{request: r}, nil
			})
		}}, true
	case "explain":
		return graphVerb{operation: graphquery.OperationExplain, decode: func(b viewdata.GraphBinding) (graphRead, error) {
			return decodeGraphRead(b, func(r graphquery.ExplainRequest) (graphRead, error) {
				if err := cmp.Or(refuseIncarnation("request.from", r.From), refuseIncarnation("request.to", r.To)); err != nil {
					return nil, err
				}
				r.Links = graphquery.LinksOff
				return explainRead{request: r}, nil
			})
		}}, true
	case "diff":
		return graphVerb{operation: graphquery.OperationDiff, decode: func(b viewdata.GraphBinding) (graphRead, error) {
			return decodeGraphRead(b, func(r graphquery.DiffRequest) (graphRead, error) {
				if err := refuseIncarnation("request.target", r.Target); err != nil {
					return nil, err
				}
				r.Links = graphquery.LinksOff
				return diffRead{request: r}, nil
			})
		}}, true
	case "changes":
		return graphVerb{operation: graphquery.OperationChanges, decode: func(b viewdata.GraphBinding) (graphRead, error) {
			return decodeGraphRead(b, func(r graphquery.ChangesRequest) (graphRead, error) { return changesRead{request: r}, nil })
		}}, true
	case "history":
		return graphVerb{operation: graphquery.OperationHistory, decode: func(b viewdata.GraphBinding) (graphRead, error) {
			return decodeGraphRead(b, func(r graphquery.HistoryRequest) (graphRead, error) { return historyRead{request: r}, nil })
		}}, true
	}
	return graphVerb{operation: "", decode: nil}, false
}

// decodeGraphRead reads the request of the binding into the hub's request value, and makes the read of it. A request that is not the hub's is refused, naming the field.
func decodeGraphRead[T any](b viewdata.GraphBinding, build func(T) (graphRead, error)) (graphRead, error) {
	var request T
	if err := b.DecodeRequest(&request); err != nil {
		return nil, resourcev2.NewError("INVALID_REQUEST", "Binding field \"request\" is not the request that the hub defines for the read \""+b.Read+"\".")
	}
	read, err := build(request)
	if err != nil {
		return nil, err
	}
	if err = read.validate(); err != nil {
		return nil, err
	}
	return read, nil
}

// refuseIncarnation refuses a read that names an incarnation of a resource, when the hub does not hold the read to it: the answer would be about another object than the one the binding
// names. The hub holds a history, a neighbourhood and the changes around a resource to it, and the root of a watch.
func refuseIncarnation(field string, target graphquery.Target) error {
	if reference := target.Reference; reference != nil && reference.Incarnation != nil && *reference.Incarnation != "" {
		return resourcev2.NewError("UNSUPPORTED", "Binding field \""+field+"\" names an incarnation, which the hub does not hold this read to.")
	}
	return nil
}

// pagedAnswer is the answer of a read whose result carries a [graphquery.Page]: what a window is told of it holds no cursor of the hub's, and what the arm compares it by holds neither that
// nor the instant it settled at. What the page says of how far to trust it is kept for the state.
func pagedAnswer[T any](result T, page func(*T) *graphquery.Page) graphAnswer {
	var answer graphAnswer
	held := page(&result)
	answer.observed.Coverage, answer.observed.Truncation, answer.observed.Settled = held.Coverage, held.Truncation, held.Settled
	held.Next = ""
	answer.value = result
	held.Settled = ""
	answer.identity = result
	return answer
}

// pageHalving is what a page that was too large is divided by.
const pageHalving = 2

// halved is half of the page that a request asks for, which is its default when it asks for none, and false when there is no smaller page.
func halved(asked, byDefault int) (int, bool) {
	if asked <= 0 {
		asked = byDefault
	}
	smaller := asked / pageHalving
	return smaller, smaller >= 1
}

// watchRoot is the watch of the neighbourhood of one resource, and of the connections that its links reach, with the record of the root's connection when state says so.
func watchRoot(target graphquery.Target, up, down int, relationships []string, links bool, extra []graphquery.WatchConnection, state bool) graphquery.WatchRequest {
	var request graphquery.WatchRequest
	request.Notify = true
	request.Changes = &graphquery.WatchChanges{
		Connections: slices.Clone(extra),
		Root:        &graphquery.WatchRoot{Target: target, Up: up, Down: down, Relationships: slices.Clone(relationships), Links: links},
	}
	if state {
		request.State = &graphquery.WatchState{PluginID: target.PluginID, Connection: target.Route.Connection}
	}
	return request
}

// watchConnections is the watch of what a read of a connection depends on: the connection, narrowed to some of its types when it names a few, then the connections beyond it that the
// links of the answer reach, as many as one watch names in all; and the record of the connection when state says so. More types than a watch names are followed as the whole connection.
func watchConnections(plugin, connection string, types []string, extra []graphquery.WatchConnection, state bool) graphquery.WatchRequest {
	if len(types) >= graphquery.MaxWatchTargets {
		types = nil
	}
	room := graphquery.MaxWatchTargets - max(1, len(types))
	connections := make([]graphquery.WatchConnection, 0, 1+min(room, len(extra)))
	connections = append(connections, graphquery.WatchConnection{PluginID: plugin, Connection: connection, Types: slices.Clone(types), Scope: nil})
	connections = append(connections, extra[:min(room, len(extra))]...)
	var request graphquery.WatchRequest
	request.Notify = true
	request.Changes = &graphquery.WatchChanges{Connections: connections, Root: nil}
	if state {
		request.State = &graphquery.WatchState{PluginID: plugin, Connection: connection}
	}
	return request
}

// graphDisclosures holds the connections named beyond the root. A page may name a far node or run even when the edge joining it did not change.
type graphDisclosures map[access.Key]struct{}

func (d *graphDisclosures) note(root graphquery.Target, plugin, connection string) {
	if plugin == "" || connection == "" || plugin == root.PluginID && connection == root.Route.Connection {
		return
	}
	if *d == nil {
		*d = make(graphDisclosures)
	}
	(*d)[access.Key{Plugin: plugin, Connection: connection}] = struct{}{}
}

func (d *graphDisclosures) resource(root graphquery.Target, resource graphquery.Resource) {
	d.note(root, resource.PluginID, resource.Route.Connection)
}

func (d *graphDisclosures) changes(root graphquery.Target, nodes []graphquery.NodeChange, edges []graphquery.EdgeChange) {
	for i := range nodes {
		d.resource(root, nodes[i].Resource)
	}
	for i := range edges {
		d.resource(root, edges[i].Source)
		d.resource(root, edges[i].Target)
	}
}

func (d *graphDisclosures) run(root graphquery.Target, links []graphquery.RunLink) {
	for i := range links {
		d.resource(root, links[i].Resource)
	}
}

func (d *graphDisclosures) coverage(root graphquery.Target, coverage graphquery.Coverage) {
	for _, entry := range coverage.Indexing {
		d.note(root, entry.Plugin, entry.Connection)
	}
	for _, entry := range coverage.KeysLeft {
		d.note(root, entry.Plugin, entry.Connection)
	}
	for _, entry := range coverage.Left {
		d.note(root, entry.Plugin, entry.Connection)
	}
}

// graphReach names a connection by its plugin and its name.
type graphReach struct{ plugin, connection string }

// graphReaches are the connections, but the root's, that the keys of an answer reach, each with the least depth at which it was reached.
type graphReaches map[graphReach]int

// note records that a resource of the connection was reached at depth, unless it is of the root's connection or names none.
func (r graphReaches) note(root graphquery.Target, plugin, connection string, depth int) {
	if plugin == "" || connection == "" || plugin == root.PluginID && connection == root.Route.Connection {
		return
	}
	reached := graphReach{plugin: plugin, connection: connection}
	depth = max(depth, -depth)
	if held, ok := r[reached]; !ok || depth < held {
		r[reached] = depth
	}
}

// connections are the reached connections, the nearest to the root first and by name after, so that the same answer names the same connections in the same order and a bound that cuts
// keeps the nearest: at most one less than a watch names, which the root's own connection takes the place of.
func (r graphReaches) connections() []graphquery.WatchConnection {
	type reach struct {
		connection graphquery.WatchConnection
		depth      int
	}
	reaches := make([]reach, 0, len(r))
	for connection, depth := range r {
		reaches = append(reaches, reach{connection: graphquery.WatchConnection{PluginID: connection.plugin, Connection: connection.connection, Types: nil, Scope: nil}, depth: depth})
	}
	slices.SortFunc(reaches, func(a, b reach) int {
		return cmp.Or(cmp.Compare(a.depth, b.depth), cmp.Compare(a.connection.PluginID, b.connection.PluginID), cmp.Compare(a.connection.Connection, b.connection.Connection))
	})
	if room := graphquery.MaxWatchTargets - 1; len(reaches) > room {
		reaches = reaches[:room]
	}
	linked := make([]graphquery.WatchConnection, len(reaches))
	for i, held := range reaches {
		linked[i] = held.connection
	}
	return linked
}

// linkedConnections are the connections, other than the root's, that the links of a neighbourhood reach: the ends of its edges that keys made, each once. The arm names them in the watch of
// the read, as a window's own page once did. A stub stands for a resource that the reader may not read and names no connection.
func linkedConnections(result graphquery.Neighbourhood, root graphquery.Target) []graphquery.WatchConnection {
	reached := make(graphReaches)
	for i := range result.Edges {
		edge := &result.Edges[i]
		if edge.Origin != graphquery.OriginKeys {
			continue
		}
		for _, end := range [...]int{edge.Source, edge.Target} {
			if end < 0 || end >= len(result.Nodes) || result.Nodes[end].Stub != nil {
				continue
			}
			node := &result.Nodes[end]
			reached.note(root, node.Resource.PluginID, node.Resource.Route.Connection, node.Depth)
		}
	}
	return reached.connections()
}

// alsoFollowed adds a connection to those a watch names beside the root's, unless it is the root's or named already.
func alsoFollowed(linked []graphquery.WatchConnection, root graphquery.Target, key access.Key) []graphquery.WatchConnection {
	if key.Plugin == root.PluginID && key.Connection == root.Route.Connection || slices.ContainsFunc(linked, func(one graphquery.WatchConnection) bool {
		return one.PluginID == key.Plugin && one.Connection == key.Connection
	}) {
		return linked
	}
	return append(linked, graphquery.WatchConnection{PluginID: key.Plugin, Connection: key.Connection, Types: nil, Scope: nil})
}

// followsLinks says that a read crosses the links that keys make, which a watch of a root follows when they are the strong ones. A request that names no mode follows the strong links.
func followsLinks(mode graphquery.LinkMode) bool { return mode != graphquery.LinksOff }

// followsWeakLinks says that a read crosses the weak links as well, which no watch of a root follows: the connections that make them are watched whole.
func followsWeakLinks(mode graphquery.LinkMode) bool { return mode == graphquery.LinksAll }

// weakly says in the watch of a read that crosses the weak links that it does, so that the hub tells it of a change of the live index that only a weak rule joins.
func weakly(request graphquery.WatchRequest) graphquery.WatchRequest {
	request.Changes.Links = graphquery.LinksAll
	return request
}

type neighbourhoodRead struct {
	request   graphquery.NeighbourhoodRequest
	unwatched bool
	// page is set when a plugin's page asks: it is told no fact of an edge.
	page bool
}

func (r neighbourhoodRead) targets() []graphquery.Target {
	return []graphquery.Target{r.request.Target}
}

func (r neighbourhoodRead) feed() bool  { return false }
func (r neighbourhoodRead) fixed() bool { return r.request.At != "" }

func (r neighbourhoodRead) follow(extra []graphquery.WatchConnection) graphquery.WatchRequest {
	target := r.request.Target
	if !followsLinks(r.request.Links) {
		return watchRoot(target, r.request.Up, r.request.Down, r.request.Relationships, false, nil, true)
	}
	if followsWeakLinks(r.request.Links) {
		return weakly(watchConnections(target.PluginID, target.Route.Connection, nil, extra, true))
	}
	return watchRoot(target, r.request.Up, r.request.Down, r.request.Relationships, true, extra, true)
}

func (r neighbourhoodRead) smaller() (graphRead, bool) {
	nodes, ok := halved(r.request.MaxNodes, graphquery.MaxNeighbourhoodNodes)
	if !ok {
		return nil, false
	}
	r.request.MaxNodes = nodes
	return r, true
}

func (r neighbourhoodRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, detail graphquery.Detail) (graphAnswer, error) {
	var options []graphquery.Option
	if detail == graphquery.DetailFull {
		// The links to what the reader may not read are drawn for a person's own window only.
		options = append(options, graphquery.WithPerson(), graphquery.WithStubs())
	}
	result, err := q.hub.Neighbourhood(ctx, principal, r.request, options...)
	if err != nil {
		return graphAnswer{}, err
	}
	var badges []graphBadgeGrant
	if detail == graphquery.DetailFull && !r.fixed() && !r.unwatched && principal == principalOf(ctx) {
		q.projectFindings(ctx, &result, &badges)
	}
	if r.page {
		withoutEdgeFacts(result.Edges)
	}
	answer := neighbourhoodAnswer(result)
	answer.badges = badges
	if followsLinks(r.request.Links) {
		answer.linked = linkedConnections(result, r.request.Target)
		// A connection whose keys are being listed may come to hold the far end of a link: it is followed after the ones the answer reaches.
		for _, entry := range result.Coverage.Indexing {
			answer.linked = alsoFollowed(answer.linked, r.request.Target, access.Key{Plugin: entry.Plugin, Connection: entry.Connection})
		}
		for i := range result.Nodes {
			if node := &result.Nodes[i]; node.Stub == nil {
				answer.far.resource(r.request.Target, node.Resource)
			}
		}
		answer.far.coverage(r.request.Target, result.Coverage)
	}
	return answer, nil
}

func neighbourhoodAnswer(result graphquery.Neighbourhood) graphAnswer {
	return pagedAnswer(result, func(n *graphquery.Neighbourhood) *graphquery.Page { return &n.Page })
}

// linkedRead is what the resources of a list are linked to: the roots are admitted one by one with each read, as the service admits them (see [GraphQueryService.Linked]), and one that is refused is
// answered as not found, in its place.
type linkedRead struct{ request graphquery.LinkedRequest }

func (r linkedRead) targets() []graphquery.Target { return []graphquery.Target{r.request.Target} }

func (r linkedRead) feed() bool  { return false }
func (r linkedRead) fixed() bool { return r.request.At != "" }

// follow watches what the answer depends on, and no more: of the list's connection the types of its rows and the ones asked about, of every other the ones asked about. It follows nothing of what the host says of the history of the
// connection, which is said again with every commit of any type of it (its size, its start): a connection that comes or goes, or is no longer recorded, is another reach, which the watch of the data tells.
func (r linkedRead) follow(extra []graphquery.WatchConnection) graphquery.WatchRequest {
	own := slices.Clone(r.request.Types)
	for i := range r.request.Roots {
		own = append(own, r.request.Roots[i].Address.Type)
	}
	slices.Sort(own)
	own = slices.Compact(own)
	// More types than a watch names are followed as the whole connection.
	if len(own) > graphquery.MaxWatchTargets {
		own = nil
	}
	request := watchConnections(r.request.Target.PluginID, r.request.Target.Route.Connection, own, nil, false)
	// Each type of each connection counts against what one watch names. The connections that are left over past [graphquery.MaxWatchTargets] are not followed: a change in one of them is read with the next read that something else
	// brings.
	room := graphquery.MaxWatchTargets - max(1, len(own))
	each := max(1, len(r.request.Types))
	for _, one := range extra {
		if room < each {
			break
		}
		room -= each
		one.Types = slices.Clone(r.request.Types)
		request.Changes.Connections = append(request.Changes.Connections, one)
	}
	if followsWeakLinks(r.request.Links) {
		return weakly(request)
	}
	return request
}

func (r linkedRead) smaller() (graphRead, bool) { return nil, false }

// ends are the roots as the further targets of the read, in their places.
func (r linkedRead) ends() []graphquery.Target {
	ends := make([]graphquery.Target, len(r.request.Roots))
	for i := range ends {
		ends[i] = graphquery.Target{PluginID: r.request.Target.PluginID, Route: r.request.Target.Route, Reference: &r.request.Roots[i]}
	}
	return ends
}

// without is the read with the roots that admission refused, those of `ends` with no reference, left out.
func (r linkedRead) without(ends []graphquery.Target) linkedRead {
	for i := range ends {
		if ends[i].Reference == nil {
			r.request.OmitRoot(i)
		}
	}
	return r
}

func (r linkedRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, detail graphquery.Detail) (graphAnswer, error) {
	var options []graphquery.Option
	if detail == graphquery.DetailFull {
		options = append(options, graphquery.WithPerson())
	}
	result, err := q.hub.Linked(ctx, principal, r.request, options...)
	if err != nil {
		return graphAnswer{}, err
	}
	answer := pagedAnswer(result, func(l *graphquery.Linked) *graphquery.Page { return &l.Page })
	if followsLinks(r.request.Links) {
		root := r.request.Target
		reached := make(graphReaches)
		for i := range result.Roots {
			for j := range result.Roots[i].Nodes {
				node := &result.Roots[i].Nodes[j]
				reached.note(root, node.Resource.PluginID, node.Resource.Route.Connection, node.Depth)
				answer.far.resource(root, node.Resource)
			}
		}
		answer.linked = reached.connections()
		answer.far.coverage(root, result.Coverage)
		// The connections that could come to hold what is asked about, though no row of this answer reaches them.
		declaring, declaringErr := q.hub.Declaring(ctx, principal, r.request.Types)
		if declaringErr != nil {
			return graphAnswer{}, declaringErr
		}
		for _, key := range declaring {
			answer.linked = alsoFollowed(answer.linked, root, key)
		}
	}
	return answer, nil
}

type findRead struct{ request graphquery.FindRequest }

func (r findRead) targets() []graphquery.Target { return []graphquery.Target{r.request.Target} }

func (r findRead) feed() bool  { return false }
func (r findRead) fixed() bool { return r.request.At != "" }

func (r findRead) follow([]graphquery.WatchConnection) graphquery.WatchRequest {
	var types []string
	if r.request.Type != "" {
		types = []string{r.request.Type}
	}
	return watchConnections(r.request.Target.PluginID, r.request.Target.Route.Connection, types, nil, true)
}

func (r findRead) smaller() (graphRead, bool) {
	limit, ok := halved(r.request.Limit, graphhistory.DefaultFindResults)
	if !ok {
		return nil, false
	}
	r.request.Limit = limit
	return r, true
}

func (r findRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, _ graphquery.Detail) (graphAnswer, error) {
	result, err := q.hub.Find(ctx, principal, r.request)
	if err != nil {
		return graphAnswer{}, err
	}
	return pagedAnswer(result, func(m *graphquery.Matches) *graphquery.Page { return &m.Page }), nil
}

type coverageRead struct{ request graphquery.CoverageRequest }

func (r coverageRead) targets() []graphquery.Target { return []graphquery.Target{r.request.Target} }

func (r coverageRead) feed() bool  { return false }
func (r coverageRead) fixed() bool { return r.request.To != "" }

func (r coverageRead) follow([]graphquery.WatchConnection) graphquery.WatchRequest {
	var types []string
	switch {
	case r.request.Type != "":
		types = []string{r.request.Type}
	default:
		for _, unit := range r.request.Units {
			if !slices.Contains(types, unit.Type) {
				types = append(types, unit.Type)
			}
		}
	}
	return watchConnections(r.request.Target.PluginID, r.request.Target.Route.Connection, types, nil, true)
}

func (r coverageRead) smaller() (graphRead, bool) { return nil, false }

func (r coverageRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, _ graphquery.Detail) (graphAnswer, error) {
	result, err := q.hub.Coverage(ctx, principal, r.request)
	if err != nil {
		return graphAnswer{}, err
	}
	return pagedAnswer(result, func(c *graphquery.CoverageResult) *graphquery.Page { return &c.Page }), nil
}

type infoRead struct {
	request graphquery.InfoRequest
	// page is set when a plugin's page asks: it is told the fields of [pageInfo] and no other.
	page bool
}

func (r infoRead) targets() []graphquery.Target {
	var target graphquery.Target
	target.PluginID, target.Route = r.request.PluginID, r.request.Route
	return []graphquery.Target{target}
}

func (r infoRead) feed() bool  { return false }
func (r infoRead) fixed() bool { return false }

// follow is the state part of a watch: what Info says of the connection (or of every connection the reader may read, when the request names none) changes when recording does.
func (r infoRead) follow([]graphquery.WatchConnection) graphquery.WatchRequest {
	var request graphquery.WatchRequest
	request.Notify = true
	request.State = &graphquery.WatchState{PluginID: r.request.PluginID, Connection: r.request.Route.Connection}
	return request
}

func (r infoRead) smaller() (graphRead, bool) { return nil, false }

// read is what the service that reads the graph answers to an info read: what the hub says of the history, and what the host records of the connection the request names. The size and the
// usage of the history are the hub's to tell the person's own window alone, and are asked for the one that is told the full detail.
func (r infoRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, detail graphquery.Detail) (graphAnswer, error) {
	var options []graphquery.Option
	if detail == graphquery.DetailFull {
		options = append(options, graphquery.WithSize())
	}
	info, err := q.hub.Info(ctx, principal, r.request, options...)
	if err != nil {
		return graphAnswer{}, err
	}
	result := GraphQueryInfo{Info: info, Recording: nil, Heard: 0}
	if info.Available && r.request.Route.Connection != "" {
		result.Recording = q.ingest.recording(r.request.PluginID, r.request.Route.Connection)
	}
	var answer graphAnswer
	answer.value = result
	answer.observed.Unavailable = !info.Available
	// A connection that the request names and the hub did not read is not read for the answer either: it says so in the coverage of the state.
	answer.observed.Coverage.Skipped = info.Skipped
	if r.page {
		answer.value = pageInfo(result)
	}
	return answer, nil
}

// withoutEdgeFacts takes the facts that resources declare on their edges (where one is mounted, what it reads) out of what a plugin's page is told: the history of a page told none, and a fact that a
// page may have is a decision, made by name.
func withoutEdgeFacts(lists ...[]graphquery.Edge) {
	for _, edges := range lists {
		for i := range edges {
			edges[i].Attributes = nil
		}
	}
}

// pageInfo is what a plugin's page is told of the history of a connection: whether it can be read and why not, since when, how far a view walks to begin with, and what is recorded. A field more is a
// decision, made here.
func pageInfo(info GraphQueryInfo) GraphQueryInfo {
	var told graphquery.Info
	told.Available, told.Reason = info.Available, info.Reason
	told.HistoryStart, told.NeighbourhoodDepth = info.HistoryStart, info.NeighbourhoodDepth
	told.Settings, told.Skipped = []graphquery.Setting{}, []graphquery.Skipped{}
	return GraphQueryInfo{Info: told, Recording: info.Recording, Heard: 0}
}

type pathRead struct{ request graphquery.PathRequest }

func (r pathRead) targets() []graphquery.Target {
	return []graphquery.Target{r.request.From, r.request.To}
}

func (r pathRead) feed() bool  { return false }
func (r pathRead) fixed() bool { return r.request.At != "" }

func (r pathRead) follow([]graphquery.WatchConnection) graphquery.WatchRequest {
	return watchConnections(r.request.From.PluginID, r.request.From.Route.Connection, nil, nil, true)
}

func (r pathRead) smaller() (graphRead, bool) { return nil, false }

func (r pathRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, _ graphquery.Detail) (graphAnswer, error) {
	result, err := q.hub.Path(ctx, principal, r.request)
	if err != nil {
		return graphAnswer{}, err
	}
	return pagedAnswer(result, func(p *graphquery.Path) *graphquery.Page { return &p.Page }), nil
}

type explainRead struct{ request graphquery.ExplainRequest }

func (r explainRead) targets() []graphquery.Target {
	return []graphquery.Target{r.request.From, r.request.To}
}

func (r explainRead) feed() bool  { return false }
func (r explainRead) fixed() bool { return r.request.At != "" }

func (r explainRead) follow([]graphquery.WatchConnection) graphquery.WatchRequest {
	return watchConnections(r.request.From.PluginID, r.request.From.Route.Connection, nil, nil, true)
}

func (r explainRead) smaller() (graphRead, bool) { return nil, false }

func (r explainRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, _ graphquery.Detail) (graphAnswer, error) {
	result, err := q.hub.Explain(ctx, principal, r.request)
	if err != nil {
		return graphAnswer{}, err
	}
	return pagedAnswer(result, func(e *graphquery.Explanation) *graphquery.Page { return &e.Page }), nil
}

type diffRead struct{ request graphquery.DiffRequest }

func (r diffRead) targets() []graphquery.Target { return []graphquery.Target{r.request.Target} }

func (r diffRead) feed() bool  { return false }
func (r diffRead) fixed() bool { return r.request.To != "" }

func (r diffRead) follow([]graphquery.WatchConnection) graphquery.WatchRequest {
	return watchConnections(r.request.Target.PluginID, r.request.Target.Route.Connection, nil, nil, true)
}

func (r diffRead) smaller() (graphRead, bool) { return nil, false }

func (r diffRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, _ graphquery.Detail) (graphAnswer, error) {
	result, err := q.hub.Diff(ctx, principal, r.request)
	if err != nil {
		return graphAnswer{}, err
	}
	return pagedAnswer(result, func(c *graphquery.Changes) *graphquery.Page { return &c.Page }), nil
}

type changesRead struct{ request graphquery.ChangesRequest }

// A feed of connections has no root. Its individual connections are admitted separately at open, just as the service admits them separately from its empty call target.
func (r changesRead) targets() []graphquery.Target { return []graphquery.Target{r.request.Target} }

// feed says that the changes are told as deltas, which the watch of the hub makes of the strong links: one that crosses the weak links as well is told as an answer that is read again.
// No delta says reset to such an answer, so the walk around its resource is compared beside it (walkSignal).
func (r changesRead) feed() bool  { return !followsWeakLinks(r.request.Links) }
func (r changesRead) fixed() bool { return r.request.To != "" }

func (r changesRead) follow(extra []graphquery.WatchConnection) graphquery.WatchRequest {
	target := r.request.Target
	if target.Reference == nil {
		var request graphquery.WatchRequest
		request.Notify = true
		request.Changes = &graphquery.WatchChanges{Connections: r.request.Connections, Root: nil}
		return request
	}
	if !followsLinks(r.request.Links) {
		return watchRoot(target, r.request.Up, r.request.Down, r.request.Relationships, false, nil, false)
	}
	if followsWeakLinks(r.request.Links) {
		return weakly(watchConnections(target.PluginID, target.Route.Connection, nil, extra, true))
	}
	return watchRoot(target, r.request.Up, r.request.Down, r.request.Relationships, true, extra, false)
}

func (r changesRead) smaller() (graphRead, bool) {
	limit, ok := halved(r.request.Limit, graphhistory.DefaultChangeEntries)
	if !ok {
		return nil, false
	}
	r.request.Limit = limit
	return r, true
}

func (r changesRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, _ graphquery.Detail) (graphAnswer, error) {
	if r.request.Target.Reference == nil {
		if err := q.admitChanges(ctx, graphquery.OperationChanges, &graphquery.WatchChanges{Connections: r.request.Connections, Root: nil}); err != nil {
			return graphAnswer{}, err
		}
	}
	result, err := q.hub.Changes(ctx, principal, r.request)
	if err != nil {
		return graphAnswer{}, err
	}
	answer := pagedAnswer(result, func(c *graphquery.Changes) *graphquery.Page { return &c.Page })
	if r.request.Target.Reference != nil && followsLinks(r.request.Links) {
		answer.far.changes(r.request.Target, result.Nodes, result.Edges)
		for i := range result.Runs {
			answer.far.run(r.request.Target, result.Runs[i].Links)
		}
		answer.far.coverage(r.request.Target, result.Coverage)
	}
	return answer, nil
}

// currentWalk follows the same directions, relationships and link mode as the feed, independently of its time window and page size.
func (r changesRead) currentWalk(ctx context.Context, q *GraphQueryService, options ...graphquery.Option) (graphquery.Neighbourhood, error) {
	request := graphquery.NeighbourhoodRequest{
		Target: r.request.Target, At: "", Up: r.request.Up, Down: r.request.Down, Relationships: r.request.Relationships, MaxNodes: graphquery.MaxNeighbourhoodNodes, Links: r.request.Links,
	}
	return q.hub.Neighbourhood(ctx, principalOf(ctx), request, options...)
}

// walkSignal is what the walk around the resource of a changes answer that crosses the weak links says of the live index, which no such answer holds. No instant of the walk is part of it,
// so that a walk that is read again and is the same tells nobody.
type walkSignal struct {
	// links is the digest of the links that keys make between resources the reader may read, and of how far the index knows their types. stubs is the digest of the links that end in a stub,
	// which a change the reader is not to hear of can move: only a read the reader asks for compares it.
	links, stubs [sha256.Size]byte
	// far are the connections the two were read from: a reader that may not read one when it is handed the signal is told nothing.
	far graphDisclosures
	// resources counts the resources that were encoded to make the digests: each node of the walk once at most, however many links it ends.
	resources int
}

// moved says that a walk says other links than this one, which the readers were told with: the stubs are compared for a read that the reader asked for. Nothing moved before a walk was
// held, or when none was made.
func (s *walkSignal) moved(next *walkSignal, asked bool) bool {
	return s != nil && next != nil && (next.links != s.links || asked && next.stubs != s.stubs)
}

// digestStream takes the records of one of the two digests of a walk as they are made.
type digestStream struct {
	hash.Hash

	records *json.Encoder
}

func newDigestStream() digestStream {
	sum := sha256.New()
	return digestStream{Hash: sum, records: json.NewEncoder(sum)}
}

// walkNodes holds the digest of each node of a walk that a link ends in, made once.
type walkNodes struct {
	walk    *graphquery.Neighbourhood
	digests [][sha256.Size]byte
	made    []bool
}

func (n *walkNodes) digest(i int, signal *walkSignal) ([]byte, error) {
	if n.made[i] {
		return n.digests[i][:], nil
	}
	text, err := json.Marshal(struct {
		Resource graphquery.Resource `json:"resource"`
		Stub     *graphquery.Stub    `json:"stub"`
	}{n.walk.Nodes[i].Resource, n.walk.Nodes[i].Stub})
	n.digests[i], n.made[i] = sha256.Sum256(text), true
	signal.resources++
	return n.digests[i][:], err
}

// link writes a link that keys made into the digest of what it ends in, and pins the connections of the ends the reader may read.
func (n *walkNodes) link(root graphquery.Target, edge *graphquery.Edge, signal *walkSignal, links, stubs digestStream) error {
	ends := [...]int{edge.Source, edge.Target}
	into := links
	for _, node := range ends {
		if n.walk.Nodes[node].Stub != nil {
			into = stubs
		}
	}
	for _, node := range ends {
		digest, err := n.digest(node, signal)
		if err != nil {
			return err
		}
		into.Write(digest)
		if n.walk.Nodes[node].Stub == nil {
			signal.far.resource(root, n.walk.Nodes[node].Resource)
		}
	}
	return into.records.Encode(struct {
		Type     string          `json:"type"`
		Label    string          `json:"label"`
		Via      *graphquery.Via `json:"via"`
		Conflict bool            `json:"conflict"`
	}{edge.Type, edge.Label, edge.Via, edge.Conflict})
}

// signalOf digests a walk as it goes, holding one digest for each node and one link at a time.
func signalOf(root graphquery.Target, walk *graphquery.Neighbourhood) (walkSignal, error) {
	var signal walkSignal
	links, stubs := newDigestStream(), newDigestStream()
	nodes := walkNodes{walk: walk, digests: make([][sha256.Size]byte, len(walk.Nodes)), made: make([]bool, len(walk.Nodes))}
	var err error
	for i := range walk.Edges {
		if edge := &walk.Edges[i]; edge.Origin == graphquery.OriginKeys {
			err = cmp.Or(err, nodes.link(root, edge, &signal, links, stubs))
		}
	}
	for _, entry := range walk.Coverage.Indexing {
		signal.far.note(root, entry.Plugin, entry.Connection)
		// When the type was last listed moves with every list that says the same.
		entry.ListedAt = ""
		err = cmp.Or(err, links.records.Encode(entry))
	}
	if err != nil {
		return walkSignal{}, resourcev2.NewError(graphInternalCode, "The answer of the hub could not be written.")
	}
	links.Sum(signal.links[:0])
	stubs.Sum(signal.stubs[:0])
	return signal, nil
}

type historyRead struct{ request graphquery.HistoryRequest }

func (r historyRead) targets() []graphquery.Target { return []graphquery.Target{r.request.Target} }

func (r historyRead) feed() bool  { return true }
func (r historyRead) fixed() bool { return r.request.To != "" }

func (r historyRead) follow([]graphquery.WatchConnection) graphquery.WatchRequest {
	return watchRoot(r.request.Target, 0, 0, nil, false, nil, false)
}

func (r historyRead) smaller() (graphRead, bool) {
	limit, ok := halved(r.request.Limit, graphhistory.DefaultHistoryVersions)
	if !ok {
		return nil, false
	}
	r.request.Limit = limit
	return r, true
}

func (r historyRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, _ graphquery.Detail) (graphAnswer, error) {
	result, err := q.hub.History(ctx, principal, r.request)
	if err != nil {
		return graphAnswer{}, err
	}
	return pagedAnswer(result, func(h *graphquery.HistoryResult) *graphquery.Page { return &h.Page }), nil
}

// validate holds the reads to the kind of target the service that reads the graph holds them to: a resource for the neighbourhood, the history, the changes and the diff of one, a
// connection for a find and a coverage, the connection or none for an info, and two resources of one connection for a path and an explain.
func (r neighbourhoodRead) validate() error {
	return graphquery.ValidateTarget(r.request.Target, graphquery.TargetResource)
}

func (r linkedRead) validate() error {
	return graphquery.ValidateRoots(r.request.Target, r.request.Roots)
}

func (r findRead) validate() error {
	return graphquery.ValidateTarget(r.request.Target, graphquery.TargetConnection)
}

func (r coverageRead) validate() error {
	return graphquery.ValidateTarget(r.request.Target, graphquery.TargetConnection)
}

func (r infoRead) validate() error {
	return graphquery.ValidateTarget(r.targets()[0], graphquery.TargetOptional)
}

func (r pathRead) validate() error { return graphquery.ValidateEnds(r.request.From, r.request.To) }

func (r explainRead) validate() error { return graphquery.ValidateEnds(r.request.From, r.request.To) }

func (r diffRead) validate() error {
	return graphquery.ValidateTarget(r.request.Target, graphquery.TargetResource)
}

func (r changesRead) validate() error {
	if r.request.Target.Reference == nil && len(r.request.Connections) == 0 {
		return graphquery.Invalid("A changes binding names a resource or the connections to follow.")
	}
	return graphquery.ValidateChanges(r.request)
}

func (r historyRead) validate() error {
	return graphquery.ValidateTarget(r.request.Target, graphquery.TargetResource)
}
