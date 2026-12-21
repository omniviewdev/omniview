package resource

import (
	"slices"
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

// Charge variable fields as they are translated, not by making another copy
// of the reply. Each repeated message also pays for its tags, lengths, scalars,
// timestamps and bounded enums. Leave room for the envelope and fixed fields.
const (
	hostGraphReplyBytes = 512 << 10
	hostGraphEnvelope   = 1024
	hostGraphPayload    = hostGraphReplyBytes - hostGraphEnvelope

	// Conservative protobuf overheads per list member, from a single
	// length-delimited field to a version with six nested timestamps.
	wireField    = 8
	wirePair     = 24
	wireRow      = 48
	wireResource = 96
	wireRecord   = 192
)

type hostGraphAnswer struct {
	fault error
	bytes int
}

func (a *hostGraphAnswer) instant(at graphquery.Instant) time.Time {
	value, err := graphhistory.Instant(at).Time()
	if err != nil && a.fault == nil {
		a.fault = err
	}
	return value
}

func (a *hostGraphAnswer) resource(source graphquery.Resource) sdkgraph.Resource {
	// The canonical address key contains every component of the reference.
	a.bytes += wireResource + len(source.PluginID) + len(source.Route.Connection) + 2*len(source.AddressKey) + len(source.Handle)
	if ref := source.Reference; ref != nil {
		a.bytes += wirePair * len(ref.Address.Scope)
		if ref.Incarnation != nil {
			a.bytes += len(*ref.Incarnation)
		}
	}
	return sdkgraph.Resource{
		PluginID: source.PluginID, Connection: source.Route.Connection, Reference: source.Reference, AddressKey: source.AddressKey, Handle: sdkgraph.Handle(source.Handle),
	}
}

func (a *hostGraphAnswer) truncation(source graphquery.Truncation) sdkgraph.Truncation {
	causes := make([]sdkgraph.Cause, len(source.Causes))
	for i, cause := range source.Causes {
		a.bytes += wireField + len(cause)
		causes[i] = sdkgraph.Cause(cause)
	}
	return sdkgraph.Truncation{Truncated: source.Truncated, Causes: causes}
}

func (a *hostGraphAnswer) coverage(source *graphquery.Coverage) sdkgraph.Coverage {
	var out sdkgraph.Coverage
	out.Partial, out.UnobservedTotal, out.BeforeHistoryStart = source.Partial, source.UnobservedTotal, source.BeforeHistoryStart
	out.HistoryStart = a.instant(source.HistoryStart)
	for _, population := range source.Unobserved {
		a.bytes += wireRow + len(population.Connection) + len(population.Type) + len(population.Scope)
		out.Unobserved = append(out.Unobserved, sdkgraph.Population{Connection: population.Connection, Type: population.Type, Scope: population.Scope})
	}
	out.Skipped = a.skipped(source.Skipped)
	for _, unread := range source.Unread {
		a.bytes += wireRow + len(unread.Connection) + len(unread.Type) + len(unread.Reason)
		out.Unread = append(out.Unread, sdkgraph.Unread{Connection: unread.Connection, Type: unread.Type, Reason: sdkgraph.UnreadReason(unread.Reason)})
	}
	return out
}

func (a *hostGraphAnswer) skipped(source []graphquery.Skipped) []sdkgraph.Skipped {
	var out []sdkgraph.Skipped
	for _, skip := range source {
		a.bytes += wireRow + len(skip.Plugin) + len(skip.Connection) + len(skip.Reason)
		out = append(out, sdkgraph.Skipped{Plugin: skip.Plugin, Connection: skip.Connection, Reason: sdkgraph.SkipReason(skip.Reason)})
	}
	return out
}

func (a *hostGraphAnswer) page(source *graphquery.Page) sdkgraph.Page {
	a.bytes += len(source.Next)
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
		a.bytes += wireRow + len(source[i].Attributes)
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
		a.bytes += wireRecord + len(source[i].Type) + len(source[i].Label)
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
		a.bytes += wireResource + len(group.Relationship) + len(group.Type)
		out.ByRelationship = append(out.ByRelationship, sdkgraph.RelationshipCount{
			Relationship: group.Relationship, Sense: sdkgraph.Sense(group.Sense), Direction: sdkgraph.CountDirection(group.Direction), Type: group.Type, Count: a.count(group.Count),
		})
	}
	for _, group := range source.ByAttribute {
		a.bytes += wireRow + len(group.Value)
		out.ByAttribute = append(out.ByAttribute, sdkgraph.AttributeCount{Value: group.Value, Count: a.count(group.Count)})
	}
	return &out
}

