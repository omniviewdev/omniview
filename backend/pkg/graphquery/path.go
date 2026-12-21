package graphquery

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// PathDirection says which way a path may cross the relationships it follows.
type PathDirection string

// The directions of a path. They are declared together, in one block of one file.
const (
	// PathDown crosses each relationship in the sense it reads in, as the Down of a neighbourhood does: a path from an owner reaches what it owns, and a path from what is owned does not
	// reach its owner. A relationship of the symmetric sense reads both ways, so a path crosses it from either end.
	PathDown PathDirection = "down"
	// PathAny crosses a relationship either way, so that two resources are joined when they are related at all, whichever reads from the other.
	PathAny PathDirection = "any"
)

// PathRequest asks for the shortest chain of relationships between two resources: the fewest relationships that lead from one to the other, as of an instant or now.
type PathRequest struct {
	// From and To name the two resources, each by a target that names a plugin, a connection and the resource. The two are read through one connection: they name the same plugin and
	// the same connection.
	From Target `json:"from"`
	To   Target `json:"to"`
	// Direction says whether the path may cross a relationship against its sense. It is required.
	Direction PathDirection `json:"direction"`
	// At is the instant to read, and now when empty.
	At Instant `json:"at"`
	// Hops is the most relationships the path crosses, from zero to MaxPathHops: MaxPathHops when zero.
	Hops int `json:"hops"`
	// Relationships limits the edges crossed. Empty crosses every relationship.
	Relationships []string `json:"relationships"`
	// Links says which of the links that keys make the path crosses, besides the relationships that resources declare: strong ones when it is empty, none for [LinksOff], and the weak ones as well
	// for [LinksAll]. A link is crossed in the sense its rule gives it, is limited by Relationships like an edge, and reads as an edge of the origin [OriginKeys]. Only a window or the host crosses
	// links, and then the second resource may be of another connection than the first: of a connection the caller may read that bears keys, whole.
	Links LinkMode `json:"links,omitempty"`
}

// Path is the shortest chain of relationships between two resources, or the news that the search found none.
type Path struct {
	Page
	// Found is true when a chain of at most the hops that were asked for joins the two. A chain that is not found is not shown not to exist unless the truncation of the answer is empty.
	Found bool `json:"found"`
	// Nodes are the resources of the chain, the first resource first and the last resource last: each node's depth is the number of edges crossed to reach it, so that the first is zero. A
	// path from a resource to itself holds that resource alone. It is empty, never null, when no chain was found.
	Nodes []Node `json:"nodes"`
	// Edges are the relationships crossed: Edges[i] joins Nodes[i] and Nodes[i+1], and reads from its source to its target in the sense of its relationship, whichever way the path crossed
	// it. It is empty, never null, when no chain was found.
	Edges []Edge `json:"edges"`
}

// pathEnd is one of the two resources of a read about how two are related: the resource of the history that it names, and why the call cannot name one.
type pathEnd struct {
	ref graphhistory.Ref
	why access.Reason
}

// Path returns the shortest chain of relationships between two resources as of an instant, or now, that crosses at most the hops that were asked for, each in the sense it reads in or,
// when the request asks for [PathAny], either way. It crosses the relationships that resources declared and, for a request that follows links, the links that the history joins from the keys of
// recorded resources (see [PathRequest.Links]); it crosses a link only within the history, and the coverage names the types that are live only, whose links it left out. Both resources are read through one
// connection, unless the call follows links: a window or the host that does may name the second in another connection that it may read and that bears keys, and the connections that the call added
// are read only in the populations the caller may read whole, so that a chain never has to leave out a resource that the caller may not read. A resource that the caller may not read, or that
// was never recorded, is answered as one that was never recorded: the answer is the same, and a chain never crosses what the caller may not read. Every resource of the answer is admitted again for the
// caller before it is returned, and the answer is held to what was asked: a chain that does not begin at the first resource and end at the second, that is longer than the hops, that crosses a
// relationship against its sense when it was asked to go down, that crosses one that was not asked for, or that holds a link that no rule in force makes, fails the whole call.
func (h *Hub) Path(ctx context.Context, principal invocation.Principal, request PathRequest, opts ...Option) (Path, error) {
	if err := h.validatePath(ctx, principal, &request); err != nil {
		return Path{}, err
	}
	c, ends, err := h.openEnds(ctx, OperationPath, principal, &request.From, &request.To, request.Links, request.Relationships, opts)
	live, err := c.useLive(request.At, err)
	if err != nil {
		return Path{}, err
	}
	if live {
		return c.livePath(ctx, request)
	}
	for _, end := range ends {
		if end.why == access.NeverRecorded {
			return Path{}, c.words(ctx, graphhistory.ErrNotFound)
		}
		if end.why != access.Reads {
			return Path{}, c.refusal(ctx, end.why)
		}
	}
	query := graphhistory.PathQuery{
		From: ends[0].ref, To: ends[1].ref, Direction: graphhistory.PathDirection(request.Direction), At: graphhistory.Instant(request.At), MaxHops: request.Hops,
		Relationships: request.Relationships, Links: c.link != nil, Weak: c.link.weak(), Allow: c.reach.Allow(),
	}
	out, err := c.readPath(ctx, query)
	if err != nil {
		return Path{}, c.words(ctx, err)
	}
	return c.pathOf(ctx, &query, out, &request.From, &request.To)
}

