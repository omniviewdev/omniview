package graphquery

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The window of a read of changes: the changes of resources and the runs of actions in one order, a page at a time.

// recordRun records a run of an action that touched pods of the fixture, a second after the last thing recorded.
func (f *fixture) recordRun(id string, pods ...string) {
	f.t.Helper()
	f.ref.Advance(time.Second)
	stamp, digest := f.ref.Clock(), strings.Repeat("a", 64)
	links := make([]graphhistory.ActionLink, len(pods))
	for i, name := range pods {
		links[i] = graphhistory.ActionLink{Node: podRef(f.env, name), Incarnation: "uid-" + name, Role: graphhistory.ActionRoleTarget, Disposition: ""}
	}
	require.NoError(f.t, f.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
		Environment: f.env, RunID: id, PluginID: "kubernetes", ActionID: "restart", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "person", Outcome: "succeeded",
		Started: stamp, Finished: stamp, Links: links,
	}))
}

// revise records a new version of a pod of the fixture a second after the last thing recorded.
func (f *fixture) revise(name, revision string) {
	f.t.Helper()
	f.ref.Advance(time.Second)
	set := graphhistory.Ref{Environment: f.env, Type: "replicasets", Scope: namespaceDefault, Name: "rs-1"}
	node := graphhistory.Ref{Environment: f.env, Type: "nodes", Scope: "", Name: "node-1"}
	require.NoError(f.t, f.ref.Update(graphhistory.Population{Environment: f.env, Type: "pods", Scope: ""}, []graphhistory.Upsert{
		upsertOf(namespaceDefault, name, revision, "uid-"+name, edgeOf(set, "owns", graphhistory.SenseInverse), edgeOf(node, "runs_on", graphhistory.SenseForward)),
	}, nil))
}

// busyFixture is the fixture with runs and versions after one another: runs of actions before and after two more commits of pods.
func busyFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, false)
	f.recordRun("run-a", "web-0")
	f.recordRun("run-b", "web-1")
	f.recordRun("run-c", "web-0")
	f.revise("web-0", "5")
	f.recordRun("run-d", "web-0", "web-1")
	f.recordRun("run-e", "web-0")
	f.revise("web-1", "6")
	f.recordRun("run-f", "web-1")
	return f
}

// placed is where an entry of a page stands in the order of the window: the instant, and at one instant the changes before the runs.
type placed struct {
	at   int64
	rank int
	name string
}

func (p placed) compare(other placed) int {
	return cmp.Or(cmp.Compare(p.at, other.at), cmp.Compare(p.rank, other.rank), cmp.Compare(p.name, other.name))
}

func placedOf(t *testing.T, page *Changes) []placed {
	t.Helper()
	at := func(instant Instant) int64 {
		micros, err := graphhistory.Instant(instant).Micros()
		require.NoError(t, err)
		return micros
	}
	entries := make([]placed, 0, len(page.Nodes)+len(page.Edges)+len(page.Runs))
	for i := range page.Nodes {
		entries = append(entries, placed{at: at(page.Nodes[i].At), rank: 0, name: "node " + string(page.Nodes[i].Kind) + " " + page.Nodes[i].Resource.AddressKey})
	}
	for i := range page.Edges {
		edge := &page.Edges[i]
		entries = append(entries, placed{at: at(edge.At), rank: 0, name: "edge " + string(edge.Kind) + " " + edge.Type + " " + edge.Source.AddressKey + " " + edge.Target.AddressKey})
	}
	for i := range page.Runs {
		entries = append(entries, placed{at: at(page.Runs[i].At), rank: 1, name: "run " + page.Runs[i].RunID})
	}
	return entries
}

// readWindow reads every page of a window, following the cursor of each until there is none.
func readWindow(t *testing.T, f *fixture, request ChangesRequest) []Changes {
	t.Helper()
	var pages []Changes
	for {
		page, err := f.hub.Changes(f.ctx, f.principal, request)
		require.NoError(t, err)
		pages = append(pages, page)
		if page.Next == "" {
			return pages
		}
		request.Cursor = page.Next
		require.Less(t, len(pages), 200, "a window that never ends")
	}
}

// requireEachOnceInOrder holds the pages of a window to the entries of the whole of it: every entry once, and every entry of a page before every entry of the page after it, by the
// instant of each and, at one instant, the changes before the runs.
func requireEachOnceInOrder(t *testing.T, pages []Changes, whole *Changes) {
	t.Helper()
	var got, previous []placed
	for i := range pages {
		entries := placedOf(t, &pages[i])
		if len(entries) == 0 {
			continue
		}
		slices.SortFunc(entries, placed.compare)
		if len(previous) != 0 {
			last, first := previous[len(previous)-1], entries[0]
			assert.LessOrEqual(t, cmp.Or(cmp.Compare(last.at, first.at), cmp.Compare(last.rank, first.rank)), 0,
				"page %d ends at %v, after the %v at which page %d begins: the pages of a window are stretches of its order", i-1, last, first, i)
		}
		previous = entries
		got = append(got, entries...)
	}
	want := placedOf(t, whole)
	slices.SortFunc(got, placed.compare)
	slices.SortFunc(want, placed.compare)
	assert.Equal(t, want, got, "every entry of the window once")
}

// windowForms are the two forms of a read of changes that the tests of a window loop over.
func windowForms() map[string]func(f *fixture) ChangesRequest {
	return map[string]func(f *fixture) ChangesRequest{
		"around one resource": func(f *fixture) ChangesRequest {
			return ChangesRequest{Target: f.pod("web-0"), Up: 1, Down: 1, Runs: true}
		},
		"of populations": func(*fixture) ChangesRequest {
			return ChangesRequest{Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "c1", Types: nil}}, Runs: true}
		},
	}
}

