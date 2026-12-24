package resource

import (
	"encoding/json"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func newBadgeRig(t *testing.T) (*graphArmRig, *graphReader) {
	t.Helper()
	host := newHostWindowRealm()
	rig := newGraphArmRigSetup(t, &host, nil)
	checkHost, _ := newTestCheckHost(t, rig.ingest.ctrl, rig.ingest.FindingsChanged)
	loadIngestCheck(t, checkHost.Engine(), "p1", "p1", "pods")
	rig.queries.checks = checkHost
	checkHost.connectionReady("p1", "busy", rig.ingest.ctrl.plugins["p1"])
	checkHost.connectionReady("p1", "quiet", rig.ingest.ctrl.plugins["p1"])
	synctest.Wait()
	checkHost.engine.Flush()
	rig.settle()
	return rig, rig.hostReader(host)
}

func requireGraphFindings(t *testing.T, raw []byte, expected *graphquery.FindingBadge) {
	t.Helper()
	var result graphquery.Neighbourhood
	require.NoError(t, json.Unmarshal(raw, &result))
	require.NotEmpty(t, result.Nodes)
	require.Equal(t, expected, result.Nodes[0].Findings)
	for i := 1; i < len(result.Nodes); i++ {
		require.Nil(t, result.Nodes[i].Findings)
	}
	if expected == nil {
		require.NotContains(t, string(raw), `"findings"`)
	}
	require.NotContains(t, string(raw), "p1/phase")
	require.NotContains(t, string(raw), "Running resource")
	require.NotContains(t, string(raw), "Resource is running")
}

func TestGraphFindingsRequireLiveHostWindowOnBothReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own := newBadgeRig(t)
		other := rig.reader(12)
		want := &graphquery.FindingBadge{Count: 1, Severity: "warning"}
		req := graphquery.NeighbourhoodRequest{Target: rig.podTarget("busy"), Up: 1, Down: 1}
		for _, tc := range []struct {
			reader *graphReader
			at     graphquery.Instant
			badge  *graphquery.FindingBadge
		}{
			{own, "", want},
			{other, "", nil},
			{own, graphquery.Instant(rig.history.Clock()), nil},
		} {
			req.At = tc.at
			result, err := rig.queries.Neighbourhood(tc.reader.ctx, req)
			require.NoError(t, err)
			raw, err := json.Marshal(result)
			require.NoError(t, err)
			requireGraphFindings(t, raw, tc.badge)
			opened := rig.open(tc.reader, rig.podNeighbourhood("busy", "", string(tc.at)))
			requireGraphFindings(t, []byte(viewAnswerOf(t, firstTold(tc.reader, opened))), tc.badge)
		}

		// Holding the same principal does not replace the transport's stamp.
		req.At = ""
		unstamped, err := rig.queries.Neighbourhood(own.scope.Context(t.Context()), req)
		require.NoError(t, err)
		require.NotEmpty(t, unstamped.Nodes)
		require.Nil(t, unstamped.Nodes[0].Findings)

		// A window allowed the full read may also be served a deliberately trimmed answer.
		read := neighbourhoodRead{request: req}
		admitted, err := rig.queries.admitTarget(own.ctx, graphquery.OperationNeighbourhood, req.Target, requireWindow)
		require.NoError(t, err)
		answer, err := read.read(admitted, rig.queries, own.scope.Principal(), graphquery.DetailTrimmed)
		require.NoError(t, err)
		raw, err := json.Marshal(answer.value)
		require.NoError(t, err)
		requireGraphFindings(t, raw, nil)

		binding, err := viewdata.Decode([]byte(rig.podNeighbourhood("busy", "", "")))
		require.NoError(t, err)
		for _, scope := range []*invocation.Scope{
			invocation.ForPluginUI("p1", own.scope.Principal()), invocation.ForPlugin("p1"),
			invocation.ForAgent("session"), invocation.NewScope(invocation.KindHost),
		} {
			ctx := scope.Context(t.Context())
			result, queryErr := rig.queries.Neighbourhood(ctx, req)
			require.Error(t, queryErr, scope.Principal().Kind())
			require.Empty(t, result.Nodes)
			_, openErr := rig.arm.Open(ctx, binding, viewdata.Reader{})
			require.Error(t, openErr, scope.Principal().Kind())
		}
	})
}