// openEnds opens a read about two resources: the call is the caller's, each connection is one the caller may read and the history can serve, and what the caller may
// read of it is computed before the history is asked anything. A call that follows links (a window or the host, with a mode that is not off, once the host has rules) reads the connections that bear
// keys, whole, as well, and the second resource may be of one of them. It then names each of the two in the history's terms, or says why it cannot: that is for the read to answer, because what
// the caller is told of a resource it may not read is the one thing that a read about two resources must keep the same for a resource that does not exist.
func (h *Hub) openEnds(
	ctx context.Context, operation string, principal invocation.Principal, from, to *Target, mode LinkMode, relationships []string, opts []Option,
) (*call, [2]pathEnd, error) {
	c, err := h.openFor(ctx, operation, principal, Target{PluginID: from.PluginID, Route: from.Route, Reference: nil, page: nil}, opts)
	if err != nil {
		return c, [2]pathEnd{}, err
	}
	var ends [2]pathEnd
	if c.beginLinks(ctx, mode, relationships); c.link != nil {
		if err = c.reachLinked(ctx); err != nil {
			return nil, ends, err
		}
	} else if c.anchored == nil {
		if err = ValidateEnds(*from, *to); err != nil {
			return nil, ends, err
		}
	}
	for i, end := range [...]*Target{from, to} {
		ends[i].ref, ends[i].why, err = c.resolveRef(c.reach, end)
		if err != nil {
			return nil, [2]pathEnd{}, err
		}
		if principal.Kind() == invocation.KindPlugin && (ends[i].why == access.NeverRecorded || ends[i].why == access.NotObserved) {
			// openFor established that the connection itself has recording.
			// Explain can tell a missing type from an unrelated pair.
			if operation == OperationExplain {
				ends[i].why = access.NotObserved
				continue
			}
			return nil, [2]pathEnd{}, c.noRecording()
		}
	}
	return c, ends, nil
}

// pathCuts never reports unverified holder limits. Both limits can occur together,
// so confirm a declared-edge limit independently at the same instant.
func (c *call) pathCuts(ctx context.Context, asked *graphhistory.PathQuery, out *graphhistory.PathResult) error {
	if err := c.checkLinkCuts(out.LinkCuts); err != nil {
		return err
	}
	if len(out.LinkCuts) == 0 || !slices.Contains(out.Truncation.Causes, graphhistory.CauseFanOut) {
		return nil
	}
	declared := *asked
	declared.Links, declared.Weak = false, false
	declared.At = cmp.Or(declared.At, graphhistory.Instant(settledOf(out.Settled)))
	plain, err := c.hub.reader.Path(ctx, declared)
	if err != nil {
		return c.words(ctx, err)
	}
	if err = checkPath(&declared, &plain); err != nil {
		return err
	}
	if !slices.Contains(plain.Truncation.Causes, graphhistory.CauseFanOut) {
		withholdFanOut(&out.Truncation)
	}
	return nil
}

