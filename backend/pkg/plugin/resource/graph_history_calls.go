package resource

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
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

// checkGraphHistoryBounds refuses an answer that is larger than the bounds the history was asked to keep to. The history is not
// trusted to have kept them: what a window is sent is bounded here too.
func checkGraphHistoryBounds(count, maximum int, coverage graphhistory.Coverage) error {
	if count > maximum || len(coverage.Unobserved) > graphhistory.MaxUnobserved {
		return resourcev2.NewError("INTERNAL", "Graph history returned more than the request allows.")
	}
	return nil
}

// Info says whether the history can be read, and why not when it cannot. A request that names a connection has that
// connection admitted first and gets the start of its history; one that names none asks about the history as a whole.
// An unavailable history is an answer and never an error, so a window can ask before it shows anything.
func (s *GraphHistoryService) Info(ctx context.Context, request GraphHistoryInfoRequest) (GraphHistoryInfo, error) {
	target := GraphHistoryTarget{PluginID: request.PluginID, Route: request.Route, Reference: nil}
	if err := validateGraphHistoryTarget(target, targetOptional); err != nil {
		return GraphHistoryInfo{}, err
	}
	var result GraphHistoryInfo
	err := s.serve(ctx, "graphhistory.Info", target, s.readTimeout, false, func(ctx context.Context, call *graphHistoryCall) error {
		info, err := s.backend.Info(ctx)
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		if !info.Available {
			result = unavailableInfo(info.Reason)
			return nil
		}
		result = GraphHistoryInfo{Available: true, Reason: "", Version: info.Version, Usage: info.Usage, HistoryStart: "", Settings: info.Settings}
		if result.Settings == nil {
			result.Settings = []graphhistory.Setting{}
		}
		if target.Route.Connection != "" && s.reachOf(ctx, call) == nil {
			result.HistoryStart = historyStartOf(info.Horizons, call.reach.Environment)
		}
		return nil
	})
	return result, err
}

func unavailableInfo(reason graphhistory.Reason) GraphHistoryInfo {
	return GraphHistoryInfo{Available: false, Reason: reason, Version: "", Usage: graphhistory.Usage{FileBytes: 0, LogBytes: 0, UsedBytes: 0, FreeBytes: 0, HistoryStart: ""}, HistoryStart: "", Settings: []graphhistory.Setting{}}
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
// one the caller may not read, are answered alike.
func (s *GraphHistoryService) History(ctx context.Context, request GraphHistoryRequest) (graphhistory.HistoryResult, error) {
	if err := validateGraphHistoryTarget(request.Target, targetResource); err != nil {
		return graphhistory.HistoryResult{}, err
	}
	if err := validateGraphHistoryWindow(request.From, request.To); err != nil {
		return graphhistory.HistoryResult{}, err
	}
	if err := validateGraphHistoryPage(request.Limit, graphhistory.MaxHistoryVersions, request.Cursor); err != nil {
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
		if err = checkGraphHistoryBounds(len(out.Versions), graphhistory.MaxHistoryVersions, out.Coverage); err != nil {
			return err
		}
		result = out
		return nil
	})
	return result, err
}

// Neighbourhood returns the resources around one resource as of an instant, or now, and the edges between them. The
// first node is the resource itself. Every resource of the answer is admitted again for the caller before it is returned.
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
		out, err := s.backend.Neighbourhood(ctx, graphhistory.NeighbourhoodQuery{
			Root: subject(call.reach, *request.Target.Reference), At: request.At, Up: request.Up, Down: request.Down,
			Relationships: request.Relationships, MaxNodes: request.MaxNodes, Allow: call.reach.Allow,
		})
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		if err = checkGraphHistoryBounds(len(out.Nodes), graphhistory.MaxNeighbourhoodNodes, out.Coverage); err != nil {
			return err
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
	if request.Up < 0 || request.Up > graphhistory.MaxNeighbourhoodDepth || request.Down < 0 || request.Down > graphhistory.MaxNeighbourhoodDepth {
		return invalidGraphHistory("Depth must be between zero and five.")
	}
	if request.MaxNodes < 0 || request.MaxNodes > graphhistory.MaxNeighbourhoodNodes {
		return invalidGraphHistory("A neighbourhood holds at most 250 nodes.")
	}
	if len(request.Relationships) > graphhistory.MaxRelationshipFilters {
		return invalidGraphHistory("A neighbourhood is limited to at most 64 relationships.")
	}
	for _, relationship := range request.Relationships {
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
		nodes = append(nodes, GraphHistoryNode{Resource: resource, Depth: node.Depth, State: node.State})
	}
	edges := make([]GraphHistoryEdge, 0, len(out.Links))
	for _, link := range out.Links {
		source, hasSource := position[link.Source]
		target, hasTarget := position[link.Target]
		if !hasSource || !hasTarget {
			return GraphHistoryNeighbourhood{}, resourcev2.NewError("INTERNAL", "Graph history returned an edge between resources it did not return.")
		}
		edges = append(edges, GraphHistoryEdge{Source: source, Target: target, Type: link.Relationship, Label: link.Label, From: link.From, To: link.To})
	}
	return GraphHistoryNeighbourhood{Nodes: nodes, Edges: edges, Coverage: out.Coverage, Truncation: out.Truncation}, nil
}

