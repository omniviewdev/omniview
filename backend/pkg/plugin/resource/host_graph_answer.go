package resource

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkgraph "github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph"
)

// The translation of the hub's answers into the SDK's, for the backend of a plugin. The SDK's types are the plugin's contract and the hub's are the host's: the two
// have the same words, and the SDK's leave out what a plugin is never told. Of an answer, a plugin is told no stub, no edge fact and no key link ([graphquery.Edge.Via],
// [graphquery.Edge.Attributes], the keys of an explanation, the key kinds of a catalog and the coverage of the live key index), because the SDK has no member for them and the hub makes
// none for this kind of caller; the session and the parameters of a run and the usage, the size and the settings of the history never are told to it either. Every instant is converted at the
// microsecond, which is the precision of the history.

// hostGraphAnswer holds the first fault of a translation: an instant that the history wrote in a form that no reader takes. The history is at fault for it, and the call fails with
// INTERNAL and no word of it.
type hostGraphAnswer struct {
	fault error
}

func (a *hostGraphAnswer) instant(at graphquery.Instant) time.Time {
	value, err := graphhistory.Instant(at).Time()
	if err != nil && a.fault == nil {
		a.fault = err
	}
	return value
}

func (a *hostGraphAnswer) resource(source graphquery.Resource) sdkgraph.Resource {
	return sdkgraph.Resource{
		PluginID: source.PluginID, Connection: source.Route.Connection, Reference: source.Reference, AddressKey: source.AddressKey, Handle: sdkgraph.Handle(source.Handle),
	}
}

func (a *hostGraphAnswer) truncation(source graphquery.Truncation) sdkgraph.Truncation {
	causes := make([]sdkgraph.Cause, len(source.Causes))
	for i, cause := range source.Causes {
		causes[i] = sdkgraph.Cause(cause)
	}
	return sdkgraph.Truncation{Truncated: source.Truncated, Causes: causes}
}

func (a *hostGraphAnswer) coverage(source *graphquery.Coverage) sdkgraph.Coverage {
	var out sdkgraph.Coverage
	out.Partial, out.UnobservedTotal, out.BeforeHistoryStart = source.Partial, source.UnobservedTotal, source.BeforeHistoryStart
	out.HistoryStart = a.instant(source.HistoryStart)
	for _, population := range source.Unobserved {
		out.Unobserved = append(out.Unobserved, sdkgraph.Population{Connection: population.Connection, Type: population.Type, Scope: population.Scope})
	}
	out.Skipped = a.skipped(source.Skipped)
	for _, unread := range source.Unread {
		out.Unread = append(out.Unread, sdkgraph.Unread{Connection: unread.Connection, Type: unread.Type, Reason: sdkgraph.UnreadReason(unread.Reason)})
	}
	return out
}

func (a *hostGraphAnswer) skipped(source []graphquery.Skipped) []sdkgraph.Skipped {
	var out []sdkgraph.Skipped
	for _, skip := range source {
		out = append(out, sdkgraph.Skipped{Plugin: skip.Plugin, Connection: skip.Connection, Reason: sdkgraph.SkipReason(skip.Reason)})
	}
	return out
}

func (a *hostGraphAnswer) page(source *graphquery.Page) sdkgraph.Page {
	return sdkgraph.Page{Next: source.Next, Coverage: a.coverage(&source.Coverage), Truncation: a.truncation(source.Truncation), Settled: a.instant(source.Settled)}
}

func (a *hostGraphAnswer) count(source graphquery.Count) sdkgraph.Count {
	return sdkgraph.Count{N: source.N, AtLeast: source.AtLeast}
}

func (a *hostGraphAnswer) optionalCount(source *graphquery.Count) *sdkgraph.Count {
	if source == nil {
		return nil
	}
	out := a.count(*source)
	return &out
}

func (a *hostGraphAnswer) nodes(source []graphquery.Node) []sdkgraph.Node {
	out := make([]sdkgraph.Node, len(source))
	for i := range source {
		out[i] = sdkgraph.Node{
			Resource: a.resource(source[i].Resource), Depth: source[i].Depth, State: sdkgraph.NodeState(source[i].State), Unresolved: source[i].Unresolved,
			Attributes: source[i].Attributes,
		}
	}
	return out
}