func TestAWindowOfChangesAndRunsPagesEachOnceAndInOrderWhateverThePageSize(t *testing.T) {
	for form, build := range windowForms() {
		for _, limit := range []int{1, 2, 3, 5, 7, MaxChangeEntries} {
			t.Run(fmt.Sprintf("%s/page of %d", form, limit), func(t *testing.T) {
				f := busyFixture(t)
				request := build(f)
				request.Limit = MaxChangeEntries
				whole := readWindow(t, f, request)
				require.Len(t, whole, 1)
				require.NotEmpty(t, whole[0].Runs, "the window holds runs")
				require.NotEmpty(t, whole[0].Nodes, "and changes")
				request.Limit = limit

				pages := readWindow(t, f, request)

				requireEachOnceInOrder(t, pages, &whole[0])
			})
		}
	}
}

func TestTheRunsOfAWindowAroundOneResourceTellTheResourcesOfItsNeighbourhoodOnly(t *testing.T) {
	f := busyFixture(t)

	around := readWindow(t, f, ChangesRequest{Target: f.pod("web-0"), Up: 1, Down: 1, Runs: true})[0]
	populations := readWindow(t, f, windowForms()["of populations"](f))[0]

	assert.Len(t, populations.Runs, 7, "every run that touched a pod")
	assert.Len(t, around.Runs, 5, "run-b and run-f touched web-1 alone, which is no neighbour of web-0")
	for _, run := range around.Runs {
		require.Len(t, run.Links, 1, "run-d touched web-1 too, and tells of it in no read around web-0")
		assert.Equal(t, "web-0", run.Links[0].Resource.Reference.Address.ID)
	}
	var both int
	for _, run := range populations.Runs {
		both += max(0, len(run.Links)-1)
	}
	assert.Equal(t, 1, both, "a read of the populations tells both of the pods that run-d touched")
}

func TestARestartShowsBesideTheVersionsOfTheResource(t *testing.T) {
	f := newFixture(t, false)
	f.revise("web-0", "5")
	f.recordRun("run-between", "web-0")
	f.revise("web-0", "6")
	for form, request := range map[string]ChangesRequest{
		"around one resource": {Target: f.pod("web-0"), Runs: true},
		"of populations":      {Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "c1", Types: []string{"pods"}}}, Runs: true},
	} {
		t.Run(form, func(t *testing.T) {
			page := readWindow(t, f, request)[0]
			var ofWeb0 []placed
			for _, entry := range placedOf(t, &page) {
				if strings.HasPrefix(entry.name, "run ") || (strings.HasPrefix(entry.name, "node ") && strings.Contains(entry.name, "web-0")) {
					ofWeb0 = append(ofWeb0, entry)
				}
			}
			slices.SortFunc(ofWeb0, placed.compare)

			var order []string
			for _, entry := range ofWeb0 {
				order = append(order, strings.Join(strings.Fields(entry.name)[:min(2, len(strings.Fields(entry.name)))], " "))
				if strings.HasPrefix(entry.name, "run ") {
					order[len(order)-1] = "run"
				}
			}
			assert.Equal(t, []string{"node added", "node modified", "node modified", "node modified", "run", "node modified", "run", "node modified"}, order,
				"the versions of the pod, the restart that the fixture recorded after its fourth, the fifth, the restart between and the sixth")
		})
	}
}

func TestChangesComeBeforeRunsAtOneInstantWhateverThePageSize(t *testing.T) {
	for _, limit := range []int{1, 2, 3, 4, 100} {
		t.Run(fmt.Sprintf("page of %d", limit), func(t *testing.T) {
			f := busyFixture(t)
			request := windowForms()["of populations"](f)
			request.Limit = MaxChangeEntries
			// Every run is recorded at the instant of the commit that listed the pods: its changes are many, so that a page ends among them.
			var tied Instant
			for _, change := range readWindow(t, f, request)[0].Nodes {
				if change.Kind == ChangeAdded && change.Resource.Reference.Address.Type == "pods" {
					tied = change.At
					break
				}
			}
			require.NotEmpty(t, tied)
			f.hub.reader = &liar{Reader: f.reader, populationRuns: func(query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
				out, err := f.ref.PopulationActionRuns(context.Background(), query)
				for i := range out.Runs {
					out.Runs[i].Recorded = graphhistory.Instant(tied)
				}
				return out, err
			}}
			whole := readWindow(t, f, request)[0]
			require.NotEmpty(t, whole.Runs)
			request.Limit = limit

			pages := readWindow(t, f, request)

			requireEachOnceInOrder(t, pages, &whole)
		})
	}
}

func TestTheEndOfAWindowIsFixedByItsFirstPage(t *testing.T) {
	for form, build := range windowForms() {
		t.Run(form, func(t *testing.T) {
			f := busyFixture(t)
			asked := build(f)
			asked.Limit = 2
			first, err := f.hub.Changes(f.ctx, f.principal, asked)
			require.NoError(t, err)
			require.NotEmpty(t, first.Next)
			whole := build(f)
			whole.Limit = MaxChangeEntries
			unpaged := readWindow(t, f, whole)[0]
			// A change and a run are recorded while the pages are read: they belong to the window that begins where this one ends.
			f.revise("web-0", "7")
			f.recordRun("run-late", "web-0")

			asked.Cursor = first.Next
			pages := slices.Concat([]Changes{first}, readWindow(t, f, asked))

			requireEachOnceInOrder(t, pages, &unpaged)
			last := pages[len(pages)-1]
			assert.Equal(t, first.Settled, last.Settled, "every page of a window says where the window that follows begins")
			next := build(f)
			next.From = last.Settled
			late := readWindow(t, f, next)[0]
			assert.Len(t, late.Runs, 1, "the run that was recorded after the window ended is in the window that follows")
			assert.NotEmpty(t, late.Nodes)
		})
	}
}

