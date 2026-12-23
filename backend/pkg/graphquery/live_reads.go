package graphquery

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Only a call whose reach was admitted and whose connection has no history can take the live arm.
// In particular, an outage, a stale anchor or a refused connection must not try a second backend.
func (c *call) useLive(at Instant, err error) (bool, error) {
	if err == nil {
		return false, nil
	}
	var none noRecordError
	if !errors.As(err, &none) {
		return false, err
	}
	// A contribution does not walk the subject's connection: nothing of it but the subject is the contributor's to be told.
	if c.contributes() {
		if at != "" {
			return false, none.words
		}
		return true, nil
	}
	// Live demand belongs to one connection. An allow list covering another connection must
	// neither grant this connection its scopes nor disappear from what would be a union read.
	if at != "" || c.recorded || c.hub.live == nil || c.target.Route.Connection == "" || len(c.reach.Connections()) != 1 {
		return false, none.words
	}
	return true, nil
}

func (c *call) liveRequest(target Target, relationships []string) LiveRequest {
	var request LiveRequest
	request.Operation, request.Target, request.Relationships = c.operation, target, relationships
	request.Admit = c.liveAdmit
	return request
}

// No recording means no recorded population to require. A known scope restriction still applies.
func (c *call) liveAdmit(ctx context.Context, ref resourcev2.ResourceReference) error {
	_, why := c.reach.Ref(c.target.PluginID, c.target.Route, ref)
	if why != access.Reads && why != access.NotObserved && why != access.NeverRecorded {
		return notFound()
	}
	return c.hub.admit(ctx, c.operation, access.Location{PluginID: c.target.PluginID, Route: c.target.Route, Reference: ref})
}

func brokenLive() error {
	return answeredWrongly("The live graph returned an answer that breaks what was asked.")
}

// Rebuild the page rather than passing through a watermark, skipped connection or history metadata.
func (c *call) livePage(unread []Unread, cut Truncation) (Page, error) {
	if len(unread) > MaxUnobserved || cut.Truncated != (len(cut.Causes) > 0) {
		return Page{}, brokenLive()
	}
	for _, gap := range unread {
		if gap.Connection != c.target.Route.Connection || gap.Type == "" || !ValidText(gap.Type) || gap.Reason != UnreadPending && gap.Reason != UnreadRefused {
			return Page{}, brokenLive()
		}
	}
	for _, cause := range cut.Causes {
		switch cause {
		case CauseDepth, CauseNodes, CauseEdges, CauseFanOut, CauseRows, CauseScan:
		default:
			return Page{}, brokenLive()
		}
	}
	if cut.Causes == nil {
		cut.Causes = []Cause{}
	}
	var coverage Coverage
	coverage.Partial, coverage.Unread = len(unread) > 0, unread
	coverage.Unobserved, coverage.Skipped = []Population{}, []Skipped{}
	return Page{Next: "", Coverage: coverage, Truncation: cut, Settled: ""}, nil
}

func liveEnd(node *Node, asked *resourcev2.ResourceReference) bool {
	if node.Unresolved || node.Resource.Reference == nil || node.Resource.AddressKey != mustKey(asked) {
		return false
	}
	if !namesIncarnation(asked) {
		return true
	}
	got := node.Resource.Reference.Incarnation
	// The live walk checks the native token before projecting the node. Only a token
	// the graph cannot represent is omitted from that projection.
	if !graphhistory.ValidText(*asked.Incarnation) {
		return got == nil
	}
	return got != nil && *got == *asked.Incarnation
}

func (c *call) checkLiveNode(ctx context.Context, node *Node, attributes []string) error {
	r := &node.Resource
	if r.Reference == nil || r.PluginID != c.target.PluginID || r.Route != c.target.Route || r.Part != nil || r.Handle != "" || node.Stub != nil {
		return brokenLive()
	}
	key, err := resourcev2.AddressKey(r.Reference.Address)
	if err != nil || key != r.AddressKey || checkFacts(node.Attributes, attributes) != nil {
		return brokenLive()
	}
	if node.Unresolved {
		if node.State != NodeRemoved || r.Reference.Incarnation != nil || len(node.Attributes) > 0 && string(node.Attributes) != "{}" {
			return brokenLive()
		}
	} else if node.State != NodeLive {
		return brokenLive()
	}
	return c.liveAdmit(ctx, *r.Reference)
}

