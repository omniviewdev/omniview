package graphquery

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The allow list is the permission of a read, and the host hands it on to a history that it does not build. It does not rest on the history to have kept to it: every
// part of an answer that names a resource or a population is held to what the call may read and to what it asked, and an answer that goes outside either is the fault of
// the history, never shown to the person. The history here lies: it answers what the real one would never answer, and each read must refuse, in the words the host
// documents, or show the answer when it is one it may.

// liar is a reader that answers a read as its test says, and every other read as the history does.
type liar struct {
	Reader
	find          func(graphhistory.FindQuery) (graphhistory.FindResult, error)
	history       func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error)
	neighbourhood func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error)
	path          func(graphhistory.PathQuery) (graphhistory.PathResult, error)
	diff          func(graphhistory.DiffQuery) (graphhistory.DiffResult, error)
	changes       func(graphhistory.ChangesQuery) (graphhistory.ChangesResult, error)
	coverage      func(graphhistory.CoverageQuery) (graphhistory.CoverageResult, error)
	statement     func(graphhistory.StatementQuery) (graphhistory.StatementResult, error)
	catalog       func(graphhistory.CatalogQuery) (graphhistory.CatalogResult, error)
	actionRuns    func(graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error)
	// populationChanges and populationRuns are the two feeds that a read of changes merges.
	populationChanges func(graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error)
	populationRuns    func(graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error)
	// count, tally and linked are the three reads that count: of populations, of what a walk reaches, and of the first hop of several roots.
	count  func(graphhistory.CountQuery) (graphhistory.CountResult, error)
	tally  func(graphhistory.TallyQuery) (graphhistory.TallyResult, error)
	linked func(graphhistory.LinkedQuery) (graphhistory.LinkedResult, error)
}

func (l *liar) Count(ctx context.Context, query graphhistory.CountQuery) (graphhistory.CountResult, error) {
	if l.count == nil {
		return l.Reader.Count(ctx, query)
	}
	return l.count(query)
}

func (l *liar) Tally(ctx context.Context, query graphhistory.TallyQuery) (graphhistory.TallyResult, error) {
	if l.tally == nil {
		return l.Reader.Tally(ctx, query)
	}
	return l.tally(query)
}

func (l *liar) Linked(ctx context.Context, query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
	if l.linked == nil {
		return l.Reader.Linked(ctx, query)
	}
	return l.linked(query)
}

func (l *liar) PopulationChanges(ctx context.Context, query graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
	if l.populationChanges == nil {
		return l.Reader.PopulationChanges(ctx, query)
	}
	return l.populationChanges(query)
}

func (l *liar) PopulationActionRuns(ctx context.Context, query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
	if l.populationRuns == nil {
		return l.Reader.PopulationActionRuns(ctx, query)
	}
	return l.populationRuns(query)
}

func (l *liar) Find(ctx context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error) {
	if l.find == nil {
		return l.Reader.Find(ctx, query)
	}
	return l.find(query)
}

func (l *liar) History(ctx context.Context, query graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
	if l.history == nil {
		return l.Reader.History(ctx, query)
	}
	return l.history(query)
}

func (l *liar) Neighbourhood(ctx context.Context, query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	if l.neighbourhood == nil {
		return l.Reader.Neighbourhood(ctx, query)
	}
	return l.neighbourhood(query)
}

func (l *liar) Path(ctx context.Context, query graphhistory.PathQuery) (graphhistory.PathResult, error) {
	if l.path == nil {
		return l.Reader.Path(ctx, query)
	}
	return l.path(query)
}

func (l *liar) Diff(ctx context.Context, query graphhistory.DiffQuery) (graphhistory.DiffResult, error) {
	if l.diff == nil {
		return l.Reader.Diff(ctx, query)
	}
	return l.diff(query)
}

func (l *liar) Changes(ctx context.Context, query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	if l.changes == nil {
		return l.Reader.Changes(ctx, query)
	}
	return l.changes(query)
}

func (l *liar) Coverage(ctx context.Context, query graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
	if l.coverage == nil {
		return l.Reader.Coverage(ctx, query)
	}
	return l.coverage(query)
}

func (l *liar) Statement(ctx context.Context, query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	if l.statement == nil {
		return l.Reader.Statement(ctx, query)
	}
	return l.statement(query)
}

func (l *liar) Catalog(ctx context.Context, query graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
	if l.catalog == nil {
		return l.Reader.Catalog(ctx, query)
	}
	return l.catalog(query)
}

func (l *liar) ActionRuns(ctx context.Context, query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
	if l.actionRuns == nil {
		return l.Reader.ActionRuns(ctx, query)
	}
	return l.actionRuns(query)
}

// removedBase is an instant of the tests, in microseconds since the epoch, and removedAt names the instant that many microseconds after it.
const removedBase = int64(1_700_000_000_000_000)

func removedAt(after int64) graphhistory.Instant {
	return graphhistory.InstantFromMicros(removedBase + after)
}

const (
	lyingRunID      = "11111111-1111-4111-8111-111111111111"
	lyingOtherRunID = "22222222-2222-4222-8222-222222222222"
	// internalFault is the class of an answer that breaks what was asked or allowed, and showsAnswer is the class of the answer that does not: it is shown.
	internalFault = "INTERNAL"
	showsAnswer   = ""
)