func TestAWindowIsToldThatTheConnectionChangedWhenTheReachItBeganUnderHasChanged(t *testing.T) {
	for form, build := range windowForms() {
		t.Run(form, func(t *testing.T) {
			f := busyFixture(t)
			asked := build(f)
			asked.Limit = 1
			first, err := f.hub.Changes(f.ctx, f.principal, asked)
			require.NoError(t, err)
			require.NotEmpty(t, first.Next)
			f.allow = append(f.allow, graphhistory.Population{Environment: f.env, Type: "secrets", Scope: ""})
			asked.Cursor = first.Next

			_, err = f.hub.Changes(f.ctx, f.principal, asked)

			assert.Equal(t, "RESET_REQUIRED", codeOf(err))
		})
	}
}

func TestSettledIsTheEarlierOfTheInstantsOfTheTwoFeedsAndNeverGoesBack(t *testing.T) {
	f := busyFixture(t)
	request := windowForms()["of populations"](f)
	request.Limit = 2
	var settled Instant
	for _, page := range readWindow(t, f, request) {
		require.NotEmpty(t, page.Settled)
		assert.GreaterOrEqual(t, string(page.Settled), string(settled), "the instant a window is complete up to never goes back")
		settled = page.Settled
	}

	earlier := graphhistory.Instant("1700000000000002")
	f.hub.reader = &liar{Reader: f.reader, populationRuns: func(query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
		out, err := f.ref.PopulationActionRuns(context.Background(), query)
		out.Settled = earlier
		return out, err
	}}
	request.To = settled

	page, err := f.hub.Changes(f.ctx, f.principal, request)

	require.NoError(t, err)
	assert.Equal(t, Instant(earlier), page.Settled, "a page is complete up to the earlier of what its two feeds say")
}

func TestTheRunsOfAWindowAreShownAsTheRunsOfOneResourceAre(t *testing.T) {
	f := newFixture(t, false)
	request := ChangesRequest{Target: f.pod("web-0"), Runs: true}

	trimmed, err := f.hub.Changes(f.ctx, f.principal, request)
	require.NoError(t, err)
	full, err := f.hub.Changes(f.ctx, f.principal, request, WithDetail(DetailFull))
	require.NoError(t, err)
	one, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: f.pod("web-0")}, DetailTrimmed)
	require.NoError(t, err)

	require.Len(t, trimmed.Runs, 1)
	require.Len(t, full.Runs, 1)
	assert.Empty(t, trimmed.Runs[0].SessionLabel, "no caller is shown a session unless a person's own window asks")
	assert.Equal(t, one.Runs[0].RunID, trimmed.Runs[0].RunID, "the same name for the same run in every read")
	assert.Equal(t, "run-1", full.Runs[0].RunID)
	assert.Equal(t, "a1b2c3d4", full.Runs[0].SessionLabel)

	agent := newAgentFixture(t, false)
	told, err := agent.hub.Changes(agentRead(agent.ctx, t, OperationChanges), agent.principal, request, WithDetail(DetailFull))
	require.NoError(t, err)
	require.Len(t, told.Runs, 1)
	assert.Empty(t, told.Runs[0].SessionLabel, "a caller that is not a person's own window is shown the trimmed run, whatever the host asks")
	assert.NotEqual(t, "run-1", told.Runs[0].RunID)
}

func TestAgentChangesTellOnlyTrimmedRunsWithProvenTargets(t *testing.T) {
	f := newAgentFixture(t, true)
	f.denied["web-1"] = true
	pod := f.pod("web-0")
	one, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: pod}, DetailFull)
	require.NoError(t, err)
	require.Len(t, one.Runs, 1)
	require.True(t, one.Trimmed)
	want := one.Runs[0].RunID
	for _, target := range []graphhistory.Ref{
		{Environment: f.env, Type: "secrets", Scope: namespaceDefault, Name: "token"}, // projected away by the reader
		podRef(f.env, "web-1"), // retained by the reader but denied by the host
	} {
		f.ref.Advance(time.Second)
		stamp, digest := f.ref.Clock(), strings.Repeat("b", 64)
		require.NoError(t, f.ref.RecordActionRun(f.ctx, graphhistory.ActionRun{
			Environment: f.env, RunID: "hidden-" + target.Name, PluginID: "kubernetes", ActionID: "drain", DescriptorDigest: digest, ParamsHash: digest,
			ActorKind: "person", Started: stamp, Finished: stamp, Outcome: "succeeded",
			Links: []graphhistory.ActionLink{
				{Node: target, Incarnation: "uid-" + target.Name, Role: graphhistory.ActionRoleTarget},
				{Node: podRef(f.env, "web-0"), Incarnation: "uid-web-0", Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted},
			},
		}))
	}
	populations, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: f.connection(), Limit: 1}, DetailFull)
	require.NoError(t, err)
	require.Len(t, populations.Runs, 1)
	require.Equal(t, want, populations.Runs[0].RunID)
	require.Empty(t, populations.Next, "no page for the two hidden originals")
	check := func(page Changes) {
		t.Helper()
		require.Len(t, page.Runs, 1)
		require.Equal(t, want, page.Runs[0].RunID)
		require.Empty(t, page.Runs[0].SessionLabel)
		require.Empty(t, page.Runs[0].ParamsHash)
		require.Nil(t, page.RunTruncation)
	}
	for name, form := range windowForms() {
		page, readErr := f.hub.Changes(agentRead(f.ctx, t, OperationChanges), f.principal, form(f), WithDetail(DetailFull))
		require.NoError(t, readErr, name)
		check(page)
	}
	diff, err := f.hub.Diff(agentRead(f.ctx, t, OperationDiff), f.principal, DiffRequest{Target: pod, From: Instant(f.began), Runs: true}, WithDetail(DetailFull))
	require.NoError(t, err)
	check(diff)
}