func (c *call) showLiveNode(ctx context.Context, node *Node, attributes []string) error {
	if err := c.checkLiveNode(ctx, node, attributes); err != nil {
		return err
	}
	resource, err := c.shown(node.Resource)
	if err != nil {
		return err
	}
	node.Resource = resource
	return nil
}

func liveEdgeOf(edge *Edge, size int, relationships []string) bool {
	if edge.Source < 0 || edge.Source >= size || edge.Target < 0 || edge.Target >= size || edge.Type == "" || !ValidText(edge.Type) || !ValidText(edge.Label) ||
		len(relationships) > 0 && !slices.Contains(relationships, edge.Type) || !validLiveSense(edge.Sense) ||
		len(edge.Attributes) > 0 && graphhistory.ValidateEdgeAttributes(edge.Attributes) != nil {
		return false
	}
	edge.Origin, edge.Via, edge.From, edge.To, edge.Conflict = OriginLive, nil, "", "", false
	return true
}

func validLiveSense(s Sense) bool {
	return s == SenseForward || s == SenseInverse || s == SenseSymmetric
}

func liveCrossing(edge *Edge, from, to int, either bool) bool {
	return edge.Source == from && edge.Target == to || (either || edge.Sense == SenseSymmetric) && edge.Source == to && edge.Target == from
}

func liveBound(n Count, bound int, cut Truncation) bool {
	return n.N >= 0 && n.N <= bound && (!n.AtLeast || slices.Contains(cut.Causes, CauseScan))
}

func validLiveCounts(request *NeighbourhoodRequest, out *LiveNeighbourhood) bool {
	counts := out.Counts
	if !request.Counts {
		return counts == nil
	}
	bound := MaxCount
	if request.CountBy != "" {
		bound = MaxTally
	}
	if counts == nil || counts.Reason != "" || counts.Total == nil || !liveBound(*counts.Total, bound, out.Truncation) ||
		len(counts.ByRelationship) > counts.Total.N || len(counts.ByAttribute) > counts.Total.N {
		return false
	}
	n := 0
	for _, g := range counts.ByRelationship {
		if !validLiveSense(g.Sense) || g.Direction != CountUp && g.Direction != CountDown || g.Type == "" || !ValidText(g.Type) ||
			g.Relationship == "" || !ValidText(g.Relationship) || len(request.Relationships) > 0 && !slices.Contains(request.Relationships, g.Relationship) ||
			!liveBound(g.Count, bound, out.Truncation) || g.Count.AtLeast != counts.Total.AtLeast {
			return false
		}
		n += g.Count.N
	}
	if n != counts.Total.N || request.CountBy == "" {
		return n == counts.Total.N && len(counts.ByAttribute) == 0
	}
	n = 0
	for _, g := range counts.ByAttribute {
		if !liveBound(g.Count, bound, out.Truncation) || g.Count.AtLeast != counts.Total.AtLeast ||
			len(g.Value) > graphhistory.MaxAttributesBytes || len(g.Value) > 0 && !json.Valid(g.Value) {
			return false
		}
		n += g.Count.N
	}
	return n == counts.Total.N
}