// lyingRun is a run of an action that is valid for the incarnation of the first pod of the fixture, as a history would answer it.
func lyingRun(f *fixture, uid string) graphhistory.ActionRun {
	return graphhistory.ActionRun{
		Environment: f.env, RunID: lyingRunID, PluginID: "kubernetes", ActionID: "restart", DescriptorDigest: strings.Repeat("a", 64), ParamsHash: strings.Repeat("b", 64),
		ActorKind: "person", Started: "1700000000000001", Finished: "1700000000000003", Outcome: "succeeded",
		Links: []graphhistory.ActionLink{{Node: podRef(f.env, "web-0"), Incarnation: uid, Role: graphhistory.ActionRoleTarget, Disposition: ""}},
	}
}

// statementOf is the answer of the history to a statement that names resources, with the changes a test makes to its envelope: what the history said, and then what it
// would say if it lied.
func statementOf(f *fixture, change func(map[string]any)) func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	return func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
		out, err := f.ref.Statement(context.Background(), graphhistory.StatementQuery{
			Text: "MATCH (p:pods)-[r]->(d) RETURN p.name, r, d.name ORDER BY p.name", Params: nil, At: "", Links: false, Explain: false, MaxRows: 0, Allow: f.allow,
		})
		if err != nil {
			return out, err
		}
		var document map[string]any
		if err = json.Unmarshal(out.Envelope, &document); err != nil {
			return out, err
		}
		change(document)
		out.Envelope, err = json.Marshal(document)
		return out, err
	}
}

func objectOf(parent map[string]any, name string) map[string]any {
	object, _ := parent[name].(map[string]any)
	if object == nil {
		object = map[string]any{}
		parent[name] = object
	}
	return object
}

func itemOf(parent map[string]any, list string, index int) map[string]any {
	items, _ := objectOf(parent, "graph")[list].([]any)
	item, _ := items[index].(map[string]any)
	return item
}

func statementRefOf(f *fixture, kind, scope, name string) map[string]any {
	return map[string]any{"env": string(f.env), "kind": kind, "scope": scope, "name": name}
}

// lie is one answer that a history gives, and the read that is made of it.
type lie struct {
	name string
	// answer says what the history lies. It sets what it answers, and the call reads it as the person would.
	answer func(*fixture, *liar)
	call   func(*fixture) error
	// code is the class of the refusal, and empty for an answer that is within what the caller may read and asked for, and is shown: so that the refusals are of the
	// answer and of nothing else.
	code string
}

// The reads of the table: each makes one call of the hub, as the window would, for the fixture's connection or its first pod.

func askFind(request FindRequest) func(*fixture) error {
	return func(f *fixture) error {
		request.Target, request.Type = f.connection(), "pods"
		_, err := f.hub.Find(f.ctx, f.principal, request)
		return err
	}
}

func askHistory(f *fixture) error {
	_, err := f.hub.History(f.ctx, f.principal, HistoryRequest{Target: f.pod("web-0")})
	return err
}

func askNeighbourhood(f *fixture) error {
	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1})
	return err
}

func askChanges(f *fixture) error {
	_, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: f.pod("web-0"), Up: 1})
	return err
}

func askCoverage(f *fixture) error {
	_, err := f.hub.Coverage(f.ctx, f.principal, CoverageRequest{Target: f.connection()})
	return err
}

func askCatalog(f *fixture) error {
	_, err := f.hub.Catalog(f.ctx, f.principal, CatalogRequest{Target: f.connection()})
	return err
}

func askStatement(f *fixture) error {
	_, err := f.hub.Statement(f.ctx, f.principal, StatementRequest{Target: f.connection(), Text: "MATCH (p:pods)-[r]->(d) RETURN p.name, r, d.name ORDER BY p.name"})
	return err
}

func askRuns(request ActionRunsRequest) func(*fixture) error {
	return func(f *fixture) error {
		request.Target = f.pod("web-0")
		_, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailFull)
		return err
	}
}

// The resources and populations the answers of the table name.

func podOf(f *fixture, name string) graphhistory.Ref { return podRef(f.env, name) }

func outsideRef(f *fixture) graphhistory.Ref {
	return graphhistory.Ref{Environment: f.env, Type: "secrets", Scope: namespaceDefault, Name: "token"}
}

func elsewhereRef(f *fixture) graphhistory.Ref { return podRef(f.other, "web-0") }

func secretsPopulation(f *fixture) graphhistory.Population {
	return graphhistory.Population{Environment: f.env, Type: "secrets", Scope: ""}
}

func unobserved(population graphhistory.Population) graphhistory.Coverage {
	return graphhistory.Coverage{Partial: true, Unobserved: []graphhistory.Population{population}, UnobservedTotal: 1}
}

func linkOf(source, target graphhistory.Ref) graphhistory.Link {
	return graphhistory.Link{Source: source, Target: target, Relationship: "owns", Sense: graphhistory.SenseForward, Label: "owns", From: "1700000000000002"}
}

func rootNode(f *fixture) graphhistory.Node {
	return graphhistory.Node{Ref: podOf(f, "web-0"), State: graphhistory.NodeLive}
}

func noLinks(*fixture) []graphhistory.Link { return nil }

func noNodeChanges(*fixture) []graphhistory.NodeChange { return nil }

func noLinkChanges(*fixture) []graphhistory.LinkChange { return nil }