func TestARunThatTouchedAResourceOutsideTheReachTellsNothingOfIt(t *testing.T) {
	f := newFixture(t, true)
	f.ref.Advance(time.Second)
	stamp, digest := f.ref.Clock(), strings.Repeat("a", 64)
	secret := graphhistory.Ref{Environment: f.env, Type: "secrets", Scope: namespaceDefault, Name: "token"}
	require.NoError(t, f.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
		Environment: f.env, RunID: "run-both", PluginID: "kubernetes", ActionID: "restart", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "person", Outcome: "succeeded",
		Started: stamp, Finished: stamp, Links: []graphhistory.ActionLink{
			{Node: podRef(f.env, "web-0"), Incarnation: "uid-web-0", Role: graphhistory.ActionRoleTarget, Disposition: ""},
			{Node: secret, Incarnation: "uid-token", Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted},
		},
	}))
	for form, build := range windowForms() {
		t.Run(form, func(t *testing.T) {
			page := readWindow(t, f, build(f))[0]

			assert.Len(t, page.Runs, 2, "the run of the fixture, and the one that touched a pod and the secret: not the run that touched the secret alone")
			for _, run := range page.Runs {
				require.NotEmpty(t, run.Links)
				for _, link := range run.Links {
					assert.Equal(t, "pods", link.Resource.Reference.Address.Type, "a run tells the resources that the caller may read that it touched, and no others")
				}
			}
		})
	}
	runs, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: f.connection()}, DetailFull)
	require.NoError(t, err)
	require.Len(t, runs.Runs, 2)
	for _, run := range runs.Runs {
		require.Len(t, run.Links, 1)
		assert.Equal(t, "pods", run.Links[0].Resource.Reference.Address.Type)
	}
}

func TestRunPagesBindBothSizeAndTrimming(t *testing.T) {
	f := busyFixture(t)
	for _, target := range []Target{f.pod("web-0"), f.connection()} {
		request := ActionRunsRequest{Target: target, Limit: 1}
		page, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailFull)
		require.NoError(t, err)
		require.NotEmpty(t, page.Next)
		for _, changed := range []ActionRunsRequest{
			{Target: target, Cursor: page.Next, Limit: 2},
			{Target: target, Cursor: page.Next, Limit: 1, TrimRuns: true},
		} {
			before := f.reader.callCount()
			_, err = f.hub.ActionRuns(f.ctx, f.principal, changed, DetailFull)
			assert.Equal(t, "INVALID_REQUEST", codeOf(err))
			assert.Equal(t, before, f.reader.callCount())
		}
	}
}

func TestRunScanIsBoundedAndContinuesInOrder(t *testing.T) {
	f := newFixture(t, false)
	f.denied["web-1"] = true
	for i := range 20 {
		f.recordRun(fmt.Sprintf("hidden-%d", i), "web-1")
	}
	f.recordRun("last", "web-0")
	reads, largest := 0, 0
	f.hub.reader = &liar{Reader: f.reader, populationRuns: func(query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
		reads++
		largest = max(largest, query.Limit)
		// A history page may be short because of its byte limit.
		query.Limit = 1
		return f.ref.PopulationActionRuns(f.ctx, query)
	}}
	request := ChangesRequest{Target: f.pod("web-0"), Limit: 1, Runs: true, From: Instant(f.began)}
	var ids []string
	for pages := 0; ; pages++ {
		require.Less(t, pages, 12, "a short page must advance its cursor")
		reads = 0
		page, err := f.hub.Changes(f.ctx, f.principal, request, WithDetail(DetailFull))
		require.NoError(t, err)
		assert.LessOrEqual(t, reads, 9)
		assert.Nil(t, page.RunTruncation, "a cursor continues the scan; no admitted run has been cut")
		for _, run := range page.Runs {
			ids = append(ids, run.RunID)
		}
		if request.Cursor = page.Next; request.Cursor == "" {
			break
		}
	}
	assert.Greater(t, largest, 1, "refills must not ask for one rejected row at a time")
	assert.Equal(t, []string{"run-1", "last"}, ids)
}

func TestRunScanRejectsARepeatedRowAcrossCursors(t *testing.T) {
	f := busyFixture(t)
	f.hub.reader = &liar{Reader: f.reader, populationRuns: func(q graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
		out, err := f.ref.PopulationActionRuns(f.ctx, graphhistory.PopulationActionRunsQuery{Populations: q.Populations, Limit: 1, Allow: q.Allow})
		out.Next = q.Cursor + "x"
		return out, err
	}}
	_, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: f.connection(), Limit: 1}, DetailFull)
	assert.Equal(t, "INTERNAL", codeOf(err))
}

