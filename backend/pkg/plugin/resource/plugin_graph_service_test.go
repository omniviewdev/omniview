package resource

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What `ctx.graph` of a plugin's page is answered. Every read of [PluginGraphService] is held against the same read of the person's own window over one history: the window's is asked for
// everything it can be (every link, the runs), and what the page is answered is never more than that.

// pageReads is what each method of the service is asked, by a page and by the window.
type pageReads struct {
	service *PluginGraphService
	queries *GraphQueryService
	busy    graphquery.Target
	since   graphquery.Instant
}

type pageRead struct {
	page   func(context.Context, PluginGraphCaller) (any, error)
	window func(context.Context) (any, error)
}

func (p pageReads) rows(plugin string) map[string]pageRead {
	resource := p.busy
	resource.PluginID = plugin
	connection := graphquery.Target{PluginID: plugin, Route: resource.Route, Reference: nil}
	info := graphquery.InfoRequest{PluginID: plugin, Route: resource.Route}
	neighbourhood := graphquery.NeighbourhoodRequest{Target: resource, Up: 2, Down: 2, Links: graphquery.LinksAll}
	linked := graphquery.LinkedRequest{Target: connection, Roots: []resourcev2.ResourceReference{*resource.Reference}, Types: []string{"nodes", "pods"}}
	history := graphquery.HistoryRequest{Target: resource}
	changes := graphquery.ChangesRequest{Target: resource, Up: 1, Down: 1, Links: graphquery.LinksAll, Runs: true}
	find := graphquery.FindRequest{Target: connection, Type: "pods"}
	path := graphquery.PathRequest{From: resource, To: resource, Direction: graphquery.PathAny, Links: graphquery.LinksAll}
	diff := graphquery.DiffRequest{Target: resource, Up: 1, Down: 1, From: p.since, Links: graphquery.LinksAll, Runs: true}
	explain := graphquery.ExplainRequest{From: resource, To: resource, Links: graphquery.LinksAll}
	dependents := graphquery.DependentsRequest{Target: resource, Depth: 2}
	coverage := graphquery.CoverageRequest{Target: connection, Type: "pods"}
	catalog := graphquery.CatalogRequest{Target: connection}
	runs := graphquery.ActionRunsRequest{Target: resource}
	// The window asks of the same connections: what it reads across a link would say how far another connection is covered.
	own, ownChanges, ownDiff, ownPath, ownExplain := neighbourhood, changes, diff, path, explain
	ownLinked := linked
	ownLinked.Links = graphquery.LinksOff
	own.Links, ownChanges.Links, ownDiff.Links, ownPath.Links, ownExplain.Links = graphquery.LinksOff, graphquery.LinksOff, graphquery.LinksOff, graphquery.LinksOff, graphquery.LinksOff
	s, q := p.service, p.queries
	return map[string]pageRead{
		"Info": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.Info(ctx, c, info) },
			func(ctx context.Context) (any, error) { return q.Info(ctx, info) },
		},
		"Neighbourhood": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) {
				return s.Neighbourhood(ctx, c, neighbourhood)
			},
			func(ctx context.Context) (any, error) { return q.Neighbourhood(ctx, own) },
		},
		"Linked": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.Linked(ctx, c, linked) },
			func(ctx context.Context) (any, error) { return q.Linked(ctx, ownLinked) },
		},
		"History": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.History(ctx, c, history) },
			func(ctx context.Context) (any, error) { return q.History(ctx, history) },
		},
		"Changes": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.Changes(ctx, c, changes) },
			func(ctx context.Context) (any, error) { return q.Changes(ctx, ownChanges) },
		},
		"Find": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.Find(ctx, c, find) },
			func(ctx context.Context) (any, error) { return q.Find(ctx, find) },
		},
		"Path": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.Path(ctx, c, path) },
			func(ctx context.Context) (any, error) { return q.Path(ctx, ownPath) },
		},
		"Diff": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.Diff(ctx, c, diff) },
			func(ctx context.Context) (any, error) { return q.Diff(ctx, ownDiff) },
		},
		"Explain": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.Explain(ctx, c, explain) },
			func(ctx context.Context) (any, error) { return q.Explain(ctx, ownExplain) },
		},
		"Dependents": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.Dependents(ctx, c, dependents) },
			func(ctx context.Context) (any, error) { return q.Dependents(ctx, dependents) },
		},
		"Coverage": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.Coverage(ctx, c, coverage) },
			func(ctx context.Context) (any, error) { return q.Coverage(ctx, coverage) },
		},
		"Catalog": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.Catalog(ctx, c, catalog) },
			func(ctx context.Context) (any, error) { return q.Catalog(ctx, catalog) },
		},
		"ActionRuns": {
			func(ctx context.Context, c PluginGraphCaller) (any, error) { return s.ActionRuns(ctx, c, runs) },
			func(ctx context.Context) (any, error) { return q.ActionRuns(ctx, runs) },
		},
	}
}

