package graphtools

import (
	"encoding/json"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func pathSpec() spec {
	hops := strconv.Itoa(graphquery.MaxPathHops)
	return spec{
		verb:  "path",
		label: "Find the chain between two resources",
		description: "Find the shortest chain of relationships between two resources of one connection at an instant, up to " + hops + " hops. " +
			"Both resources must be in the same connection. The answer says whether a chain was found; one that was not found is not proof that none exists unless the answer is whole.",
		keywords:  []string{"path", "chain", wordDependencies, "route"},
		operation: graphquery.OperationPath,
		params: closed(map[string]sdkaction.SchemaProperty{
			argFrom: targetSchema("The resource the chain starts at."),
			"to":    targetSchema("The resource the chain ends at, in the same connection."),
			"at":    instantSchema("The instant to read. Omit for now."),
			"hops":  integer("The most relationships the chain crosses, at most " + hops + ". " + hops + " when omitted."),
			"direction": choice("down crosses each relationship the way it reads, as from an owner to what it owns; any crosses it either way. any when omitted.",
				string(graphquery.PathDown), string(graphquery.PathAny)),
			argRelationships: relationshipsSchema(),
		}, "from", "to"),
		follows: false,
		prepare: preparePath,
	}
}

// pathArgs are the arguments of the tool.
type pathArgs struct {
	From          targetArg `json:"from"`
	To            targetArg `json:"to"`
	At            string    `json:"at"`
	Hops          int       `json:"hops"`
	Direction     string    `json:"direction"`
	Relationships []string  `json:"relationships"`
}

func preparePath(arguments json.RawMessage) (prepared, error) {
	var args pathArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if err := args.From.check(); err != nil {
		return prepared{}, err
	}
	if err := args.To.check(); err != nil {
		return prepared{}, err
	}
	at, err := instantOf(args.At)
	if err != nil {
		return prepared{}, err
	}
	direction := graphquery.PathDirection(args.Direction)
	if direction == "" {
		direction = graphquery.PathAny
	}
	request := graphquery.PathRequest{From: args.From.hub(), To: args.To.hub(), Direction: direction, At: at, Hops: args.Hops, Relationships: args.Relationships}
	return prepared{
		targets:   []invocation.Target{args.From.admission(), args.To.admission()},
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.Path(r.ctx, r.principal, request)
			if readErr != nil {
				return nil, readErr
			}
			nodes, edges, ok := r.m.graph(out.Nodes, out.Edges)
			answer := &pathResult{Found: out.Found, Nodes: nodes, Edges: edges, page: r.m.page(out.Page)}
			if !ok || len(nodes) != len(out.Nodes) || len(edges) != len(out.Edges) {
				answer.cut(0)
			}
			return answer, nil
		},
	}, nil
}

// pathResult is the answer of the tool: the chain, from the first resource to the last, and whether there is one.
type pathResult struct {
	Found bool   `json:"found"`
	Nodes []node `json:"nodes"`
	Edges []edge `json:"edges"`
	page
}

// cut leaves the chain out when it cannot fit: a chain cut in the middle would say something that is not true. A chain holds at most one node for each hop and the first.
func (r *pathResult) cut(int) {
	r.Found, r.Nodes, r.Edges = false, []node{}, []edge{}
	r.withholdChain()
}
