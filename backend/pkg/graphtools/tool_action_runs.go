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
		label: "List the action runs of a resource",
		description: "List the recorded action runs that touched one resource incarnation, newest first, without who ran them or with what. " +
			"The reference must name the incarnation. Pass the cursor of an answer to read the older runs.",
		operation: graphquery.OperationActionRuns,
		params: closed(map[string]sdkaction.SchemaProperty{
			argTarget: targetSchema("The resource, with the incarnation in its reference."),
			argFrom:   instantSchema("The earliest time a run finished. Omit for the start of the history."),
			"to":      instantSchema("The end of the window, not included. Omit for now."),
			argLimit:  limitSchema(graphquery.MaxActionRuns),
			argCursor: cursorSchema(),
		}, "target"),
		prepare: prepareActionRuns,
	}
}

func prepareActionRuns(arguments json.RawMessage) (prepared, error) {
	var args historyArgs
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
	request := graphquery.ActionRunsRequest{Target: args.Target.hub(), Units: nil, From: from, To: to, Limit: args.Limit, Cursor: args.Cursor, TrimRuns: true}
	return prepared{
		targets: []invocation.Target{args.Target.admission()},
		read: func(r *reading) (result, error) {
			// The runs of an agent are always the trimmed ones: no session label, no parameter hash and no identifier of the record the host keeps.
			out, readErr := r.hub.ActionRuns(r.ctx, r.principal, request, graphquery.DetailTrimmed)
			if readErr != nil {
				return nil, readErr
			}
			if !out.Trimmed {
				return nil, refused("INTERNAL", "Graph history could not complete the request.")
			}
			answer := &runsResult{Runs: runsOf(r.m, out.Runs), Cursor: out.Next, Skipped: r.m.skipped(out.Skipped), Omitted: nil, Note: ""}
			if r.m.withheld {
				answer.Note = withheldNote
			}
			return answer, nil
		},
	}, nil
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

// run is an action run, in relation to the incarnation that was asked about. It says what ran and how it ended, and not who ran it or with what.
type run struct {
	// RunID names the run for this answer and every other of this host: it is no identifier of the record the host keeps of it.
	RunID       string  `json:"run_id"`
	ActionID    string  `json:"action_id"`
	ActorKind   string  `json:"actor_kind"`
	Origin      *origin `json:"origin,omitempty"`
	Started     string  `json:"started"`
	Finished    string  `json:"finished"`
	Outcome     string  `json:"outcome"`
	Role        string  `json:"role"`
	Disposition string  `json:"disposition,omitempty"`
	Incomplete  bool    `json:"incomplete,omitempty"`
}

func runsOf(m *mapper, runs []graphquery.ActionRun) []run {
	shown := make([]run, len(runs))
	for i := range runs {
		r := &runs[i]
		shown[i] = run{
			RunID: m.text(r.RunID), ActionID: m.text(r.ActionID), ActorKind: m.text(r.ActorKind), Origin: nil, Started: rfc3339(r.Started), Finished: rfc3339(r.Finished),
			Outcome: m.text(r.Outcome), Role: m.text(r.Role), Disposition: m.text(r.Disposition), Incomplete: r.Incomplete,
		}
		if o := r.Origin; o != nil {
			shown[i].Origin = &origin{
				Kind: m.text(o.Kind), CheckID: m.text(o.CheckID), CheckVersion: m.text(o.CheckVersion), FindingID: m.text(o.FindingID), FixID: m.text(o.FixID), OfRun: m.text(o.OfRun),
			}
		}
	}
	return shown
}

// runsResult is the answer of the tool: a page of runs, newest first.
type runsResult struct {
	Runs    []run     `json:"runs"`
	Cursor  string    `json:"cursor,omitempty"`
	Skipped []skipped `json:"skipped,omitempty"`
	Omitted omitted   `json:"omitted,omitempty"`
	Note    string    `json:"note,omitempty"`
}

// cut keeps the first runs that fit. The cursor of the page is withheld: it would skip the runs that were left out.
func (r *runsResult) cut(budget int) {
	all := r.Runs
	r.Runs, r.Omitted, r.Cursor = []run{}, omission(pagedNote, map[string]int{listRuns: len(all)}), ""
	r.Runs = all[:prefix(sizesOf(all), room(budget, r))]
	r.Omitted = omission(pagedNote, map[string]int{listRuns: len(all) - len(r.Runs)})
}