func (c *call) livePath(ctx context.Context, query PathRequest) (Path, error) {
	for _, end := range []*Target{&query.From, &query.To} {
		if end.PluginID != c.target.PluginID || end.Route != c.target.Route || c.liveAdmit(ctx, *end.Reference) != nil {
			return Path{}, cmp.Or(ctx.Err(), notFound())
		}
	}
	request := c.liveRequest(query.From, query.Relationships)
	request.Down = cmp.Or(query.Hops, MaxPathHops)
	if query.Direction == PathAny {
		request.Up = request.Down
	}
	out, err := c.hub.live.Path(ctx, request, *query.To.Reference)
	if err != nil {
		return Path{}, c.liveWords(ctx, err)
	}
	out.Page, err = c.livePage(out.Coverage.Unread, out.Truncation)
	if err != nil {
		return Path{}, err
	}
	if !out.Found {
		if len(out.Nodes) != 0 || len(out.Edges) != 0 {
			return Path{}, brokenLive()
		}
		out.Nodes, out.Edges = []Node{}, []Edge{}
		return out, nil
	}
	return c.liveChain(ctx, &query, request, out)
}

func (c *call) liveChain(ctx context.Context, query *PathRequest, request LiveRequest, out Path) (Path, error) {
	if len(out.Nodes) == 0 || len(out.Edges) != len(out.Nodes)-1 || len(out.Edges) > request.Down ||
		!liveEnd(&out.Nodes[0], query.From.Reference) || !liveEnd(&out.Nodes[len(out.Nodes)-1], query.To.Reference) {
		return Path{}, brokenLive()
	}
	for i := range out.Nodes {
		node := &out.Nodes[i]
		if node.Depth != i || slices.ContainsFunc(out.Nodes[:i], func(before Node) bool { return before.Resource.AddressKey == node.Resource.AddressKey }) {
			return Path{}, brokenLive()
		}
		if err := c.showLiveNode(ctx, node, nil); err != nil {
			return Path{}, err
		}
	}
	for i := range out.Edges {
		edge := &out.Edges[i]
		if !liveEdgeOf(edge, len(out.Nodes), query.Relationships) || !liveCrossing(edge, i, i+1, request.Up > 0) {
			return Path{}, brokenLive()
		}
	}
	return out, nil
}

func (c *call) liveExplain(ctx context.Context, request *ExplainRequest) (Explanation, error) {
	path, err := c.livePath(ctx, PathRequest{From: request.From, To: request.To, Direction: PathAny, At: "", Hops: cmp.Or(request.Hops, DefaultExplainHops), Relationships: nil})
	if resourcev2.ErrorCode(err) == "NOT_FOUND" {
		return c.unexplained(ExplainOutOfReach, nil)
	}
	if err != nil {
		return Explanation{}, err
	}
	out := Explanation{Page: path.Page, Related: path.Found, Reason: "", Nodes: path.Nodes, Edges: path.Edges}
	if !out.Related {
		out.Reason = ExplainUnrelated
		// Only depth leaves every route within the requested hops exhausted.
		if out.Coverage.Partial || slices.ContainsFunc(out.Truncation.Causes, func(c Cause) bool { return c != CauseDepth }) {
			out.Reason = ExplainNotRecorded
		}
	}
	return out, nil
}