func (a *hostGraphAnswer) info(source *graphquery.Info) sdkgraph.Info {
	a.bytes += len(source.Version) + len(source.Promptness)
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

func versionBytes(v *graphquery.Version) int {
	n := wireRecord + len(v.Incarnation) + len(v.Attributes) + len(v.SourceRevision) + len(v.EndReason)
	for key, value := range v.Labels {
		n += wirePair + len(key) + len(value)
	}
	for _, key := range v.WithheldLabels {
		n += wireField + len(key)
	}
	return n
}

func (a *hostGraphAnswer) history(source *graphquery.HistoryResult) sdkgraph.HistoryResult {
	page := a.page(&source.Page)
	versions := make([]sdkgraph.ResourceVersion, 0, len(source.Versions))
	for i := range source.Versions {
		n := versionBytes(&source.Versions[i])
		if a.bytes+n > hostGraphPayload {
			// A cursor after the original page would skip the omitted tail.
			page.Next = ""
			page.Truncation.Truncated = true
			if !slices.Contains(page.Truncation.Causes, sdkgraph.CauseRows) {
				page.Truncation.Causes = append(page.Truncation.Causes, sdkgraph.CauseRows)
			}
			break
		}
		a.bytes += n
		versions = append(versions, a.version(&source.Versions[i]))
	}
	return sdkgraph.HistoryResult{Page: page, Versions: versions, Count: a.optionalCount(source.Count)}
}

func (a *hostGraphAnswer) runLinks(source []graphquery.RunLink) []sdkgraph.RunLink {
	var out []sdkgraph.RunLink
	for _, link := range source {
		a.bytes += wireRow + len(link.Role) + len(link.Disposition)
		out = append(out, sdkgraph.RunLink{Resource: a.resource(link.Resource), Role: link.Role, Disposition: link.Disposition})
	}
	return out
}

func (a *hostGraphAnswer) runChange(source *graphquery.RunChange) sdkgraph.RunChange {
	a.bytes += wireRecord + len(source.RunID) + len(source.ActionID) + len(source.ActorKind) + len(source.Outcome)
	return sdkgraph.RunChange{
		RunID: source.RunID, ActionID: source.ActionID, ActorKind: source.ActorKind, Started: a.instant(source.Started), Finished: a.instant(source.Finished),
		Outcome: source.Outcome, Incomplete: source.Incomplete, Links: a.runLinks(source.Links),
	}
}

func (a *hostGraphAnswer) nodeChanges(source []graphquery.NodeChange) []sdkgraph.NodeChange {
	out := make([]sdkgraph.NodeChange, len(source))
	for i := range source {
		a.bytes += wireResource
		out[i] = sdkgraph.NodeChange{
			Kind: sdkgraph.ChangeKind(source[i].Kind), At: a.instant(source[i].At), AtGap: a.instant(source[i].AtGap), Resource: a.resource(source[i].Resource), Depth: source[i].Depth,
		}
	}
	return out
}

func (a *hostGraphAnswer) edgeChanges(source []graphquery.EdgeChange) []sdkgraph.EdgeChange {
	out := make([]sdkgraph.EdgeChange, len(source))
	for i := range source {
		a.bytes += wireRecord + len(source[i].Type) + len(source[i].Label)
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
		a.bytes += wireResource + len(match.Attributes)
		out.Matches[i] = sdkgraph.Match{
			Resource: a.resource(match.Resource), State: sdkgraph.NodeState(match.State), Removed: match.Removed, RemovedAt: a.instant(match.RemovedAt),
			RemovedGap: a.instant(match.RemovedGap), Attributes: match.Attributes,
		}
	}
	for _, row := range source.Counts {
		a.bytes += wireResource + len(row.Plugin) + len(row.Connection) + len(row.Type)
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
		p := &population.Population
		a.bytes += wireResource + len(p.Connection) + len(p.Type) + len(p.Scope) + wireRow*len(population.Gaps)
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
		a.bytes += wireRow + len(entry.Name)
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
	a.bytes += wireResource + len(source.Kind) + len(source.CheckID) + len(source.CheckVersion) + len(source.FindingID) + len(source.FixID) + len(source.OfRun)
	return &sdkgraph.ActionOrigin{
		Kind: source.Kind, CheckID: source.CheckID, CheckVersion: source.CheckVersion, FindingID: source.FindingID, FixID: source.FixID, OfRun: source.OfRun,
	}
}

func (a *hostGraphAnswer) actionRuns(source *graphquery.ActionRunsResult) sdkgraph.ActionRunsResult {
	a.bytes += len(source.Next)
	out := sdkgraph.ActionRunsResult{
		Runs: make([]sdkgraph.ActionRun, len(source.Runs)), Next: source.Next, Settled: a.instant(source.Settled), Truncation: a.optionalTruncation(source.Truncation),
		Skipped: a.skipped(source.Skipped),
	}
	for i := range source.Runs {
		run := &source.Runs[i]
		a.bytes += wireRecord + len(run.RunID) + len(run.ActionID) + len(run.ActorKind) + len(run.Outcome) + len(run.Role) + len(run.Disposition)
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
	a.bytes += len(source.Cursor)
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
			a.bytes += wirePair + len(connection.Plugin) + len(connection.Connection)
			held.Connections = append(held.Connections, sdkgraph.WatchedConnection{Plugin: connection.Plugin, Connection: connection.Connection})
		}
		out.Reset = held
	}
	if a.bytes > hostGraphPayload {
		// A very large address or coverage list can still overflow a short
		// page. Deliver its continuation, not an error that replays it forever.
		a.bytes = len(out.Cursor)
		var reset sdkgraph.Delta
		reset.Cursor, reset.Settled, reset.More = out.Cursor, out.Settled, out.More
		reset.Reset = &sdkgraph.Reset{Cause: sdkgraph.ResetOverflow, Connections: nil}
		return reset
	}
	return out
}

// Do not hand an oversized message to the SDK encoder. A walk cannot
// lose arbitrary rows without changing its meaning.
func (a *hostGraphAnswer) resultError() error {
	if a.bytes > hostGraphPayload {
		return resourcev2.NewError(scopeCodeResourceLimit, "The graph answer is too large. Ask for a smaller page or selection.")
	}
	if a.fault == nil {
		return nil
	}
	return resourcev2.NewError("INTERNAL", "Graph history could not complete the request.")
}