// pluginGraphRig is the person's own window over two recorded connections whose pods a key links, with one run of an action on the pod of busy.
func pluginGraphRig(t *testing.T) (*graphArmRig, *graphReader, pageReads) {
	t.Helper()
	host := newHostWindowRealm()
	rig, reads := pluginGraphRigOver(t, host)
	return rig, rig.hostReader(host), reads
}

// pluginGraphRigOver is the history of pluginGraphRig over the windows that a test names.
func pluginGraphRigOver(t *testing.T, host hostWindowRealm) (*graphArmRig, pageReads) {
	t.Helper()
	rig := newGraphArmRigOver(t, &host)
	rig.certifies = true
	rig.linkPods()
	busy := rig.podTarget("busy")
	incarnation := "uid-busy"
	busy.Reference.Incarnation = &incarnation
	since := graphquery.Instant(rig.history.Clock())

	rig.history.Advance(time.Second)
	run := historyActionRun(incarnation)
	run.Environment, run.PluginID = rig.busy, "p1"
	run.Started, run.Finished = rig.history.Clock(), rig.history.Clock()
	run.Links[0].Node = graphhistory.Ref{Environment: rig.busy, Type: "pods", Name: "pod-busy"}
	require.NoError(t, rig.history.RecordActionRun(context.Background(), run))
	rig.updateLinkedPod("busy", "changed")
	shows := func(plugin string) bool { return plugin == "p1" || plugin == "p2" }
	return rig, pageReads{service: NewPluginGraphService(rig.queries, shows), queries: rig.queries, busy: busy, since: since}
}

func TestPluginGraphNeverAnswersMoreThanThePersonsOwnWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own, reads := pluginGraphRig(t)
		rows := reads.rows("p1")
		methods := reflect.TypeOf(reads.service)
		// Contribution and Open are no reads of a page's own resources, which a window could make: see plugin_graph_contribution_test.go.
		require.Len(t, rows, methods.NumMethod()-2, "every read of a page has a row")
		for _, recorded := range []bool{true, false} {
			if !recorded {
				rig.settings.silence("p1", "busy", true)
				rig.ingest.SettingsChanged()
				rig.settleState()
			}
			answered := 0
			for i := range methods.NumMethod() {
				name := methods.Method(i).Name
				if name == "Contribution" || name == "Open" {
					continue
				}
				row, ok := rows[name]
				require.True(t, ok, "%s has no row", name)
				page, pageErr := row.page(own.ctx, PluginGraphCaller{Plugin: "p1"})
				window, windowErr := row.window(own.ctx)
				require.Equal(t, classOf(windowErr), classOf(pageErr), "%s, recorded %t: %v / %v", name, recorded, windowErr, pageErr)
				if pageErr != nil {
					assert.False(t, recorded, "%s of a recorded connection: %v", name, pageErr)
					continue
				}
				answered++
				assertWithin(t, name, plain(t, page), plain(t, window))
			}
			if recorded {
				assert.Equal(t, len(rows), answered, "every read of a recorded connection is answered")
			}
		}
	})
}