func (c *call) liveLinked(ctx context.Context, query *LinkedRequest) (Linked, error) {
	if c.contributes() {
		return c.subjectLinked(ctx, query)
	}
	roots := query.Roots
	if query.Target.Reference != nil {
		roots = []resourcev2.ResourceReference{*query.Target.Reference}
	}
	answers := make([]LinkedRoot, len(roots))
	admitted := make([]resourcev2.ResourceReference, 0, len(roots))
	positions := make([]int, 0, len(roots))
	for i, root := range roots {
		answers[i].Nodes, answers[i].Edges = []Node{}, []Edge{}
		if query.omitted&(1<<i) == 0 && c.liveAdmit(ctx, root) == nil {
			admitted, positions = append(admitted, root), append(positions, i)
		}
	}
	if err := ctx.Err(); err != nil {
		return Linked{}, err
	}
	var out Linked
	var keys []LiveKeys
	var rest []LiveRest
	limit := cmp.Or(query.PerRoot, DefaultLinkedPerRoot)
	c.beginLinks(ctx, query.Links, query.Relationships)
	if len(admitted) > 0 {
		target := query.Target
		target.Reference = &admitted[0]
		request := c.liveRequest(target, query.Relationships)
		request.Up, request.Down, request.Attributes, request.MaxNodes = 1, 1, query.Attributes, limit
		// What a key joins a root to is listed after what the walk lists, and is told apart from all that the walk counted, which it names without listing more.
		request.Keys = c.link != nil
		walked, err := c.hub.live.Linked(ctx, request, admitted, query.Types)
		if err != nil {
			return Linked{}, c.liveWords(ctx, err)
		}
		out, keys, rest = walked.Linked, walked.Keys, walked.Rest
		if len(out.Roots) != len(admitted) {
			return Linked{}, brokenLive()
		}
		for i := range out.Roots {
			root := &out.Roots[i]
			if err = c.liveLinkedRoot(ctx, root, &request, query.Types, out.Truncation); err != nil {
				return Linked{}, err
			}
			answers[positions[i]] = *root
		}
	}
	if query.Target.Reference != nil && !answers[0].Found {
		return Linked{}, notFound()
	}
	page, err := c.livePage(out.Coverage.Unread, out.Truncation)
	if err != nil {
		return Linked{}, err
	}
	// The port saw neither the slots restored here nor the handles added by shown.
	out.Page, out.Roots = page, answers
	if c.link != nil {
		walked := liveJoin{roots: admitted, positions: positions, keys: keys, rest: rest, types: query.Types, limit: limit}
		if err = c.completeLive(ctx, &walked, &out); err != nil {
			return Linked{}, c.words(ctx, err)
		}
	}
	if err = CheckLiveLinkedDelivery(&out, nil); err != nil {
		return Linked{}, c.liveWords(ctx, err)
	}
	return out, nil
}

// CheckLiveLinkedDelivery charges the encoded page and each slot without buffering a second
// copy of the batch. The live port names one slot just before charging it, so it can stop
// building an oversized answer early. The Hub checks the finished slots with name nil.
func CheckLiveLinkedDelivery(out *Linked, name func(i int, root *LinkedRoot) error) error {
	// Linked embeds Page. Add the roots field and one comma between adjacent slots.
	used := liveLinkedBytes(len(`,"roots":[]`) + max(0, len(out.Roots)-1))
	if err := used.charge(&out.Page); err != nil {
		return err
	}
	for i := range out.Roots {
		root := &out.Roots[i]
		if name != nil {
			if err := name(i, root); err != nil {
				return err
			}
		}
		if err := used.charge(root); err != nil {
			return err
		}
	}
	return nil
}

type liveLinkedBytes int

func (n *liveLinkedBytes) Write(p []byte) (int, error) {
	*n += liveLinkedBytes(len(p))
	return len(p), nil
}

func (n *liveLinkedBytes) charge(value any) error {
	if err := json.NewEncoder(n).Encode(value); err != nil {
		return err
	}
	*n-- // Encode appends a newline that is not part of the value.
	if *n > MaxLiveResultBytes {
		return resourcev2.NewError("RESOURCE_LIMIT", "Graph result delivery limit reached.")
	}
	return nil
}

func (c *call) liveLinkedRoot(ctx context.Context, root *LinkedRoot, request *LiveRequest, types []string, cut Truncation) error {
	if len(root.Nodes) != len(root.Edges) || len(root.Nodes) > request.MaxNodes || !liveBound(root.Count, MaxCount, cut) ||
		root.Count.N < len(root.Nodes) || !root.Found && (root.Count.N != 0 || root.Count.AtLeast) {
		return brokenLive()
	}
	if len(root.Nodes) == 0 {
		root.Nodes, root.Edges = []Node{}, []Edge{}
	}
	for i := range root.Nodes {
		node, edge := &root.Nodes[i], &root.Edges[i]
		if node.Resource.Reference == nil || !slices.Contains(types, node.Resource.Reference.Address.Type) || node.Depth != 1 && node.Depth != -1 ||
			!liveEdgeOf(edge, len(root.Nodes)+1, request.Relationships) {
			return brokenLive()
		}
		from, to := 0, i+1
		if node.Depth < 0 {
			from, to = to, from
		}
		if !liveCrossing(edge, from, to, false) {
			return brokenLive()
		}
		if err := c.showLiveNode(ctx, node, request.Attributes); err != nil {
			return err
		}
	}
	return nil
}

