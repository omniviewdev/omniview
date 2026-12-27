package resource

import (
	"context"
	"reflect"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// PluginGraphCaller names the page that asks: the plugin it is a page of. It is an attribution and no proof (see [PluginGraphService]).
type PluginGraphCaller struct {
	Plugin string `json:"plugin"`
	// Subject is the resource of the page that the plugin contributes to, and nil for the plugin's own page.
	Subject *graphquery.Target `json:"subject,omitempty"`
}

// PluginGraphService is what `ctx.graph` of a plugin's page calls: the typed reads of the graph hub, one method each, of the connections of the page's own plugin. A read is made as the window
// that the transport authenticated for the call, admitted as [GraphQueryService] admits that window's own, and narrowed as a page's binding is (see view_graph_page.go): another plugin's name
// is refused, no link between connections is followed, and what only the person's own window is told (the links to what it may not read, the size of the history, the session and the
// parameters of a run, the facts of an edge, the kinds of key) is left out. So a page is never answered more than its window is.
//
// The host's runtime names the plugin of the page in each call. A page shares the JavaScript realm of its window, so that name is an attribution and no proof: the narrowing is hygiene and a
// stable contract until the permissions phase gives a page an identity the host can prove.
type PluginGraphService struct {
	queries *GraphQueryService
	// shows says whether a plugin is loaded and may show pages.
	shows func(plugin string) bool
}

// NewPluginGraphService returns the service of the plugin pages' reads, over the service that reads the graph for a window.
func NewPluginGraphService(queries *GraphQueryService, shows func(plugin string) bool) *PluginGraphService {
	return &PluginGraphService{queries: queries, shows: shows}
}

// Info says whether the history of one connection of the plugin can be read, and what the host records of it. See [GraphQueryService.Info]: the page is told no size.
func (s *PluginGraphService) Info(ctx context.Context, caller PluginGraphCaller, request graphquery.InfoRequest) (GraphQueryInfo, error) {
	var result GraphQueryInfo
	read, err := narrowed(ctx, s, caller, infoRead{request: request, page: false})
	if err != nil {
		return result, err
	}
	err = s.queries.read(ctx, graphquery.OperationInfo, read.targets()[0], graphquery.TargetOptional, s.queries.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		answer, readErr := read.read(ctx, s.queries, principal, graphquery.DetailTrimmed)
		if readErr != nil {
			return readErr
		}
		info, ok := answer.value.(GraphQueryInfo)
		if !ok {
			return resourcev2.NewError("INTERNAL", "The info of the graph could not be read.")
		}
		result = info
		return nil
	})
	return result, err
}

// Neighbourhood is [GraphQueryService.Neighbourhood] of a resource of the plugin, with no link between connections, no stub and no finding.
func (s *PluginGraphService) Neighbourhood(ctx context.Context, caller PluginGraphCaller, request graphquery.NeighbourhoodRequest) (graphquery.Neighbourhood, error) {
	var result graphquery.Neighbourhood
	read, err := narrowed(ctx, s, caller, neighbourhoodRead{request: request, unwatched: false, page: false})
	if err != nil {
		return result, err
	}
	err = s.queries.read(ctx, graphquery.OperationNeighbourhood, read.request.Target, graphquery.TargetResource, s.queries.readTimeout, func(ctx context.Context, principal invocation.Principal) error {
		var readErr error
		result, readErr = s.queries.hub.Neighbourhood(ctx, principal, read.request)
		withoutEdgeFacts(result.Edges)
		return readErr
	})
	return result, err
}