func (a *hostGraphAnswer) edges(source []graphquery.Edge) []sdkgraph.Edge {
	out := make([]sdkgraph.Edge, len(source))
	for i := range source {
		out[i] = sdkgraph.Edge{
			Source: source[i].Source, Target: source[i].Target, Type: source[i].Type, Label: source[i].Label, Sense: sdkgraph.Sense(source[i].Sense),
			Origin: sdkgraph.Origin(source[i].Origin), From: a.instant(source[i].From), To: a.instant(source[i].To),
		}
	}
	return out
}

func (a *hostGraphAnswer) counts(source *graphquery.Counts) *sdkgraph.Counts {
	if source == nil {
		return nil
	}
	var out sdkgraph.Counts
	out.Total, out.Reason = a.optionalCount(source.Total), sdkgraph.CountReason(source.Reason)
	for _, group := range source.ByRelationship {
		out.ByRelationship = append(out.ByRelationship, sdkgraph.RelationshipCount{
			Relationship: group.Relationship, Sense: sdkgraph.Sense(group.Sense), Direction: sdkgraph.CountDirection(group.Direction), Type: group.Type, Count: a.count(group.Count),
		})
	}
	for _, group := range source.ByAttribute {
		out.ByAttribute = append(out.ByAttribute, sdkgraph.AttributeCount{Value: group.Value, Count: a.count(group.Count)})
	}
	return &out
}

func (a *hostGraphAnswer) info(source *graphquery.Info) sdkgraph.Info {
	return sdkgraph.Info{
		Available: source.Available, Reason: sdkgraph.UnavailableReason(source.Reason), Version: source.Version, HistoryStart: a.instant(source.HistoryStart),
		Promptness: source.Promptness, Skipped: a.skipped(source.Skipped),
	}
}

func (a *hostGraphAnswer) neighbourhood(source *graphquery.Neighbourhood) sdkgraph.Neighbourhood {
	return sdkgraph.Neighbourhood{Page: a.page(&source.Page), Nodes: a.nodes(source.Nodes), Edges: a.edges(source.Edges), Counts: a.counts(source.Counts)}
}

func (a *hostGraphAnswer) version(source *graphquery.Version) sdkgraph.ResourceVersion {
	var out sdkgraph.ResourceVersion
	out.From, out.FromGap, out.To, out.ToGap = a.instant(source.From), a.instant(source.FromGap), a.instant(source.To), a.instant(source.ToGap)
	out.EventTime, out.EndEventTime = a.instant(source.EventTime), a.instant(source.EndEventTime)
	out.Incarnation, out.Labels, out.WithheldLabels, out.Attributes = source.Incarnation, source.Labels, source.WithheldLabels, source.Attributes
	out.EndReason, out.SourceRevision = sdkgraph.EndReason(source.EndReason), source.SourceRevision
	return out
}

func (a *hostGraphAnswer) history(source *graphquery.HistoryResult) sdkgraph.HistoryResult {
	versions := make([]sdkgraph.ResourceVersion, len(source.Versions))
	for i := range source.Versions {
		versions[i] = a.version(&source.Versions[i])
	}
	return sdkgraph.HistoryResult{Page: a.page(&source.Page), Versions: versions, Count: a.optionalCount(source.Count)}
}

func (a *hostGraphAnswer) runLinks(source []graphquery.RunLink) []sdkgraph.RunLink {
	var out []sdkgraph.RunLink
	for _, link := range source {
		out = append(out, sdkgraph.RunLink{Resource: a.resource(link.Resource), Role: link.Role, Disposition: link.Disposition})
	}
	return out
}

func (a *hostGraphAnswer) runChange(source *graphquery.RunChange) sdkgraph.RunChange {
	return sdkgraph.RunChange{
		RunID: source.RunID, ActionID: source.ActionID, ActorKind: source.ActorKind, Started: a.instant(source.Started), Finished: a.instant(source.Finished),
		Outcome: source.Outcome, Incomplete: source.Incomplete, Links: a.runLinks(source.Links),
	}
}

