package resource

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// GraphQueryInfo is what a window learns before it asks for anything of the graph: what the hub says of the history, and what the host records of the connection
// the request names. What the host records is its own work and is not the graph's, so the hub does not say it.
type GraphQueryInfo struct {
	graphquery.Info
	// Recording says what the host records of the connection the request names, when recording is on for it.
	Recording *GraphHistoryRecording `json:"recording,omitempty"`
	// Heard says, in the view of a request that names no connection, how many times the hub told the window that what a connection records, or what the host's record says of it, changed since the
	// window began to read: such an answer holds neither, and moves with this count, so that a reader of the whole of the history is told that either did. It is zero in every other answer.
	Heard uint64 `json:"heard,omitempty"`
}

// GraphQueryService reads the graph the host has recorded, for a window: the versions of one resource, the resources around it as of an instant, the shortest chain of
// relationships between two resources and whether they are related, the resources of a type whose names begin with a prefix or that carry labels, hold a key or have a name,
// what changed in a window and what differs between two instants, since when each population was observed, the runs of actions that touched a resource, the types
// the history holds and the statements a person writes over it. What a window follows of it is told through its views
// ([GraphViewArm]), which watch the hub over this service's admission. It is the only way a window
// reaches the history, and it records nothing: the ingest of the host does. What a person does to the history, clearing it, removing older details or compacting it, is
// [GraphHistoryAdminService]'s.
//
// Every call is admitted as a resource read is: the target is admitted by the host's boundary and checked against the route's current catalog, and the hub then
// computes what the caller may read from what the sources of the connection observe at that moment, refuses a resource a call is about that lies outside it before
// the history is asked, admits every resource that comes back again, and refuses one that lies outside it. An answer says how far to trust it: the populations
// that were not observed, whether it reaches before the history starts, and which bound cut it. The services of the graph history share one admission, so they
// draw on the same slots.
//
// Only a window of the host that the transport authenticated sees the session and parameters of a run or the findings badges of a live neighbourhood.
type GraphQueryService struct {
	*GraphHistoryAdmission
	hub    *graphquery.Hub
	policy *access.Policy
	// checks puts the findings badges on a person's own graph. Nil shows none.
	checks *CheckHost
}

// NewGraphQueryService returns the service that reads the graph, over the admission it shares with the service that maintains the history
// ([NewGraphHistoryAdminService]), the hub that reads it for the host, and the policy that says which windows the transport authenticated.
func NewGraphQueryService(admission *GraphHistoryAdmission, hub *graphquery.Hub, policy *access.Policy, checks *CheckHost) *GraphQueryService {
	return &GraphQueryService{GraphHistoryAdmission: admission, hub: hub, policy: policy, checks: checks}
}

// read admits a call that reads the graph and runs it under a deadline, with the principal the admission made of its caller. The target is checked before the host is
// asked about it.
func (s *GraphQueryService) read(
	ctx context.Context, operation string, target graphquery.Target, kind graphquery.TargetKind, timeout time.Duration,
	run func(context.Context, invocation.Principal) error,
) error {
	if err := graphquery.ValidateTarget(target, kind); err != nil {
		return err
	}
	return s.serve(ctx, operation, target, nil, timeout, func(ctx context.Context, _ *graphHistoryCall) error { return run(ctx, principalOf(ctx)) })
}

func (s *GraphQueryService) readEnds(
	ctx context.Context, operation string, from, to graphquery.Target, mode graphquery.LinkMode, relationships []string,
	run func(context.Context, invocation.Principal) error,
) error {
	caller := requireWindow
	if invalid := graphquery.ValidateEnds(from, to); invalid != nil {
		window, authenticated := s.policy.AuthenticatedWindow(ctx)
		if !authenticated || !s.hub.FollowsLinks(ctx, window, mode, relationships) {
			return invalid
		}
		for _, end := range [...]graphquery.Target{from, to} {
			if err := graphquery.ValidateTarget(end, graphquery.TargetResource); err != nil {
				return err
			}
		}
		// The boundary supplies the actual principal. Check both ends once, before the first catalog lookup.
		checked := false
		caller = func(ctx context.Context) error {
			if err := requireWindow(ctx); err != nil || checked {
				return err
			}
			checked = true
			return s.hub.CheckLinkedEnds(ctx, principalOf(ctx), operation, from, to, mode, relationships)
		}
	}
	return s.serveWith(ctx, s.realm, operation, from, []graphquery.Target{to}, s.readTimeout, true, caller,
		func(ctx context.Context, _ *graphHistoryCall) error { return run(ctx, principalOf(ctx)) })
}