// The answers of the table, each a function that sets what the history answers.

func neighbourhoodAnswer(nodes func(*fixture) []graphhistory.Node, links func(*fixture) []graphhistory.Link) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.neighbourhood = func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
			return graphhistory.NeighbourhoodResult{Nodes: nodes(f), Links: links(f)}, nil
		}
	}
}

func changesAnswer(nodes func(*fixture) []graphhistory.NodeChange, links func(*fixture) []graphhistory.LinkChange) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.changes = func(graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
			return graphhistory.ChangesResult{Nodes: nodes(f), Links: links(f)}, nil
		}
	}
}

func coverageAnswer(populations func(*fixture) []graphhistory.PopulationCoverage) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.coverage = func(graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
			return graphhistory.CoverageResult{Populations: populations(f)}, nil
		}
	}
}

// discovered is the populations a coverage says it found, each first observed at the start of the history.
func discovered(populations ...graphhistory.Population) []graphhistory.PopulationCoverage {
	covered := make([]graphhistory.PopulationCoverage, len(populations))
	for i, population := range populations {
		covered[i] = graphhistory.PopulationCoverage{Population: population, FirstObserved: "1700000000000001"}
	}
	return covered
}

func catalogAnswer(types []graphhistory.CatalogEntry, coverage func(*fixture) graphhistory.Coverage) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.catalog = func(graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
			return graphhistory.CatalogResult{Types: types, Coverage: coverage(f)}, nil
		}
	}
}

func noCoverage(*fixture) graphhistory.Coverage { return graphhistory.Coverage{} }

// matchesOf is the matches a find answers, each made for the fixture.
func matchesOf(f *fixture, matches []func(*fixture) graphhistory.Match) []graphhistory.Match {
	listed := make([]graphhistory.Match, len(matches))
	for i, match := range matches {
		listed[i] = match(f)
	}
	return listed
}

func foundAnswer(matches ...func(*fixture) graphhistory.Match) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
			return graphhistory.FindResult{Matches: matchesOf(f, matches)}, nil
		}
	}
}

func liveMatch(name string) func(*fixture) graphhistory.Match {
	return func(f *fixture) graphhistory.Match {
		return graphhistory.Match{Ref: podOf(f, name), State: graphhistory.NodeLive}
	}
}

func removedMatch(name string, at, gap graphhistory.Instant) func(*fixture) graphhistory.Match {
	return func(f *fixture) graphhistory.Match {
		return graphhistory.Match{Ref: podOf(f, name), State: graphhistory.NodeRemoved, Removed: true, RemovedAt: at, RemovedGap: gap}
	}
}

// removalCase is a find that is answered with a live resource and a match that says it was removed, or says what a resource that was not removed must not.
func removalCase(name string, request FindRequest, match func(*fixture) graphhistory.Match, code string) lie {
	return lie{name: name, answer: foundAnswer(liveMatch("web-1"), match), call: askFind(request), code: code}
}

// runsPage is a page of two runs, newest first, as a history answers it, with the change a test makes to it.
func runsPage(f *fixture, change func(*graphhistory.ActionRunsResult)) func(graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
	return func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
		newest, oldest := lyingRun(f, query.Incarnation), lyingRun(f, query.Incarnation)
		newest.RunID, newest.Finished = lyingOtherRunID, "1700000000000005"
		answered := graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{newest, oldest}, Next: "next-page"}
		change(&answered)
		return answered, nil
	}
}

func runsCase(name string, change func(*graphhistory.ActionRunsResult)) lie {
	return lie{
		name:   name,
		answer: func(f *fixture, l *liar) { l.actionRuns = runsPage(f, change) },
		call:   askRuns(ActionRunsRequest{To: "1700000000000009", Limit: 2}),
		code:   internalFault,
	}
}

// reachCase is a page of runs that is answered when what the caller may read has changed since the read began.
func reachCase(name, code string, change func(*fixture)) lie {
	return lie{
		name: name,
		answer: func(f *fixture, l *liar) {
			l.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
				run := lyingRun(f, query.Incarnation)
				change(f)
				return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{run}, Next: "next-page"}, nil
			}
		},
		call: askRuns(ActionRunsRequest{Limit: 1}),
		code: code,
	}
}

func statementCase(name, code string, change func(*fixture, map[string]any)) lie {
	return lie{
		name: name,
		answer: func(f *fixture, l *liar) {
			l.statement = statementOf(f, func(document map[string]any) { change(f, document) })
		},
		call: askStatement,
		code: code,
	}
}

// costCase is a statement whose cost the history says another way than its plan has it: the history answers as the reference does, and the test changes the cost of the answer to the request
// that asked for the plan, or to the one that asked for the run.
func costCase(name, code string, change func(query graphhistory.StatementQuery, out *graphhistory.StatementResult)) lie {
	return lie{
		name: name,
		answer: func(f *fixture, l *liar) {
			l.statement = func(query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
				out, err := f.ref.Statement(context.Background(), query)
				change(query, &out)
				return out, err
			}
		},
		call: askStatement,
		code: code,
	}
}

// repeatedCursor reads the first page, which the history gives a cursor for, and then the page that cursor continues, for which the history gives the cursor it was asked from.
func repeatedCursor(f *fixture) error {
	request := ActionRunsRequest{Target: f.pod("web-0"), To: "1700000000000009", Limit: 2}
	result, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailFull)
	if err != nil {
		return err
	}
	request.Cursor = result.Next
	_, err = f.hub.ActionRuns(f.ctx, f.principal, request, DetailFull)
	return err
}

