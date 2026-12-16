package graphtools

import (
	"encoding/json"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// neighbourhoodDepth is how far a walk goes in each direction when a call names none.
const neighbourhoodDepth = 1

func neighbourhoodSpec() spec {
	depth := strconv.Itoa(graphquery.MaxNeighbourhoodDepth)
	return spec{
		verb:  "neighbourhood",
		label: "Read what is related to a resource",
		description: "Read the resources related to one resource, and how, as recorded at an instant or live now. " +
			"A walk follows relationships down, the way they read, and up, against the way they read. " +
			"Each node carries the reference that the resource tools take.",
		operation: graphquery.OperationNeighbourhood,
		params: closed(map[string]sdkaction.SchemaProperty{
			argTarget:        targetSchema("The resource to read around."),
			"at":             instantSchema("The instant to read. Omit for now."),
			"up":             integer("How many steps to follow relationships against the way they read, from what is owned to its owner. " + strconv.Itoa(neighbourhoodDepth) + " when omitted, at most " + depth + ", 0 for none."),
			"down":           integer("How many steps to follow relationships the way they read, from an owner to what it owns. " + strconv.Itoa(neighbourhoodDepth) + " when omitted, at most " + depth + ", 0 for none."),
			argRelationships: relationshipsSchema(),
			"max_nodes":      integer("The most nodes in the answer, the resource included. " + strconv.Itoa(graphquery.MaxNeighbourhoodNodes) + " when omitted, which is the most."),
		}, "target"),
		follows: false,
		prepare: prepareNeighbourhood,
	}
}

// neighbourhoodArgs are the arguments of the tool.
type neighbourhoodArgs struct {
	Target        targetArg `json:"target"`
	At            string    `json:"at"`
	Up            *int      `json:"up"`
	Down          *int      `json:"down"`
	Relationships []string  `json:"relationships"`
	MaxNodes      int       `json:"max_nodes"`
}

func prepareNeighbourhood(arguments json.RawMessage) (prepared, error) {
	var args neighbourhoodArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if err := args.Target.check(); err != nil {
		return prepared{}, err
	}
	at, err := instantOf(args.At)
	if err != nil {
		return prepared{}, err
	}
	// An agent follows no link that keys make: the hub follows them for a window and for the host, and the plain walk is what an agent reads.
	request := graphquery.NeighbourhoodRequest{
		Target: args.Target.hub(), At: at, Up: orDefault(args.Up, neighbourhoodDepth), Down: orDefault(args.Down, neighbourhoodDepth),
		Relationships: args.Relationships, MaxNodes: args.MaxNodes, Links: graphquery.LinksOff,
	}
	return prepared{
		targets:   []invocation.Target{args.Target.admission()},
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.Neighbourhood(r.ctx, r.principal, request)
			if readErr != nil {
				return nil, readErr
			}
			return graphResult(r.m, out.Nodes, out.Edges, out.Page)
		},
	}, nil
}

// neighbourhoodResult is the answer of the tool: the resources around the one that was asked about, which is the first, and the relationships among them.
type neighbourhoodResult struct {
	Nodes   []node  `json:"nodes"`
	Edges   []edge  `json:"edges"`
	Omitted omitted `json:"omitted,omitempty"`
	page
}

func graphResult(m *mapper, nodes []graphquery.Node, edges []graphquery.Edge, p graphquery.Page) (result, error) {
	shown, links, ok := m.graph(nodes, edges)
	if !ok {
		return nil, notFound()
	}
	return &neighbourhoodResult{Nodes: shown, Edges: links, Omitted: nil, page: m.page(p)}, nil
}

// cut keeps the first nodes, which are the nearest to the resource, and the edges among them.
func (r *neighbourhoodResult) cut(budget int) {
	nodes, edges := r.Nodes, r.Edges
	r.Nodes, r.Edges, r.Omitted = []node{}, []edge{}, omission("", map[string]int{listNodes: len(nodes), listEdges: len(edges)})
	r.Nodes, r.Edges = cutGraph(room(budget, r), nodes, edges)
	r.Omitted = omission("", map[string]int{listNodes: len(nodes) - len(r.Nodes), listEdges: len(edges) - len(r.Edges)})
}