func TestAnUnchangedWindowDoesNotReadRuns(t *testing.T) {
	f := newFixture(t, false)
	target := f.pod("web-0")
	first, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: target, Runs: true})
	require.NoError(t, err)
	require.NotEmpty(t, first.Settled)
	f.hub.reader = noRunReads(t, f.reader)
	page, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: target, Runs: true, From: first.Settled})
	require.NoError(t, err)
	diff, err := f.hub.Diff(f.ctx, f.principal, DiffRequest{Target: target, Runs: true, From: first.Settled})
	require.NoError(t, err)
	for _, empty := range []Changes{page, diff} {
		assert.Empty(t, empty.Runs)
		assert.Empty(t, empty.Next)
		assert.Equal(t, first.Settled, empty.Settled)
	}
}

func TestRunWindowChecksTheIncarnationAtItsPinnedEnd(t *testing.T) {
	f := busyFixture(t)
	var pinned graphhistory.Instant
	checks := 0
	f.hub.reader = &liar{
		Reader: f.reader,
		changes: func(q graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
			page, err := f.ref.Changes(f.ctx, q)
			if q.To == "" {
				// The resource page cannot say where it settled. A replacement arrives
				// after the watermark of this window, before the incarnation probe.
				pinned, page.Settled = page.Settled, ""
				f.recreatePod("web-0", "next-object")
			}
			return page, err
		},
		populationChanges: func(graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
			return graphhistory.ChangesResult{Settled: pinned}, nil
		},
		history: func(q graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
			checks++
			return f.ref.History(f.ctx, q)
		},
	}
	request := ChangesRequest{Target: f.pod("web-0"), Runs: true, Limit: 1}
	pages := readWindow(t, f, request)
	require.NotEmpty(t, pinned)
	require.Equal(t, 1, checks, "probe once, not on refills, prefix reads or continuations")
	assert.Equal(t, Instant(pinned), pages[0].Settled)
	assert.Len(t, actionsOf(pages), 5)

	f.hub.reader = f.reader
	page, err := f.hub.Changes(f.ctx, f.principal, request)
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", codeOf(err), "the next window includes the replacement")
	assert.Empty(t, page)
}

func TestMissingFirstSettledDoesNotMoveTheRunCursor(t *testing.T) {
	f := busyFixture(t)
	first := true
	var ends []graphhistory.Instant
	f.hub.reader = &liar{
		Reader: f.reader,
		populationChanges: feedChanges(f, func(page *graphhistory.ChangesResult) {
			if first {
				first = false
				page.Settled = ""
			}
		}),
		populationRuns: func(q graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
			ends = append(ends, q.To)
			return f.ref.PopulationActionRuns(f.ctx, q)
		},
	}
	request := windowForms()["of populations"](f)
	request.Limit = 1
	page, err := f.hub.Changes(f.ctx, f.principal, request)
	require.NoError(t, err)
	require.NotEmpty(t, page.Next)
	f.recordRun("too-late", "web-0")
	request.Cursor = page.Next
	pages := append([]Changes{page}, readWindow(t, f, request)...)
	require.Len(t, actionsOf(pages), 7)
	require.NotEmpty(t, ends)
	assert.NotEmpty(t, ends[0])
	assert.Len(t, slices.Compact(ends), 1)
}

func TestUntoldKeysDoNotTakeSlotsOrPromisePages(t *testing.T) {
	for name, build := range windowForms() {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, false)
			request := build(f)
			request.Limit, request.Runs = 1, false
			if !request.populations() {
				request.Links = LinksOff
			}
			read := func(cursor string) (graphhistory.ChangesResult, error) {
				ref := podRef(f.env, "web-0")
				key := graphhistory.KeyChange{Ref: ref, At: f.began}
				switch cursor {
				case "":
					return graphhistory.ChangesResult{Keys: []graphhistory.KeyChange{key}, Next: "node", Truncation: graphhistory.Cut(graphhistory.CauseRows)}, nil
				case "node":
					return graphhistory.ChangesResult{Nodes: []graphhistory.NodeChange{{Ref: ref, At: f.began, Kind: graphhistory.ChangeAdded}}, Next: "key", Truncation: graphhistory.Cut(graphhistory.CauseRows)}, nil
				default:
					return graphhistory.ChangesResult{Keys: []graphhistory.KeyChange{key}}, nil
				}
			}
			f.hub.reader = &liar{
				Reader: f.reader,
				changes: func(q graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
					return read(q.Cursor)
				},
				populationChanges: func(q graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
					return read(q.Cursor)
				},
			}
			page, err := f.hub.Changes(f.ctx, f.principal, request)
			require.NoError(t, err)
			require.Len(t, page.Nodes, 1)
			assert.Empty(t, page.Next)
			assert.False(t, page.Truncation.Truncated)
		})
	}
}