// requireClass holds the error of a call to the class the history's lie is refused with, or holds the call to showing the answer.
func requireClass(t *testing.T, err error, code string) {
	t.Helper()
	if code == showsAnswer {
		require.NoError(t, err, "an answer inside the list is shown, so that the refusals are of the list and of nothing else")
		return
	}
	require.Error(t, err, "a history that breaks what was asked or allowed must be refused")
	assert.Equal(t, code, codeOf(err), "an answer that breaks what was asked or allowed is the fault of the history, and nothing of it is shown")
}

// A coverage that discovers asks the history about one environment at a time, and an answer that names a population of another environment is the history's fault even when the
// caller may read that population: it would be told twice.
func TestACoverageThatDiscoversAPopulationOfAnotherEnvironmentTheCallerMayReadIsRefused(t *testing.T) {
	c := newClusters(t).open()
	c.seam.Reader = &liar{Reader: c.ref, coverage: func(graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
		return graphhistory.CoverageResult{Populations: discovered(graphhistory.Population{Environment: c.west, Type: "pods", Scope: ""})}, nil
	}}

	_, err := c.hub.Coverage(c.ctx, c.caller, CoverageRequest{Target: clusterTarget("e1")}, WithTargets(alsoTarget("w1", "")))

	require.Error(t, err)
	assert.Equal(t, "INTERNAL", codeOf(err), "an answer that breaks what was asked is the fault of the history, and nothing of it is shown")
}

// coverageLies are the answers whose coverage, or whose populations, say what the caller may not read, and the neighbourhoods and changes that name it.
func coverageLies() []lie {
	return []lie{
		{"a find whose coverage says a population outside the list was not observed", func(f *fixture, l *liar) {
			l.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
				return graphhistory.FindResult{Coverage: unobserved(secretsPopulation(f))}, nil
			}
		}, askFind(FindRequest{}), internalFault},
		{"a history whose coverage says a population outside the list was not observed", func(f *fixture, l *liar) {
			l.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
				return graphhistory.HistoryResult{Coverage: unobserved(secretsPopulation(f))}, nil
			}
		}, askHistory, internalFault},
		{"a history whose coverage says the population it may read was not observed", func(f *fixture, l *liar) {
			l.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
				return graphhistory.HistoryResult{Coverage: unobserved(graphhistory.Population{Environment: f.env, Type: "replicasets", Scope: ""})}, nil
			}
		}, askHistory, showsAnswer},
		{"a coverage that discovers a population outside the list",
			coverageAnswer(func(f *fixture) []graphhistory.PopulationCoverage { return discovered(secretsPopulation(f)) }), askCoverage, internalFault},
		{"a coverage that discovers a population of another environment",
			coverageAnswer(func(f *fixture) []graphhistory.PopulationCoverage {
				return discovered(graphhistory.Population{Environment: f.other, Type: "pods", Scope: ""})
			}), askCoverage, internalFault},
		{"a coverage that discovers a population of the list",
			coverageAnswer(func(f *fixture) []graphhistory.PopulationCoverage {
				return discovered(graphhistory.Population{Environment: f.env, Type: "pods", Scope: namespaceDefault})
			}), askCoverage, showsAnswer},
		{"a catalog that counts a type outside the list",
			catalogAnswer([]graphhistory.CatalogEntry{{Name: "pods", Count: 2}, {Name: "secrets", Count: 3}}, noCoverage), askCatalog, internalFault},
		{"a catalog whose coverage names a population outside the list",
			catalogAnswer([]graphhistory.CatalogEntry{{Name: "pods", Count: 2}}, func(f *fixture) graphhistory.Coverage { return unobserved(secretsPopulation(f)) }), askCatalog, internalFault},
		{"a catalog of the types of the list",
			catalogAnswer([]graphhistory.CatalogEntry{{Name: "pods", Count: 2}, {Name: "replicasets", Count: 1}}, noCoverage), askCatalog, showsAnswer},
	}
}