// readRoots is read for a call about several resources of one connection: every root is checked before the host is asked about any, and admitted as the target of a call is, each by its own
// boundary, before a slot is taken.
func (s *GraphQueryService) readRoots(
	ctx context.Context, request *graphquery.LinkedRequest, run func(context.Context, invocation.Principal) error,
) error {
	target, roots := request.Target, request.Roots
	if err := graphquery.ValidateRoots(target, roots); err != nil {
		return err
	}
	ends := make([]graphquery.Target, len(roots))
	for i := range roots {
		ends[i] = graphquery.Target{PluginID: target.PluginID, Route: target.Route, Reference: &roots[i]}
	}
	return s.serve(ctx, graphquery.OperationLinked, target, ends, s.readTimeout, func(ctx context.Context, _ *graphHistoryCall) error {
		for i := range ends {
			if ends[i].Reference == nil {
				request.OmitRoot(i)
			}
		}
		return run(ctx, principalOf(ctx))
	})
}

// Info says whether the history can be read, and why not when it cannot. See [graphquery.Hub.Info]: what the host records of the connection a request names is told
// with it.
func (s *GraphQueryService) Info(ctx context.Context, request graphquery.InfoRequest) (GraphQueryInfo, error) {
	target := graphquery.Target{PluginID: request.PluginID, Route: request.Route, Reference: nil}
	var result GraphQueryInfo
	err := s.read(ctx, graphquery.OperationInfo, target, graphquery.TargetOptional, s.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		var options []graphquery.Option
		if s.ownWindow(ctx) {
			options = append(options, graphquery.WithSize())
		}
		info, err := s.hub.Info(ctx, principal, request, options...)
		if err != nil {
			return err
		}
		result = GraphQueryInfo{Info: info, Recording: nil}
		if info.Available && request.Route.Connection != "" {
			result.Recording = s.ingest.recording(request.PluginID, request.Route.Connection)
		}
		return nil
	})
	return result, err
}

// History returns the versions of one resource, newest first, a page at a time. See [graphquery.Hub.History].
func (s *GraphQueryService) History(ctx context.Context, request graphquery.HistoryRequest) (graphquery.HistoryResult, error) {
	var result graphquery.HistoryResult
	err := s.read(ctx, graphquery.OperationHistory, request.Target, graphquery.TargetResource, s.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		result, err = s.hub.History(ctx, principal, request)
		return err
	})
	return result, err
}

// ActionRuns returns the completed attempts linked to one exact resource incarnation, newest first, or those that touched resources of the populations of a connection, oldest first:
// see [graphquery.Hub.ActionRuns]. A window of the host that the transport authenticated is shown the
// session label and the parameter hash of each run, and every other caller that is admitted the same runs without them.
func (s *GraphQueryService) ActionRuns(ctx context.Context, request graphquery.ActionRunsRequest) (graphquery.ActionRunsResult, error) {
	var result graphquery.ActionRunsResult
	kind := graphquery.TargetResource
	if request.Target.Reference == nil {
		kind = graphquery.TargetConnection
	}
	err := s.read(ctx, graphquery.OperationActionRuns, request.Target, kind, s.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		result, err = s.hub.ActionRuns(ctx, principal, request, s.actionDetail(ctx))
		return err
	})
	return result, err
}

// actionDetail says how much of an action run the caller of an admitted call is shown: all of it for a window the host created itself ([invocation.WindowRealm.HostWindow],
// which the realm of the service says only of the windows it saw the host create and issued a principal for) when the transport authenticated that same window for the
// call ([access.Policy.AuthenticatedWindow]), and the trimmed run for any other caller, a browser page and an audit session included. Without authenticated windows
// nobody is shown the whole.
func (s *GraphQueryService) actionDetail(ctx context.Context) graphquery.Detail {
	if !s.ownWindow(ctx) {
		return graphquery.DetailTrimmed
	}
	return graphquery.DetailFull
}

