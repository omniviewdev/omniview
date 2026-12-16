package graphquery

import (
	"context"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Live is what the hub reads a connection through when the history holds nothing of it: the person has recording off for it, nothing of it was ever recorded, or this build
// has no history at all. It walks the graph around one resource of one connection as the connection shows it now, in the model of the hub, and keeps no history: it answers
// the current instant and no other. The host implements it over the sources of the connection, and the hub, which imports no plugin and no controller, only asks it.
//
// The hub has already decided that the caller may read the connection, and the walk takes that one connection: it names no resource of another. The hub admits again
// every resource the walk returns, and fails the call at one that it names outside the connection.
type Live interface {
	// Neighbourhood walks the graph around the resource of the request. The first node of the answer is the resource itself.
	Neighbourhood(ctx context.Context, request LiveRequest) (LiveNeighbourhood, error)
}

// LiveRequest is what a live walk is asked: the neighbourhood the call named, for the connection it named.
type LiveRequest struct {
	// Operation is the operation the call was admitted for. Every population the walk reads is admitted again for it.
	Operation string
	// Target names the connection and the resource the walk starts from.
	Target Target
	// Up and Down say how far to follow the edges, each from zero to [MaxNeighbourhoodDepth]; Relationships limits the edges followed, none follows every one.
	Up, Down      int
	Relationships []string
	// MaxNodes is the most nodes the answer holds, the resource included: the hub has set it between one and [MaxNeighbourhoodNodes].
	MaxNodes int
	// Admit says whether the caller may be shown a resource of the answer, as the hub admits every resource of it again: nil when it may, an error when not. The walk asks it of every
	// resource it would count toward MaxNodes and its other bounds, and leaves out what it refuses, so that what bounds the walk, and what its truncation says, is only what the caller
	// may see. The resource the call names is not asked. A nil Admit admits every resource.
	Admit func(ctx context.Context, reference resourcev2.ResourceReference) error
	// Reads says whether the caller may read the members of a type, in a scope: the answer that its get tool of the type would get. The walk reads no population of a type that it refuses, in
	// the scope it refuses, makes no edge to a resource of it and counts nothing of it toward a bound, so that what the caller may not read neither moves what the walk cuts nor is listed
	// from the plugin for it, and a type it refuses is never reported unread. A nil Reads reads every type, as the hub does.
	Reads func(typ string, scope resourcev2.QueryScope) bool
	// ReadScopes lists the scopes in which the caller may read the members of a type, each as a scope of the query dimensions of the type: the walk lists the members that can hold an edge to a
	// resource in exactly these, which is every scope for a type that the caller may read in all of them, and none for a type that it may read in none. A scope that allows several values of a
	// dimension is listed in each, in at most the populations a walk reads. A population that it lists in a scope the caller may read is one it tried, so that the types it reports unread name only
	// what the caller may see. A nil ReadScopes lists every type in every scope, as the hub does.
	ReadScopes func(typ string) []resourcev2.QueryScope
}

// LiveNeighbourhood is what a live walk found. Its nodes and its edges are the model of the hub, and its edges carry no origin: the hub marks them as live.
type LiveNeighbourhood struct {
	// Nodes holds the resource first, then the others in the order of their distance from it.
	Nodes []Node
	// Edges are the edges between the nodes, which they name by position.
	Edges []Edge
	// Truncation says which bound cut the walk.
	Truncation Truncation
	// Unread lists the types that can hold what the walk asked for and that it could not read: the plugin refused to list them.
	Unread []Unread
	// Keys are the keys, with their values, of the nodes of the answer that the walk read them of: it holds them for the resources it read the edges of. A link of such a node that the hub
	// joins from the live key index says the value of the key that made it, which the index does not hold. A node of the answer that is not among them is one the walk read no keys of.
	Keys []LiveKeys
	// ProviderOnly says that a declaration that only the plugin resolves, one with no extractor and none on the type it points back from, says a relationship that the walk was asked
	// for, between types that the caller may read: what such a declaration holds is not in the answer, which the host cannot compute. Computed says that a declaration that the host
	// reads, one with an extractor, said one as well, so that the answer holds the edges of that one. The hub does not read either.
	ProviderOnly, Computed bool
}

// LiveKeys are the keys that a live walk read of one node of its answer.
type LiveKeys struct {
	// Node is the position of the node in the answer.
	Node int
	// Keys are the keys the node carries now, as the ingest reads them: a value of a sensitive kind is the keyed hash of it.
	Keys []graphhistory.Key
}

// Holders says which types of a connection can hold the edges of the relationships that point at the resources of a type, from what the plugin of the connection declares of
// them. A neighbourhood of a resource lacks what such a type holds while the connection is not reading the type, and the hub says so in the coverage of its answer.
type Holders interface {
	// Holders lists, sorted and once each, the types of the connection whose members hold an edge of one of the relationships (any when none is named) that points at a
	// resource of the type.
	Holders(plugin, connection, resourceType string, relationships []string) []string
}

// noRecordError is what a read that needs the history is answered inside the hub when the history holds nothing of the connection of the call. A neighbourhood is read live
// when the host has a way to; every other read is told, in the words it carries, that nothing is recorded.
type noRecordError struct{ words error }

func (e noRecordError) Error() string { return e.words.Error() }

func (e noRecordError) Unwrap() error { return e.words }

// notRecorded is the answer to a read of a connection that the history holds nothing of, which is a question to ask again once something is recorded, or to ask of the live
// graph where there is one: it names the connection, so that a window that reads several says which it means.
func notRecorded(connection string) error {
	return resourcev2.NewError("UNAVAILABLE", "No history is recorded for connection "+connection+".")
}

// primaryNotPermitted says whether the connection a call names is one that the caller may not read: the first connection of the call, which the reach lists with the reason.
func (c *call) primaryNotPermitted(reach access.Reach) bool {
	connections := reach.Connections()
	return c.target.Route.Connection != "" && len(connections) > 0 && connections[0].Reason == access.NotPermitted
}

// recordsNothing says whether the history cannot serve the connection a call names because it records nothing of it: the person has recording off for it, or this build has no
// history. A history whose file cannot be used is an outage, which holds something of the connection that cannot be read, and is told as one.
func (c *call) recordsNothing(err error) bool {
	var unavailable *graphhistory.UnavailableError
	if c.target.Route.Connection == "" || !errors.As(err, &unavailable) {
		return false
	}
	return unavailable.Reason == graphhistory.ReasonOff || unavailable.Reason == graphhistory.ReasonNotInBuild
}

// holdsNothing says whether the history holds nothing of the connection a call names: no connection of the call reads, and the one it names is not being read now, which is
// the answer of recording turned off for it, of a connection that observes none of its types and of one whose sources have not listed anything yet. A connection that
// reads some of its types is recorded, and a type of it that is not read is told as such.
func (c *call) holdsNothing(reach access.Reach) bool {
	connections := reach.Connections()
	if c.target.Route.Connection == "" || len(reach.Allow()) > 0 || len(connections) == 0 || c.stalled(reach) {
		return false
	}
	return connections[0].Reason == access.NotObserved || connections[0].Reason == access.NeverRecorded
}

// stalled says whether the connection a call names timed out when the host was asked what it observes: it is listed as not read just now, and the host tries it again at the time
// the reach gives. A stalled connection is skipped and said, as every read skips it: the live graph would wait on the same plugin, and it is not asked. The reach keeps one time for all
// the connections of a call, so that a call that names more than one skips the connection it names for the stall of another that is not read either, which is the safe side.
func (c *call) stalled(reach access.Reach) bool {
	connections := reach.Connections()
	return c.target.Route.Connection != "" && len(connections) > 0 && connections[0].Reason == access.NotObserved && !reach.RetryAt().IsZero()
}

// liveNeighbourhood answers a neighbourhood of a connection that the history holds nothing of from a walk of the connection as it is now. An instant is a question for
// the history: a walk knows only the present, and the answer to a past is that nothing is recorded.
func (h *Hub) liveNeighbourhood(ctx context.Context, c *call, request NeighbourhoodRequest) (Neighbourhood, error) {
	connection := request.Target.Route.Connection
	if request.At != "" || h.live == nil {
		return Neighbourhood{}, notRecorded(connection)
	}
	maxNodes := request.MaxNodes
	if maxNodes == 0 {
		maxNodes = MaxNeighbourhoodNodes
	}
	out, err := h.live.Neighbourhood(ctx, LiveRequest{
		Operation: c.operation, Target: request.Target, Up: request.Up, Down: request.Down, Relationships: request.Relationships, MaxNodes: maxNodes,
		Admit: func(ctx context.Context, reference resourcev2.ResourceReference) error {
			return c.hub.admit(ctx, c.operation, access.Location{PluginID: request.Target.PluginID, Route: request.Target.Route, Reference: reference})
		},
		Reads: nil, ReadScopes: nil,
	})
	if err != nil {
		return Neighbourhood{}, c.liveWords(ctx, err)
	}
	answer, err := c.liveOf(ctx, request, maxNodes, out)
	if err != nil {
		return Neighbourhood{}, err
	}
	// The walk read the connection as it is now, which no history holds: every node of it is live only, so every link of it is a pair this hub joins.
	if c.beginLinks(request.Links, request.Relationships); c.link != nil {
		if err = c.reachLinked(ctx); err != nil {
			return Neighbourhood{}, err
		}
		join := newJoiner(c, &request, false)
		join.start(&answer)
		join.live = keysOfLive(out.Keys)
		if err = c.completeLinks(ctx, join); err != nil {
			return Neighbourhood{}, c.words(ctx, err)
		}
	}
	return answer, nil
}

// validLiveKeys says whether the keys that a live walk returned are keys of its nodes, within the bound on what a resource carries, and keys the history could hold.
func validLiveKeys(out *LiveNeighbourhood) bool {
	for _, held := range out.Keys {
		if held.Node < 0 || held.Node >= len(out.Nodes) || len(held.Keys) > graphhistory.MaxKeys || slices.ContainsFunc(held.Keys, func(key graphhistory.Key) bool { return key.Validate() != nil }) {
			return false
		}
	}
	return true
}

// keysOfLive lays out the keys of a live walk by the position of the node that carries them.
func keysOfLive(held []LiveKeys) map[int][]graphhistory.Key {
	keys := make(map[int][]graphhistory.Key, len(held))
	for _, node := range held {
		keys[node.Node] = node.Keys
	}
	return keys
}

// liveWords turns what a live walk failed with into the host's words. A walk reads plugins, and what a plugin says of a failure is its own text, which a classified error can carry
// through the walk: only the class of the failure is kept, and told in the host's sentence for it. The end of the call is told as the bare error of the context, and anything of a
// class that has no sentence as a failure that the host logs.
func (c *call) liveWords(ctx context.Context, err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	var classified *resourcev2.ResourceOperationError
	if errors.As(err, &classified) && classified != nil {
		if sentence, told := liveSentence(classified.Code); told {
			return resourcev2.NewError(classified.Code, sentence)
		}
	}
	c.hub.report.Failed(ctx, c.operation, err)
	return resourcev2.NewError("INTERNAL", "The live graph could not complete the request.")
}

// liveSentence is the host's sentence for a class of failure of a live walk, and says whether the class has one.
func liveSentence(code string) (string, bool) {
	switch code {
	case "FORBIDDEN":
		return "The caller may not read this connection as it is now.", true
	case "UNAUTHORIZED":
		return "The connection did not let the host read it as it is now.", true
	case "NOT_FOUND":
		return "The resource is not found in the connection as it is now.", true
	case "RESOURCE_LIMIT":
		return "The connection is too large to read as it is now.", true
	case "RESET_REQUIRED":
		return "The connection changed while it was read.", true
	case "UNAVAILABLE":
		return "The connection cannot be read as it is now.", true
	case "UNSUPPORTED":
		return "The connection does not support a live graph for this resource.", true
	}
	return "", false
}

// liveOf checks what a live walk returned against what it was asked and admits every resource of it again, then marks each edge as one the walk made. The walk is not trusted
// to have kept to the connection of the call, to the depth it was given or to the bound on its nodes: what breaks them fails the call and is never shown.
func (c *call) liveOf(ctx context.Context, request NeighbourhoodRequest, maxNodes int, out LiveNeighbourhood) (Neighbourhood, error) {
	broken := func() error {
		return resourcev2.NewError("INTERNAL", "The live graph returned an answer that breaks what was asked.")
	}
	target := request.Target
	if len(out.Nodes) == 0 || len(out.Nodes) > maxNodes || len(out.Unread) > MaxUnobserved {
		return Neighbourhood{}, broken()
	}
	for i := range out.Nodes {
		if err := c.checkLive(ctx, target, request, &out.Nodes[i], i == 0); err != nil {
			return Neighbourhood{}, err
		}
		resource, err := c.shown(out.Nodes[i].Resource)
		if err != nil {
			return Neighbourhood{}, err
		}
		out.Nodes[i].Resource = resource
	}
	if !validLiveKeys(&out) {
		return Neighbourhood{}, broken()
	}
	edges := out.Edges
	if edges == nil {
		edges = []Edge{}
	}
	for i := range edges {
		edge := &edges[i]
		if edge.Source < 0 || edge.Source >= len(out.Nodes) || edge.Target < 0 || edge.Target >= len(out.Nodes) || edge.Type == "" {
			return Neighbourhood{}, broken()
		}
		if edge.Sense != SenseForward && edge.Sense != SenseInverse && edge.Sense != SenseSymmetric {
			return Neighbourhood{}, broken()
		}
		edge.Origin, edge.Via, edge.From, edge.To = OriginLive, nil, "", ""
	}
	for _, unread := range out.Unread {
		if unread.Connection != target.Route.Connection || unread.Type == "" || (unread.Reason != UnreadPending && unread.Reason != UnreadRefused) {
			return Neighbourhood{}, broken()
		}
	}
	causes := out.Truncation.Causes
	if causes == nil {
		causes = []Cause{}
	}
	coverage := Coverage{
		Partial: len(out.Unread) > 0, Unobserved: []Population{}, UnobservedTotal: 0, HistoryStart: "", BeforeHistoryStart: false, Skipped: []Skipped{}, Unread: slices.Clone(out.Unread),
		Indexing: nil, IndexingTotal: 0, KeysLeft: nil, Dangling: nil, Left: nil,
	}
	page := Page{Next: "", Coverage: coverage, Truncation: Truncation{Truncated: out.Truncation.Truncated, Causes: causes}, Settled: ""}
	return Neighbourhood{Page: page, Nodes: out.Nodes, Edges: edges, LinkCuts: nil}, nil
}

// checkLive holds one node of a live answer to the connection and the depths of the call, and admits its resource again.
func (c *call) checkLive(ctx context.Context, target Target, request NeighbourhoodRequest, node *Node, first bool) error {
	broken := resourcev2.NewError("INTERNAL", "The live graph returned an answer that breaks what was asked.")
	resource := &node.Resource
	if resource.Reference == nil || resource.PluginID != target.PluginID || resource.Route.Connection != target.Route.Connection {
		return broken
	}
	key, err := resourcev2.AddressKey(resource.Reference.Address)
	if err != nil || key != resource.AddressKey || node.Depth < -request.Up || node.Depth > request.Down {
		return broken
	}
	if first != (node.Depth == 0) || (first && key != mustKey(target.Reference)) || (node.State != NodeLive && node.State != NodeRemoved) {
		return broken
	}
	return c.hub.admit(ctx, c.operation, access.Location{PluginID: resource.PluginID, Route: resource.Route, Reference: *resource.Reference})
}

// mustKey is the key of the address of a reference the call named, which the host admitted before the hub was asked: it is empty for one that has none, which no node has.
func mustKey(reference *resourcev2.ResourceReference) string {
	if reference == nil {
		return ""
	}
	key, err := resourcev2.AddressKey(reference.Address)
	if err != nil {
		return ""
	}
	return key
}

// unreadOf lists the types that can hold what a neighbourhood asked for into its resource and that its connection is not reading, each with why the connection says it is not:
// what such a type holds of the resource is missing from the answer. It lists none for a hub that has no table of holders, and for a connection that observes all of its
// types.
func (c *call) unreadOf(request NeighbourhoodRequest) []Unread {
	connections := c.reach.Connections()
	// An anchor is the one resource of its connection that the caller reads: what the connection does not read of its types is not told.
	if c.anchored != nil || c.hub.holders == nil || request.Target.Reference == nil || len(connections) == 0 || connections[0].Reason != access.Reads || len(connections[0].Unobserved) == 0 {
		return nil
	}
	primary := &connections[0]
	var unread []Unread
	for _, typ := range c.hub.holders.Holders(primary.Plugin, primary.Connection, request.Target.Reference.Address.Type, request.Relationships) {
		i := slices.IndexFunc(primary.Unobserved, func(held access.Unobserved) bool { return held.Type == typ })
		if i < 0 {
			continue
		}
		reason := UnreadPending
		if primary.Unobserved[i].Reason == access.Refused {
			reason = UnreadRefused
		}
		unread = append(unread, Unread{Connection: primary.Connection, Type: typ, Reason: reason})
	}
	return unread
}