// The history writes two changes of an edge before a refused node at the same
// instant. Its cursor, not the three lists of a page, preserves that order.
func tiedChangeFeed(f *fixture, before, after int) func(string, int) (graphhistory.ChangesResult, error) {
	holder := podRef(f.env, "web-0")
	link := storedOn(holder, nodeRef(f), "runs_on", graphhistory.SenseForward)
	at := f.ref.Clock()
	total := before + 3 + after
	return func(cursor string, limit int) (graphhistory.ChangesResult, error) {
		start := 0
		if cursor != "" {
			if _, err := fmt.Sscanf(cursor, "after:%d", &start); err != nil {
				return graphhistory.ChangesResult{}, err
			}
		}
		end := min(start+limit, total)
		page := graphhistory.ChangesResult{Settled: at}
		for i := start; i < end; i++ {
			switch i - before {
			case 0:
				page.Links = append(page.Links, graphhistory.LinkChange{Link: link, At: at, Kind: graphhistory.ChangeRemoved})
			case 1:
				page.Links = append(page.Links, graphhistory.LinkChange{Link: link, At: at, Kind: graphhistory.ChangeAdded})
			case 2:
				page.Nodes = append(page.Nodes, graphhistory.NodeChange{Ref: setRef(f), At: at, Kind: graphhistory.ChangeModified})
			default:
				page.Keys = append(page.Keys, graphhistory.KeyChange{Ref: holder, At: at})
			}
		}
		if end < total {
			page.Next, page.Truncation = fmt.Sprintf("after:%d", end), graphhistory.Cut(graphhistory.CauseRows)
		}
		return page, nil
	}
}

func TestTypedRefillsKeepTheHistoryCursorOrderAcrossTiedKinds(t *testing.T) {
	const batch = graphhistory.DefaultChangeEntries
	for form, build := range windowForms() {
		for _, test := range []struct {
			name          string
			before, after int // untold keys around the two edges and the refused node
		}{
			{"edges before a refused node", 1, 0},
			{"keys after the split", 1, batch - 3},
			{"keys until the last two slots of the last batch", 1 + (maxFeedReads-1)*batch - 2, 0},
		} {
			t.Run(form+"/"+test.name, func(t *testing.T) {
				f := newFixture(t, false)
				f.denied[setRef(f).Name] = true
				request := build(f)
				request.Limit, request.Runs = 1, false
				read := tiedChangeFeed(f, test.before, test.after)
				reads := 0
				f.hub.reader = &liar{
					Reader: f.reader,
					changes: func(q graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
						reads++
						return read(q.Cursor, q.Limit)
					},
					populationChanges: func(q graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
						reads++
						return read(q.Cursor, q.Limit)
					},
				}
				for _, want := range []ChangeKind{ChangeRemoved, ChangeAdded} {
					reads = 0
					page, err := f.hub.Changes(f.ctx, f.principal, request)
					require.NoError(t, err)
					assert.LessOrEqual(t, reads, maxFeedReads+8, "one bounded search of a split batch")
					assert.Empty(t, page.Nodes)
					require.Len(t, page.Edges, 1)
					assert.Equal(t, want, page.Edges[0].Kind)
					assert.Equal(t, want == ChangeRemoved, page.Next != "")
					request.Cursor = page.Next
				}
			})
		}
	}
}

func TestDenseKeysDoNotHideTheNextChange(t *testing.T) {
	f := newFixture(t, false)
	for _, name := range []string{"web-0", "web-1"} {
		f.ref.Advance(time.Second)
		pod := upsertOf(namespaceDefault, name, "5", "uid-"+name)
		for i := range 18 {
			pod.Keys = append(pod.Keys, graphhistory.Key{Kind: "acme.serial", Value: fmt.Sprintf("serial-%d", i)})
		}
		require.NoError(t, f.ref.Update(graphhistory.Population{Environment: f.env, Type: "pods"}, []graphhistory.Upsert{pod}, nil))
	}
	request := windowForms()["of populations"](f)
	request.Limit, request.Runs = 1, false
	pages := readWindow(t, f, request)
	for i := range pages {
		assert.Equal(t, 1, len(pages[i].Nodes)+len(pages[i].Edges), "key-only page %d", i)
	}
}

func TestRunsAreWithheldWhenAClearOverlapsTheRead(t *testing.T) {
	for _, diff := range []bool{false, true} {
		f := newFixture(t, false)
		read := func() (Changes, error) {
			if diff {
				return f.hub.Diff(f.ctx, f.principal, DiffRequest{Target: f.pod("web-0"), From: Instant(f.began), Runs: true})
			}
			return f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: f.pod("web-0"), Runs: true})
		}
		f.gate.set(func(g *scriptedGate) { g.clearing = true })
		_, err := read()
		require.Equal(t, "UNAVAILABLE", codeOf(err))
		f.gate.set(func(g *scriptedGate) { g.clearing = false })
		f.hub.reader = &liar{Reader: f.reader, populationRuns: feedRuns(f, func(*graphhistory.PopulationActionRunsResult) {
			f.gate.set(func(g *scriptedGate) { g.cleared = f.began })
		})}
		answer, err := read()
		require.Equal(t, "UNAVAILABLE", codeOf(err))
		assert.Empty(t, answer.Runs)
	}
}

func TestRunLinkTruncationCountsAdmittedLinksOnly(t *testing.T) {
	f := newFixture(t, false)
	names := make([]string, MaxWatchRunLinks+1)
	for i := range names {
		names[i] = fmt.Sprintf("pod-%d", i)
	}
	f.recordRun("wide", names...)
	for _, refused := range []bool{true, false} {
		f.denied[names[0]] = refused
		runs, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: f.connection()}, DetailTrimmed)
		require.NoError(t, err)
		page, err := f.hub.Changes(f.ctx, f.principal, windowForms()["of populations"](f))
		require.NoError(t, err)
		require.Len(t, page.Runs, 2)
		require.Len(t, runs.Runs, 2)
		require.Len(t, page.Runs[1].Links, MaxWatchRunLinks)
		require.Len(t, runs.Runs[1].Links, MaxWatchRunLinks)
		assert.False(t, page.Truncation.Truncated)
		if refused {
			assert.Nil(t, page.RunTruncation)
			assert.Nil(t, runs.Truncation)
			assert.Equal(t, names[1], page.Runs[1].Links[0].Resource.Reference.Address.ID)
		} else {
			require.NotNil(t, page.RunTruncation)
			assert.Contains(t, page.RunTruncation.Causes, CauseRows)
			assert.Equal(t, page.RunTruncation, runs.Truncation)
		}
	}
}