// Linked is [GraphQueryService.Linked] of resources of one connection of the plugin.
func (s *PluginGraphService) Linked(ctx context.Context, caller PluginGraphCaller, request graphquery.LinkedRequest) (graphquery.Linked, error) {
	if anchored(caller, request.Target) {
		return s.anchoredLinked(ctx, caller, request)
	}
	if err := s.admitPage(ctx, caller, request.Target); err != nil {
		return graphquery.Linked{}, err
	}
	// The hub follows the links that keys make unless it is asked not to, and they reach other plugins' resources.
	request.Links = graphquery.LinksOff
	result, err := s.queries.Linked(ctx, request)
	for i := range result.Roots {
		withoutEdgeFacts(result.Roots[i].Edges)
	}
	return result, err
}

// A view of a contributor names one resource of another plugin, the subject of its page, and reads from it what is linked to it of the contributor's own resources alone.

// anchored says whether a read is rooted at the subject of the page, which is another plugin's.
func anchored(caller PluginGraphCaller, target graphquery.Target) bool {
	subject := caller.Subject
	return subject != nil && subject.Reference != nil && subject.PluginID != caller.Plugin &&
		target.PluginID == subject.PluginID && target.Route == subject.Route && reflect.DeepEqual(target.Reference, subject.Reference)
}

// anchoredLinked answers `linked` from the subject of a page as [PluginGraphService.Contribution] answers its view's offers, for the same caller and under the same checks.
func (s *PluginGraphService) anchoredLinked(ctx context.Context, caller PluginGraphCaller, request graphquery.LinkedRequest) (graphquery.Linked, error) {
	asked, err := graphquery.ContributionOfLinked(&request)
	if err != nil {
		return graphquery.Linked{}, err
	}
	answer, err := s.Contribution(ctx, caller, asked)
	if err != nil {
		return graphquery.Linked{}, err
	}
	return answer.Linked(request.PerRoot)
}

// Contribution is what the resource of a page is linked to, of the plugin that contributes to the page ([PluginGraphCaller.Subject]): an answer to each ask of its own resources, or of the types
// that the page's plugin lends it, each row with the handle that opens it and what joined it. The links are followed as the person's own window follows them, so no other window is answered: an answer with no links would say that there are
// none.
func (s *PluginGraphService) Contribution(ctx context.Context, caller PluginGraphCaller, request graphquery.ContributionRequest) (graphquery.Contribution, error) {
	var result graphquery.Contribution
	subject := caller.Subject
	if subject == nil || subject.Reference == nil {
		return result, graphquery.Invalid("A contribution reads from the one resource it names as its subject.")
	}
	// The subject is of whichever plugin the page is of, so the caller is held to its own name alone.
	if err := s.admitPage(ctx, caller); err != nil {
		return result, err
	}
	window, _ := s.queries.policy.AuthenticatedWindow(ctx)
	if !s.queries.ownsWindow(ctx, window) {
		return result, resourcev2.NewError("FORBIDDEN", "Links are read by the person's own window.")
	}
	contributor := invocation.ForPluginUI(caller.Plugin, window).Principal()
	// Before the read: what changes while it is made is told to this window too.
	s.queries.ingest.readsLinks(ctx, window)
	// An answer is joined once more when what it rests on changed before it could go out; a subject whose links keep changing says nothing.
	for range 2 {
		var admission graphquery.LinkedRequest
		admission.Target = *subject
		err := s.queries.readRoots(ctx, &admission, func(ctx context.Context, principal invocation.Principal) error {
			var readErr error
			result, readErr = s.queries.hub.Contributed(ctx, principal, contributor, *subject, request)
			return readErr
		})
		if err != nil {
			return graphquery.Contribution{}, err
		}
		// The read takes a while: before the answer goes out, the subject, its connection, what is recorded and the far ends are read again, and the contributor is looked at again. What the
		// answer rests on is compared last, after every one of those.
		var again graphquery.LinkedRequest
		again.Target = *subject
		readmitted := false
		err = s.queries.readRoots(ctx, &again, func(ctx context.Context, _ invocation.Principal) error {
			var readmitErr error
			readmitted, readmitErr = s.queries.hub.Readmit(ctx, contributor, &result)
			return readmitErr
		})
		if err == nil {
			err = s.admitPage(ctx, caller)
		}
		if err != nil {
			return graphquery.Contribution{}, err
		}
		if readmitted && s.queries.hub.Stands(ctx, contributor, &result) {
			return result, nil
		}
	}
	return graphquery.Withdrawn(request), ctx.Err()
}