func (a *hostGraphAnswer) nodeChanges(source []graphquery.NodeChange) []sdkgraph.NodeChange {
	out := make([]sdkgraph.NodeChange, len(source))
	for i := range source {
		out[i] = sdkgraph.NodeChange{
			Kind: sdkgraph.ChangeKind(source[i].Kind), At: a.instant(source[i].At), AtGap: a.instant(source[i].AtGap), Resource: a.resource(source[i].Resource), Depth: source[i].Depth,
		}
	}
	return out
}

func (a *hostGraphAnswer) edgeChanges(source []graphquery.EdgeChange) []sdkgraph.EdgeChange {
	out := make([]sdkgraph.EdgeChange, len(source))
	for i := range source {
		out[i] = sdkgraph.EdgeChange{
			Kind: sdkgraph.ChangeKind(source[i].Kind), At: a.instant(source[i].At), AtGap: a.instant(source[i].AtGap), Source: a.resource(source[i].Source),
			Target: a.resource(source[i].Target), Type: source[i].Type, Label: source[i].Label, Sense: sdkgraph.Sense(source[i].Sense), Origin: sdkgraph.Origin(source[i].Origin),
			Depth: source[i].Depth,
		}
	}
	return out
}

func (a *hostGraphAnswer) runChanges(source []graphquery.RunChange) []sdkgraph.RunChange {
	var out []sdkgraph.RunChange
	for i := range source {
		out = append(out, a.runChange(&source[i]))
	}
	return out
}

func (a *hostGraphAnswer) optionalTruncation(source *graphquery.Truncation) *sdkgraph.Truncation {
	if source == nil {
		return nil
	}
	out := a.truncation(*source)
	return &out
}

func (a *hostGraphAnswer) changes(source *graphquery.Changes) sdkgraph.Changes {
	var out sdkgraph.Changes
	out.Page, out.Nodes, out.Edges = a.page(&source.Page), a.nodeChanges(source.Nodes), a.edgeChanges(source.Edges)
	for i := range source.Runs {
		out.Runs = append(out.Runs, sdkgraph.ChangeRun{RunChange: a.runChange(&source.Runs[i].RunChange), At: a.instant(source.Runs[i].At)})
	}
	out.RunTruncation = a.optionalTruncation(source.RunTruncation)
	return out
}

func (a *hostGraphAnswer) matches(source *graphquery.Matches) sdkgraph.Matches {
	out := sdkgraph.Matches{Page: a.page(&source.Page), Matches: make([]sdkgraph.Match, len(source.Matches)), Counts: nil}
	for i := range source.Matches {
		match := &source.Matches[i]
		out.Matches[i] = sdkgraph.Match{
			Resource: a.resource(match.Resource), State: sdkgraph.NodeState(match.State), Removed: match.Removed, RemovedAt: a.instant(match.RemovedAt),
			RemovedGap: a.instant(match.RemovedGap), Attributes: match.Attributes,
		}
	}
	for _, row := range source.Counts {
		out.Counts = append(out.Counts, sdkgraph.CountRow{
			Plugin: row.Plugin, Connection: row.Connection, Type: row.Type, Count: a.optionalCount(row.Count), Reason: sdkgraph.CountReason(row.Reason),
		})
	}
	return out
}

func (a *hostGraphAnswer) path(source *graphquery.Path) sdkgraph.Path {
	return sdkgraph.Path{Page: a.page(&source.Page), Found: source.Found, Nodes: a.nodes(source.Nodes), Edges: a.edges(source.Edges)}
}

func (a *hostGraphAnswer) explanation(source *graphquery.Explanation) sdkgraph.Explanation {
	return sdkgraph.Explanation{
		Page: a.page(&source.Page), Related: source.Related, Reason: sdkgraph.ExplainReason(source.Reason), Nodes: a.nodes(source.Nodes), Edges: a.edges(source.Edges),
	}
}

func (a *hostGraphAnswer) coverageResult(source *graphquery.CoverageResult) sdkgraph.CoverageResult {
	out := sdkgraph.CoverageResult{Page: a.page(&source.Page), Populations: make([]sdkgraph.PopulationCoverage, len(source.Populations))}
	for i := range source.Populations {
		population := &source.Populations[i]
		held := sdkgraph.PopulationCoverage{
			Population:    sdkgraph.Population{Connection: population.Population.Connection, Type: population.Population.Type, Scope: population.Population.Scope},
			FirstObserved: a.instant(population.FirstObserved), ObservedSince: a.instant(population.ObservedSince), Gaps: nil,
		}
		for _, gap := range population.Gaps {
			held.Gaps = append(held.Gaps, sdkgraph.Gap{From: a.instant(gap.From), To: a.instant(gap.To)})
		}
		out.Populations[i] = held
	}
	return out
}