func TestARequestOfChangesNamesOneResourceOrConnectionsAndKeepsToTheBounds(t *testing.T) {
	f := newFixture(t, false)
	connection := WatchConnection{PluginID: "kubernetes", Connection: "c1", Types: nil}
	for name, request := range map[string]ChangesRequest{
		"a resource and connections":                   {Target: f.pod("web-0"), Connections: []WatchConnection{connection}},
		"connections with a depth":                     {Connections: []WatchConnection{connection}, Up: 1},
		"connections with a relationship":              {Connections: []WatchConnection{connection}, Relationships: []string{"owns"}},
		"connections with links":                       {Connections: []WatchConnection{connection}, Links: LinksStrong},
		"a resource with a mode of links that is none": {Target: f.pod("web-0"), Links: "sometimes"},
		"connections with the connection of a target":  {Target: f.connection(), Connections: []WatchConnection{connection}},
		"a connection named by its plugin only":        {Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "", Types: nil}}},
		"a type that is empty":                         {Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "c1", Types: []string{""}}}},
		"more connections than a read may name":        {Connections: slices.Repeat([]WatchConnection{connection}, MaxWatchTargets+1)},
		"a page over the limit":                        {Connections: []WatchConnection{connection}, Limit: MaxChangeEntries + 1},
		"a cursor over the longest":                    {Connections: []WatchConnection{connection}, Cursor: strings.Repeat("A", MaxWatchCursorBytes+1)},
		"a window that does not start before it ends":  {Connections: []WatchConnection{connection}, From: "1700000000000009", To: "1700000000000003"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := f.hub.Changes(f.ctx, f.principal, request)

			assert.Equal(t, "INVALID_REQUEST", codeOf(err))
			assert.Zero(t, f.reader.callCount(), "a request that breaks a bound never reaches the history")
			assert.Zero(t, f.reaches, "nor the host")
		})
	}
}

func TestTheRunsOfPopulationsPageEachOnceOldestFirstWithTheResourcesTheyTouched(t *testing.T) {
	f := busyFixture(t)
	var ids []string
	var settled Instant
	request := ActionRunsRequest{Target: f.connection(), Limit: 2}
	for {
		page, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailFull)
		require.NoError(t, err)
		require.LessOrEqual(t, len(page.Runs), 2)
		assert.NotEmpty(t, page.Settled)
		assert.GreaterOrEqual(t, string(page.Settled), string(settled))
		settled = page.Settled
		for _, run := range page.Runs {
			ids = append(ids, run.RunID)
			assert.NotEmpty(t, run.Links, "a run tells the resources of the populations that it touched")
			assert.Empty(t, run.Role, "the role of a run is told by each of its links")
		}
		if page.Next == "" {
			break
		}
		request.Cursor = page.Next
	}
	assert.Equal(t, []string{"run-1", "run-a", "run-b", "run-c", "run-d", "run-e", "run-f"}, ids, "every run once, in the order it was recorded")
}

func TestTheRunsOfPopulationsAreNarrowedByUnitsAndAUnitOutOfReachAnswersLikeOneWithNoRun(t *testing.T) {
	f := newFixture(t, true)
	read := func(units ...Unit) ActionRunsResult {
		result, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: f.connection(), Units: units}, DetailFull)
		require.NoError(t, err)
		return result
	}

	pods := read(Unit{Type: "pods", Scope: nil})
	scoped := read(Unit{Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}})
	elsewhere := read(Unit{Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "kube-system"}}})
	nodes := read(Unit{Type: "nodes", Scope: nil})
	secrets := read(Unit{Type: "secrets", Scope: nil})
	nothing := read(Unit{Type: "ghosts", Scope: nil})

	require.Len(t, pods.Runs, 1)
	assert.Equal(t, pods.Runs, scoped.Runs)
	assert.Empty(t, elsewhere.Runs)
	assert.Empty(t, nodes.Runs)
	assert.Equal(t, nothing, secrets, "a type the caller may not read and a type nobody recorded answer alike")
	assert.Equal(t, nodes, secrets)
	readTrimmed := func(typ string) ActionRunsResult {
		result, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: f.connection(), Units: []Unit{{Type: typ}}}, DetailTrimmed)
		require.NoError(t, err)
		return result
	}
	empty := readTrimmed("nodes")
	assert.True(t, empty.Trimmed)
	assert.NotEmpty(t, empty.Settled)
	assert.Equal(t, empty, readTrimmed("secrets"))
}

func TestARequestOfRunsNamesOneResourceOrAConnectionAndKeepsToTheBounds(t *testing.T) {
	f := newFixture(t, false)
	for name, request := range map[string]ActionRunsRequest{
		"a resource and units":                {Target: f.pod("web-0"), Units: []Unit{{Type: "pods", Scope: nil}}},
		"no connection":                       {Target: Target{}},
		"a unit with a dimension twice":       {Target: f.connection(), Units: []Unit{{Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "a"}, {Dimension: "namespace", Value: "b"}}}}},
		"a page over the limit":               {Target: f.connection(), Limit: MaxActionRuns + 1},
		"a window that ends before it begins": {Target: f.connection(), From: "1700000000000009", To: "1700000000000003"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailFull)

			assert.Equal(t, "INVALID_REQUEST", codeOf(err))
			assert.Zero(t, f.reader.callCount())
		})
	}
	agent := newAgentFixture(t, false)
	result, err := agent.hub.ActionRuns(agent.ctx, agent.principal, ActionRunsRequest{Target: agent.connection()}, DetailFull)
	require.NoError(t, err)
	require.NotEmpty(t, result.Runs)
	assert.True(t, result.Trimmed, "a caller that is not a person's own window is shown the trimmed runs of populations too")
	assert.Empty(t, result.Runs[0].SessionLabel)
}