// Open names the resource that the handle of a row of [PluginGraphService.Contribution] was given for, so that the plugin's page or view reads its own resource by its route and reference. It
// answers the plugin UI the handle was given to alone, the same plugin in the same window, and grants nothing: the read that follows is held to its own reach.
func (s *PluginGraphService) Open(ctx context.Context, caller PluginGraphCaller, handle graphquery.Handle) (graphquery.Target, error) {
	var none graphquery.Target
	if err := s.admitPage(ctx, caller); err != nil {
		return none, err
	}
	window, _ := s.queries.policy.AuthenticatedWindow(ctx)
	if !s.queries.ownsWindow(ctx, window) {
		return none, resourcev2.NewError("FORBIDDEN", "Links are read by the person's own window.")
	}
	var named, unnamed graphquery.Target
	// The hub answers from the handle alone: the call reads nothing, and takes no place among the reads.
	err := s.queries.serveFree(ctx, graphquery.OperationLinked, unnamed, func(ctx context.Context, _ *graphHistoryCall) error {
		var openErr error
		named, openErr = s.queries.hub.OpenPageHandle(ctx, window, invocation.ForPluginUI(caller.Plugin, window).Principal(), handle)
		return openErr
	})
	return named, err
}

// History is [GraphQueryService.History] of a resource of the plugin.
func (s *PluginGraphService) History(ctx context.Context, caller PluginGraphCaller, request graphquery.HistoryRequest) (graphquery.HistoryResult, error) {
	read, err := narrowed(ctx, s, caller, historyRead{request: request})
	if err != nil {
		return graphquery.HistoryResult{}, err
	}
	return s.queries.History(ctx, read.request)
}

// Changes is [GraphQueryService.Changes] around one resource of the plugin, without runs.
func (s *PluginGraphService) Changes(ctx context.Context, caller PluginGraphCaller, request graphquery.ChangesRequest) (graphquery.Changes, error) {
	read, err := narrowed(ctx, s, caller, changesRead{request: request})
	if err != nil {
		return graphquery.Changes{}, err
	}
	return s.queries.Changes(ctx, read.request)
}

// Find is [GraphQueryService.Find] in a connection of the plugin.
func (s *PluginGraphService) Find(ctx context.Context, caller PluginGraphCaller, request graphquery.FindRequest) (graphquery.Matches, error) {
	read, err := narrowed(ctx, s, caller, findRead{request: request})
	if err != nil {
		return graphquery.Matches{}, err
	}
	return s.queries.Find(ctx, read.request)
}

// Path is [GraphQueryService.Path] between two resources of one connection of the plugin.
func (s *PluginGraphService) Path(ctx context.Context, caller PluginGraphCaller, request graphquery.PathRequest) (graphquery.Path, error) {
	read, err := narrowed(ctx, s, caller, pathRead{request: request})
	if err != nil {
		return graphquery.Path{}, err
	}
	result, err := s.queries.Path(ctx, read.request)
	withoutEdgeFacts(result.Edges)
	return result, err
}

// Diff is [GraphQueryService.Diff] around one resource of the plugin, without runs.
func (s *PluginGraphService) Diff(ctx context.Context, caller PluginGraphCaller, request graphquery.DiffRequest) (graphquery.Changes, error) {
	read, err := narrowed(ctx, s, caller, diffRead{request: request})
	if err != nil {
		return graphquery.Changes{}, err
	}
	return s.queries.Diff(ctx, read.request)
}