func (c *call) liveDependents(ctx context.Context, query *DependentsRequest, depth int) (Dependents, error) {
	if c.liveAdmit(ctx, *query.Target.Reference) != nil {
		return Dependents{}, cmp.Or(ctx.Err(), notFound())
	}
	up, down := dependencyWalks(query.Relationships)
	request := c.liveRequest(query.Target, slices.Concat(up, down))
	request.Up, request.Down = depth, depth
	out, err := c.hub.live.Dependents(ctx, request, up, down)
	if err != nil {
		return Dependents{}, c.liveWords(ctx, err)
	}
	bound := MaxTally
	if depth == 1 {
		bound = MaxCount
	}
	if len(up) > 0 && len(down) > 0 {
		bound *= dependentWalkCount
	}
	if out.Total == nil || out.Reason != "" || !liveBound(*out.Total, bound, out.Truncation) || len(out.ByType) > out.Total.N {
		return Dependents{}, brokenLive()
	}
	n := 0
	for i, row := range out.ByType {
		if row.Type == "" || !ValidText(row.Type) || i > 0 && out.ByType[i-1].Type >= row.Type || !liveBound(row.Count, bound, out.Truncation) || row.Count.AtLeast != out.Total.AtLeast {
			return Dependents{}, brokenLive()
		}
		n += row.Count.N
	}
	if n != out.Total.N {
		return Dependents{}, brokenLive()
	}
	out.Page, err = c.livePage(out.Coverage.Unread, out.Truncation)
	if err != nil {
		return Dependents{}, err
	}
	return out, nil
}

// subjectLinked is what a subject that no history holds is linked to of a contributor's resources: the keys that the index holds of the subject, joined with what the contributor reads. The call
// was admitted to the subject before the history said that it records nothing of it.
func (c *call) subjectLinked(ctx context.Context, query *LinkedRequest) (Linked, error) {
	subject := *query.Target.Reference
	key, err := resourcev2.AddressKey(subject.Address)
	if err != nil {
		return Linked{}, notFound()
	}
	var observed graphhistory.Coverage
	var whole graphhistory.Truncation
	page, err := c.pageOf("", observed, whole, "")
	if err != nil {
		return Linked{}, err
	}
	answer := Linked{Page: page, Roots: []LinkedRoot{{Found: true, Nodes: []Node{}, Edges: []Edge{}, Count: Count{N: 0, AtLeast: false}}}, unfollowed: false}
	c.anchor = nil
	c.useReach(access.Reach{})
	c.beginLinks(ctx, query.Links, query.Relationships)
	if c.link == nil {
		answer.unfollowed = true
		return answer, nil
	}
	if err = c.reachLinked(ctx); err != nil {
		return Linked{}, err
	}
	join := c.linkedJoiner("", false)
	named := Resource{PluginID: c.target.PluginID, Subject: resourcev2.Subject{Route: c.target.Route, Reference: &subject, Part: nil}, AddressKey: key, Handle: ""}
	read := join.recordedKeys(&named)
	found, err := join.endsOf(ctx, named, &read, query.Types)
	if err != nil {
		return Linked{}, c.words(ctx, err)
	}
	root := &answer.Roots[0]
	// With no key of the subject in the index, nothing says what it is linked to.
	found.lower = read.read == nil || c.namePending(&answer.Coverage, query.Types)
	appendEnds(&answer.Truncation, root, &found, nil, cmp.Or(query.PerRoot, DefaultLinkedPerRoot), true)
	root.Count.AtLeast = root.Count.AtLeast || found.lower
	if err = c.showEnds(root, 0); err != nil {
		return Linked{}, err
	}
	c.linkCoverage(&answer.Coverage, true, false)
	return answer, ctx.Err()
}