// The lies of a history about the two feeds that a read of changes merges.

func askWindow(limit int, to Instant) func(*fixture) error {
	return func(f *fixture) error {
		_, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "c1", Types: nil}}, Limit: limit, To: to, Runs: true})
		return err
	}
}

func askRunsOfPopulations(to Instant) func(*fixture) error {
	return func(f *fixture) error {
		_, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: f.connection(), Limit: 2, To: to}, DetailFull)
		return err
	}
}

// feedRuns is the answer of the history to a read of the runs of populations, with the change a test makes to it.
func feedRuns(f *fixture, change func(*graphhistory.PopulationActionRunsResult)) func(graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
	return func(query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
		out, err := f.ref.PopulationActionRuns(context.Background(), query)
		change(&out)
		return out, err
	}
}

// feedChanges is the answer of the history to a read of the changes of populations, with the change a test makes to it.
func feedChanges(f *fixture, change func(*graphhistory.ChangesResult)) func(graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
	return func(query graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
		out, err := f.ref.PopulationChanges(context.Background(), query)
		change(&out)
		return out, err
	}
}

func windowLies() []lie {
	secret := graphhistory.ActionLink{Node: graphhistory.Ref{Environment: "", Type: "secrets", Scope: namespaceDefault, Name: "token"}, Incarnation: "uid-token", Role: graphhistory.ActionRoleTarget, Disposition: ""}
	runs := func(name string, ask func(*fixture) error, change func(*graphhistory.PopulationActionRunsResult)) lie {
		return lie{
			name: "window: " + name,
			answer: func(f *fixture, l *liar) {
				f.recordSecondRun()
				l.populationRuns = feedRuns(f, func(out *graphhistory.PopulationActionRunsResult) {
					if len(out.Runs) != 0 {
						change(out)
					}
				})
			},
			call: ask,
			code: internalFault,
		}
	}
	changes := func(name string, limit int, change func(*fixture, *graphhistory.ChangesResult)) lie {
		return lie{
			name: "window: " + name,
			// The page that fixes the end of the window holds one entry of the first population of the list, which may hold none: a lie is told by a page that holds some.
			answer: func(f *fixture, l *liar) {
				l.populationChanges = feedChanges(f, func(out *graphhistory.ChangesResult) {
					if len(out.Nodes) != 0 {
						change(f, out)
					}
				})
			},
			call: askWindow(limit, ""),
			code: internalFault,
		}
	}
	return []lie{
		{
			name: "window: a run that links a resource outside the list",
			answer: func(f *fixture, l *liar) {
				f.recordSecondRun()
				l.populationRuns = feedRuns(f, func(out *graphhistory.PopulationActionRunsResult) {
					link := secret
					link.Node.Environment = f.env
					for i := range out.Runs {
						out.Runs[i].Links = append(out.Runs[i].Links, link)
					}
				})
			},
			call: askWindow(2, ""),
			code: internalFault,
		},
		runs("runs out of order", askWindow(2, ""), func(out *graphhistory.PopulationActionRunsResult) { slices.Reverse(out.Runs) }),
		runs("a run that was never recorded", askWindow(2, ""), func(out *graphhistory.PopulationActionRunsResult) { out.Runs[0].Recorded = "" }),
		runs("more runs than were asked for", askWindow(2, ""), func(out *graphhistory.PopulationActionRunsResult) { out.Runs = slices.Repeat(out.Runs[:1], 3) }),
		runs("a cursor and no run", askWindow(2, ""), func(out *graphhistory.PopulationActionRunsResult) { out.Next, out.Runs = "a-cursor", nil }),
		runs("runs of populations that name another plugin than the connection's", askRunsOfPopulations(""), func(out *graphhistory.PopulationActionRunsResult) {
			out.Runs[0].PluginID = "another"
		}),
		runs("a run of populations that goes beyond the end of its window", askRunsOfPopulations("1700000009000000"), func(out *graphhistory.PopulationActionRunsResult) {
			out.Runs[0].Recorded = "1700000099999999"
		}),
		changes("changes of a resource outside the list", 10, func(f *fixture, out *graphhistory.ChangesResult) {
			out.Nodes = append(out.Nodes, graphhistory.NodeChange{
				Kind: graphhistory.ChangeAdded, At: out.Nodes[0].At, AtGap: "", Ref: graphhistory.Ref{Environment: f.env, Type: "secrets", Scope: namespaceDefault, Name: "token"}, Incarnation: "", Depth: 0,
			})
			out.Next = ""
		}),
		changes("a change with no instant", 2, func(_ *fixture, out *graphhistory.ChangesResult) { out.Nodes[0].At = "" }),
		changes("more changes than were asked for", 2, func(_ *fixture, out *graphhistory.ChangesResult) { out.Nodes = slices.Repeat(out.Nodes[:1], 3) }),
		changes("a cursor that is too long", 2, func(_ *fixture, out *graphhistory.ChangesResult) {
			out.Next = strings.Repeat("A", graphhistory.MaxCursorBytes+1)
		}),
	}
}
