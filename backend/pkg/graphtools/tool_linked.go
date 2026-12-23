package graphtools

import (
	"encoding/json"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func linkedSpec() spec {
	roots := strconv.Itoa(graphquery.MaxLinkedRoots)
	return spec{
		verb:  "linked",
		label: "List the resources linked to some resources",
		description: "List the resources of named kinds that each of up to " + roots + " resources of one connection is related to, one hop away in either direction. " +
			"Each start answers with found, the resources it is related to, each with its relationship and the reference that the resource tools take, and how many there are in all. " +
			"A depth of 1 follows the relationship from the start and -1 follows it back. " +
			"The sense is relative to the resource declaring the relationship: forward from it, inverse toward it or symmetric both ways. " +
			"A connection the session may not read refuses the whole call. A missing start has found false. " +
			"For a start of an unobserved type, the count is a lower bound and coverage names the gap. " +
			"It follows only the relationships that resources declare. It never joins the resources of two plugins by a value they share.",
		keywords:  []string{"linked", wordDependencies, wordRelated, "links"},
		operation: graphquery.OperationLinked,
		params: closed(map[string]sdkaction.SchemaProperty{
			"targets": list("The resources to start from, from one to "+roots+", all in one connection. A reference that names an incarnation which is not the recorded one is answered as not found.",
				targetSchema("A resource to start from.")),
			"kinds": list("The resource types of the resources to list, as the catalog tool names them, from one to "+strconv.Itoa(graphquery.MaxCountTypes)+".",
				name("A resource type.")),
			argRelationships: relationshipsSchema(),
			argAttributes:    attributesSchema("each resource listed"),
			"per_root": integer("How many resources to list for each start: " + strconv.Itoa(graphquery.DefaultLinkedPerRoot) + " when omitted, at most " + strconv.Itoa(graphquery.MaxLinkedPerRoot) +
				". It limits the list and never the count."),
			"at": instantSchema("The instant to read. Omit for now."),
		}, "targets", "kinds"),
		follows: false,
		prepare: prepareLinked,
	}
}

// linkedArgs are the arguments of the tool.
type linkedArgs struct {
	Targets       []targetArg `json:"targets"`
	Kinds         []string    `json:"kinds"`
	Relationships []string    `json:"relationships"`
	Attributes    []string    `json:"attributes"`
	PerRoot       int         `json:"per_root"`
	At            string      `json:"at"`
}

func prepareLinked(arguments json.RawMessage) (prepared, error) {
	var args linkedArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if n := len(args.Targets); n == 0 || n > graphquery.MaxLinkedRoots {
		return prepared{}, invalid("Name from one to " + strconv.Itoa(graphquery.MaxLinkedRoots) + " resources.")
	}
	roots := make([]resourcev2.ResourceReference, len(args.Targets))
	// The boundary admits each start as the target of a call, as it does for a window. What an agent may read is decided by connection, so they are all admitted or all refused, and the hub admits
	// each of them again before it asks the history anything.
	admissions := make([]invocation.Target, len(args.Targets))
	for i := range args.Targets {
		start := &args.Targets[i]
		if err := start.check(); err != nil {
			return prepared{}, err
		}
		if start.Plugin != args.Targets[0].Plugin || start.ConnectionID != args.Targets[0].ConnectionID {
			return prepared{}, invalid("Name resources of one connection.")
		}
		roots[i], admissions[i] = start.Reference, start.admission()
	}
	at, err := instantOf(args.At)
	if err != nil {
		return prepared{}, err
	}
	request := graphquery.LinkedRequest{
		Target: graphquery.Target{PluginID: args.Targets[0].Plugin, Route: resourcev2.AccessRoute{Connection: args.Targets[0].ConnectionID}, Reference: nil},
		Roots:  roots, At: at, Types: args.Kinds, Relationships: args.Relationships, Attributes: args.Attributes, PerRoot: args.PerRoot, Links: graphquery.LinksOff,
	}
	return prepared{
		targets:   admissions,
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.Linked(r.ctx, r.principal, request)
			if readErr != nil {
				return nil, readErr
			}
			return linkedOf(r.m, &out), nil
		},
	}, nil
}

// linkedEnd is a resource that a start is related to, and the relationship that relates them. A resource that is related to the start in more than one way is listed once.
type linkedEnd struct {
	node
	Relationship string `json:"relationship"`
	Label        string `json:"label,omitempty"`
	// Sense is relative to the resource that declared the relationship, not necessarily the start.
	Sense  string `json:"sense"`
	Origin string `json:"origin"`
}

// linkedRoot is the answer for one start. An unobserved start has no list and a lower bound, not an exact zero.
type linkedRoot struct {
	Found  bool        `json:"found"`
	Linked []linkedEnd `json:"linked"`
	// Count is how many resources of the kinds the start is related to in all, which is more than are listed when the list is cut by per_root or by the size of the reply.
	Count count `json:"count"`
	// Omitted is how many of the listed resources were left out to fit the reply.
	Omitted int `json:"omitted,omitempty"`
}

// linkedResult is the answer of the tool: one entry for each start, in the order the starts were named.
type linkedResult struct {
	Roots   []linkedRoot `json:"roots"`
	Omitted omitted      `json:"omitted,omitempty"`
	page
}

func linkedOf(m *mapper, out *graphquery.Linked) *linkedResult {
	roots := make([]linkedRoot, len(out.Roots))
	for i := range out.Roots {
		got := &out.Roots[i]
		ends := make([]linkedEnd, 0, len(got.Nodes))
		for j := range got.Nodes {
			far, link := &got.Nodes[j], &got.Edges[j]
			named, ok := m.resource(far.Resource)
			if !ok {
				continue
			}
			ends = append(ends, linkedEnd{
				node:         node{resource: named, Depth: far.Depth, State: string(far.State), Unresolved: far.Unresolved, Attributes: m.facts(far.Attributes)},
				Relationship: m.text(link.Type), Label: m.text(link.Label), Sense: string(link.Sense), Origin: string(link.Origin),
			})
		}
		roots[i] = linkedRoot{Found: got.Found, Linked: ends, Count: countOf(got.Count), Omitted: 0}
	}
	return &linkedResult{Roots: roots, Omitted: nil, page: m.page(out.Page)}
}

// cut keeps the first resources of each start that fit, one of each start in turn, so that no start is left with none while another keeps all, and says how many it left out.
func (r *linkedResult) cut(budget int) {
	lists := make([][]linkedEnd, len(r.Roots))
	sizes := make([][]int, len(r.Roots))
	listed := 0
	for i := range r.Roots {
		lists[i], sizes[i] = r.Roots[i].Linked, sizesOf(r.Roots[i].Linked)
		listed += len(lists[i])
		r.Roots[i].Linked, r.Roots[i].Omitted = []linkedEnd{}, len(lists[i])
	}
	r.Omitted = omission("", map[string]int{listLinked: listed})
	kept := roundRobin(room(budget, r), sizes...)
	left := 0
	for i := range r.Roots {
		r.Roots[i].Linked, r.Roots[i].Omitted = lists[i][:kept[i]], len(lists[i])-kept[i]
		left += r.Roots[i].Omitted
	}
	r.Omitted = omission("", map[string]int{listLinked: left})
}
