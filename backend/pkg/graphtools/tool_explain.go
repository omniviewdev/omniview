package graphtools

import (
	"encoding/json"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func explainSpec() spec {
	hops := strconv.Itoa(graphquery.MaxPathHops)
	return spec{
		verb:  "explain",
		label: "Explain how two resources are related",
		description: "Say why two resources of one connection are related, or why they are not: the chain of relationships that joins them, either way. " +
			"The reason says whether nothing joins them, whether the history cannot say, or whether one of them is out of reach.",
		keywords:  []string{"explain", "why", wordRelated, "connected", wordDependencies, "link", "between"},
		operation: graphquery.OperationExplain,
		params: closed(map[string]sdkaction.SchemaProperty{
			"a":    targetSchema("One of the two resources."),
			"b":    targetSchema("The other, in the same connection."),
			"at":   instantSchema("The instant to read. Omit for now."),
			"hops": integer("The most relationships the chain crosses, at most " + hops + ". " + strconv.Itoa(graphquery.DefaultExplainHops) + " when omitted, which asks whether they are related directly."),
		}, "a", "b"),
		follows: false,
		prepare: prepareExplain,
	}
}

// explainArgs are the arguments of the tool.
type explainArgs struct {
	A    targetArg `json:"a"`
	B    targetArg `json:"b"`
	At   string    `json:"at"`
	Hops int       `json:"hops"`
}

func prepareExplain(arguments json.RawMessage) (prepared, error) {
	var args explainArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if err := args.A.check(); err != nil {
		return prepared{}, err
	}
	if err := args.B.check(); err != nil {
		return prepared{}, err
	}
	at, err := instantOf(args.At)
	if err != nil {
		return prepared{}, err
	}
	request := graphquery.ExplainRequest{From: args.A.hub(), To: args.B.hub(), At: at, Hops: args.Hops}
	return prepared{
		targets:   []invocation.Target{args.A.admission(), args.B.admission()},
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.Explain(r.ctx, r.principal, request)
			if readErr != nil {
				return nil, readErr
			}
			nodes, edges, ok := r.m.graph(out.Nodes, out.Edges)
			answer := &explainResult{Related: out.Related, Reason: string(out.Reason), Nodes: nodes, Edges: edges, page: r.m.page(out.Page)}
			if !ok || len(nodes) != len(out.Nodes) || len(edges) != len(out.Edges) {
				answer.cut(0)
			}
			return answer, nil
		},
	}, nil
}

// explainResult is the answer of the tool: whether the two are related and by what chain, or why not.
type explainResult struct {
	Related bool `json:"related"`
	// Reason says why the two are not shown to be related: outOfReach (one is not read, or nothing of it was recorded), notRecorded (the history cannot say) or unrelated (both were observed and
	// nothing joins them in the hops asked), or withheld (the chain could not be shown intact).
	Reason string `json:"reason,omitempty"`
	Nodes  []node `json:"nodes"`
	Edges  []edge `json:"edges"`
	page
}

// cut leaves the chain out when it cannot fit: a chain cut in the middle would say something that is not true.
func (r *explainResult) cut(int) {
	r.Related, r.Reason, r.Nodes, r.Edges = false, "withheld", []node{}, []edge{}
	r.withholdChain()
}