// ownWindow says whether the caller of an admitted call is a window the host created itself that the transport authenticated for the call: the person's own, which
// is shown what is the person's own to see, the whole of an action run and the size of the history on disk. Without authenticated windows nobody is.
func (s *GraphQueryService) ownWindow(ctx context.Context) bool {
	return s.ownsWindow(ctx, principalOf(ctx))
}

// A queued answer belongs to the principal that opened the view, not to a later occupant of the same window.
func (s *GraphQueryService) ownsWindow(ctx context.Context, principal invocation.Principal) bool {
	window, authenticated := s.policy.AuthenticatedWindow(ctx)
	hosts := hostWindowsOf(s.realm)
	return authenticated && window == principal && hosts != nil && hosts.HostWindow(principal)
}

// Neighbourhood returns the resources around one resource as of an instant, or now, and the edges between them. See [graphquery.Hub.Neighbourhood].
func (s *GraphQueryService) Neighbourhood(ctx context.Context, request graphquery.NeighbourhoodRequest) (graphquery.Neighbourhood, error) {
	var result graphquery.Neighbourhood
	err := s.read(ctx, graphquery.OperationNeighbourhood, request.Target, graphquery.TargetResource, s.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		// A person's own window is the one view that draws the links to what it may not read, and the one whose read lists again the polled types that the index holds older than its bound,
		// once: no other caller is told of either.
		if s.ownWindow(ctx) {
			result, err = s.hub.Neighbourhood(ctx, principal, request, graphquery.WithPerson(), graphquery.WithStubs())
			if err == nil && request.At == "" {
				s.projectFindings(ctx, &result, nil)
			}
			return err
		}
		result, err = s.hub.Neighbourhood(ctx, principal, request)
		return err
	})
	return result, err
}

// Path returns the shortest chain of relationships between two resources, as of an instant or now: of one connection, or, for a window that follows links, of two. See [graphquery.Hub.Path].
func (s *GraphQueryService) Path(ctx context.Context, request graphquery.PathRequest) (graphquery.Path, error) {
	var result graphquery.Path
	err := s.readEnds(ctx, graphquery.OperationPath, request.From, request.To, request.Links, request.Relationships, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		result, err = s.hub.Path(ctx, principal, request)
		return err
	})
	return result, err
}

// Explain says whether two resources are related as of an instant or now, how, and why not when they are not: of one connection, or, for a window that follows links, of two. See [graphquery.Hub.Explain].
func (s *GraphQueryService) Explain(ctx context.Context, request graphquery.ExplainRequest) (graphquery.Explanation, error) {
	var result graphquery.Explanation
	err := s.readEnds(ctx, graphquery.OperationExplain, request.From, request.To, request.Links, nil, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		result, err = s.hub.Explain(ctx, principal, request)
		return err
	})
	return result, err
}

// Diff returns what differs between the state of one resource and its neighbours at one instant and their state at a later one, optionally with the runs of the actions recorded between the two that
// touched them. See [graphquery.Hub.Diff]. A window of the host that the transport authenticated is shown the runs as the person's own.
func (s *GraphQueryService) Diff(ctx context.Context, request graphquery.DiffRequest) (graphquery.Changes, error) {
	var result graphquery.Changes
	err := s.read(ctx, graphquery.OperationDiff, request.Target, graphquery.TargetResource, s.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		result, err = s.hub.Diff(ctx, principal, request, s.runDetail(ctx, request.Runs, request.TrimRuns)...)
		return err
	})
	return result, err
}

// Find returns the resources of one type whose names begin with a prefix, or that carry labels, hold a key or an identifier or have a name, as of an instant or now, a page at a time. See [graphquery.Hub.Find].
func (s *GraphQueryService) Find(ctx context.Context, request graphquery.FindRequest) (graphquery.Matches, error) {
	var result graphquery.Matches
	err := s.read(ctx, graphquery.OperationFind, request.Target, graphquery.TargetConnection, s.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		result, err = s.hub.Find(ctx, principal, request)
		return err
	})
	return result, err
}

// Linked returns, for each of up to fifty resources of one connection, the resources linked to it one relationship away in either direction, as of an instant or now, with how many there are in
// all. See [graphquery.Hub.Linked]. Every root is admitted as the resource of a call is, before the call takes a slot.
func (s *GraphQueryService) Linked(ctx context.Context, request graphquery.LinkedRequest) (graphquery.Linked, error) {
	return s.linked(ctx, request)
}