func TestGraphFindingsNeverJoinAnIneligibleOrDifferentSubject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own := newBadgeRig(t)
		req := graphquery.NeighbourhoodRequest{Target: rig.podTarget("busy")}
		result, err := rig.queries.Neighbourhood(own.ctx, req)
		require.NoError(t, err)
		require.NotEmpty(t, result.Nodes)
		base := result.Nodes[0]
		require.NotNil(t, base.Findings)
		base.Findings = nil
		ctx := rig.admitted(own)
		project := func(node graphquery.Node, coverage graphquery.Coverage) *graphquery.FindingBadge {
			answer := graphquery.Neighbourhood{Nodes: []graphquery.Node{node}}
			answer.Coverage = coverage
			rig.queries.projectFindings(ctx, &answer, nil)
			return answer.Nodes[0].Findings
		}
		require.NotNil(t, project(base, result.Coverage))
		for name, change := range map[string]func(*graphquery.Node){
			"restricted stub": func(n *graphquery.Node) { n.Stub = &graphquery.Stub{} },
			"unresolved":      func(n *graphquery.Node) { n.Unresolved = true },
			"historical":      func(n *graphquery.Node) { n.State = graphquery.NodeHistorical },
			"removed":         func(n *graphquery.Node) { n.State = graphquery.NodeRemoved },
			"unknown":         func(n *graphquery.Node) { n.State = "" },
			"sealed":          func(n *graphquery.Node) { n.Resource.Handle = "handle" },
			"plugin":          func(n *graphquery.Node) { n.Resource.PluginID = "other" },
			"route":           func(n *graphquery.Node) { n.Resource.Route.Connection = "quiet" },
			"key":             func(n *graphquery.Node) { n.Resource.AddressKey = "different" },
			"no reference":    func(n *graphquery.Node) { n.Resource.Reference = nil },
			"provider":        func(n *graphquery.Node) { n.Resource.Reference.Address.Provider = "other" },
			"authority":       func(n *graphquery.Node) { n.Resource.Reference.Address.Authority = "other" },
			"address":         func(n *graphquery.Node) { n.Resource.Reference.Address.ID = "other" },
			"incarnation":     func(n *graphquery.Node) { n.Resource.Reference.Incarnation = new("replacement") },
		} {
			node, ref := base, *base.Resource.Reference
			node.Resource.Reference = &ref
			change(&node)
			require.Nil(t, project(node, result.Coverage), name)
		}
		for _, gap := range []graphquery.Coverage{
			{Partial: true}, {BeforeHistoryStart: true}, {UnobservedTotal: 1},
			{Unobserved: []graphquery.Population{{Connection: "busy", Type: "pods"}}},
			{Skipped: []graphquery.Skipped{{Plugin: "p1", Connection: "busy", Reason: graphquery.SkipNotPermitted}}},
		} {
			require.Nil(t, project(base, gap))
		}

		rig.replacePod("busy", rig.busy, "pod-busy", "uid-busy-2")
		rig.settle()
		rig.queries.checks.engine.Flush()
		require.Nil(t, project(base, result.Coverage), "the old incarnation no longer owns the address")
		req.Target = rig.podTarget("busy")
		latest, err := rig.queries.Neighbourhood(own.ctx, req)
		require.NoError(t, err)
		require.NotEmpty(t, latest.Nodes)
		require.NotNil(t, latest.Nodes[0].Findings)
		require.NoError(t, rig.queries.checks.store.SetOff("p1", "busy", true))
		latest.Nodes[0].Findings = nil
		require.Nil(t, project(latest.Nodes[0], latest.Coverage), "checks turned off withdraw even a just-confirmed finding")
	})
}

func TestGraphFindingsAloneChangeTheLiveAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own := newBadgeRig(t)
		other := rig.reader(12)
		binding := rig.podNeighbourhood("busy", "", "")
		opened, trimmed := rig.open(own, binding), rig.open(other, binding)
		first := firstTold(own, opened)
		requireGraphFindings(t, []byte(viewAnswerOf(t, first)), &graphquery.FindingBadge{Count: 1, Severity: "warning"})
		requireGraphFindings(t, []byte(viewAnswerOf(t, firstTold(other, trimmed))), nil)

		// No graph commit, no refresh call: withdrawing the pack must wake the right watch,
		// and the changed badge alone must distinguish the next answer from the first.
		require.Empty(t, rig.queries.checks.engine.LoadPacks("p1", nil))
		rig.queries.checks.engine.Flush()
		rig.settle()
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindAnswer}, kindsOf(own.window.told(opened.ViewID)))
		last := lastTold(own, opened)
		require.Equal(t, first.ViewGeneration, last.ViewGeneration)
		requireGraphFindings(t, []byte(viewAnswerOf(t, last)), nil)
		require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(other.window.told(trimmed.ViewID)))
	})
}

// The Graph page reads the neighbourhood of its centre directly and follows the changes around it with a feed of the root, which reads trimmed runs. A change of the findings
// alone is no change of the history, and the feed hears it as a reset of its own: only the person's own window is told, and no other window's feed is.
func TestGraphFindingsReachAFeedOfTheRootOfAWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own := newBadgeRig(t)
		other := rig.reader(12)
		feed := graphBindingText("changes", map[string]any{"target": rig.podTarget("busy"), "up": 1, "down": 1})
		opened, trimmed := rig.open(own, feed), rig.open(other, feed)
		first := firstTold(own, opened)
		require.NotEmpty(t, rig.upstreamOf(own).token(), "the feed follows its root")

		require.Empty(t, rig.queries.checks.engine.LoadPacks("p1", nil))
		rig.queries.checks.engine.Flush()
		rig.settle()
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindReset, viewdata.KindAnswer}, kindsOf(own.window.told(opened.ViewID)))
		require.NotEqual(t, first.ViewGeneration, lastTold(own, opened).ViewGeneration, "the reader is told to read what it follows again")
		require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(other.window.told(trimmed.ViewID)))
	})
}

// A fact that the history does not version can change what a check sees and not what it says: the subject is judged again, and the finding that holds is confirmed with no change to
// tell. A badge that was read while the new version was not yet judged says there is none, and nothing would ever say otherwise, so the route is told that findings changed.
func TestGraphFindingsAreToldAgainWhenABadgedSubjectIsJudgedAgainAndStillFires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own := newBadgeRig(t)
		engine := rig.queries.checks.engine
		still := check.Check{
			ID: "p1/phase", Version: "1.0.0", Title: "Not failed", Category: check.CategoryReliability, Severity: severity.Warning, Maturity: check.MaturityStable,
			Target: check.Target{Provider: "p1", Type: "pods"}, When: `self.facts.phase != "Failed"`, Message: "Resource has not failed",
		}
		require.Empty(t, engine.LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{still}}}))
		engine.Flush()
		rig.settle()
		opened := rig.open(own, graphBindingText("changes", map[string]any{"target": rig.podTarget("busy"), "up": 1, "down": 1}))
		require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(own.window.told(opened.ViewID)))
		connection := checkConnectionOf(ingestConnectionKey{pluginID: "p1", connection: "busy"}, "p1")
		found := engine.Findings(checks.Query{Connection: connection.ID})
		require.Equal(t, 1, found.Len())
		key := found.At(0).Key
		original, ok := rig.queries.checks.feed.lookup(connection, "pods", key)
		require.True(t, ok)

		// The phase is no fact that the history keeps: it records nothing, the pod is judged again, and the finding holds.
		pending := ingestObservationFacts(rig.sessions["busy/pods"], "pod-busy", "uid-busy", ingestNodeName("node-1"), map[string]string{"revision": "0"},
			map[string]resourcev2.FactValue{"phase": resourcev2.StringFact("Pending")})
		sourceSend(rig.sessions["busy/pods"].stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
			Kind: resourcev2.SourceChangeUpsert, Observation: &pending,
		}}}})
		synctest.Wait()
		engine.Flush()
		rig.settle()
		moved, ok := rig.queries.checks.feed.lookup(connection, "pods", key)
		require.True(t, ok)
		require.Greater(t, moved.Version, original.Version, "the pod was judged again")
		require.Equal(t, 1, engine.Findings(checks.Query{Connection: connection.ID}).Len())
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindReset, viewdata.KindAnswer}, kindsOf(own.window.told(opened.ViewID)))
	})
}