// CheckLinkedEnds checks a cross-connection request before either end goes to a catalog.
// The admitted invocation, not the transport stamp alone, must be able to reach both ends.
// Execution derives its own current reach; this check grants no access.
func (h *Hub) CheckLinkedEnds(ctx context.Context, principal invocation.Principal, operation string, from, to Target, mode LinkMode, relationships []string) error {
	if err := h.admits(ctx, principal, operation); err != nil {
		return err
	}
	request, _ := invocation.FromContext(ctx)
	c := h.begin(operation, principal, Target{PluginID: from.PluginID, Route: from.Route, Reference: nil, page: nil}, optionsOf(nil))
	c.beginLinks(ctx, mode, relationships)
	if c.link == nil {
		return ValidateEnds(from, to)
	}
	for _, end := range [...]Target{from, to} {
		key := access.Key{Plugin: end.PluginID, Connection: end.Route.Connection}
		if !permitsConnection(ctx, &request, key) || !request.PermitsTarget(ctx, invocation.ResourceTarget(key.Plugin, key.Connection, end.Reference.Address)) {
			return notFound()
		}
	}
	if _, err := c.admitReach(ctx); err != nil {
		return err
	}
	if err := c.reachLinked(ctx); err != nil {
		return err
	}
	// Only an end outside the grant is concealed. Path and Explain each have
	// their own answer for an admitted end whose history is unavailable.
	for _, end := range [...]Target{from, to} {
		if _, why := c.reach.Ref(end.PluginID, end.Route, *end.Reference); why == access.NotPermitted {
			return notFound()
		}
	}
	return ctx.Err()
}

// ValidateEnds checks the two targets of a read about how two resources are related before the host is asked about either: each names a resource, and both name one connection.
func ValidateEnds(from, to Target) error {
	if err := ValidateTarget(from, TargetResource); err != nil {
		return err
	}
	if err := ValidateTarget(to, TargetResource); err != nil {
		return err
	}
	if from.PluginID != to.PluginID || from.Route != to.Route {
		return Invalid("Both resources are read through one connection: name the same plugin and the same connection for each.")
	}
	return nil
}

// validateEndsOf checks the two targets of a read about how two resources are related for the caller that makes it: a call that follows links (a window or the host, in a mode that is not off, once
// the host has rules that join keys) names two resources, which may be of two connections; every other call names them in one (see [ValidateEnds]).
func (h *Hub) validateEndsOf(ctx context.Context, principal invocation.Principal, from, to Target, mode LinkMode, relationships []string) error {
	if !h.FollowsLinks(ctx, principal, mode, relationships) {
		return ValidateEnds(from, to)
	}
	if err := ValidateTarget(from, TargetResource); err != nil {
		return err
	}
	return ValidateTarget(to, TargetResource)
}

// validatePath checks what a path asks before the host is asked about it.
func (h *Hub) validatePath(ctx context.Context, principal invocation.Principal, request *PathRequest) error {
	if !request.Links.Valid() {
		return Invalid("A path follows links in the mode off, strong or all.")
	}
	if err := h.validateEndsOf(ctx, principal, request.From, request.To, request.Links, request.Relationships); err != nil {
		return err
	}
	if request.Direction != PathDown && request.Direction != PathAny {
		return Invalid("A path crosses relationships down or either way.")
	}
	if err := validateInstant(request.At); err != nil {
		return err
	}
	if request.Hops < 0 || request.Hops > MaxPathHops {
		return Invalid(fmt.Sprintf("A path crosses at most %d relationships.", MaxPathHops))
	}
	return validateWalk(0, 0, request.Relationships)
}

// answeredWrongly is the failure of a history that answered a read with what it was not asked for: it is the history's fault, and never shown.
func answeredWrongly(sentence string) error { return resourcev2.NewError("INTERNAL", sentence) }

// pathOf checks the answer of the history to what was asked, and names every resource of the chain in the caller's terms, admitting each of them again.
func (c *call) pathOf(ctx context.Context, asked *graphhistory.PathQuery, out graphhistory.PathResult, from, to *Target) (Path, error) {
	if err := checkPath(asked, &out); err != nil {
		return Path{}, err
	}
	if asked.Links {
		if err := c.pathCuts(ctx, asked, &out); err != nil {
			return Path{}, err
		}
	}
	if out.Found {
		if staleIncarnation(from.Reference, out.Nodes[0].Incarnation) || staleIncarnation(to.Reference, out.Nodes[len(out.Nodes)-1].Incarnation) {
			return Path{}, c.words(ctx, graphhistory.ErrNotFound)
		}
	} else {
		// An empty chain cannot vouch for either endpoint. Check at the same snapshot.
		if err := c.hub.checkRoot(ctx, asked.From, from.Reference, asked.Allow, asked.At, out.Settled); err != nil {
			return Path{}, c.words(ctx, err)
		}
		if err := c.hub.checkRoot(ctx, asked.To, to.Reference, asked.Allow, asked.At, out.Settled); err != nil {
			return Path{}, c.words(ctx, err)
		}
	}
	nodes, position, err := c.nodesOf(ctx, out.Nodes, nil, nil)
	if err != nil {
		return Path{}, err
	}
	edges, err := c.edgesOf(out.Links, position, nil)
	if err != nil {
		return Path{}, err
	}
	page, err := c.pageOf("", out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return Path{}, err
	}
	if c.link != nil {
		// The history holds no end that is live only, so a chain never crosses one: the coverage names the types that were left out.
		c.linkCoverage(&page.Coverage, false, true)
	}
	return Path{Page: page, Found: out.Found, Nodes: nodes, Edges: edges}, nil
}

