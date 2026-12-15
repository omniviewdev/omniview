package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The directions of a read of related resources, as the schema of the related tool names them.
const (
	relatedOutgoing = "outgoing"
	relatedIncoming = "incoming"
	relatedBoth     = "both"

	// resourceScopeTargetKey is the key of the scope of a resource in the target that names it to the boundary.
	resourceScopeTargetKey = "resource-scope"

	// maxRelatedLabelBytes is the most bytes of the label of an edge that an answer holds, after it was made safe to show.
	maxRelatedLabelBytes = 256
	// maxRelatedResultBytes is the most that an answer takes as [relatedEdgeBytes] counts it, before it is encoded: the bound the graph held every result to.
	maxRelatedResultBytes = 8 << 20
	// relatedSessionWait is how long a read over the limit of its session waits for one of its session's reads to end before it is refused.
	relatedSessionWait = 250 * time.Millisecond
)

// errRelatedExcluded is what the walk is told of a resource the call may not cite: it leaves the resource out, as the hub leaves out one its caller may not see.
var errRelatedExcluded = errors.New("the resource is not one the call may cite")

// ResourceGraphReader reads the resources one resource is related to, with the original invocation principal. [LiveRelated] implements it.
type ResourceGraphReader interface {
	GetRelated(context.Context, RelatedRequest) (RelatedResult, error)
}

// RelatedPool bounds the reads of the live graph that the related tool makes by the pool that the services of the graph share: the place of the principal of the call, a slot of the pool, and
// the deadline of a read. [resource.GraphHistoryAdmission] implements it.
type RelatedPool interface {
	Run(ctx context.Context, run func(context.Context) error) error
}

// RelatedRequest bounds one read of the resources a resource is related to. A zero Limit requests the whole result; a positive one is the most edges the answer holds, and what it leaves out is
// said. Types are the types the lane of the call advertises a get tool for: the call reads and cites no other.
type RelatedRequest struct {
	PluginID         string
	Reference        resourcev2.ResourceReference
	Route            resourcev2.AccessRoute
	Direction        string
	RelationshipType *string
	Limit            int
	Types            map[string]RouteType
}

// RelatedResult is the edges a read found, and whether a bound cut them.
type RelatedResult struct {
	Edges     []RelatedEdge
	Truncated bool
}

// RelatedEdge is a relationship between two resources, read from the one to the other.
type RelatedEdge struct {
	Source RelatedNode                 `json:"source"`
	Target RelatedNode                 `json:"target"`
	Type   resourcev2.RelationshipType `json:"type"`
	Label  string                      `json:"label"`
}

