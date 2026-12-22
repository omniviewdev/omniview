package graphtools

import (
	"encoding/json"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// diffDepth is how far a diff follows relationships, in each direction, when a call names none.
const diffDepth = 1

func diffSpec() spec {
	depth := strconv.Itoa(graphquery.MaxNeighbourhoodDepth)
	return spec{
		verb:  "diff",
		label: "Compare a resource's surroundings at two instants",
		description: "Compare what was related to one resource at two instants: what appeared, went away or changed. " +
			"It reports the net difference. A resource or a relationship that came and went between the two is not in it. " +
			"It also lists action runs meant for the resource or one around it and recorded between the two, without who ran them or with what. " +
			"Runs not shown can also cause the scan truncation mark.",
		keywords:  []string{"diff", "compare", wordChanges, wordHistory},
		operation: graphquery.OperationDiff,
		params: closed(map[string]sdkaction.SchemaProperty{
			argTarget:        targetSchema("The resource to compare around."),
			argFrom:          instantSchema("The earlier instant."),
			"to":             instantSchema("The later instant. Omit for now."),
			"depth":          integer("How many steps to follow relationships in each direction, at most " + depth + ". " + strconv.Itoa(diffDepth) + " when omitted, 0 for the resource alone."),
			argRelationships: relationshipsSchema(),
		}, "target", "from"),
		follows: false,
		prepare: prepareDiff,
	}
}

// diffArgs are the arguments of the tool.
type diffArgs struct {
	Target        targetArg `json:"target"`
	From          string    `json:"from"`
	To            string    `json:"to"`
	Depth         *int      `json:"depth"`
	Relationships []string  `json:"relationships"`
}

func prepareDiff(arguments json.RawMessage) (prepared, error) {
	var args diffArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if err := args.Target.check(); err != nil {
		return prepared{}, err
	}
	from, to, err := instantsOf(args.From, args.To)
	if err != nil {
		return prepared{}, err
	}
	depth := orDefault(args.Depth, diffDepth)
	// The runs of an agent are always the trimmed ones: no session label, no parameter hash and no identifier of the record the host keeps, and only runs whose original targets the hub proved readable.
	request := graphquery.DiffRequest{Target: args.Target.hub(), Up: depth, Down: depth, Relationships: args.Relationships, From: from, To: to, Runs: true, TrimRuns: true}
	return prepared{
		targets:   []invocation.Target{args.Target.admission()},
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.Diff(r.ctx, r.principal, request)
			if readErr != nil {
				return nil, readErr
			}
			nodes, edges := nodeChangesOf(r.m, out.Nodes), edgeChangesOf(r.m, out.Edges)
			runs, p := changeRunsOf(r.m, &out)
			return &diffResult{Nodes: nodes, Edges: edges, Runs: runs, Omitted: nil, page: r.m.page(p)}, nil
		},
	}, nil
}

// nodeChange is a resource that appeared, went away or changed between the two instants.
type nodeChange struct {
	// Kind is added, removed or modified.
	Kind string `json:"kind"`
	// At is when the change happened as the host noticed it, and AtAfter, when it is there, says that the host noticed it only at a listing after a period in which nobody looked: it happened
	// after that instant and no later than At.
	At       string   `json:"at"`
	AtAfter  string   `json:"at_after,omitempty"`
	Depth    int      `json:"depth"`
	Resource resource `json:"resource"`
}

// edgeChange is a relationship that appeared or went away between the two instants. It reads from its source to its target in the sense of its relationship.
type edgeChange struct {
	Kind         string   `json:"kind"`
	At           string   `json:"at"`
	AtAfter      string   `json:"at_after,omitempty"`
	Depth        int      `json:"depth"`
	Source       resource `json:"source"`
	Target       resource `json:"target"`
	Relationship string   `json:"relationship"`
	Label        string   `json:"label,omitempty"`
	Sense        string   `json:"sense"`
	Origin       string   `json:"origin"`
}

func nodeChangesOf(m *mapper, changes []graphquery.NodeChange) []nodeChange {
	shown := make([]nodeChange, 0, len(changes))
	for i := range changes {
		named, ok := m.resource(changes[i].Resource)
		if !ok {
			continue
		}
		shown = append(shown, nodeChange{Kind: string(changes[i].Kind), At: rfc3339(changes[i].At), AtAfter: rfc3339(changes[i].AtGap), Depth: changes[i].Depth, Resource: named})
	}
	return shown
}

func edgeChangesOf(m *mapper, changes []graphquery.EdgeChange) []edgeChange {
	shown := make([]edgeChange, 0, len(changes))
	for i := range changes {
		c := &changes[i]
		source, sourceShown := m.resource(c.Source)
		target, targetShown := m.resource(c.Target)
		if !sourceShown || !targetShown {
			continue
		}
		shown = append(shown, edgeChange{
			Kind: string(c.Kind), At: rfc3339(c.At), AtAfter: rfc3339(c.AtGap), Depth: c.Depth, Source: source, Target: target,
			Relationship: m.text(c.Type), Label: m.text(c.Label), Sense: string(c.Sense), Origin: string(c.Origin),
		})
	}
	return shown
}

// diffResult is the answer of the tool: the differences, the first in order of time, and the runs recorded between the two instants, oldest first.
type diffResult struct {
	Nodes   []nodeChange `json:"nodes"`
	Edges   []edgeChange `json:"edges"`
	Runs    []changeRun  `json:"runs,omitempty"`
	Omitted omitted      `json:"omitted,omitempty"`
	page
}

// cut keeps the first changes of each list, a list at a time in turn, until none of them fits another.
func (r *diffResult) cut(budget int) {
	nodes, edges, runs := r.Nodes, r.Edges, r.Runs
	r.Nodes, r.Edges, r.Runs = []nodeChange{}, []edgeChange{}, []changeRun{}
	r.Omitted = omission("", map[string]int{listNodes: len(nodes), listEdges: len(edges), listRuns: len(runs)})
	kept := roundRobin(room(budget, r), sizesOf(nodes), sizesOf(edges), optionalSizes(listRuns, runs))
	r.Nodes, r.Edges, r.Runs = nodes[:kept[0]], edges[:kept[1]], runs[:kept[2]]
	r.Omitted = omission("", map[string]int{listNodes: len(nodes) - kept[0], listEdges: len(edges) - kept[1], listRuns: len(runs) - kept[2]})
}