func (a *hostGraphAnswer) entries(source []graphquery.CatalogEntry) []sdkgraph.CatalogEntry {
	out := make([]sdkgraph.CatalogEntry, len(source))
	for i, entry := range source {
		out[i] = sdkgraph.CatalogEntry{Name: entry.Name, Count: entry.Count}
	}
	return out
}

func (a *hostGraphAnswer) catalog(source *graphquery.CatalogResult) sdkgraph.CatalogResult {
	return sdkgraph.CatalogResult{
		Page: a.page(&source.Page), Types: a.entries(source.Types), Relationships: a.entries(source.Relationships), LabelKeys: a.entries(source.LabelKeys),
	}
}

func (a *hostGraphAnswer) origin(source *graphquery.ActionOrigin) *sdkgraph.ActionOrigin {
	if source == nil {
		return nil
	}
	return &sdkgraph.ActionOrigin{
		Kind: source.Kind, CheckID: source.CheckID, CheckVersion: source.CheckVersion, FindingID: source.FindingID, FixID: source.FixID, OfRun: source.OfRun,
	}
}

func (a *hostGraphAnswer) actionRuns(source *graphquery.ActionRunsResult) sdkgraph.ActionRunsResult {
	out := sdkgraph.ActionRunsResult{
		Runs: make([]sdkgraph.ActionRun, len(source.Runs)), Next: source.Next, Settled: a.instant(source.Settled), Truncation: a.optionalTruncation(source.Truncation),
		Skipped: a.skipped(source.Skipped),
	}
	for i := range source.Runs {
		run := &source.Runs[i]
		out.Runs[i] = sdkgraph.ActionRun{
			RunID: run.RunID, ActionID: run.ActionID, ActorKind: run.ActorKind, Origin: a.origin(run.Origin), Started: a.instant(run.Started), Finished: a.instant(run.Finished),
			Outcome: run.Outcome, Role: run.Role, Disposition: run.Disposition, Incomplete: run.Incomplete, Links: a.runLinks(run.Links),
		}
	}
	return out
}

// delta translates what a watch read. A reset holds no change and the SDK is told its cause as the hub words it; a cause that the SDK has no word for is left empty, which the SDK says reads as "read
// again", and the hub gives none for this kind of caller that follows no link and no live source.
func (a *hostGraphAnswer) delta(source *graphquery.Delta) sdkgraph.Delta {
	out := sdkgraph.Delta{
		Cursor: source.Cursor, More: source.More, Settled: a.instant(source.Settled), Coverage: a.coverage(&source.Coverage), Truncation: a.truncation(source.Truncation),
		Nodes: a.nodeChanges(source.Nodes), Edges: a.edgeChanges(source.Edges), Runs: a.runChanges(source.Runs), Reset: nil,
	}
	if len(out.Nodes) == 0 {
		out.Nodes = nil
	}
	if len(out.Edges) == 0 {
		out.Edges = nil
	}
	if reset := source.Reset; reset != nil {
		cause := sdkgraph.ResetCause(reset.Cause)
		if cause != sdkgraph.ResetReach && cause != sdkgraph.ResetExpired && cause != sdkgraph.ResetCleared && cause != sdkgraph.ResetRules && cause != sdkgraph.ResetOverflow &&
			cause != sdkgraph.ResetUnavailable {
			cause = ""
		}
		held := &sdkgraph.Reset{Cause: cause, Connections: nil}
		for _, connection := range reset.Connections {
			held.Connections = append(held.Connections, sdkgraph.WatchedConnection{Plugin: connection.Plugin, Connection: connection.Connection})
		}
		out.Reset = held
	}
	return out
}

// internal is the failure of a call whose answer the history wrote in a form that no reader takes.
func (a *hostGraphAnswer) internal() error {
	if a.fault == nil {
		return nil
	}
	return resourcev2.NewError("INTERNAL", "Graph history could not complete the request.")
}