// graphLies are the neighbourhoods and the changes that name what the caller may not read, a neighbourhood that does not answer with its resource first, and the ones that
// are within the list.
func graphLies() []lie {
	nodes := func(list func(*fixture) []graphhistory.Node) func(*fixture, *liar) {
		return neighbourhoodAnswer(list, noLinks)
	}
	return []lie{
		{"a neighbourhood with a node outside the list", nodes(func(f *fixture) []graphhistory.Node {
			return []graphhistory.Node{rootNode(f), {Ref: outsideRef(f), Depth: 1, State: graphhistory.NodeLive}}
		}), askNeighbourhood, internalFault},
		{"a neighbourhood with a node of another environment", nodes(func(f *fixture) []graphhistory.Node {
			return []graphhistory.Node{rootNode(f), {Ref: elsewhereRef(f), Depth: 1, State: graphhistory.NodeLive}}
		}), askNeighbourhood, internalFault},
		{"a neighbourhood with a link whose far end is outside the list",
			neighbourhoodAnswer(func(f *fixture) []graphhistory.Node { return []graphhistory.Node{rootNode(f)} },
				func(f *fixture) []graphhistory.Link {
					return []graphhistory.Link{linkOf(podOf(f, "web-0"), outsideRef(f))}
				}), askNeighbourhood, internalFault},
		{"a neighbourhood with a link whose source is outside the list",
			neighbourhoodAnswer(func(f *fixture) []graphhistory.Node { return []graphhistory.Node{rootNode(f)} },
				func(f *fixture) []graphhistory.Link {
					return []graphhistory.Link{linkOf(outsideRef(f), podOf(f, "web-0"))}
				}), askNeighbourhood, internalFault},
		{"a neighbourhood of the resource alone", nodes(func(f *fixture) []graphhistory.Node { return []graphhistory.Node{rootNode(f)} }), askNeighbourhood, showsAnswer},
		{"a neighbourhood with another resource first", nodes(func(f *fixture) []graphhistory.Node {
			return []graphhistory.Node{{Ref: podOf(f, "web-1"), State: graphhistory.NodeLive}, {Ref: podOf(f, "web-0"), Depth: 1, State: graphhistory.NodeLive}}
		}), askNeighbourhood, internalFault},
		{"a neighbourhood with its resource first", nodes(func(f *fixture) []graphhistory.Node {
			return []graphhistory.Node{rootNode(f), {Ref: podOf(f, "web-1"), Depth: 1, State: graphhistory.NodeLive}}
		}), askNeighbourhood, showsAnswer},
		{"a neighbourhood with no node at all", nodes(func(*fixture) []graphhistory.Node { return nil }), askNeighbourhood, showsAnswer},
		{"changes with a node outside the list", changesAnswer(func(f *fixture) []graphhistory.NodeChange {
			return []graphhistory.NodeChange{{Kind: graphhistory.ChangeAdded, At: "1700000000000002", Ref: outsideRef(f)}}
		}, noLinkChanges), askChanges, internalFault},
		{"changes with a link whose end is outside the list", changesAnswer(noNodeChanges, func(f *fixture) []graphhistory.LinkChange {
			return []graphhistory.LinkChange{{Kind: graphhistory.ChangeAdded, At: "1700000000000002", Link: linkOf(podOf(f, "web-0"), outsideRef(f))}}
		}), askChanges, internalFault},
		{"changes of a relationship outside the filter", changesAnswer(noNodeChanges, func(f *fixture) []graphhistory.LinkChange {
			return []graphhistory.LinkChange{{Kind: graphhistory.ChangeAdded, At: soon(f), Link: linkOf(setRef(f), podOf(f, "web-0"))}}
		}), func(f *fixture) error {
			_, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: f.pod("web-0"), Up: 1, Relationships: []string{"uses"}})
			return err
		}, internalFault},
		{"changes further down than the walk goes", changesAnswer(modifiedAt(nodeRef, soon, 1), noLinkChanges), askChanges, internalFault},
		{"changes further up than the walk goes", changesAnswer(noNodeChanges, func(f *fixture) []graphhistory.LinkChange {
			return []graphhistory.LinkChange{{Kind: graphhistory.ChangeAdded, At: soon(f), Link: linkOf(setRef(f), nodeRef(f)), Depth: -2}}
		}), askChanges, internalFault},
		{"changes of the resource alone", changesAnswer(func(f *fixture) []graphhistory.NodeChange {
			return []graphhistory.NodeChange{{Kind: graphhistory.ChangeAdded, At: "1700000000000002", Ref: podOf(f, "web-0")}}
		}, noLinkChanges), askChanges, showsAnswer},
	}
}

// findLies are the removals that do not fit what the find asked, the ways at the edge that do, and the matches the host refuses.
func findLies() []lie {
	instant := removedAt(100)
	asking := FindRequest{At: Instant(instant), IncludeRemoved: true}
	notRemoved := func(change func(*graphhistory.Match)) func(*fixture) graphhistory.Match {
		return func(f *fixture) graphhistory.Match {
			match := graphhistory.Match{Ref: podOf(f, "web-0"), State: graphhistory.NodeLive}
			change(&match)
			return match
		}
	}
	return []lie{
		removalCase("a removed resource in a find that did not ask for them", FindRequest{At: Instant(instant)}, removedMatch("web-0", removedAt(40), ""), internalFault),
		removalCase("a removal that says nothing of when", asking, removedMatch("web-0", "", ""), internalFault),
		removalCase("a removal after the instant that was read", asking, removedMatch("web-0", removedAt(101), ""), internalFault),
		removalCase("a removal at a time that is no instant", asking, removedMatch("web-0", "2026-12-07", ""), internalFault),
		removalCase("a gap that begins after the removal", asking, removedMatch("web-0", removedAt(40), removedAt(41)), internalFault),
		removalCase("a gap that is no instant", asking, removedMatch("web-0", removedAt(40), "earlier"), internalFault),
		removalCase("a resource that is not removed, with a time of removal", asking,
			notRemoved(func(match *graphhistory.Match) { match.RemovedAt = removedAt(40) }), internalFault),
		removalCase("a resource that is not removed, with the gap of a removal", asking,
			notRemoved(func(match *graphhistory.Match) { match.RemovedGap = removedAt(40) }), internalFault),
		removalCase("a removal at the very instant that was read", asking, removedMatch("web-0", instant, ""), showsAnswer),
		removalCase("a gap that begins at the removal", asking, removedMatch("web-0", removedAt(40), removedAt(40)), showsAnswer),
		removalCase("a removal in a find of the state now, whenever it happened", FindRequest{IncludeRemoved: true}, removedMatch("web-0", removedAt(999_999), removedAt(5)), showsAnswer),
		removalCase("a find that asked for them and found only resources that exist", asking, liveMatch("web-0"), showsAnswer),
		{"a removed match of a type other than the one that was asked about", foundAnswer(func(f *fixture) graphhistory.Match {
			return graphhistory.Match{Ref: outsideRef(f), State: graphhistory.NodeRemoved, Removed: true, RemovedAt: removedAt(40)}
		}), askFind(asking), internalFault},
		{"a removed match that the host refuses when it admits it again", func(f *fixture, l *liar) {
			f.denied["web-1"] = true
			foundAnswer(liveMatch("web-0"), removedMatch("web-1", removedAt(40), ""))(f, l)
		}, askFind(FindRequest{IncludeRemoved: true}), "FORBIDDEN"},
	}
}