func TestGraphFindingsAreNotHeldByAnUnwatchedView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own := newBadgeRig(t)
		rig.refuseOperation(graphquery.OperationWatch, true)
		opened := rig.open(own, rig.podNeighbourhood("busy", "", ""))
		first := firstTold(own, opened)
		require.Equal(t, viewdata.FreshnessStale, first.State.Freshness)
		requireGraphFindings(t, []byte(viewAnswerOf(t, first)), nil)

		rig.refuseOperation(graphquery.OperationWatch, false)
		require.NoError(t, rig.arm.Refresh(own.ctx, opened.ViewID))
		synctest.Wait()
		last := lastTold(own, opened)
		require.Equal(t, viewdata.FreshnessLive, last.State.Freshness)
		requireGraphFindings(t, []byte(viewAnswerOf(t, last)), &graphquery.FindingBadge{Count: 1, Severity: "warning"})
	})
}

func TestGraphFindingsRecheckReadPermissionAtHandoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own := newBadgeRig(t)
		gate := &graphBudgetGate{Delivery: rig.delivery, entered: make(chan struct{}), resume: make(chan struct{})}
		rig.arm.delivery = gate
		opened, err := rig.openOnly(own, rig.podNeighbourhood("busy", "", ""))
		require.NoError(t, err)
		synctest.Wait()
		require.Contains(t, string(rig.upstreamOf(own).picture().answer), `"findings"`)
		require.NoError(t, rig.arm.Sync(own.ctx, opened.ViewID))
		<-gate.entered
		rig.refuseOperation(graphquery.OperationNeighbourhood, true)
		close(gate.resume)
		synctest.Wait()
		told := own.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindStatus}, kindsOf(told))
		require.Equal(t, viewdata.PhaseDenied, told[0].State.Phase)
		require.Nil(t, told[0].Graph)
	})
}

func TestGraphFindingsRedeliveryRejectsLostObservationWithoutRetiringTheReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own := newBadgeRig(t)
		opened := rig.open(own, rig.podNeighbourhood("busy", "", ""))
		first := firstTold(own, opened)
		requireGraphFindings(t, []byte(viewAnswerOf(t, first)), &graphquery.FindingBadge{Count: 1, Severity: "warning"})
		cached := rig.upstreamOf(own).picture().admission
		connection := checkConnectionOf(ingestConnectionKey{pluginID: "p1", connection: "busy"}, "p1")
		rig.queries.checks.feed.claim(connection, "pods", nil).reset()
		require.False(t, cached.AdmitDelivery(own.owner), "a queued answer may not retain a count from the previous listing")
		synctest.Wait()
		last := lastTold(own, opened)
		require.NotEqual(t, first.ViewGeneration, last.ViewGeneration)
		requireGraphFindings(t, []byte(viewAnswerOf(t, last)), nil)
		require.NoError(t, rig.arm.Sync(own.ctx, opened.ViewID))
		synctest.Wait()
		requireGraphFindings(t, []byte(viewAnswerOf(t, lastTold(own, opened))), nil)
	})
}