// Changes returns what changed in a window for one resource, or for a connection and optionally one type of it, as slim
// entries in order of time, a page at a time.
func (s *GraphHistoryService) Changes(ctx context.Context, request GraphHistoryChangesRequest) (GraphHistoryChanges, error) {
	if err := validateGraphHistoryTarget(request.Target, targetEither); err != nil {
		return GraphHistoryChanges{}, err
	}
	if !graphHistoryText(request.Type) || (request.Target.Reference != nil && request.Type != "") {
		return GraphHistoryChanges{}, invalidGraphHistory("Name a type only for a call about a connection.")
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
		scope := graphhistory.Ref{Environment: call.reach.Environment, Type: request.Type, Scope: "", Name: ""}
		if request.Target.Reference != nil {
			scope = subject(call.reach, *request.Target.Reference)
		}
		out, err := s.backend.Changes(ctx, graphhistory.ChangesQuery{
			Scope: scope, From: request.From, To: request.To, Limit: request.Limit, Cursor: request.Cursor, Allow: call.reach.Allow,
		})
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		if err = checkGraphHistoryBounds(len(out.Nodes)+len(out.Links), graphhistory.MaxChangeEntries, out.Coverage); err != nil {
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
		nodes = append(nodes, GraphHistoryNodeChange{Kind: change.Kind, At: change.At, Resource: resource})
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
		edges = append(edges, GraphHistoryEdgeChange{Kind: change.Kind, At: change.At, Source: source, Target: target, Type: change.Link.Relationship, Label: change.Link.Label})
	}
	return GraphHistoryChanges{Nodes: nodes, Edges: edges, Next: out.Next, Coverage: out.Coverage, Truncation: out.Truncation}, nil
}

// Coverage says, for each population of a connection, since when it has been observed and when it was not within a
// window, so that a view never draws what nobody saw as what did not change.
func (s *GraphHistoryService) Coverage(ctx context.Context, request GraphHistoryCoverageRequest) (graphhistory.CoverageResult, error) {
	if err := validateGraphHistoryTarget(request.Target, targetConnection); err != nil {
		return graphhistory.CoverageResult{}, err
	}
	if !graphHistoryText(request.Type) {
		return graphhistory.CoverageResult{}, invalidGraphHistory("A type is valid text of at most 512 bytes.")
	}
	if err := validateGraphHistoryWindow(request.From, request.To); err != nil {
		return graphhistory.CoverageResult{}, err
	}
	var result graphhistory.CoverageResult
	err := s.serve(ctx, "graphhistory.Coverage", request.Target, s.readTimeout, true, func(ctx context.Context, call *graphHistoryCall) error {
		if err := s.reachOf(ctx, call); err != nil {
			return err
		}
		out, err := s.backend.Coverage(ctx, graphhistory.CoverageQuery{
			Environment: call.reach.Environment, Type: request.Type, From: request.From, To: request.To, Allow: call.reach.Allow,
		})
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		if err = checkGraphHistoryBounds(len(out.Populations), graphhistory.MaxAllow, out.Coverage); err != nil {
			return err
		}
		result = out
		return nil
	})
	return result, err
}

// Statement runs one bounded, read-only statement over what the caller may read, and returns its result as the opaque,
// versioned envelope of the history. It is for the host's own Graph page: a plugin's views use the typed reads.
func (s *GraphHistoryService) Statement(ctx context.Context, request GraphHistoryStatementRequest) (graphhistory.StatementResult, error) {
	if err := validateGraphHistoryTarget(request.Target, targetOptional); err != nil {
		return graphhistory.StatementResult{}, err
	}
	if err := validateGraphHistoryStatement(request); err != nil {
		return graphhistory.StatementResult{}, err
	}
	var result graphhistory.StatementResult
	err := s.serve(ctx, "graphhistory.Statement", request.Target, s.statementTimeout, true, func(ctx context.Context, call *graphHistoryCall) error {
		if err := s.reachOf(ctx, call); err != nil {
			return err
		}
		out, err := s.backend.Statement(ctx, graphhistory.StatementQuery{
			Text: request.Text, Params: request.Params, Explain: request.Explain, MaxRows: request.MaxRows, Allow: call.reach.Allow,
		})
		if err != nil {
			return s.backendError(ctx, call.operation, err)
		}
		result = out
		return nil
	})
	return result, err
}

func validateGraphHistoryStatement(request GraphHistoryStatementRequest) error {
	if request.Text == "" || len(request.Text) > graphhistory.MaxStatementBytes || !utf8.ValidString(request.Text) || strings.ContainsRune(request.Text, 0) {
		return invalidGraphHistory("A statement is text of at most 16 KiB.")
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
// for completion and filters.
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
		if err = checkGraphHistoryBounds(max(len(out.Types), len(out.Relationships), len(out.LabelKeys)), graphhistory.MaxCatalogEntries, out.Coverage); err != nil {
			return err
		}
		result = out
		return nil
	})
	return result, err
}