// statementLies are the statements whose graph, or whose unobserved populations, name what the caller may not read.
func statementLies() []lie {
	return []lie{
		statementCase("a statement whose graph holds a node outside the list", internalFault, func(f *fixture, document map[string]any) {
			itemOf(document, "nodes", 0)["ref"] = statementRefOf(f, "secrets", namespaceDefault, "token")
		}),
		statementCase("a statement whose graph holds a node that names no resource", internalFault, func(_ *fixture, document map[string]any) {
			delete(itemOf(document, "nodes", 0), "ref")
		}),
		statementCase("a statement whose relationship ends outside the list", internalFault, func(f *fixture, document map[string]any) {
			itemOf(document, "edges", 0)["dst_ref"] = statementRefOf(f, "secrets", namespaceDefault, "token")
		}),
		statementCase("a statement that says a population outside the list was not observed", internalFault, func(f *fixture, document map[string]any) {
			meta := objectOf(document, "meta")
			meta["unobserved"], meta["unobserved_total"] = []any{statementRefOf(f, "secrets", "", "")}, 1
		}),
		statementCase("a statement that says a population of the list was not observed", showsAnswer, func(f *fixture, document map[string]any) {
			meta := objectOf(document, "meta")
			meta["unobserved"], meta["unobserved_total"] = []any{statementRefOf(f, "replicasets", "", "")}, 1
		}),
		costCase("a statement whose plan has a negative round count", internalFault, func(_ graphhistory.StatementQuery, out *graphhistory.StatementResult) { out.Cost.Rounds = -1 }),
		costCase("a statement whose plan has a negative operation count", internalFault, func(_ graphhistory.StatementQuery, out *graphhistory.StatementResult) { out.Cost.Operations = -1 }),
		costCase("a statement whose plan has a number of anchors below zero", internalFault, func(_ graphhistory.StatementQuery, out *graphhistory.StatementResult) { out.Cost.Anchors = -1 }),
		costCase("a statement whose plan may return more rows than were asked for", internalFault, func(_ graphhistory.StatementQuery, out *graphhistory.StatementResult) {
			out.Cost.Rows = DefaultStatementRows + 1
		}),
		costCase("a statement whose run costs more rounds than its plan said", internalFault, func(query graphhistory.StatementQuery, out *graphhistory.StatementResult) {
			if !query.Explain {
				out.Cost.Rounds++
			}
		}),
		costCase("a statement whose run costs more rows than its plan said", internalFault, func(query graphhistory.StatementQuery, out *graphhistory.StatementResult) {
			if !query.Explain {
				out.Cost.Rows++
			}
		}),
		costCase("a statement whose run costs less than its plan said", showsAnswer, func(query graphhistory.StatementQuery, out *graphhistory.StatementResult) {
			if !query.Explain {
				out.Cost.Anchors--
			}
		}),
	}
}