// Explain is [GraphQueryService.Explain] of two resources of one connection of the plugin.
func (s *PluginGraphService) Explain(ctx context.Context, caller PluginGraphCaller, request graphquery.ExplainRequest) (graphquery.Explanation, error) {
	read, err := narrowed(ctx, s, caller, explainRead{request: request})
	if err != nil {
		return graphquery.Explanation{}, err
	}
	result, err := s.queries.Explain(ctx, read.request)
	withoutEdgeFacts(result.Edges)
	return result, err
}

// Dependents is [GraphQueryService.Dependents] of a resource of the plugin.
func (s *PluginGraphService) Dependents(ctx context.Context, caller PluginGraphCaller, request graphquery.DependentsRequest) (graphquery.Dependents, error) {
	if err := s.admitPage(ctx, caller, request.Target); err != nil {
		return graphquery.Dependents{}, err
	}
	return s.queries.Dependents(ctx, request)
}

// Coverage is [GraphQueryService.Coverage] of a connection of the plugin.
func (s *PluginGraphService) Coverage(ctx context.Context, caller PluginGraphCaller, request graphquery.CoverageRequest) (graphquery.CoverageResult, error) {
	read, err := narrowed(ctx, s, caller, coverageRead{request: request})
	if err != nil {
		return graphquery.CoverageResult{}, err
	}
	return s.queries.Coverage(ctx, read.request)
}

// Catalog is [GraphQueryService.Catalog] of one connection of the plugin, without the kinds of key, and of the types that can link to one only the plugin's own.
func (s *PluginGraphService) Catalog(ctx context.Context, caller PluginGraphCaller, request graphquery.CatalogRequest) (graphquery.CatalogResult, error) {
	if err := s.admitPage(ctx, caller, request.Target); err != nil {
		return graphquery.CatalogResult{}, err
	}
	result, err := s.queries.catalog(ctx, request, graphquery.LinkedTypesOf(caller.Plugin))
	result.KeyKinds = nil
	return result, err
}

// ActionRuns is [GraphQueryService.ActionRuns] of one resource of the plugin, as a browser page is told them: without session labels, and by the hub's names.
func (s *PluginGraphService) ActionRuns(ctx context.Context, caller PluginGraphCaller, request graphquery.ActionRunsRequest) (graphquery.ActionRunsResult, error) {
	if err := s.admitPage(ctx, caller, request.Target); err != nil {
		return graphquery.ActionRunsResult{}, err
	}
	if request.Target.Reference == nil {
		return graphquery.ActionRunsResult{}, resourcev2.NewError("INVALID_REQUEST", "A page reads the runs of one resource.")
	}
	request.TrimRuns = true
	return s.queries.ActionRuns(ctx, request)
}

// admitPage refuses, before anything is admitted, a call that no authenticated window makes, a caller that is no page and a target that is not of the page's own plugin.
func (s *PluginGraphService) admitPage(ctx context.Context, caller PluginGraphCaller, targets ...graphquery.Target) error {
	if _, authenticated := s.queries.policy.AuthenticatedWindow(ctx); !authenticated || caller.Plugin == "" || !s.shows(caller.Plugin) {
		return resourcev2.NewError("FORBIDDEN", "The graph is read by the pages of a plugin in the host's windows.")
	}
	for _, target := range targets {
		if target.PluginID != caller.Plugin {
			return pageRefusal()
		}
	}
	return nil
}

// narrowed is the read of a page, refused or narrowed to the page before anything is admitted.
func narrowed[Read graphRead](ctx context.Context, s *PluginGraphService, caller PluginGraphCaller, read Read) (Read, error) {
	var none Read
	if err := s.admitPage(ctx, caller, read.targets()...); err != nil {
		return none, err
	}
	held, err := narrowToPage(caller.Plugin, read)
	if err != nil {
		return none, err
	}
	narrow, ok := held.(Read)
	if !ok {
		return none, resourcev2.NewError("INTERNAL", "The read of a page could not be narrowed.")
	}
	return narrow, nil
}
