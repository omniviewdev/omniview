package mcprelay

import (
	"context"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The directions of a read of related resources, as the schema of the related tool names them.
const (
	relatedOutgoing = "outgoing"
	relatedIncoming = "incoming"
	relatedBoth     = "both"

	// resourceScopeTargetKey is the key of the scope of a resource in the target that names it to the boundary.
	resourceScopeTargetKey = "resource-scope"
)

// ResourceGraphReader reads the resources one resource is related to, with the original invocation principal. [LiveRelated] implements it.
type ResourceGraphReader interface {
	GetRelated(context.Context, RelatedRequest) (RelatedResult, error)
}

// RelatedRequest bounds one read of the resources a resource is related to. A zero Limit requests the whole result; a positive one cuts it, and says so.
type RelatedRequest struct {
	PluginID         string
	Reference        resourcev2.ResourceReference
	Route            resourcev2.AccessRoute
	Direction        string
	RelationshipType *string
	Limit            int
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
// has no history, one step from the resource. It reads for the call that was admitted and for no other: the resource the call names is admitted first, as the relay's authority
// requires, and every resource the answer cites is admitted again for the operation the call is bound to before the answer is returned, so that one the call may not name fails the read.
// The agent reads no recorded history: the hub does not answer an agent until the host gives its policy a rule for one.
type LiveRelated struct {
	live     graphquery.Live
	boundary *invocation.Boundary
	validate func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error
}

var _ ResourceGraphReader = (*LiveRelated)(nil)

// NewLiveRelated returns the reader of the related tool over the live graph of the host. validate checks a reference against the binding of its route: the controller's
// ValidateReference.
func NewLiveRelated(
	live graphquery.Live, boundary *invocation.Boundary, validate func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error,
) *LiveRelated {
	return &LiveRelated{live: live, boundary: boundary, validate: validate}
}

// GetRelated reads the edges that read from the resource, to it, or both ways, one step, in at most the limit of the request.
func (r *LiveRelated) GetRelated(ctx context.Context, request RelatedRequest) (RelatedResult, error) {
	var none RelatedResult
	if request.Limit < 0 || request.Limit > graphquery.MaxRelated {
		return none, resourcev2.NewError(codeInvalidRequest, "Graph related limit must be between zero and 10000.")
	}
	var up, down int
	switch request.Direction {
	case relatedOutgoing:
		down = 1
	case relatedIncoming:
		up = 1
	case relatedBoth:
		up, down = 1, 1
	default:
		return none, resourcev2.NewError(codeInvalidRequest, "Graph direction must be outgoing, incoming, or both.")
	}
	ctx, err := r.admit(ctx, request.PluginID, request.Route, request.Reference)
	if err != nil {
		return none, err
	}
	live := graphquery.LiveRequest{
		Operation: opGraphRelated, Target: graphquery.Target{PluginID: request.PluginID, Route: request.Route, Reference: &request.Reference}, Up: up, Down: down,
		Relationships: nil, MaxNodes: graphquery.MaxNeighbourhoodNodes, Admit: nil,
	}
	if request.RelationshipType != nil {
		live.Relationships = []string{*request.RelationshipType}
	}
	answer, err := r.live.Neighbourhood(ctx, live)
	if err != nil {
		return none, err
	}
	return r.cite(ctx, request, answer)
}

// cite makes the edges of the resource from what the walk found, and admits again every resource they cite. The first node of the answer is the resource itself, and an edge that
// the walk found between two others is not one of its edges.
func (r *LiveRelated) cite(ctx context.Context, request RelatedRequest, answer graphquery.LiveNeighbourhood) (RelatedResult, error) {
	const root = 0
	outgoing, incoming := request.Direction != relatedIncoming, request.Direction != relatedOutgoing
	// One fresh sequential pass of admissions: the catalog of the route is read once for it, and never kept past it.
	ctx = resource.WithAdmissionBatch(ctx)
	admitted := make([]bool, len(answer.Nodes))
	node := func(position int) (RelatedNode, error) {
		cited := answer.Nodes[position].Resource
		if !admitted[position] && position != root {
			if _, err := r.admit(ctx, cited.PluginID, cited.Route, *cited.Reference); err != nil {
				return RelatedNode{}, err
			}
		}
		admitted[position] = true
		return RelatedNode{PluginID: cited.PluginID, Reference: *cited.Reference, Route: cited.Route}, nil
	}
	result := RelatedResult{Edges: make([]RelatedEdge, 0, len(answer.Edges)), Truncated: answer.Truncation.Truncated}
	for _, edge := range answer.Edges {
		if (edge.Source != root || !outgoing) && (edge.Target != root || !incoming) {
			continue
		}
		source, err := node(edge.Source)
		if err != nil {
			return RelatedResult{}, err
		}
		target, err := node(edge.Target)
		if err != nil {
			return RelatedResult{}, err
		}
		result.Edges = append(result.Edges, RelatedEdge{Source: source, Target: target, Type: resourcev2.RelationshipType(edge.Type), Label: edge.Label})
	}
	// What the limit leaves out was admitted with the rest: a resource the call may not name fails the read, and truncation never hides one.
	if request.Limit > 0 && len(result.Edges) > request.Limit {
		result.Edges, result.Truncated = result.Edges[:request.Limit], true
	}
	return result, nil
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