// RelatedNode is a resource of an answer: the plugin that serves it, the reference of it and the route it was read on.
type RelatedNode struct {
	PluginID  string                       `json:"pluginId"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Route     resourcev2.AccessRoute       `json:"route"`
}

// MarshalJSON adds the key the host issues for the resource, so that a client never makes one.
func (n RelatedNode) MarshalJSON() ([]byte, error) {
	key, err := resourcev2.AddressKey(n.Reference.Address)
	if err != nil {
		return nil, err
	}
	if n.Reference.Address.Scope == nil {
		n.Reference.Address.Scope = []resourcev2.ScopeEntry{}
	}
	type node RelatedNode
	return json.Marshal(struct {
		node

		Key string `json:"key"`
	}{node: node(n), Key: key})
}

// LiveRelated reads what a resource is related to from the live graph of its connection, for the agent's related tool: the walk of the graph the host keeps for a connection that
// has no history, one step from the resource. It reads for the call that was admitted and for no other: the resource the call names is admitted first, as the relay's authority requires,
// and the walk reads and shows only what the get tool of each type would: the types its lane advertises, in the scopes of their capabilities. A resource that the call may not cite, or that
// cannot be shown to an agent as it is, is left out of the walk before anything counts it, so that neither the edges, nor the nodes, nor what truncation says depend on it. The agent reads
// no recorded history: the hub does not answer an agent until the host gives its policy a rule for one.
type LiveRelated struct {
	live     graphquery.Live
	boundary *invocation.Boundary
	validate func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error
	pool     RelatedPool
	sessions relatedSessions
	maxBytes int
}

var _ ResourceGraphReader = (*LiveRelated)(nil)

// NewLiveRelated returns the reader of the related tool over the live graph of the host. validate checks a reference against the binding of its route: the controller's
// ValidateReference. The pool bounds the reads as the reads of the other services of the graph are bounded; one session of an agent holds no more of it than its kind may.
func NewLiveRelated(
	live graphquery.Live, boundary *invocation.Boundary, validate func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error, pool RelatedPool,
) *LiveRelated {
	return &LiveRelated{
		live: live, boundary: boundary, validate: validate, pool: pool,
		sessions: relatedSessions{mu: sync.Mutex{}, held: make(map[string]*sessionReads), wait: relatedSessionWait}, maxBytes: maxRelatedResultBytes,
	}
}

// GetRelated reads the edges that read from the resource, to it, or both ways, one step, in at most the limit of the request.
func (r *LiveRelated) GetRelated(ctx context.Context, request RelatedRequest) (RelatedResult, error) {
	var none RelatedResult
	up, down, err := relatedSweeps(request)
	if err != nil {
		return none, err
	}
	reach := relatedReach{types: request.Types}
	if !reach.cites(request.Reference) || !safeReference(request.PluginID, request.Route, request.Reference) {
		return none, resourcev2.NewError(codeInvalidRequest, "Graph reference is not one this tool reads.")
	}
	if !reach.enumerates(request.Reference) {
		return none, resourcev2.NewError(codeUnsupported, "Graph relationships are not available for a type that this tool cannot list.")
	}
	admitted, err := r.admit(ctx, request.PluginID, request.Route, request.Reference)
	if err != nil {
		return none, err
	}
	call, _ := invocation.FromContext(admitted)
	release, err := r.sessions.take(admitted, call.Principal().Session())
	if err != nil {
		return none, err
	}
	defer release()
	var result RelatedResult
	err = r.pool.Run(admitted, func(ctx context.Context) error {
		answer, walkErr := r.live.Neighbourhood(ctx, r.walk(request, reach, up, down))
		if walkErr != nil {
			return walkErr
		}
		var citeErr error
		result, citeErr = r.cite(request, answer)
		return citeErr
	})
	if err != nil {
		return none, err
	}
	return result, nil
}

// relatedSweeps says how far the walk follows the edges up and down for the direction of a call, and refuses a limit or a direction that is not one.
func relatedSweeps(request RelatedRequest) (int, int, error) {
	if request.Limit < 0 || request.Limit > graphquery.MaxRelated {
		return 0, 0, resourcev2.NewError(codeInvalidRequest, "Graph related limit must be between zero and 10000.")
	}
	switch request.Direction {
	case relatedOutgoing:
		return 0, 1, nil
	case relatedIncoming:
		return 1, 0, nil
	case relatedBoth:
		return 1, 1, nil
	}
	return 0, 0, resourcev2.NewError(codeInvalidRequest, "Graph direction must be outgoing, incoming, or both.")
}

// walk is what the live graph is asked: the neighbourhood of the resource, in the bound of one, over only what the call may read. Every resource it would count is asked of the admission of the
// call first, and a type or a scope the call may not read is not listed.
func (r *LiveRelated) walk(request RelatedRequest, reach relatedReach, up, down int) graphquery.LiveRequest {
	live := graphquery.LiveRequest{
		Operation: opGraphRelated, Target: graphquery.Target{PluginID: request.PluginID, Route: request.Route, Reference: &request.Reference}, Up: up, Down: down,
		Relationships: nil, MaxNodes: graphquery.MaxNeighbourhoodNodes, Reads: reach.lists, ReadScopes: reach.scopes,
		Admit: func(ctx context.Context, reference resourcev2.ResourceReference) error {
			if !reach.cites(reference) || !safeReference(request.PluginID, request.Route, reference) {
				return errRelatedExcluded
			}
			_, err := r.admit(ctx, request.PluginID, request.Route, reference)
			return err
		},
	}
	if request.RelationshipType != nil {
		live.Relationships = []string{*request.RelationshipType}
	}
	return live
}

// relatedUnreadWords is what a call is told when the connection refused to list a population that the walk tried, which can hold some of what it asked for. The walk tries only what the call may
// read, in the scopes that it may read it, so that a population it reports reveals nothing that the call may not see.
const relatedUnreadWords = "The related resources cannot be listed completely: the connection refused to list a type that holds some of them."

// cite makes the edges of the resource from what the walk found. The first node of the answer is the resource itself, and an edge that the walk found between two others is not one of its
// edges. Every node of the answer was admitted by the walk. Truncation is what the caller did not choose: the depth of a call is its own scope, and what the call may not read the walk does not
// list, so that it is neither cut nor told.
func (r *LiveRelated) cite(request RelatedRequest, answer graphquery.LiveNeighbourhood) (RelatedResult, error) {
	const root = 0
	var none RelatedResult
	if len(answer.Unread) > 0 {
		return none, resourcev2.NewError("UNAVAILABLE", relatedUnreadWords)
	}
	if answer.ProviderOnly && !answer.Computed {
		return none, resourcev2.NewError(codeUnsupported, "Graph declaration requires provider-side relationship resolution.")
	}
	truncated := answer.ProviderOnly || slices.ContainsFunc(answer.Truncation.Causes, func(cause graphquery.Cause) bool { return cause != graphquery.CauseDepth })
	node := func(position int) RelatedNode {
		cited := answer.Nodes[position].Resource
		return RelatedNode{PluginID: cited.PluginID, Reference: *cited.Reference, Route: cited.Route}
	}
	labels := make(map[string]string)
	budget := relatedBudget{used: 0, limit: r.maxBytes}
	edges := make([]RelatedEdge, 0, len(answer.Edges))
	for _, edge := range answer.Edges {
		if !relatesTo(edge, root, request.Direction) || !safeText(edge.Type) {
			continue
		}
		if request.Limit > 0 && len(edges) >= request.Limit {
			truncated = true
			break
		}
		label, made := labels[edge.Label]
		if !made {
			label = clipText(agentout.Plain(agentout.Redact(edge.Label)), maxRelatedLabelBytes)
			labels[edge.Label] = label
		}
		cited := RelatedEdge{Source: node(edge.Source), Target: node(edge.Target), Type: resourcev2.RelationshipType(edge.Type), Label: label}
		if err := budget.charge(cited); err != nil {
			return none, err
		}
		edges = append(edges, cited)
	}
	return RelatedResult{Edges: edges, Truncated: truncated}, nil
}

// relatesTo says whether an edge is one of the resource of the direction named: it reads from the resource for outgoing, to it for incoming, and either for both. An edge of the symmetric sense
// reads both ways, and its ends are in the order the history stored them, so it is an edge of each of its ends for every direction.
func relatesTo(edge graphquery.Edge, root int, direction string) bool {
	from, to := edge.Source == root, edge.Target == root
	if edge.Sense == graphquery.SenseSymmetric {
		return from || to
	}
	return (from && direction != relatedIncoming) || (to && direction != relatedOutgoing)
}

// admit admits a resource for the operation the call is bound to, as the boundary of the host admits one: the call may name it, it is a valid address, the route is explicit, and
// the binding of the route knows it.
func (r *LiveRelated) admit(ctx context.Context, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) (context.Context, error) {
	admitted, err := r.boundary.Admit(ctx, opGraphRelated, referenceTarget(pluginID, route, reference))
	if err != nil {
		return admitted, err
	}
	if err = resourcev2.ValidateAddress(reference.Address); err != nil {
		return admitted, err
	}
	if route.Connection == "" {
		return admitted, resourcev2.NewError(codeInvalidRequest, "connection route is required")
	}
	return admitted, r.validate(admitted, pluginID, route, reference)
}

// referenceTarget names a resource to the boundary of the host, as the target of the call that cites it is named.
func referenceTarget(pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) invocation.Target {
	// The scope holds only strings, so it always encodes.
	encoded, _ := json.Marshal(reference.Address.Scope)
	return invocation.Target{
		Provider: pluginID, Connection: route.Connection, ResourceType: reference.Address.Type, Object: reference.Address.ID, Action: "",
		Scope: map[string]string{resourceScopeTargetKey: string(encoded), resourceAuthorityField: reference.Address.Authority},
	}
}

// safeText says whether text is one that an agent may be shown as it is: nothing in it would be removed or defused by [agentout.Plain], and no credential in it would be found by
// [agentout.Redact]. A name or an identifier that fails is left out of an answer and never altered, since an altered one names another resource.
func safeText(text string) bool {
	return agentout.Plain(text) == text && agentout.Redact(text) == text
}

// safeReference says whether every string that an answer repeats of a resource is safe to show, and its incarnation is no longer than a tool takes one.
func safeReference(pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) bool {
	address := reference.Address
	if reference.Incarnation != nil && (len(*reference.Incarnation) > resourceIncarnationMaxLength || !safeText(*reference.Incarnation)) {
		return false
	}
	for _, text := range [...]string{pluginID, route.Connection, address.Provider, address.Authority, address.Type, address.ID} {
		if !safeText(text) {
			return false
		}
	}
	return !slices.ContainsFunc(address.Scope, func(entry resourcev2.ScopeEntry) bool { return !safeText(entry.Dimension) || !safeText(entry.Value) })
}

// clipText cuts text to at most limit bytes, at the start of a character.
func clipText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}

// relatedBudget counts what an answer takes before it is encoded, and refuses the edge that takes it over its limit. What an edge takes is charged for its strings at the most that each takes
// encoded, twice for the key a node repeats of its address, so that a resource that is repeated in many edges is paid for in each.
type relatedBudget struct {
	used, limit int
}

func (b *relatedBudget) charge(edge RelatedEdge) error {
	b.used += relatedEdgeBytes(edge)
	if b.used > b.limit {
		return resourcev2.NewError("RESOURCE_LIMIT", "Graph result byte limit reached.")
	}
	return nil
}

// What an answer is charged for, as the graph charged a result: a fixed share for each edge, node and scope entry, and for each byte of a string the most it takes encoded. A byte of the text of an edge
// can take six bytes when it is escaped, and a byte of the address of a node is encoded in its reference and again in its key, and escaped in each.
const (
	relatedEdgeBytesFixed  = 128
	relatedNodeBytesFixed  = 1024
	relatedScopeBytesFixed = 192
	relatedEscapedBytes    = 6
	relatedRepeatedBytes   = 24
)

func relatedEdgeBytes(edge RelatedEdge) int {
	return relatedEdgeBytesFixed + relatedEscapedBytes*(len(edge.Type)+len(edge.Label)) + relatedNodeBytes(edge.Source) + relatedNodeBytes(edge.Target)
}

func relatedNodeBytes(node RelatedNode) int {
	address := node.Reference.Address
	bytes := relatedNodeBytesFixed + relatedRepeatedBytes*(len(node.PluginID)+len(node.Route.Connection)+len(address.Provider)+len(address.Authority)+len(address.Type)+len(address.ID))
	if node.Reference.Incarnation != nil {
		bytes += relatedRepeatedBytes * len(*node.Reference.Incarnation)
	}
	for _, entry := range address.Scope {
		bytes += relatedScopeBytesFixed + relatedRepeatedBytes*(len(entry.Dimension)+len(entry.Value))
	}
	return bytes
}

// relatedSessions holds the reads of one session of an agent to what its kind may run at once ([access.CallLimit]). The pool of the graph services accounts by principal, and every call of a
// session is made as a principal of its own, so that the pool alone does not hold three calls of one session to two: a session that asks in parallel waits behind its own reads.
type relatedSessions struct {
	mu   sync.Mutex
	held map[string]*sessionReads
	// wait is how long a read over the limit waits for one of the session's reads to end; none refuses it at once.
	wait time.Duration
}

// sessionReads are the reads of one session: its places, and how many reads hold or wait for one.
type sessionReads struct {
	places chan struct{}
	users  int
}

// take takes a place of the session for one read, and answers what gives it back. A principal that is not a session of an agent has none to hold: the pool holds it.
func (s *relatedSessions) take(ctx context.Context, session string) (func(), error) {
	if session == "" {
		return func() {}, nil
	}
	s.mu.Lock()
	reads := s.held[session]
	if reads == nil {
		reads = &sessionReads{places: make(chan struct{}, access.CallLimit(invocation.KindAgent)), users: 0}
		s.held[session] = reads
	}
	reads.users++
	s.mu.Unlock()
	leave := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if reads.users--; reads.users == 0 {
			delete(s.held, session)
		}
	}
	release := func() {
		<-reads.places
		leave()
	}
	select {
	case reads.places <- struct{}{}:
		return release, nil
	default:
	}
	if s.wait > 0 {
		timer := time.NewTimer(s.wait)
		defer timer.Stop()
		select {
		case reads.places <- struct{}{}:
			return release, nil
		case <-timer.C:
		case <-ctx.Done():
			leave()
			return nil, ctx.Err()
		}
	}
	leave()
	return nil, resourcev2.NewError("RESOURCE_LIMIT", "Too many related reads of this session are running.")
}