// runLies are the pages of action runs that break the query, and what the caller may read once the history has answered.
func runLies() []lie {
	return []lie{
		runsCase("a page of runs of another plugin", func(page *graphhistory.ActionRunsResult) { page.Runs[0].PluginID = "other" }),
		runsCase("a page whose link names another environment", func(page *graphhistory.ActionRunsResult) { page.Runs[0].Links[0].Node.Environment = "other" }),
		runsCase("a page whose link names another scope", func(page *graphhistory.ActionRunsResult) { page.Runs[0].Links[0].Node.Scope = "namespace=other" }),
		runsCase("a page with a link more than the one that was asked about", func(page *graphhistory.ActionRunsResult) {
			page.Runs[0].Links = append(page.Runs[0].Links, graphhistory.ActionLink{
				Node: graphhistory.Ref{Environment: page.Runs[0].Environment, Type: "pods", Scope: namespaceDefault, Name: "another-pod"}, Incarnation: "uid-another-pod",
				Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted,
			})
		}),
		runsCase("a page with a run that links nothing", func(page *graphhistory.ActionRunsResult) { page.Runs[0].Links = nil }),
		runsCase("a page with an outcome that is none of the outcomes", func(page *graphhistory.ActionRunsResult) { page.Runs[0].Outcome = "maybe" }),
		runsCase("a page with a full session identifier for a label", func(page *graphhistory.ActionRunsResult) {
			page.Runs[0].ActorKind, page.Runs[0].SessionLabel = "agent", lyingRunID
		}),
		runsCase("a page with a cursor over the longest", func(page *graphhistory.ActionRunsResult) {
			page.Next = strings.Repeat("x", graphhistory.MaxCursorBytes+1)
		}),
		runsCase("a page with more runs than were asked for", func(page *graphhistory.ActionRunsResult) {
			third := page.Runs[1]
			third.RunID, third.Finished = "33333333-3333-4333-8333-333333333333", "1700000000000002"
			page.Runs = append(page.Runs, third)
		}),
		runsCase("a page in ascending order", func(page *graphhistory.ActionRunsResult) { page.Runs[0], page.Runs[1] = page.Runs[1], page.Runs[0] }),
		runsCase("a page with a run twice", func(page *graphhistory.ActionRunsResult) { page.Runs[1].RunID = page.Runs[0].RunID }),
		{"a page that gives back the cursor it was asked from", func(f *fixture, l *liar) {
			l.actionRuns = runsPage(f, func(page *graphhistory.ActionRunsResult) { page.Next = "previous-page" })
		}, repeatedCursor, internalFault},
		reachCase("a population revoked while the history reads", "NOT_FOUND", func(f *fixture) {
			f.allow = []graphhistory.Population{{Environment: f.env, Type: "pods", Scope: "namespace=other"}}
		}),
		reachCase("an environment that changed while the history reads", "RESET_REQUIRED", func(f *fixture) {
			f.env = f.other
			f.allow = []graphhistory.Population{{Environment: f.other, Type: "pods", Scope: ""}}
		}),
		reachCase("the history turned off while it reads", "UNAVAILABLE", func(f *fixture) { f.gate.set(func(g *scriptedGate) { g.off = true }) }),
		reachCase("recording of the connection turned off while the history reads", "UNAVAILABLE", func(f *fixture) { f.gate.set(func(g *scriptedGate) { g.disabled = true }) }),
		reachCase("a clearing that began while the history reads", "UNAVAILABLE", func(f *fixture) { f.gate.set(func(g *scriptedGate) { g.clearing = true }) }),
		reachCase("a resource the host refuses while the history reads", "FORBIDDEN", func(f *fixture) { f.denied["web-0"] = true }),
	}
}

// endedCall is a read whose call ends while the history reads: it is no read, and what the history answered is not shown.
func endedCall() lie {
	var ended context.CancelFunc
	return lie{
		name: "a call that ended while the history read",
		answer: func(f *fixture, l *liar) {
			l.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
				ended()
				return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{lyingRun(f, query.Incarnation)}, Next: "next-page"}, nil
			}
		},
		call: func(f *fixture) error {
			var ctx context.Context
			ctx, ended = context.WithCancel(f.ctx)
			defer ended()
			_, err := f.hub.ActionRuns(ctx, f.principal, ActionRunsRequest{Target: f.pod("web-0"), Limit: 1}, DetailFull)
			return err
		},
		code: "CANCELLED",
	}
}

// everyLie is every answer of the history that a read must refuse, and every one that it must show.
func everyLie() []lie {
	var cases []lie
	for _, group := range [][]lie{
		coverageLies(), graphLies(), linkLies(), findLies(), findByLies(), pathLies(), explainLies(), diffLies(), statementLies(), runLies(), windowLies(), linkedLies(), countLies(),
		factLies(), edgeAttributeLies(), {endedCall()},
	} {
		cases = append(cases, group...)
	}
	return cases
}

func TestEveryReadRefusesWhatTheHistoryAnswersAndMustNot(t *testing.T) {
	for _, test := range everyLie() {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t, false)
			lying := &liar{
				Reader: f.reader, find: nil, history: nil, neighbourhood: nil, changes: nil, coverage: nil, statement: nil, catalog: nil, actionRuns: nil,
				populationChanges: nil, populationRuns: nil,
			}
			f.hub.reader = lying
			test.answer(f, lying)

			requireClass(t, test.call(f), test.code)
		})
	}
}

// scannedResource is a resource of a history that has removed some of its resources: it began at from and ended at to, or has not ended while to is zero. Both are
// microseconds after removedBase.
type scannedResource struct {
	name     string
	from, to int64
}

// seenAt says how a find as of the instant at, in microseconds, or now when it is zero, sees the resource: as it was when it existed then, as its last state when it did
// not and the find asks for the removed, or not at all.
func (r scannedResource) seenAt(f *fixture, at int64, includeRemoved bool) (graphhistory.Match, bool) {
	from, to := removedBase+r.from, removedBase+r.to
	state := graphhistory.NodeLive
	if r.to != 0 {
		state = graphhistory.NodeRemoved
	}
	switch {
	case at != 0 && from > at:
		return graphhistory.Match{}, false
	case r.to == 0, at != 0 && to > at:
		return graphhistory.Match{Ref: podRef(f.env, r.name), State: state}, true
	case includeRemoved:
		return graphhistory.Match{Ref: podRef(f.env, r.name), State: state, Removed: true, RemovedAt: graphhistory.InstantFromMicros(to)}, true
	}
	return graphhistory.Match{}, false
}