// checkPath refuses an answer to a path that holds what was not asked: a chain that is not from the first resource to the second, that crosses more relationships than the hops, that
// crosses a relationship against its sense when the path was to go down, that crosses one the request did not name, that visits a resource twice, or that holds a link that keys made when none
// was asked for.
// The history is not trusted to have kept to what it was asked. A resource outside the list is refused where it is named.
func checkPath(asked *graphhistory.PathQuery, out *graphhistory.PathResult) error {
	if err := checkBounds(len(out.Nodes), MaxPathHops+1, out.Coverage, asked.Allow); err != nil {
		return err
	}
	if !asked.Links && len(out.LinkCuts) != 0 {
		return answeredWrongly("Graph history counted links that were not asked for.")
	}
	if !out.Found {
		if len(out.Nodes) != 0 || len(out.Links) != 0 {
			return answeredWrongly("Graph history returned a path that it did not find.")
		}
		return nil
	}
	if len(out.Nodes) == 0 || len(out.Links) != len(out.Nodes)-1 || len(out.Links) > cmp.Or(asked.MaxHops, MaxPathHops) {
		return answeredWrongly("Graph history returned a path that is not the length it can be.")
	}
	if out.Nodes[0].Ref != asked.From || out.Nodes[len(out.Nodes)-1].Ref != asked.To {
		return answeredWrongly("Graph history returned a path that does not join the resources it was asked to join.")
	}
	if err := checkNodes(out.Nodes); err != nil {
		return err
	}
	for i := range out.Nodes {
		if out.Nodes[i].Depth != i || slices.ContainsFunc(out.Nodes[:i], func(before graphhistory.Node) bool { return before.Ref == out.Nodes[i].Ref }) {
			return answeredWrongly("Graph history returned a path that does not cross one relationship at a time.")
		}
	}
	return checkCrossings(asked, out)
}

// checkCrossings refuses a chain whose relationships do not join its resources one after another, that it may not cross in the direction that was asked, or that were not asked for.
func checkCrossings(asked *graphhistory.PathQuery, out *graphhistory.PathResult) error {
	for i := range out.Links {
		link := &out.Links[i]
		if !crossesFrom(link, out.Nodes[i].Ref, out.Nodes[i+1].Ref, asked.Direction) {
			return answeredWrongly("Graph history returned a relationship that does not join the resources of the path, or that the path may not cross.")
		}
		if len(asked.Relationships) > 0 && !slices.Contains(asked.Relationships, link.Relationship) {
			return answeredWrongly("Graph history returned a relationship that was not asked for.")
		}
	}
	return nil
}

// crossesFrom says whether a link joins two resources of a path, and may be crossed from the first to the second: in the sense its relationship reads in when the path goes down, and
// either way when it goes any way. A link that the history stored from the second to the first and that reads from the first to the second is crossed in its sense, as one stored the other
// way round is: the sense says which. A sense the history does not define is its fault.
func crossesFrom(link *graphhistory.Link, from, to graphhistory.Ref, direction graphhistory.PathDirection) bool {
	stored := link.Source == from && link.Target == to
	reversed := link.Source == to && link.Target == from
	if !stored && !reversed {
		return false
	}
	switch link.Sense {
	case graphhistory.SenseForward:
		return stored || direction == graphhistory.PathAny
	case graphhistory.SenseInverse:
		return reversed || direction == graphhistory.PathAny
	case graphhistory.SenseSymmetric:
		return true
	}
	return false
}
