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

// countsShare says that the counts of a neighbourhood that is cut keep one part in this many of what the reply may take, and the nodes keep the rest.
const countsShare = 2

func neighbourhoodSpec() spec {
	depth := strconv.Itoa(graphquery.MaxNeighbourhoodDepth)
	return spec{
		verb:  "neighbourhood",
		label: "Read what is related to a resource",
		description: "Read the resources related to one resource, and how, as recorded at an instant or live now. " +
			"A walk follows relationships down, the way they read, and up, against the way they read. " +
			"Each node carries the reference that the resource tools take. " +
			"It can also return recorded facts on each node, and count the resources one relationship away without listing them.",
		keywords:  []string{wordDependencies, wordRelated, "topology", "neighbors"},
		operation: graphquery.OperationNeighbourhood,
		params: closed(map[string]sdkaction.SchemaProperty{
			argTarget:        targetSchema("The resource to read around."),
			"at":             instantSchema("The instant to read. Omit for now."),
			"up":             integer("How many steps to follow relationships against the way they read, from what is owned to its owner. " + strconv.Itoa(neighbourhoodDepth) + " when omitted, at most " + depth + ", 0 for none."),
			"down":           integer("How many steps to follow relationships the way they read, from an owner to what it owns. " + strconv.Itoa(neighbourhoodDepth) + " when omitted, at most " + depth + ", 0 for none."),
			argRelationships: relationshipsSchema(),
			"max_nodes":      integer("The most nodes in the answer, the resource included. " + strconv.Itoa(graphquery.MaxNeighbourhoodNodes) + " when omitted, which is the most."),
			argAttributes:    attributesSchema("each node"),
			"counts": flag("Also count the resources one relationship away, by relationship, direction and type. The count is not cut by the depth of the walk or by max_nodes. " +
				"It is exact up to a bound and says at_least past it. No total means the answer says why in reason."),
			"count_by": name("Group the count by the value of this recorded fact. Sensitive fact names are refused. Implies counts."),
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
	Attributes    []string  `json:"attributes"`
	Counts        bool      `json:"counts"`
	CountBy       string    `json:"count_by"`
}

func prepareNeighbourhood(arguments json.RawMessage) (prepared, error) {
	var args neighbourhoodArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if err := args.Target.check(); err != nil {
		return prepared{}, err
	}
	if _, safe := filteredText(args.CountBy, true); !safe {
		return prepared{}, invalid(invalidArguments)
	}
	at, err := instantOf(args.At)
	if err != nil {
		return prepared{}, err
	}
	// An agent follows no link that keys make: the hub follows them for a window and for the host, and the plain walk is what an agent reads.
	request := graphquery.NeighbourhoodRequest{
		Target: args.Target.hub(), At: at, Up: orDefault(args.Up, neighbourhoodDepth), Down: orDefault(args.Down, neighbourhoodDepth),
		Relationships: args.Relationships, Attributes: args.Attributes, Counts: args.Counts || args.CountBy != "", CountBy: args.CountBy, MaxNodes: args.MaxNodes, Links: graphquery.LinksOff,
	}
	return prepared{
		targets:   []invocation.Target{args.Target.admission()},
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.Neighbourhood(r.ctx, r.principal, request)
			if readErr != nil {
				return nil, readErr
			}
			return neighbourhoodOf(r.m, &out)
		},
	}, nil
}

// neighbourhoodResult is the answer of the tool: the resources around the one that was asked about, which is the first, and the relationships among them, and the first hop counted when it was asked for.
type neighbourhoodResult struct {
	Nodes   []node  `json:"nodes"`
	Edges   []edge  `json:"edges"`
	Counts  *counts `json:"counts,omitempty"`
	Omitted omitted `json:"omitted,omitempty"`
	page
}

func neighbourhoodOf(m *mapper, out *graphquery.Neighbourhood) (result, error) {
	shown, links, ok := m.graph(out.Nodes, out.Edges)
	if !ok {
		return nil, notFound()
	}
	return &neighbourhoodResult{Nodes: shown, Edges: links, Counts: m.counts(out.Counts), Omitted: nil, page: m.page(out.Page)}, nil
}

// cut keeps the first nodes, which are the nearest to the resource, and the edges among them. The counts are the summary of the first hop, so they keep up to half of what the answer may take, a
// group of each list in turn, and the nodes have the rest.
func (r *neighbourhoodResult) cut(budget int) {
	nodes, edges := r.Nodes, r.Edges
	var groups []relationshipCount
	var values []attributeCount
	if r.Counts != nil {
		groups, values = r.Counts.ByRelationship, r.Counts.ByAttribute
		r.Counts.ByRelationship, r.Counts.ByAttribute = []relationshipCount{}, nil
	}
	r.Nodes, r.Edges = []node{}, []edge{}
	r.Omitted = omission("", map[string]int{listNodes: len(nodes), listEdges: len(edges), listGroups: len(groups), listValues: len(values)})
	avail := room(budget, r)
	groupSizes, valueSizes := sizesOf(groups), optionalSizes(listValues, values)
	kept := roundRobin(avail/countsShare, groupSizes, valueSizes)
	if r.Counts != nil {
		r.Counts.ByRelationship = groups[:kept[0]]
		if kept[1] > 0 {
			r.Counts.ByAttribute = values[:kept[1]]
		}
		avail -= total(groupSizes[:kept[0]]) + total(valueSizes[:kept[1]])
	}
	r.Nodes, r.Edges = cutGraph(avail, nodes, edges)
	r.Omitted = omission("", map[string]int{
		listNodes: len(nodes) - len(r.Nodes), listEdges: len(edges) - len(r.Edges), listGroups: len(groups) - kept[0], listValues: len(values) - kept[1],
	})
}
