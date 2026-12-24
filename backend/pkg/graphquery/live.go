package graphquery

import (
	"context"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Live is what the hub reads a connection through when the history holds nothing of it: the person has recording off for it, nothing of it was ever recorded, or this build
// has no history at all. It reads one connection as the connection shows it now, in the model of the hub, and keeps no history: it answers
// the current instant and no other. The host implements it over the sources of the connection, and the hub, which imports no plugin and no controller, only asks it.
//
// The hub has already decided that the caller may read the connection, and the walk takes that one connection: it names no resource of another. The hub admits again
// every resource the walk returns, and fails the call at one that it names outside the connection.
type Live interface {
	// Neighbourhood walks the graph around the resource of the request. The first node of the answer is the resource itself.
	Neighbourhood(ctx context.Context, request LiveRequest) (LiveNeighbourhood, error)
	// Find receives the unsealed position of the last match, or a list of types admitted for whole-population counts.
	Find(ctx context.Context, request LiveRequest, query FindRequest) (Matches, error)
	// Linked lists one hop for each admitted root. MaxNodes bounds each list, not its count.
	Linked(ctx context.Context, request LiveRequest, roots []resourcev2.ResourceReference, types []string) (LiveLinked, error)
	// Path crosses at most Down relationships, in either direction when Up is also set.
	Path(ctx context.Context, request LiveRequest, to resourcev2.ResourceReference) (Path, error)
	// Dependents counts separate sweeps over the hub's two sets of relationships.
	Dependents(ctx context.Context, request LiveRequest, up, down []string) (Dependents, error)
}

// LiveRequest is the demand of one current read. The hub sets the limits and chooses the relationships.
type LiveRequest struct {
	// Operation is the operation the call was admitted for. Every population the walk reads is admitted again for it.
	Operation string
	// Target names the connection and, for a walk, its root (the first for a batch).
	Target Target
	// Up and Down say how far to follow the edges. Relationships limits the edges followed; none follows every one.
	Up, Down      int
	Relationships []string
	// MaxNodes limits a neighbourhood (including its root) or each linked list (excluding its root).
	MaxNodes int
	// Attributes selects node facts. Counts asks for both directions of the first hop, independent of the list.
	Attributes []string
	Counts     bool
	CountBy    string
	// Keys asks a linked walk for the keys of its roots, which the hub joins with the live key index: a neighbourhood walk reads them whatever it says.
	Keys bool
	// Exact asks a linked walk for the edges whose declarations name their other end: no selector chooses one.
	Exact bool
	// Declarations is what the walks of one call have read of what each type declares, which a linked walk adds to and does not ask the plugin for again. Nil shares nothing.
	Declarations LiveDeclarations
	// Admit says whether the caller may be shown a resource of the answer, as the hub admits every resource of it again: nil when it may, an error when not. The walk asks it of every
	// resource it would count toward MaxNodes and its other bounds, and leaves out what it refuses, so that what bounds the walk, and what its truncation says, is only what the caller
	// may see. The resource the call names is not asked. A nil Admit admits every resource.
	Admit func(ctx context.Context, reference resourcev2.ResourceReference) error
}

// LiveDeclarations are what a plugin said that types declare, under keys that the walk makes of the catalog's revision and the type.
type LiveDeclarations map[string][]resourcev2.RelationshipDescriptor

// LiveLinked is what a live walk found of the first hop of each root of a batch.
type LiveLinked struct {
	Linked
	// Keys are the keys of the roots that the walk read them of, when the request asked for them ([LiveRequest.Keys]): [LiveKeys.Node] is the position of the root among the ones the walk was given.
	Keys []LiveKeys
	// Rest names the neighbours of the roots that the walk counted and did not list, when the request asked for keys: the hub lists what keys join a root to after what the walk listed, and
	// counts a resource once.
	Rest []LiveRest
}

// LiveRest names, by their address keys, neighbours of one root that a live walk of a linked read counted and did not list, at most [MaxLinkedPerRoot] with the ones it listed. They are
// bare identities: nothing of them is named, projected or told.
type LiveRest struct {
	// Node is the position of the root among the ones the walk was given.
	Node        int
	AddressKeys []string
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
	// Counts partitions the first hop before any limit on listed nodes.
	Counts *Counts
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

// noRecordError lets a current read use the live port. A read that needs time returns the words it carries.
type noRecordError struct{ words error }

func (e noRecordError) Error() string { return e.words.Error() }

func (e noRecordError) Unwrap() error { return e.words }

// NotRecorded is the answer to a read of a connection that the history holds nothing of, which is a question to ask again once something is recorded, or to ask of the live
// graph where there is one: it names the connection, so that a window that reads several says which it means.
func NotRecorded(connection string) error {
	return ReadNotRecorded.Wrap(resourcev2.NewError("UNAVAILABLE", "No history is recorded for connection "+connection+"."))
}

// primaryNotPermitted says whether the connection a call names is one that the caller may not read: the first connection of the call, which the reach lists with the reason.
func (c *call) primaryNotPermitted(reach access.Reach) bool {
	connections := reach.Connections()
	if c.target.Route.Connection == "" || len(connections) == 0 {
		return false
	}
	reason := connections[0].Reason
	return reason == access.NotPermitted || (reason == access.NotConnected && c.principal.Kind() == invocation.KindAgent)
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
		return Neighbourhood{}, NotRecorded(connection)
	}
	maxNodes := request.MaxNodes
	if maxNodes == 0 {
		maxNodes = MaxNeighbourhoodNodes
	}
	demand := c.liveRequest(request.Target, request.Relationships)
	demand.Up, demand.Down, demand.MaxNodes = request.Up, request.Down, maxNodes
	demand.Attributes, demand.Counts, demand.CountBy = request.Attributes, request.Counts, request.CountBy
	out, err := h.live.Neighbourhood(ctx, demand)
	if err != nil {
		return Neighbourhood{}, c.liveWords(ctx, err)
	}
	answer, err := c.liveOf(ctx, request, maxNodes, out)
	if err != nil {
		return Neighbourhood{}, err
	}
	// The walk read the connection as it is now, which no history holds: every node of it is live only, so every link of it is a pair this hub joins.
	if c.beginLinks(ctx, request.Links, request.Relationships); c.link != nil {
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
	// Carry only the host's reason across the live boundary. The original error
	// (including anything wrapped around a deadline) must not escape the walk.
	reason := ReadReasonOf(err)
	if errors.Is(err, context.DeadlineExceeded) {
		return reason.Wrap(context.DeadlineExceeded)
	}
	if apperror.IsBusy(err) {
		return ReadBusy.Wrap(apperror.Busy(resourcev2.NewError("RESOURCE_LIMIT", "The host is reading too much of the live graph to take another read now.")))
	}
	var classified *resourcev2.ResourceOperationError
	if errors.As(err, &classified) && classified != nil {
		if sentence, told := liveSentence(classified.Code); told {
			return reason.Wrap(resourcev2.NewError(classified.Code, sentence))
		}
	}
	c.hub.report.Failed(ctx, c.operation, err)
	return reason.Wrap(resourcev2.NewError("INTERNAL", "The live graph could not complete the request."))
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
	case "UNAVAILABLE", "CONNECTION_ERROR", "CONNECTION_NOT_STARTED", "CERTIFICATE_ERROR":
		return "The connection cannot be read as it is now.", true
	case "TIMEOUT":
		return "The live graph read timed out.", true
	case "UNSUPPORTED":
		return "The connection does not support a live graph for this resource.", true
	}
	return "", false
}

// liveOf checks what a live walk returned against what it was asked and admits every resource of it again, then marks each edge as one the walk made. The walk is not trusted
// to have kept to the connection of the call, to the depth it was given or to the bound on its nodes: what breaks them fails the call and is never shown.
func (c *call) liveOf(ctx context.Context, request NeighbourhoodRequest, maxNodes int, out LiveNeighbourhood) (Neighbourhood, error) {
	target := request.Target
	if len(out.Nodes) == 0 || len(out.Nodes) > maxNodes || len(out.Edges) > 4*MaxNeighbourhoodNodes {
		return Neighbourhood{}, brokenLive()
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
	if !validLiveKeys(&out) || !validLiveCounts(&request, &out) {
		return Neighbourhood{}, brokenLive()
	}
	edges := out.Edges
	if edges == nil {
		edges = []Edge{}
	}
	for i := range edges {
		if !liveEdgeOf(&edges[i], len(out.Nodes), request.Relationships) {
			return Neighbourhood{}, brokenLive()
		}
	}
	page, err := c.livePage(out.Unread, out.Truncation)
	if err != nil {
		return Neighbourhood{}, err
	}
	return Neighbourhood{Page: page, Nodes: out.Nodes, Edges: edges, LinkCuts: nil, Counts: out.Counts}, nil
}

// checkLive holds one node of a live answer to the connection and the depths of the call, and admits its resource again.
func (c *call) checkLive(ctx context.Context, target Target, request NeighbourhoodRequest, node *Node, first bool) error {
	if node.Depth < -request.Up || node.Depth > request.Down || first != (node.Depth == 0) || first && !liveEnd(node, target.Reference) {
		return brokenLive()
	}
	return c.checkLiveNode(ctx, node, request.Attributes)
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
	return c.unreadWithin(request, 1)
}

// unreadWithin is unreadOf for a walk of several hops: it lists the types that can hold what the walk asks for into the resource, or into a type that can hold it into the resource, to the
// depth of the walk, and that the connection is not reading. Each type is listed once, in the order the walk first reaches it.
func (c *call) unreadWithin(request NeighbourhoodRequest, depth int) []Unread {
	connections := c.reach.Connections()
	// An anchor is the one resource of its connection that the caller reads: what the connection does not read of its types is not told.
	if c.anchored != nil || c.hub.holders == nil || request.Target.Reference == nil || len(connections) == 0 || connections[0].Reason != access.Reads || len(connections[0].Unobserved) == 0 {
		return nil
	}
	primary := &connections[0]
	var unread []Unread
	var reached []string
	frontier := []string{request.Target.Reference.Address.Type}
	for hop := 0; hop < depth && len(frontier) > 0; hop++ {
		var next []string
		for _, held := range frontier {
			for _, typ := range c.hub.holders.Holders(primary.Plugin, primary.Connection, held, request.Relationships) {
				if slices.Contains(reached, typ) {
					continue
				}
				reached = append(reached, typ)
				next = append(next, typ)
				if gap, unobserved := unreadType(primary, typ); unobserved {
					unread = append(unread, gap)
				}
			}
		}
		frontier = next
	}
	return unread
}

// unreadType says whether the connection is not reading a type, and why.
func unreadType(connection *access.Connection, typ string) (Unread, bool) {
	i := slices.IndexFunc(connection.Unobserved, func(unobserved access.Unobserved) bool { return unobserved.Type == typ })
	if i < 0 {
		return Unread{Connection: "", Type: "", Reason: ""}, false
	}
	reason := UnreadPending
	if connection.Unobserved[i].Reason == access.Refused {
		reason = UnreadRefused
	}
	return Unread{Connection: connection.Connection, Type: typ, Reason: reason}, true
}