func (s *GraphQueryService) linked(ctx context.Context, request graphquery.LinkedRequest, options ...graphquery.Option) (graphquery.Linked, error) {
	var result graphquery.Linked
	err := s.readRoots(ctx, &request, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		if s.ownWindow(ctx) {
			options = append(options, graphquery.WithPerson())
		}
		result, err = s.hub.Linked(ctx, principal, request, options...)
		return err
	})
	return result, err
}

// Dependents counts the resources that depend on one resource, as of an instant or now, in all and by type. See [graphquery.Hub.Dependents].
func (s *GraphQueryService) Dependents(ctx context.Context, request graphquery.DependentsRequest) (graphquery.Dependents, error) {
	var result graphquery.Dependents
	err := s.read(ctx, graphquery.OperationDependents, request.Target, graphquery.TargetResource, s.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		result, err = s.hub.Dependents(ctx, principal, request)
		return err
	})
	return result, err
}

func (s *GraphQueryService) runDetail(ctx context.Context, runs, trim bool) []graphquery.Option {
	if !runs || trim {
		return nil
	}
	return []graphquery.Option{graphquery.WithDetail(s.actionDetail(ctx))}
}

// Changes returns what changed in a window among one resource and its neighbours, or in the populations that the caller may read of some connections, a page at a time, optionally with the runs
// of the actions that touched what the changes are of. See [graphquery.Hub.Changes]. A window of the host that the transport authenticated is shown the runs as the person's own.
func (s *GraphQueryService) Changes(ctx context.Context, request graphquery.ChangesRequest) (graphquery.Changes, error) {
	var result graphquery.Changes
	kind := graphquery.TargetResource
	if request.Target.Reference == nil {
		kind = graphquery.TargetOptional
	}
	err := s.read(ctx, graphquery.OperationChanges, request.Target, kind, s.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		if request.Target.Reference == nil {
			if err := s.admitChanges(ctx, graphquery.OperationChanges, &graphquery.WatchChanges{Connections: request.Connections, Root: nil}); err != nil {
				return err
			}
		}
		var err error
		result, err = s.hub.Changes(ctx, principal, request, s.runDetail(ctx, request.Runs, request.TrimRuns)...)
		return err
	})
	return result, err
}

// Coverage says, for the populations a request names, or for those it finds when it names none, since when each has been observed and when it was not. See
// [graphquery.Hub.Coverage].
func (s *GraphQueryService) Coverage(ctx context.Context, request graphquery.CoverageRequest) (graphquery.CoverageResult, error) {
	var result graphquery.CoverageResult
	err := s.read(ctx, graphquery.OperationCoverage, request.Target, graphquery.TargetConnection, s.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		result, err = s.hub.Coverage(ctx, principal, request)
		return err
	})
	return result, err
}

// Statement runs one bounded, read-only statement over what the caller may read. See [graphquery.Hub.Statement]. It runs under the longer deadline of a statement, and under the budget
// of its caller, which the hub decides from the caller's kind and, for a window, from whether it is the person's own, the one the transport authenticated and the host created: the plan
// of the statement is asked for first, and a statement whose plan costs more than the budget of a guest (any other window, an agent) allows is refused before it runs.
func (s *GraphQueryService) Statement(ctx context.Context, request graphquery.StatementRequest) (graphquery.StatementResult, error) {
	var result graphquery.StatementResult
	err := s.read(ctx, graphquery.OperationStatement, request.Target, graphquery.TargetOptional, s.statementTimeout, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		result, err = s.hub.Statement(ctx, principal, request)
		return err
	})
	return result, err
}

// Catalog lists the resource types, relationships and label keys that what the caller may read holds, with counts. See [graphquery.Hub.Catalog].
func (s *GraphQueryService) Catalog(ctx context.Context, request graphquery.CatalogRequest) (graphquery.CatalogResult, error) {
	return s.catalog(ctx, request)
}

func (s *GraphQueryService) catalog(ctx context.Context, request graphquery.CatalogRequest, opts ...graphquery.Option) (graphquery.CatalogResult, error) {
	var result graphquery.CatalogResult
	err := s.read(ctx, graphquery.OperationCatalog, request.Target, graphquery.TargetOptional, s.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		var err error
		result, err = s.hub.Catalog(ctx, principal, request, opts...)
		return err
	})
	return result, err
}
