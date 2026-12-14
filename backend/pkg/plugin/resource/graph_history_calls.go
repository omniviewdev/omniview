package resource

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The kinds of target a call takes.
type graphHistoryTargetKind int

const (
	// targetOptional is a call that may name a connection and may name none.
	targetOptional graphHistoryTargetKind = iota
	// targetConnection is a call about one connection.
	targetConnection
	// targetResource is a call about one resource.
	targetResource
	// targetEither is a call about one resource or one connection.
	targetEither
)

// maxGraphHistoryText is the longest plugin, connection, type or relationship a request names.
const maxGraphHistoryText = graphhistory.MaxNameBytes

// invalidGraphHistory is a refusal of a request that never reached the boundary, so it has no request ID: it is the host's error all the same.
func invalidGraphHistory(sentence string) error {
	return apperror.ForResource(resourcev2.NewError("INVALID_REQUEST", sentence), "")
}

// graphHistoryText reports whether text is one the history can keep: valid UTF-8, without a NUL byte and not too long.
func graphHistoryText(text string) bool {
	return len(text) <= maxGraphHistoryText && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// validateGraphHistoryTarget checks what a call names before the boundary is asked about it. A resource is checked in full
// by the admission that follows.
func validateGraphHistoryTarget(target GraphHistoryTarget, kind graphHistoryTargetKind) error {
	if !graphHistoryText(target.PluginID) || !graphHistoryText(target.Route.Connection) {
		return invalidGraphHistory("The plugin and the connection must be valid text of at most 512 bytes.")
	}
	named := target.PluginID != "" || target.Route.Connection != ""
	if named && (target.PluginID == "" || target.Route.Connection == "") {
		return invalidGraphHistory("Name a plugin and a connection together, or neither.")
	}
	switch kind {
	case targetOptional:
		if target.Reference != nil {
			return invalidGraphHistory("This call is about connections, not about one resource.")
		}
	case targetConnection:
		if !named || target.Reference != nil {
			return invalidGraphHistory("This call is about one connection: name a plugin and a connection, and no resource.")
		}
	case targetResource:
		if !named || target.Reference == nil {
			return invalidGraphHistory("This call is about one resource: name a plugin, a connection and a resource.")
		}
	case targetEither:
		if !named {
			return invalidGraphHistory("Name a plugin and a connection, and optionally a resource.")
		}
	}
	return nil
}

// validateGraphHistoryWindow checks the two ends of a window: canonical instants, the start before the end.
func validateGraphHistoryWindow(from, to graphhistory.Instant) error {
	start, err := from.Micros()
	if err != nil {
		return invalidGraphHistory("A window starts at an instant in microseconds since the epoch.")
	}
	end, err := to.Micros()
	if err != nil {
		return invalidGraphHistory("A window ends at an instant in microseconds since the epoch.")
	}
	if start != 0 && end != 0 && start >= end {
		return invalidGraphHistory("A window must start before it ends.")
	}
	return nil
}

// graphHistoryMaxVersions is the most versions that one page of a History call holds: the bound that GraphHistoryRequest.Limit says, which the generated types and the
// runtime of the window repeat. The seam holds pages of up to [graphhistory.MaxHistoryVersions], which is more, and the host keeps to what its binding says until the
// binding is generated again with the larger bound: a request over it is refused before the history is asked, and so is an answer over it.
const graphHistoryMaxVersions = 500

// validateGraphHistoryPage checks the size of a page and its cursor against the bounds of the history.
func validateGraphHistoryPage(limit, maximum int, cursor string) error {
	if limit < 0 || limit > maximum {
		return invalidGraphHistory("The page size is over the limit of the call.")
	}
	if len(cursor) > graphhistory.MaxCursorBytes || !utf8.ValidString(cursor) {
		return invalidGraphHistory("The cursor is not one this call gave.")
	}
	return nil
}

func validateGraphHistoryInstant(at graphhistory.Instant) error {
	if _, err := at.Micros(); err != nil {
		return invalidGraphHistory("An instant is microseconds since the epoch.")
	}
	return nil
}

// checkGraphHistoryBounds refuses an answer that is larger than the bounds the history was asked to keep to, and one whose
// coverage names a population that the caller may not read. The history is not trusted to have kept to either: what a window
// is sent is held to them here too.
func checkGraphHistoryBounds(count, maximum int, coverage graphhistory.Coverage, allow []graphhistory.Population) error {
	if count > maximum || len(coverage.Unobserved) > graphhistory.MaxUnobserved {
		return resourcev2.NewError("INTERNAL", "Graph history returned more than the request allows.")
	}
	for _, population := range coverage.Unobserved {
		if !(graphhistory.Unit{Type: population.Type, Scope: population.Scope}).Within(population.Environment, allow) {
			return resourcev2.NewError("INTERNAL", "Graph history returned a population the caller may not read.")
		}
	}
	return nil
}

// checkGraphHistoryCatalogTypes refuses a catalog that counts a type that no population of the allow list holds: that there is such
// a type is something the caller may not know. The names of relationships and label keys name no population, so what they count rests
// on the history, which must count nothing outside the list.
func checkGraphHistoryCatalogTypes(types []graphhistory.CatalogEntry, allow []graphhistory.Population) error {
	for _, entry := range types {
		if !slices.ContainsFunc(allow, func(population graphhistory.Population) bool { return population.Type == entry.Name }) {
			return resourcev2.NewError("INTERNAL", "Graph history counted a type the caller may not read.")
		}
	}
	return nil
}

// Info says whether the history can be read, and why not when it cannot. A history that is turned off says so without being asked
// anything, so that its files are left alone. A request that names a connection also asks whether recording is on for it; one that
// names none asks about the history as a whole. An unavailable history is an answer and never an error, so a window can ask before
// it shows anything. What it says of a connection is what that connection observes: the start of the history is told only to a
// connection that reaches something of it, and a connection that reaches nothing is told nothing of the environment it shares. The
// size and the settings are those of the whole history.
func (s *GraphHistoryService) Info(ctx context.Context, request GraphHistoryInfoRequest) (GraphHistoryInfo, error) {
	target := GraphHistoryTarget{PluginID: request.PluginID, Route: request.Route, Reference: nil}
	if err := validateGraphHistoryTarget(target, targetOptional); err != nil {
		return GraphHistoryInfo{}, err
	}
	var result GraphHistoryInfo
	err := s.serve(ctx, "graphhistory.Info", target, s.readTimeout, false, func(ctx context.Context, call *graphHistoryCall) error {
		if !s.settings.Active() {
			result = unavailableInfo(graphhistory.ReasonOff)
			return nil
		}
		info, err := s.backend.Info(ctx)
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		if !info.Available {
			result = unavailableInfo(info.Reason)
			return nil
		}
		if target.Route.Connection != "" && !s.settings.Enabled(target.PluginID, target.Route.Connection) {
			result = unavailableInfo(graphhistory.ReasonOff)
			return nil
		}
		result = GraphHistoryInfo{
			Available: true, Reason: "", Version: info.Version, Usage: info.Usage, HistoryStart: "", Settings: info.Settings, Promptness: info.Promptness,
			NeighbourhoodDepth: s.settings.NeighbourhoodDepth(), Recording: nil,
		}
		if result.Settings == nil {
			result.Settings = []graphhistory.Setting{}
		}
		if target.Route.Connection != "" {
			result.Recording = s.ingest.recording(target.PluginID, target.Route.Connection)
			if s.reachOf(ctx, call) == nil {
				result.HistoryStart = historyStartOf(info.Horizons, call.reach.Environment)
			} else {
				// A connection that reaches nothing is told nothing of when the history it shares began, in whichever field: with one
				// environment the usage says it too. The sizes stay.
				result.Usage.HistoryStart = ""
			}
		}
		return nil
	})
	return result, err
}

func unavailableInfo(reason graphhistory.Reason) GraphHistoryInfo {
	return GraphHistoryInfo{Available: false, Reason: reason, Version: "", Usage: graphhistory.Usage{FileBytes: 0, LogBytes: 0, UsedBytes: 0, FreeBytes: 0, HistoryStart: ""}, HistoryStart: "", Settings: []graphhistory.Setting{}, Promptness: "", NeighbourhoodDepth: 0, Recording: nil}
}

// settledOf is the instant a history says its answer is complete up to, when it is one: an instant that is not in the form of
// an instant is the history's fault and is no instant, so a window claims nothing of how complete the answer is. The history is
// not trusted to have kept to its contract here, as it is not anywhere in this file.
func settledOf(settled graphhistory.Instant) graphhistory.Instant {
	if _, err := settled.Micros(); err != nil {
		return ""
	}
	return settled
}

func historyStartOf(horizons []graphhistory.Horizon, environment graphhistory.Environment) graphhistory.Instant {
	for _, horizon := range horizons {
		if horizon.Environment == environment {
			return horizon.HistoryStart
		}
	}
	return ""
}

// History returns the versions of one resource, newest first, a page at a time. A resource that was never recorded, and
// one the caller may not read, are answered alike. A label whose value the host withholds is a key of the version's
// WithheldLabels, and never of its Labels: a version says that the label exists and that its value is not recorded.
func (s *GraphHistoryService) History(ctx context.Context, request GraphHistoryRequest) (graphhistory.HistoryResult, error) {
	if err := validateGraphHistoryTarget(request.Target, targetResource); err != nil {
		return graphhistory.HistoryResult{}, err
	}
	if err := validateGraphHistoryWindow(request.From, request.To); err != nil {
		return graphhistory.HistoryResult{}, err
	}
	if err := validateGraphHistoryPage(request.Limit, graphHistoryMaxVersions, request.Cursor); err != nil {
		return graphhistory.HistoryResult{}, err
	}
	var result graphhistory.HistoryResult
	err := s.serve(ctx, "graphhistory.History", request.Target, s.readTimeout, true, func(ctx context.Context, call *graphHistoryCall) error {
		if err := s.reachOf(ctx, call); err != nil {
			return err
		}
		out, err := s.backend.History(ctx, graphhistory.HistoryQuery{
			Node: subject(call.reach, *request.Target.Reference), From: request.From, To: request.To,
			Limit: request.Limit, Cursor: request.Cursor, Allow: call.reach.Allow,
		})
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		if err = checkGraphHistoryBounds(len(out.Versions), graphHistoryMaxVersions, out.Coverage, call.reach.Allow); err != nil {
			return err
		}
		for i := range out.Versions {
			if out.Versions[i].WithheldLabels == nil {
				out.Versions[i].WithheldLabels = []string{}
			}
		}
		out.Settled = settledOf(out.Settled)
		result = out
		return nil
	})
	return result, err
}

// ActionRuns returns the completed attempts linked to one exact resource incarnation, newest first.
func (s *GraphHistoryService) ActionRuns(ctx context.Context, request GraphHistoryRequest) (GraphActionRunsResult, error) {
	if err := validateGraphHistoryTarget(request.Target, targetResource); err != nil {
		return GraphActionRunsResult{}, err
	}
	if uid := request.Target.Reference.Incarnation; uid == nil || *uid == "" || !graphHistoryText(*uid) {
		return GraphActionRunsResult{}, invalidGraphHistory("Action history requires a valid resource incarnation.")
	}
	if err := validateGraphHistoryWindow(request.From, request.To); err != nil {
		return GraphActionRunsResult{}, err
	}
	if err := validateGraphHistoryPage(request.Limit, graphhistory.MaxActionRuns, request.Cursor); err != nil {
		return GraphActionRunsResult{}, err
	}
	if s.actionWindows.WindowRealm == nil {
		return GraphActionRunsResult{}, apperror.ForResource(resourcev2.NewError("FORBIDDEN", "Action history requires an authenticated window."), "")
	}
	var result GraphActionRunsResult
	err := s.serveWith(ctx, s.actionWindows, "graphhistory.ActionRuns", request.Target, s.readTimeout, true, true, func(ctx context.Context, call *graphHistoryCall) error {
		page, readErr := s.readActionRuns(ctx, call, request)
		result = page
		return readErr
	})
	if err != nil {
		return GraphActionRunsResult{}, err
	}
	return result, nil
}

func (s *GraphHistoryService) readActionRuns(ctx context.Context, call *graphHistoryCall, request GraphHistoryRequest) (GraphActionRunsResult, error) {
	if err := s.reachOf(ctx, call); err != nil {
		return GraphActionRunsResult{}, err
	}
	reference := *call.target.Reference
	query := graphhistory.ActionRunsQuery{
		Node: subject(call.reach, reference), Incarnation: *reference.Incarnation, Allow: call.reach.Allow,
		From: request.From, To: request.To, Limit: request.Limit, Cursor: request.Cursor,
	}
	if err := query.Validate(); err != nil {
		return GraphActionRunsResult{}, s.backendError(ctx, call.operation, err)
	}
	details := s.details()
	environment := query.Node.Environment
	environments := []graphhistory.Environment{environment}
	cleared := details.clearedIn(environments)
	if details.clearingIn(environment) {
		return GraphActionRunsResult{}, resourcev2.NewError("UNAVAILABLE", "This graph history is being cleared.")
	}
	out, err := s.backend.ActionRuns(ctx, query)
	if err != nil {
		return GraphActionRunsResult{}, s.backendError(ctx, call.operation, err)
	}
	result, err := projectGraphActionRuns(out, query, call.target.PluginID)
	if err != nil {
		return GraphActionRunsResult{}, err
	}
	// The same incarnation must still be reachable when the read finishes.
	if err = s.checkReference(ctx, call.target.PluginID, call.target.Route, reference); err != nil {
		return GraphActionRunsResult{}, err
	}
	if err = s.reachOf(ctx, call); err != nil {
		return GraphActionRunsResult{}, err
	}
	if call.reach.Environment != environment {
		return GraphActionRunsResult{}, resourcev2.NewError("RESET_REQUIRED", "The connection changed while the history was read.")
	}
	if !s.settings.Active() || !s.settings.Enabled(call.target.PluginID, call.target.Route.Connection) {
		return GraphActionRunsResult{}, s.backendError(ctx, call.operation, graphhistory.Unavailable(graphhistory.ReasonOff))
	}
	// A clear can start and finish while the backend read is in flight.
	if details.clearedIn(environments) != cleared || details.clearingIn(environment) {
		return GraphActionRunsResult{}, resourcev2.NewError("UNAVAILABLE", "This graph history changed while it was read.")
	}
	if err = invocation.Recheck(ctx); err != nil {
		return GraphActionRunsResult{}, err
	}
	return result, nil
}

func projectGraphActionRuns(out graphhistory.ActionRunsResult, query graphhistory.ActionRunsQuery, pluginID string) (GraphActionRunsResult, error) {
	if err := out.Validate(query); err != nil {
		return GraphActionRunsResult{}, resourcev2.NewError("INTERNAL", "Graph history returned an invalid action run page.")
	}
	runs := make([]GraphActionRun, len(out.Runs))
	for i := range out.Runs {
		run := &out.Runs[i]
		if run.PluginID != pluginID {
			return GraphActionRunsResult{}, resourcev2.NewError("INTERNAL", "Graph history returned an invalid action run page.")
		}
		link := &run.Links[0]
		// When both roles match, prefer the explicit receipt over the requested target.
		for j := 1; j < len(run.Links); j++ {
			if run.Links[j].Role == graphhistory.ActionRoleAffected {
				link = &run.Links[j]
			}
		}
		runs[i] = GraphActionRun{
			RunID: run.RunID, ActionID: run.ActionID, ActorKind: run.ActorKind, SessionLabel: run.SessionLabel,
			Started: run.Started, Finished: run.Finished, Outcome: run.Outcome, Role: link.Role,
			Disposition: link.Disposition, Incomplete: run.Incomplete,
		}
	}
	return GraphActionRunsResult{Runs: runs, Next: out.Next}, nil
}

// Neighbourhood returns the resources around one resource as of an instant, or now, and the edges between them. The
// first node is the resource itself. Every resource of the answer is admitted again for the caller before it is returned.
// A resource of a type, or of a scope, that the connection does not observe is not returned, and nor is a relationship that
// reaches one: a view draws no line to a resource it cannot be shown. A resource of a type that the connection does not
// observe is answered as a resource of a type that was never recorded.
func (s *GraphHistoryService) Neighbourhood(ctx context.Context, request GraphHistoryNeighbourhoodRequest) (GraphHistoryNeighbourhood, error) {
	if err := validateGraphHistoryTarget(request.Target, targetResource); err != nil {
		return GraphHistoryNeighbourhood{}, err
	}
	if err := validateGraphHistoryNeighbourhood(request); err != nil {
		return GraphHistoryNeighbourhood{}, err
	}
	var result GraphHistoryNeighbourhood
	err := s.serve(ctx, "graphhistory.Neighbourhood", request.Target, s.readTimeout, true, func(ctx context.Context, call *graphHistoryCall) error {
		if err := s.reachOf(ctx, call); err != nil {
			return err
		}
		root := subject(call.reach, *request.Target.Reference)
		out, err := s.backend.Neighbourhood(ctx, graphhistory.NeighbourhoodQuery{
			Root: root, At: request.At, Up: request.Up, Down: request.Down,
			Relationships: request.Relationships, Links: false, MaxNodes: request.MaxNodes, Allow: call.reach.Allow,
		})
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		if err = checkGraphHistoryBounds(len(out.Nodes), graphhistory.MaxNeighbourhoodNodes, out.Coverage, call.reach.Allow); err != nil {
			return err
		}
		if err = checkGraphHistoryNodes(out.Nodes); err != nil {
			return err
		}
		if len(out.Nodes) > 0 && out.Nodes[0].Ref != root {
			return resourcev2.NewError("INTERNAL", "Graph history did not answer with the resource first.")
		}
		result, err = s.translateNeighbourhood(ctx, call, out)
		return err
	})
	return result, err
}

func validateGraphHistoryNeighbourhood(request GraphHistoryNeighbourhoodRequest) error {
	if err := validateGraphHistoryInstant(request.At); err != nil {
		return err
	}
	if err := validateGraphHistoryReach(request.Up, request.Down, request.Relationships); err != nil {
		return err
	}
	if request.MaxNodes < 0 || request.MaxNodes > graphhistory.MaxNeighbourhoodNodes {
		return invalidGraphHistory("A neighbourhood holds at most 250 nodes.")
	}
	return nil
}

// validateGraphHistoryReach checks how far a call follows the edges around a resource, and along which relationships.
func validateGraphHistoryReach(up, down int, relationships []string) error {
	if up < 0 || up > graphhistory.MaxNeighbourhoodDepth || down < 0 || down > graphhistory.MaxNeighbourhoodDepth {
		return invalidGraphHistory("Depth must be between zero and five.")
	}
	if len(relationships) > graphhistory.MaxRelationshipFilters {
		return invalidGraphHistory("A neighbourhood is limited to at most 64 relationships.")
	}
	for _, relationship := range relationships {
		if relationship == "" || !graphHistoryText(relationship) {
			return invalidGraphHistory("A relationship is valid text of at most 512 bytes.")
		}
	}
	return nil
}

// translateNeighbourhood names every node of the answer in the caller's terms and admits it again, then points each edge at its
// nodes. An edge whose end is not among the nodes breaks the contract of the history and fails the call.
func (s *GraphHistoryService) translateNeighbourhood(ctx context.Context, call *graphHistoryCall, out graphhistory.NeighbourhoodResult) (GraphHistoryNeighbourhood, error) {
	nodes := make([]GraphHistoryNode, 0, len(out.Nodes))
	position := make(map[graphhistory.Ref]int, len(out.Nodes))
	for _, node := range out.Nodes {
		resource, err := s.resourceOf(ctx, call, node.Ref)
		if err != nil {
			return GraphHistoryNeighbourhood{}, err
		}
		position[node.Ref] = len(nodes)
		nodes = append(nodes, GraphHistoryNode{Resource: resource, Depth: node.Depth, State: node.State, Unresolved: node.Unresolved})
	}
	edges := make([]GraphHistoryEdge, 0, len(out.Links))
	for _, link := range out.Links {
		source, hasSource := position[link.Source]
		target, hasTarget := position[link.Target]
		if !hasSource || !hasTarget {
			return GraphHistoryNeighbourhood{}, resourcev2.NewError("INTERNAL", "Graph history returned an edge between resources it did not return.")
		}
		if link.Sense == graphhistory.SenseInverse {
			source, target = target, source
		}
		edges = append(edges, GraphHistoryEdge{Source: source, Target: target, Type: link.Relationship, Label: link.Label, From: link.From, To: link.To})
	}
	return GraphHistoryNeighbourhood{Nodes: nodes, Edges: edges, Coverage: out.Coverage, Truncation: out.Truncation, Settled: settledOf(out.Settled)}, nil
}

// Find returns the resources of one type whose names begin with a prefix, as of an instant or now, in order of scope and
// name, a page at a time. The caller must be able to read the type, and the scope when one is named: what it cannot read is
// not found, as a resource that was never recorded is not. A resource found as of an instant says whether it still exists
// now. A find that asks for the removed resources also returns those that did not exist at the instant and had existed
// before it, each as its last state, with the instant that state ended. Every resource of the answer is admitted again for
// the caller before it is returned, and the answer is held to what was asked: a resource of another type or scope, or whose
// name does not begin with the prefix, or a removal that does not fit the request, fails the whole call.
func (s *GraphHistoryService) Find(ctx context.Context, request GraphHistoryFindRequest) (GraphHistoryMatches, error) {
	unit, err := validateGraphHistoryFind(request)
	if err != nil {
		return GraphHistoryMatches{}, err
	}
	var result GraphHistoryMatches
	err = s.serve(ctx, "graphhistory.Find", request.Target, s.readTimeout, true, func(ctx context.Context, call *graphHistoryCall) error {
		var found error
		result, found = s.find(ctx, call, request, unit)
		return found
	})
	return result, err
}

// find asks the history for one page of a find within what the caller may read, and names every match in the caller's terms.
func (s *GraphHistoryService) find(ctx context.Context, call *graphHistoryCall, request GraphHistoryFindRequest, unit graphhistory.Unit) (GraphHistoryMatches, error) {
	if err := s.reachOf(ctx, call); err != nil {
		return GraphHistoryMatches{}, err
	}
	if !graphHistoryReaches(call.reach, unit) {
		return GraphHistoryMatches{}, s.backendError(ctx, call.operation, graphhistory.ErrNotFound)
	}
	asked := graphhistory.FindQuery{
		Environment: call.reach.Environment, Type: unit.Type, Scope: unit.Scope, Prefix: request.Prefix, Name: "", Labels: nil,
		Key: graphhistory.Key{Kind: "", Value: "", Relationship: ""}, At: request.At,
		Limit: request.Limit, Cursor: request.Cursor, Allow: call.reach.Allow, IncludeRemoved: request.IncludeRemoved,
	}
	out, err := s.backend.Find(ctx, asked)
	if err != nil {
		return GraphHistoryMatches{}, s.backendError(ctx, call.operation, err)
	}
	if err = checkGraphHistoryBounds(len(out.Matches), graphhistory.MaxFindResults, out.Coverage, call.reach.Allow); err != nil {
		return GraphHistoryMatches{}, err
	}
	if err = checkGraphHistoryFound(out.Matches, &asked); err != nil {
		return GraphHistoryMatches{}, err
	}
	return s.translateFind(ctx, call, out)
}

// validateGraphHistoryFind checks what a find asks before the boundary is asked about it, and returns the population it
// looks in: the type, and the key of the scope that was named, which is empty for every scope.
func validateGraphHistoryFind(request GraphHistoryFindRequest) (graphhistory.Unit, error) {
	if err := validateGraphHistoryTarget(request.Target, targetConnection); err != nil {
		return graphhistory.Unit{}, err
	}
	units, err := graphHistoryUnits([]GraphHistoryUnit{{Type: request.Type, Scope: request.Scope}})
	if err != nil {
		return graphhistory.Unit{}, err
	}
	if !graphHistoryText(request.Prefix) {
		return graphhistory.Unit{}, invalidGraphHistory("A prefix is valid text of at most 512 bytes.")
	}
	if err = validateGraphHistoryInstant(request.At); err != nil {
		return graphhistory.Unit{}, err
	}
	if err = validateGraphHistoryPage(request.Limit, graphhistory.MaxFindResults, request.Cursor); err != nil {
		return graphhistory.Unit{}, err
	}
	return units[0], nil
}

// graphHistoryReaches reports whether a find may look in a unit. A unit that names a scope is read when the caller may read
// that scope. A unit of every scope is read when the caller may read some scope of its type, and the history leaves out the
// scopes it may not: the allow list is permission, and never selection.
func graphHistoryReaches(reach graphHistoryReach, unit graphhistory.Unit) bool {
	if unit.Scope != "" {
		return unit.Within(reach.Environment, reach.Allow)
	}
	return slices.ContainsFunc(reach.Allow, func(population graphhistory.Population) bool {
		return population.Environment == reach.Environment && population.Type == unit.Type
	})
}

// checkGraphHistoryFound refuses an answer to a find that holds what was not asked about: a resource of another environment or
// type, outside the scope that was named, or with a name that does not begin with the prefix, and a removal that does not fit
// what was asked. The history is not trusted to have kept to what it was asked about.
func checkGraphHistoryFound(matches []graphhistory.Match, asked *graphhistory.FindQuery) error {
	for i := range matches {
		match := &matches[i]
		ref := match.Ref
		if ref.Environment != asked.Environment || ref.Type != asked.Type || (asked.Scope != "" && ref.Scope != asked.Scope) || !strings.HasPrefix(ref.Name, asked.Prefix) {
			return resourcev2.NewError("INTERNAL", "Graph history returned a resource that was not asked about.")
		}
		if !graphHistoryRemovalFits(match, asked) {
			return resourcev2.NewError("INTERNAL", "Graph history returned a removal that does not fit what was asked.")
		}
	}
	return nil
}

// graphHistoryRemovalFits reports whether what a match says of its removal fits what the find asked. A resource that is not
// removed says nothing of one. A resource that is removed was asked for, and says when its last state ended: at or before the
// instant that was read, when one was given, and, when it names the start of a gap the end was found after, no later than
// that end.
func graphHistoryRemovalFits(match *graphhistory.Match, asked *graphhistory.FindQuery) bool {
	if !match.Removed {
		return match.RemovedAt == "" && match.RemovedGap == ""
	}
	removedAt, err := match.RemovedAt.Micros()
	if err != nil || removedAt == 0 || !asked.IncludeRemoved {
		return false
	}
	at, err := asked.At.Micros()
	if err != nil || (at != 0 && removedAt > at) {
		return false
	}
	gap, err := match.RemovedGap.Micros()
	return err == nil && gap <= removedAt
}

// translateFind names every match of the answer in the caller's terms and admits each of them again.
func (s *GraphHistoryService) translateFind(ctx context.Context, call *graphHistoryCall, out graphhistory.FindResult) (GraphHistoryMatches, error) {
	matches := make([]GraphHistoryMatch, 0, len(out.Matches))
	for _, match := range out.Matches {
		resource, err := s.resourceOf(ctx, call, match.Ref)
		if err != nil {
			return GraphHistoryMatches{}, err
		}
		matches = append(matches, GraphHistoryMatch{Resource: resource, State: match.State, Removed: match.Removed, RemovedAt: match.RemovedAt, RemovedGap: match.RemovedGap})
	}
	return GraphHistoryMatches{Matches: matches, Next: out.Next, Coverage: out.Coverage, Truncation: out.Truncation, Settled: settledOf(out.Settled)}, nil
}

// Changes returns what changed in a window among one resource and its neighbours, as slim entries in order of time, a
// page at a time. The neighbours are those of the resource as it was at the start of the window and as it was at its
// end: a resource linked to it only inside the window may be missing. As for a neighbourhood, a resource that the
// connection does not observe, and a relationship that reaches one, is not among them.
func (s *GraphHistoryService) Changes(ctx context.Context, request GraphHistoryChangesRequest) (GraphHistoryChanges, error) {
	if err := validateGraphHistoryTarget(request.Target, targetResource); err != nil {
		return GraphHistoryChanges{}, err
	}
	if err := validateGraphHistoryReach(request.Up, request.Down, request.Relationships); err != nil {
		return GraphHistoryChanges{}, err
	}
	if err := validateGraphHistoryWindow(request.From, request.To); err != nil {
		return GraphHistoryChanges{}, err
	}
	if err := validateGraphHistoryPage(request.Limit, graphhistory.MaxChangeEntries, request.Cursor); err != nil {
		return GraphHistoryChanges{}, err
	}
	var result GraphHistoryChanges
	err := s.serve(ctx, "graphhistory.Changes", request.Target, s.readTimeout, true, func(ctx context.Context, call *graphHistoryCall) error {
		if err := s.reachOf(ctx, call); err != nil {
			return err
		}
		out, err := s.backend.Changes(ctx, graphhistory.ChangesQuery{
			Root: subject(call.reach, *request.Target.Reference), Up: request.Up, Down: request.Down, Relationships: request.Relationships, Links: false,
			From: request.From, To: request.To, Limit: request.Limit, Cursor: request.Cursor, Allow: call.reach.Allow,
		})
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		if err = checkGraphHistoryBounds(len(out.Nodes)+len(out.Links), graphhistory.MaxChangeEntries, out.Coverage, call.reach.Allow); err != nil {
			return err
		}
		result, err = s.translateChanges(ctx, call, out)
		return err
	})
	return result, err
}

// translateChanges names the resources of every change in the caller's terms and admits each of them again.
func (s *GraphHistoryService) translateChanges(ctx context.Context, call *graphHistoryCall, out graphhistory.ChangesResult) (GraphHistoryChanges, error) {
	nodes := make([]GraphHistoryNodeChange, 0, len(out.Nodes))
	for _, change := range out.Nodes {
		resource, err := s.resourceOf(ctx, call, change.Ref)
		if err != nil {
			return GraphHistoryChanges{}, err
		}
		nodes = append(nodes, GraphHistoryNodeChange{Kind: change.Kind, At: change.At, AtGap: change.AtGap, Resource: resource})
	}
	edges := make([]GraphHistoryEdgeChange, 0, len(out.Links))
	for _, change := range out.Links {
		source, err := s.resourceOf(ctx, call, change.Link.Source)
		if err != nil {
			return GraphHistoryChanges{}, err
		}
		target, err := s.resourceOf(ctx, call, change.Link.Target)
		if err != nil {
			return GraphHistoryChanges{}, err
		}
		if change.Link.Sense == graphhistory.SenseInverse {
			source, target = target, source
		}
		edges = append(edges, GraphHistoryEdgeChange{Kind: change.Kind, At: change.At, AtGap: change.AtGap, Source: source, Target: target, Type: change.Link.Relationship, Label: change.Link.Label})
	}
	return GraphHistoryChanges{Nodes: nodes, Edges: edges, Next: out.Next, Coverage: out.Coverage, Truncation: out.Truncation, Settled: settledOf(out.Settled)}, nil
}

// Coverage says, for the populations a request names, or for those it finds when it names none, since when each has
// been observed and when it was not within a window, so that a view never draws what nobody saw as what did not
// change. A population that is named must be one the caller may read, and its answer is held to what was named. The
// populations it finds are those the connection observes, and no other the environment holds.
func (s *GraphHistoryService) Coverage(ctx context.Context, request GraphHistoryCoverageRequest) (graphhistory.CoverageResult, error) {
	if err := validateGraphHistoryTarget(request.Target, targetConnection); err != nil {
		return graphhistory.CoverageResult{}, err
	}
	if !graphHistoryText(request.Type) {
		return graphhistory.CoverageResult{}, invalidGraphHistory("A type is valid text of at most 512 bytes.")
	}
	units, err := graphHistoryUnits(request.Units)
	if err != nil {
		return graphhistory.CoverageResult{}, err
	}
	if len(units) > 0 && request.Type != "" {
		return graphhistory.CoverageResult{}, invalidGraphHistory("Name units or a type, not both.")
	}
	if err = validateGraphHistoryWindow(request.From, request.To); err != nil {
		return graphhistory.CoverageResult{}, err
	}
	var result graphhistory.CoverageResult
	err = s.serve(ctx, "graphhistory.Coverage", request.Target, s.readTimeout, true, func(ctx context.Context, call *graphHistoryCall) error {
		if err := s.reachOf(ctx, call); err != nil {
			return err
		}
		for _, unit := range units {
			if !unit.Within(call.reach.Environment, call.reach.Allow) {
				return s.backendError(ctx, call.operation, graphhistory.ErrNotFound)
			}
		}
		out, err := s.backend.Coverage(ctx, graphhistory.CoverageQuery{
			Environment: call.reach.Environment, Units: units, Type: request.Type, From: request.From, To: request.To, Allow: call.reach.Allow,
		})
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		maximum := graphhistory.MaxAllow
		if len(units) > 0 {
			maximum = len(units)
		}
		if err = checkGraphHistoryBounds(len(out.Populations), maximum, out.Coverage, call.reach.Allow); err != nil {
			return err
		}
		if err = checkGraphHistoryNamed(out.Populations, call.reach.Environment, units); err != nil {
			return err
		}
		if err = checkGraphHistoryReadable(out.Populations, call.reach.Allow); err != nil {
			return err
		}
		if err = checkGraphHistoryFirstObserved(out.Populations); err != nil {
			return err
		}
		out.Settled = settledOf(out.Settled)
		result = out
		return nil
	})
	return result, err
}

// graphHistoryUnits names the units of a request in the history's terms: the scope entries of each become its scope key,
// which must be the canonical one, so that a unit is the same text whoever wrote it.
func graphHistoryUnits(units []GraphHistoryUnit) ([]graphhistory.Unit, error) {
	if len(units) > graphhistory.MaxCoverageUnits {
		return nil, invalidGraphHistory("A coverage request names at most 256 units.")
	}
	named := make([]graphhistory.Unit, len(units))
	for i, unit := range units {
		key := graphhistory.ScopeKey(scopeEntries(unit.Scope))
		if _, err := graphhistory.ParseScopeKey(key); err != nil {
			return nil, invalidGraphHistory("A scope names each dimension once, with a dimension that is not empty.")
		}
		named[i] = graphhistory.Unit{Type: unit.Type, Scope: key}
	}
	if err := graphhistory.ValidateUnits(named); err != nil {
		return nil, invalidGraphHistory("A unit is a type, and a scope, of valid text of at most 512 bytes.")
	}
	return named, nil
}

// checkGraphHistoryNamed refuses an answer to named units that holds a population that was not named. The history is not
// trusted to have kept to what it was asked about. A request that names no units is not held to anything here.
func checkGraphHistoryNamed(populations []graphhistory.PopulationCoverage, environment graphhistory.Environment, units []graphhistory.Unit) error {
	if len(units) == 0 {
		return nil
	}
	for _, coverage := range populations {
		unit := graphhistory.Unit{Type: coverage.Population.Type, Scope: coverage.Population.Scope}
		if coverage.Population.Environment != environment || !slices.Contains(units, unit) {
			return resourcev2.NewError("INTERNAL", "Graph history returned a population that was not asked about.")
		}
	}
	return nil
}

// checkGraphHistoryReadable refuses an answer to a coverage read that holds a population the caller may not read, whether the
// read named units or discovered them. The history is not trusted to have kept to what it was allowed to read.
func checkGraphHistoryReadable(populations []graphhistory.PopulationCoverage, allow []graphhistory.Population) error {
	for _, coverage := range populations {
		unit := graphhistory.Unit{Type: coverage.Population.Type, Scope: coverage.Population.Scope}
		if !unit.Within(coverage.Population.Environment, allow) {
			return resourcev2.NewError("INTERNAL", "Graph history returned a population the caller may not read.")
		}
	}
	return nil
}

// checkGraphHistoryFirstObserved refuses an answer that puts a gap, or observation, before its population was first observed: the
// time before that is before the history of the population, which is never a gap. The history is not trusted to have kept to it.
// A population with no first observation is held to nothing: it was never observed.
func checkGraphHistoryFirstObserved(populations []graphhistory.PopulationCoverage) error {
	broken := resourcev2.NewError("INTERNAL", "Graph history returned observation from before a population was first observed.")
	for i := range populations {
		population := &populations[i]
		first, err := population.FirstObserved.Micros()
		if err != nil {
			return broken
		}
		if first == 0 {
			continue
		}
		since, err := population.ObservedSince.Micros()
		if err != nil || (since != 0 && since < first) {
			return broken
		}
		for _, gap := range population.Gaps {
			from, gapErr := gap.From.Micros()
			if gapErr != nil || from < first {
				return broken
			}
		}
	}
	return nil
}

// checkGraphHistoryNodes refuses an answer with a node that is unresolved and holds a state: a resource of which the history holds
// no state at the instant has no incarnation, and is not compared with an earlier state, so it is not historical.
func checkGraphHistoryNodes(nodes []graphhistory.Node) error {
	for _, node := range nodes {
		if node.Unresolved && (node.Incarnation != "" || node.State == graphhistory.NodeHistorical) {
			return resourcev2.NewError("INTERNAL", "Graph history returned a resource that is not recorded as if it were.")
		}
	}
	return nil
}

// Statement runs one bounded, read-only statement over what the caller may read, and returns its result as the versioned
// envelope of the history, which the host checks against the rules of the seam, and against the allow list for every resource
// and population it names, and passes on. It is for the host's own Graph page: a plugin's views use the typed reads.
//
// A statement the history refuses, and can say why, is answered with the diagnostic of the refusal, so that an editor
// can show what is wrong beside the text, whether the statement was to run or to be explained. Any other failure is
// told by its class and nothing else.
func (s *GraphHistoryService) Statement(ctx context.Context, request GraphHistoryStatementRequest) (GraphHistoryStatementResult, error) {
	if err := validateGraphHistoryTarget(request.Target, targetOptional); err != nil {
		return GraphHistoryStatementResult{}, err
	}
	if err := validateGraphHistoryStatement(request); err != nil {
		return GraphHistoryStatementResult{}, err
	}
	var result GraphHistoryStatementResult
	err := s.serve(ctx, "graphhistory.Statement", request.Target, s.statementTimeout, true, func(ctx context.Context, call *graphHistoryCall) error {
		if err := s.reachOf(ctx, call); err != nil {
			return err
		}
		out, err := s.backend.Statement(ctx, graphhistory.StatementQuery{
			Text: request.Text, Params: request.Params, At: request.At, Links: false, Explain: request.Explain, MaxRows: request.MaxRows, Allow: call.reach.Allow,
		})
		if diagnostic, refused := admitGraphHistoryDiagnostic(request.Text, err); refused {
			result = GraphHistoryStatementResult{EnvelopeVersion: 0, Envelope: nil, Diagnostic: &diagnostic, Settled: ""}
			return nil
		}
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		if err = out.ValidateWithin(call.reach.Allow); err != nil {
			// The text of the error says which rule of the seam was broken in fixed words, and holds nothing of the answer.
			s.log.Warnw(ctx, "graph history returned an answer to a statement that breaks the seam", "operation", call.operation, "rule", err.Error())
			return resourcev2.NewError("INTERNAL", "Graph history returned an answer that cannot be shown.")
		}
		result = GraphHistoryStatementResult{EnvelopeVersion: out.EnvelopeVersion, Envelope: out.Envelope, Diagnostic: nil, Settled: settledOf(out.Settled)}
		return nil
	})
	return result, err
}

// admitGraphHistoryDiagnostic returns the diagnostic an error carries when it may be shown, and false when it carries
// none or none that may. What the history says of a statement reaches a window only through here: its message must be
// text the host admits to a person, and its position must lie in the statement that was sent. It is not a proof that
// the message holds no data: that is the rule of [graphhistory.Diagnostic].
func admitGraphHistoryDiagnostic(text string, err error) (graphhistory.Diagnostic, bool) {
	diagnostic, carried := graphhistory.DiagnosticOf(err)
	if !carried {
		return graphhistory.Diagnostic{Message: "", Line: 0, Column: 0}, false
	}
	message, admitted := apperror.PublicText(diagnostic.Message, graphhistory.MaxDiagnosticRunes)
	if !admitted || !positionInGraphHistoryText(text, diagnostic.Line, diagnostic.Column) {
		return graphhistory.Diagnostic{Message: "", Line: 0, Column: 0}, false
	}
	diagnostic.Message = message
	return diagnostic, true
}

// positionInGraphHistoryText reports whether a line and a column, counted from one and zero for unknown, name a place in
// the text: a line it has, and a column from its first character to just past its last. A column needs a line.
func positionInGraphHistoryText(text string, line, column int) bool {
	if line < 0 || column < 0 || (line == 0 && column != 0) {
		return false
	}
	if line == 0 {
		return true
	}
	rest := text
	for range line - 1 {
		_, after, found := strings.Cut(rest, "\n")
		if !found {
			return false
		}
		rest = after
	}
	current, _, _ := strings.Cut(rest, "\n")
	return column == 0 || column <= utf8.RuneCountInString(current)+1
}

func validateGraphHistoryStatement(request GraphHistoryStatementRequest) error {
	if request.Text == "" || len(request.Text) > graphhistory.MaxStatementBytes || !utf8.ValidString(request.Text) || strings.ContainsRune(request.Text, 0) {
		return invalidGraphHistory("A statement is text of at most 16 KiB.")
	}
	if err := validateGraphHistoryInstant(request.At); err != nil {
		return err
	}
	if request.MaxRows < 0 || request.MaxRows > graphhistory.MaxStatementRows {
		return invalidGraphHistory("A statement returns at most 10000 rows.")
	}
	if len(request.Params) > 0 {
		trimmed := strings.TrimSpace(string(request.Params))
		if len(request.Params) > graphhistory.MaxStatementParamsBytes || !json.Valid(request.Params) || !strings.HasPrefix(trimmed, "{") {
			return invalidGraphHistory("Parameters are a JSON object of at most 16 KiB.")
		}
	}
	return nil
}

// Catalog lists the resource types, relationships and label keys that what the caller may read holds, with counts,
// for completion and filters. A type the connection does not observe is not listed, and nothing of it is counted.
func (s *GraphHistoryService) Catalog(ctx context.Context, request GraphHistoryCatalogRequest) (graphhistory.CatalogResult, error) {
	if err := validateGraphHistoryTarget(request.Target, targetOptional); err != nil {
		return graphhistory.CatalogResult{}, err
	}
	var result graphhistory.CatalogResult
	err := s.serve(ctx, "graphhistory.Catalog", request.Target, s.readTimeout, true, func(ctx context.Context, call *graphHistoryCall) error {
		if err := s.reachOf(ctx, call); err != nil {
			return err
		}
		out, err := s.backend.Catalog(ctx, graphhistory.CatalogQuery{Allow: call.reach.Allow})
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		if err = checkGraphHistoryBounds(max(len(out.Types), len(out.Relationships), len(out.LabelKeys)), graphhistory.MaxCatalogEntries, out.Coverage, call.reach.Allow); err != nil {
			return err
		}
		if err = checkGraphHistoryCatalogTypes(out.Types, call.reach.Allow); err != nil {
			return err
		}
		out.Settled = settledOf(out.Settled)
		result = out
		return nil
	})
	return result, err
}