// What the own window is told and a page is not: the link to the other connection, the size of the history and who ran an action.
func TestPluginGraphIsToldNoLinkNoSizeAndNoRunDetail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, own, reads := pluginGraphRig(t)
		rows := reads.rows("p1")
		said := func(name string) (string, string) {
			page, err := rows[name].page(own.ctx, PluginGraphCaller{Plugin: "p1"})
			require.NoError(t, err, name)
			window, err := rows[name].window(own.ctx)
			require.NoError(t, err, name)
			pageText, err := json.Marshal(page)
			require.NoError(t, err)
			windowText, err := json.Marshal(window)
			require.NoError(t, err)
			return string(pageText), string(windowText)
		}

		page, _ := said("Neighbourhood")
		linked, err := reads.queries.Neighbourhood(own.ctx, graphquery.NeighbourhoodRequest{Target: reads.busy, Up: 2, Down: 2, Links: graphquery.LinksAll})
		require.NoError(t, err)
		text, err := json.Marshal(linked)
		require.NoError(t, err)
		require.Contains(t, string(text), "pod-quiet", "the window follows the link that the page asked for")
		assert.NotContains(t, page, "pod-quiet")

		// The hub follows links from the roots of a window's linked read unless it is asked not to. A page's mode is the host's, whatever it sends.
		roots := graphquery.LinkedRequest{
			Target: graphquery.Target{PluginID: "p1", Route: reads.busy.Route, Reference: nil}, Roots: []resourcev2.ResourceReference{*reads.busy.Reference}, Types: []string{"pods"}, Links: graphquery.LinksAll,
		}
		across, err := reads.queries.Linked(own.ctx, roots)
		require.NoError(t, err)
		require.Contains(t, jsonOf(t, across), "pod-quiet", "the window follows the link from the roots")
		bounded, err := reads.service.Linked(own.ctx, PluginGraphCaller{Plugin: "p1"}, roots)
		require.NoError(t, err)
		assert.NotContains(t, jsonOf(t, bounded), "pod-quiet", "a page's linked read follows none")

		page, window := said("Info")
		require.NotContains(t, window, `"size":{"usedBytes":0,"capBytes":0`)
		assert.Contains(t, page, `"size":{"usedBytes":0,"capBytes":0`)

		page, window = said("ActionRuns")
		require.Contains(t, window, "a1b2c3d4")
		assert.NotContains(t, page, "a1b2c3d4")
		for _, name := range []string{"Changes", "Diff"} {
			page, window = said(name)
			require.Contains(t, window, `"actionID"`, name)
			assert.NotContains(t, page, `"actionID"`, name)
		}
	})
}

func TestPluginGraphRefusesBeforeAnythingIsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own, reads := pluginGraphRig(t)
		before := rig.admittedReads()
		refused := func(why, code string, ctx context.Context, caller, target string) {
			messages := map[string]string{}
			for name, row := range reads.rows(target) {
				_, err := row.page(ctx, PluginGraphCaller{Plugin: caller})
				require.Error(t, err, "%s: %s", name, why)
				assert.Equal(t, code, classOf(err), "%s: %s: %v", name, why, err)
				messages[err.Error()] = name
			}
			assert.Len(t, messages, 1, "%s: every read refuses in the same words", why)
		}
		// Another plugin's resources, whether or not that plugin exists, in the same words.
		refused("another plugin", "INVALID_REQUEST", own.ctx, "p1", "p2")
		refused("a plugin that is not there", "INVALID_REQUEST", own.ctx, "p1", "ghost")
		// A caller that the window cannot be told from, and a plugin that shows no page.
		refused("no authenticated window", "FORBIDDEN", rig.reader(11).ctx, "p1", "p1")
		refused("a plugin with no page", "FORBIDDEN", own.ctx, "ghost", "ghost")
		assert.Equal(t, before, rig.admittedReads(), "nothing was admitted")
	})
}

// A page reads the connections of its own plugin, and of no other: a request that names a second plugin's connection beside its own is refused by the host.
func TestPluginGraphRefusesAnotherPluginsConnectionBesideItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, own, reads := pluginGraphRig(t)
		caller := PluginGraphCaller{Plugin: "p1"}
		other := reads.busy
		other.PluginID = "p2"

		_, err := reads.service.Path(own.ctx, caller, graphquery.PathRequest{From: reads.busy, To: other, Direction: graphquery.PathAny})
		assert.Equal(t, "INVALID_REQUEST", classOf(err), "path: %v", err)
		_, err = reads.service.Explain(own.ctx, caller, graphquery.ExplainRequest{From: other, To: reads.busy})
		assert.Equal(t, "INVALID_REQUEST", classOf(err), "explain: %v", err)
		_, err = reads.service.Changes(own.ctx, caller, graphquery.ChangesRequest{Target: reads.busy, Connections: []graphquery.WatchConnection{{PluginID: "p2", Connection: "busy"}}})
		assert.Equal(t, "INVALID_REQUEST", classOf(err), "changes: %v", err)
	})
}

