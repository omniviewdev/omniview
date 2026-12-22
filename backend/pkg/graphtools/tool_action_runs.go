package graphtools

import (
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func actionRunsSpec() spec {
	return spec{
		verb:  "action_runs",
		label: "List the action runs of a resource or of connections",
		description: "List the recorded action runs of one resource, or of some connections over a window, without who ran them or with what. " +
			"The runs of a resource come newest first, and its reference must name the incarnation. The runs of connections come oldest first, each with the resources it touched. " +
			"Pass the cursor of an answer to read the next page.",
		keywords:  []string{"actions", "runs", "audit", wordHistory, wordChanges},
		operation: graphquery.OperationActionRuns,
		params: closed(map[string]sdkaction.SchemaProperty{
			argTarget: targetSchema("The resource, with the incarnation in its reference. Name it or connections, and not both."),
			argConnections: connectionsSchema("The connections whose resources' runs to list, all of one plugin. " +
				"The first is the one the call is about: a session that may not read it is refused. A later one that the session may not read is left out, and the answer says so."),
			argFrom:   instantSchema("For a resource: the earliest time a run finished, and omit for the start of the history. For connections: the runs recorded after this time, and omit for the start."),
			"to":      instantSchema("For a resource: the end of the window, not included. For connections: the end, included. Omit for now."),
			argLimit:  limitSchema(graphquery.MaxActionRuns),
			argCursor: cursorSchema(),
		}),
		follows: false,
		prepare: prepareActionRuns,
	}
}

// actionRunsArgs are the arguments of the tool.
type actionRunsArgs struct {
	Target      *targetArg  `json:"target"`
	Connections connections `json:"connections"`
	From        string      `json:"from"`
	To          string      `json:"to"`
	Limit       int         `json:"limit"`
	Cursor      string      `json:"cursor"`
}

// request is the read of the hub that the arguments ask for, and what the boundary admits first, with the other connections that a read of connections names.
func (a *actionRunsArgs) request(from, to graphquery.Instant) (graphquery.ActionRunsRequest, []invocation.Target, []graphquery.Option, error) {
	var none graphquery.ActionRunsRequest
	switch {
	case a.Target != nil && len(a.Connections) != 0:
		return none, nil, nil, invalid("Name a resource or connections, and not both.")
	case a.Target != nil:
		if err := a.Target.check(); err != nil {
			return none, nil, nil, err
		}
		return graphquery.ActionRunsRequest{Target: a.Target.hub(), Units: nil, From: from, To: to, Limit: a.Limit, Cursor: a.Cursor, TrimRuns: true},
			[]invocation.Target{a.Target.admission()}, nil, nil
	}
	if err := a.Connections.check(true); err != nil {
		return none, nil, nil, err
	}
	// The hub reads the runs of a plugin's own actions: the connections of the populations are of one plugin.
	for _, other := range a.Connections[1:] {
		if other.Plugin != a.Connections[0].Plugin {
			return none, nil, nil, invalid("Name connections of one plugin.")
		}
	}
	target, options := a.Connections.hub()
	return graphquery.ActionRunsRequest{Target: target, Units: nil, From: from, To: to, Limit: a.Limit, Cursor: a.Cursor, TrimRuns: true}, a.Connections.admissions(), options, nil
}

func prepareActionRuns(arguments json.RawMessage) (prepared, error) {
	var args actionRunsArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if args.Target == nil && len(args.Connections) == 0 {
		return prepared{}, invalid("Name a resource or connections.")
	}
	from, to, err := instantsOf(args.From, args.To)
	if err != nil {
		return prepared{}, err
	}
	request, targets, options, err := args.request(from, to)
	if err != nil {
		return prepared{}, err
	}
	return prepared{
		targets:   targets,
		following: false,
		read: func(r *reading) (result, error) {
			// The runs of an agent are always the trimmed ones: no session label, no parameter hash and no identifier of the record the host keeps.
			out, readErr := r.hub.ActionRuns(r.ctx, r.principal, request, graphquery.DetailTrimmed, options...)
			if readErr != nil {
				return nil, readErr
			}
			if !out.Trimmed {
				return nil, refused("INTERNAL", "Graph history could not complete the request.")
			}
			answer := &runsResult{
				Runs: runsOf(r.m, out.Runs), Settled: rfc3339(out.Settled), Truncation: nil, Cursor: out.Next, Skipped: r.m.skipped(out.Skipped), Omitted: nil, Note: "",
			}
			if t := out.Truncation; t != nil {
				answer.Truncation = &truncation{Truncated: t.Truncated, Causes: causesOf(t.Causes)}
			}
			if r.m.withheld {
				answer.Note = withheldNote
			}
			return answer, nil
		},
	}, nil
}

// causesOf names the bounds that cut an answer.
func causesOf(causes []graphquery.Cause) []string {
	named := make([]string, len(causes))
	for i, cause := range causes {
		named[i] = string(cause)
	}
	return named
}

// origin is the finding behind a fix or a rollback.
type origin struct {
	Kind         string `json:"kind"`
	CheckID      string `json:"check_id"`
	CheckVersion string `json:"check_version"`
	FindingID    string `json:"finding_id"`
	FixID        string `json:"fix_id"`
	// OfRun is the run that a rollback undoes.
	OfRun string `json:"of_run,omitempty"`
}

// runLink is a resource that a run touched, and how: the resource that it was meant for, or one that it is evidence the run changed.
type runLink struct {
	resource
	Role        string `json:"role"`
	Disposition string `json:"disposition,omitempty"`
}

// runLinksOf names the resources that runs touched. A resource that is not shown is left out.
func runLinksOf(m *mapper, links []graphquery.RunLink) []runLink {
	shown := make([]runLink, 0, len(links))
	for i := range links {
		named, ok := m.resource(links[i].Resource)
		if !ok {
			continue
		}
		shown = append(shown, runLink{resource: named, Role: m.text(links[i].Role), Disposition: m.text(links[i].Disposition)})
	}
	return shown
}

// run is an action run, in relation to the incarnation that was asked about, or to the connections. It says what ran and how it ended, and not who ran it or with what.
type run struct {
	// RunID names the run for this answer and every other of this host: it is no identifier of the record the host keeps of it.
	RunID       string  `json:"run_id"`
	ActionID    string  `json:"action_id"`
	ActorKind   string  `json:"actor_kind"`
	Origin      *origin `json:"origin,omitempty"`
	Started     string  `json:"started"`
	Finished    string  `json:"finished"`
	Outcome     string  `json:"outcome"`
	Role        string  `json:"role,omitempty"`
	Disposition string  `json:"disposition,omitempty"`
	Incomplete  bool    `json:"incomplete,omitempty"`
	// Links are the resources of the connections that the run touched, in the runs of connections.
	Links []runLink `json:"links,omitempty"`
}

func runsOf(m *mapper, runs []graphquery.ActionRun) []run {
	shown := make([]run, len(runs))
	for i := range runs {
		r := &runs[i]
		shown[i] = run{
			RunID: m.text(r.RunID), ActionID: m.text(r.ActionID), ActorKind: m.text(r.ActorKind), Origin: nil, Started: rfc3339(r.Started), Finished: rfc3339(r.Finished),
			Outcome: m.text(r.Outcome), Role: m.text(r.Role), Disposition: m.text(r.Disposition), Incomplete: r.Incomplete, Links: runLinksOf(m, r.Links),
		}
		if o := r.Origin; o != nil {
			shown[i].Origin = &origin{
				Kind: m.text(o.Kind), CheckID: m.text(o.CheckID), CheckVersion: m.text(o.CheckVersion), FindingID: m.text(o.FindingID), FixID: m.text(o.FixID), OfRun: m.text(o.OfRun),
			}
		}
	}
	return shown
}

// runsResult is the answer of the tool: a page of runs. The runs of a resource are newest first, and the runs of connections oldest first.
type runsResult struct {
	Runs []run `json:"runs"`
	// Settled is the instant the runs of connections are complete up to: a window that follows them reads on from it.
	Settled    string      `json:"settled,omitempty"`
	Truncation *truncation `json:"truncation,omitempty"`
	Cursor     string      `json:"cursor,omitempty"`
	Skipped    []skipped   `json:"skipped,omitempty"`
	Omitted    omitted     `json:"omitted,omitempty"`
	Note       string      `json:"note,omitempty"`
}

// cut keeps the first runs that fit. The cursor of the page is withheld: it would skip the runs that were left out.
func (r *runsResult) cut(budget int) {
	all := r.Runs
	r.Runs, r.Omitted, r.Cursor = []run{}, omission(pagedNote, map[string]int{listRuns: len(all)}), ""
	r.Runs = all[:prefix(sizesOf(all), room(budget, r))]
	r.Omitted = omission(pagedNote, map[string]int{listRuns: len(all) - len(r.Runs)})
}