// scanning answers a find as the seam says it of a history that holds removed resources: the resources after its cursor, in order of name, of which it examines at most
// examine in a page, whether they match or not, so that a page the bound ends may hold no match and has a cursor that names the last resource it examined.
func scanning(f *fixture, resources []scannedResource, examine int, asked *[]graphhistory.FindQuery) func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
	return func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
		*asked = append(*asked, query)
		at, err := query.At.Micros()
		if err != nil {
			return graphhistory.FindResult{}, err
		}
		var result graphhistory.FindResult
		scanned := 0
		for _, resource := range resources {
			if resource.name <= query.Cursor {
				continue
			}
			if scanned == examine {
				break
			}
			scanned++
			result.Next, result.Truncation = resource.name, graphhistory.Cut(graphhistory.CauseScan)
			if match, found := resource.seenAt(f, at, query.IncludeRemoved); found {
				result.Matches = append(result.Matches, match)
			}
		}
		if scanned < examine || !hasAfter(resources, result.Next) {
			result.Next, result.Truncation = "", graphhistory.Truncation{}
		}
		return result, nil
	}
}

// hasAfter says whether a resource of the list lies after the name.
func hasAfter(resources []scannedResource, name string) bool {
	for _, resource := range resources {
		if resource.name > name {
			return true
		}
	}
	return false
}

// findPages reads every page of a find, following the cursor of each until there is none.
func findPages(t *testing.T, f *fixture, request FindRequest) []Matches {
	t.Helper()
	var pages []Matches
	for {
		require.Less(t, len(pages), 10, "a find that never ends returns its cursor again")
		page, err := f.hub.Find(f.ctx, f.principal, request)
		require.NoError(t, err)
		pages = append(pages, page)
		if page.Next == "" {
			return pages
		}
		request.Cursor = page.Next
	}
}

// A find that the bound on the work of the history ended before it found a match has an empty page and a cursor: the host follows the cursor, as its caller does,
// until the history has none, and every page continues where the one before it ended.
func TestAFindFollowsTheCursorThroughPagesTheBoundOnItsWorkEnded(t *testing.T) {
	f := newFixture(t, false)
	// The first two began after the instant that is read, so that the bound on the work of the history ends the first page before it found a match.
	resources := []scannedResource{{"web-0", 200, 0}, {"web-1", 300, 0}, {"web-2", 1, 0}, {"web-3", 1, 40}, {"web-4", 10, 150}}
	var asked []graphhistory.FindQuery
	f.hub.reader = &liar{Reader: f.reader, find: scanning(f, resources, 2, &asked)}

	pages := findPages(t, f, FindRequest{Target: f.connection(), Type: "pods", At: Instant(removedAt(100)), IncludeRemoved: true})

	var names []string
	for _, page := range pages {
		for _, match := range page.Matches {
			names = append(names, match.Resource.Reference.Address.ID)
		}
	}
	assert.Equal(t, []string{"web-2", "web-3", "web-4"}, names, "following the cursor returns every match once, in order, the removed among the others")
	require.Len(t, pages, 3)
	assert.Empty(t, pages[0].Matches, "the bound on the work of the read ended the first page before it found a match")
	assert.NotNil(t, pages[0].Matches, "and its list is an array on the wire, never null")
	assert.Equal(t, Truncation{Truncated: true, Causes: []Cause{CauseScan}}, pages[0].Truncation)
	assert.NotEmpty(t, pages[0].Next, "an empty page is not the end of the list")
	assert.Empty(t, pages[2].Next, "the last page has no cursor")
	require.Len(t, asked, len(pages))
	for i, query := range asked {
		assert.True(t, query.IncludeRemoved, "every page is asked for the removed resources")
		assert.Equal(t, removedAt(100), query.At, "and as of the same instant")
		if i > 0 {
			assert.NotEqual(t, pages[i-1].Next, query.Cursor, "the history is given its own cursor, and never the one the window was given")
			assert.NotEmpty(t, query.Cursor)
		}
	}
}

// What the retention left out is said by every read, a find of the removed resources included: the answer says that what was removed before the history start is not
// in it, whether or not there was any.
func TestAFindSaysWhatTheRetentionLeftOut(t *testing.T) {
	f := newFixture(t, false)
	trimmed := graphhistory.Coverage{HistoryStart: removedAt(20), BeforeHistoryStart: true}
	f.hub.reader = &liar{Reader: f.reader, find: func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
		if query.At != "" && query.At < removedAt(20) {
			return graphhistory.FindResult{Coverage: trimmed}, nil
		}
		return graphhistory.FindResult{
			Matches:  []graphhistory.Match{{Ref: podRef(f.env, "web-0"), State: graphhistory.NodeRemoved, Removed: true, RemovedAt: removedAt(40)}},
			Coverage: trimmed,
		}, nil
	}}

	found, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Type: "pods", At: Instant(removedAt(100)), IncludeRemoved: true})
	require.NoError(t, err)
	before, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Type: "pods", At: Instant(removedAt(10)), IncludeRemoved: true})
	require.NoError(t, err)

	assert.Len(t, found.Matches, 1, "what was removed after the history start is found")
	assert.True(t, found.Coverage.BeforeHistoryStart, "and the answer says that what was removed before the history start is not")
	assert.Equal(t, Instant(removedAt(20)), found.Coverage.HistoryStart)
	assert.True(t, before.Coverage.BeforeHistoryStart, "an instant before the history start is not an error either")
	assert.Empty(t, before.Matches)
	wire, err := json.Marshal(found.Coverage)
	require.NoError(t, err)
	assert.Contains(t, string(wire), `"beforeHistoryStart":true`)
}