// A page is told of its connection's history what its history views use, field by field. A field more is a decision.
func TestPluginGraphInfoTellsAPageTheFieldsItUses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, own, reads := pluginGraphRig(t)
		request := graphquery.InfoRequest{PluginID: "p1", Route: reads.busy.Route}
		window, err := reads.queries.Info(own.ctx, request)
		require.NoError(t, err)
		require.NotEmpty(t, window.Promptness, "the window is told more than a page")
		require.NotNil(t, window.Recording)

		page, err := reads.service.Info(own.ctx, PluginGraphCaller{Plugin: "p1"}, request)
		require.NoError(t, err)

		assert.Equal(t, GraphQueryInfo{
			Info: graphquery.Info{
				Available: window.Available, Reason: window.Reason, HistoryStart: window.HistoryStart, NeighbourhoodDepth: window.NeighbourhoodDepth,
				Settings: []graphquery.Setting{}, Skipped: []graphquery.Skipped{},
			},
			Recording: window.Recording,
			Heard:     0,
		}, page)
	})
}

// The feeds and the runs of a page are of one resource, as its history always was.
func TestPluginGraphReadsChangesAndRunsOfOneResource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, own, reads := pluginGraphRig(t)
		caller := PluginGraphCaller{Plugin: "p1"}
		connection := graphquery.Target{PluginID: "p1", Route: reads.busy.Route, Reference: nil}
		_, err := reads.service.Changes(own.ctx, caller, graphquery.ChangesRequest{Connections: []graphquery.WatchConnection{{PluginID: "p1", Connection: "busy"}}})
		assert.Equal(t, "INVALID_REQUEST", classOf(err))
		_, err = reads.service.ActionRuns(own.ctx, caller, graphquery.ActionRunsRequest{Target: connection})
		assert.Equal(t, "INVALID_REQUEST", classOf(err))
	})
}

// classOf is the class of an error of a read, and empty for none.
func classOf(err error) string {
	if err == nil {
		return ""
	}
	return graphErrorCode(err)
}

// admittedReads is how many calls the boundary admitted, of every operation.
func (r *graphArmRig) admittedReads() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	total := 0
	for _, calls := range r.calls {
		total += calls
	}
	return total
}

// plain is an answer as decoded JSON, with each end of an edge named by the resource it is, since a node's place in one answer is not its place in another.
func plain(t *testing.T, answer any) any {
	t.Helper()
	raw, err := json.Marshal(answer)
	require.NoError(t, err)
	var decoded any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	if object, ok := decoded.(map[string]any); ok {
		nodes, _ := object["nodes"].([]any)
		edges, _ := object["edges"].([]any)
		for _, edge := range edges {
			ends, _ := edge.(map[string]any)
			for _, end := range []string{"source", "target"} {
				if at, numbered := ends[end].(float64); numbered {
					node, _ := nodes[int(at)].(map[string]any)
					resource, _ := node["resource"].(map[string]any)
					ends[end] = resource["addressKey"]
				}
			}
		}
	}
	return decoded
}

// within says why got tells something that all does not: every member of got that says something is in all, and every element of a list of got is within one of all's.
func within(got, all any) bool {
	switch g := got.(type) {
	case map[string]any:
		a, ok := all.(map[string]any)
		return ok && membersWithin(g, a)
	case []any:
		a, ok := all.([]any)
		if !ok {
			return len(g) == 0
		}
		return !slices.ContainsFunc(g, func(element any) bool {
			return !slices.ContainsFunc(a, func(candidate any) bool { return within(element, candidate) })
		})
	default:
		return reflect.DeepEqual(got, all)
	}
}

func membersWithin(got, all map[string]any) bool {
	for name, value := range got {
		switch name {
		// These differ between two calls and tell nothing more: a cursor, the instant an answer is complete up to, the hub's name of a run and the mark that runs were trimmed.
		case "next", "settled", "runID", "trimmed":
		default:
			if !says(value, all[name]) {
				return false
			}
		}
	}
	return true
}

// says is within for a member, where a value that says nothing is within anything.
func says(got, all any) bool {
	switch g := got.(type) {
	case nil:
		return true
	case string:
		return g == "" || g == all
	case bool:
		return !g || g == all
	case float64:
		return g == 0 || g == all
	case []any:
		return len(g) == 0 || within(g, all)
	case map[string]any:
		if all == nil {
			all = map[string]any{}
		}
		return within(g, all)
	}
	return false
}

func assertWithin(t *testing.T, name string, page, window any) {
	t.Helper()
	assert.True(t, within(page, window), "%s answers more than the window:\npage   %v\nwindow %v", name, page, window)
}

// What a resource declares on an edge (where it is mounted, what it reads) is the window's: a page is told the edge and none of its facts, in every read that holds edges, its binding's too.
func TestPluginGraphIsToldNoFactOfAnEdge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own, reads := pluginGraphRig(t)
		var pod, mounted graphhistory.Upsert
		pod.Name, pod.Incarnation, pod.Labels, pod.EdgeOrigins = "pod-busy", "uid-busy", map[string]string{"revision": "mounting"}, []string{"declared"}
		pod.Edges = []graphhistory.Edge{{
			Relationship: "uses", Sense: graphhistory.SenseForward, Label: "", Target: graphhistory.Ref{Environment: rig.busy, Type: "pods", Name: "pod-mounted"}, Origin: "declared",
			Attributes: json.RawMessage(`{"mountPath":"/etc/creds"}`),
		}}
		mounted.Name, mounted.Incarnation = "pod-mounted", "uid-mounted"
		rig.history.Advance(time.Second)
		require.NoError(t, rig.history.Update(graphhistory.Population{Environment: rig.busy, Type: "pods", Scope: ""}, []graphhistory.Upsert{pod, mounted}, nil))
		require.True(t, rig.history.Drain(time.Minute))

		other := *reads.busy.Reference
		other.Address.ID, other.Incarnation = "pod-mounted", nil
		to := reads.busy
		to.Reference = &other
		connection := graphquery.Target{PluginID: "p1", Route: reads.busy.Route, Reference: nil}
		caller := PluginGraphCaller{Plugin: "p1"}
		neighbourhood := graphquery.NeighbourhoodRequest{Target: reads.busy, Up: 2, Down: 2}
		window, err := reads.queries.Neighbourhood(own.ctx, neighbourhood)
		require.NoError(t, err)
		require.Contains(t, jsonOf(t, window), "/etc/creds", "the window is told the facts of the edge")

		for name, read := range map[string]func() (any, error){
			"neighbourhood": func() (any, error) { return reads.service.Neighbourhood(own.ctx, caller, neighbourhood) },
			"linked": func() (any, error) {
				return reads.service.Linked(own.ctx, caller, graphquery.LinkedRequest{Target: connection, Roots: []resourcev2.ResourceReference{*reads.busy.Reference}, Types: []string{"pods"}})
			},
			"path": func() (any, error) {
				return reads.service.Path(own.ctx, caller, graphquery.PathRequest{From: reads.busy, To: to, Direction: graphquery.PathAny})
			},
			"explain": func() (any, error) {
				return reads.service.Explain(own.ctx, caller, graphquery.ExplainRequest{From: reads.busy, To: to})
			},
		} {
			answer, readErr := read()
			require.NoError(t, readErr, name)
			told := jsonOf(t, answer)
			require.Contains(t, told, "pod-mounted", "%s tells the edge", name)
			assert.NotContains(t, told, "/etc/creds", name)
		}
		bound := rig.open(own, asPage(graphBindingText("neighbourhood", map[string]any{"target": reads.busy, "up": 2, "down": 2}), "p1"))
		told := viewAnswerOf(t, lastTold(own, bound))
		require.Contains(t, told, "pod-mounted")
		assert.NotContains(t, told, "/etc/creds", "the bound neighbourhood")
	})
}

func jsonOf(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return string(raw)
}
