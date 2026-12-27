package causes_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/causes"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/query"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	plugin      = "fixture"
	machineType = "fixture::v1::Machine"
	jobType     = "fixture::v1::Job"
	causeCheck  = plugin + "/machine.down"
	jobCheck    = plugin + "/job.stuck"
)

// pack is a check of machines that explains jobs, which it reaches by follow.
func pack(follow ...check.Hop) check.Pack {
	of := func(id, class, typ string) check.Check {
		return check.Check{
			ID: id, Version: "1.0.0", Title: id, Class: class, Category: check.CategoryReliability, Severity: severity.Error,
			Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: typ}, When: "true", Message: "it fires",
		}
	}
	down := of(causeCheck, "machine.down", machineType)
	down.Bind = map[string]check.Binding{"jobs": {Related: &check.Related{
		Follow: follow, Max: 0,
	}}}
	down.Explains = []check.Explain{{Class: "job.*", Via: "jobs", Reason: "it runs on the machine"}}
	return check.Pack{Schema: check.PackSchema, Checks: []check.Check{down, of(jobCheck, "job.stuck", jobType)}}
}

type library struct{ compiled *eval.Library }

func (l *library) Check(id string) (*eval.Check, bool) { return l.compiled.Check(id) }

func reference(typ, name, incarnation string) resourcev2.ResourceReference {
	out := resourcev2.ResourceReference{
		Address:     resourcev2.ResourceAddress{Provider: plugin, Authority: "a", Type: typ, Scope: nil, ID: name},
		Incarnation: nil,
	}
	if incarnation != "" {
		out.Incarnation = &incarnation
	}
	return out
}

func direct() check.Hop { return check.Hop{Rel: "runs_on", Dir: check.DirectionIn, Type: jobType} }

// graph answers which object each one reads to, per connection: the machine that a job runs on.
type graph struct {
	mu sync.Mutex
	// on is what each object reads to, by connection and the name of the object.
	on       map[string]resourcev2.ResourceReference
	calls    int
	running  int
	most     int
	answerAs string
	partial  bool
	// cutAfter has a read answer so many roots and then fail, once, and refusesOver a read of more fail.
	cutAfter, refusesOver int
	err                   error
	wait                  chan struct{}
	lastRequest           graphquery.LinkedRequest
	roots                 int
}

func (g *graph) Linked(ctx context.Context, request graphquery.LinkedRequest) (graphquery.Linked, error) {
	g.mu.Lock()
	g.calls, g.running, g.lastRequest, g.roots = g.calls+1, g.running+1, request, g.roots+len(request.Roots)
	g.most = max(g.most, g.running)
	wait, err := g.wait, g.err
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.running--
		g.mu.Unlock()
	}()
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
			return graphquery.Linked{}, ctx.Err()
		}
	}
	if err != nil {
		return graphquery.Linked{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	var out graphquery.Linked
	out.Coverage.Partial = g.partial
	if g.refusesOver > 0 && len(request.Roots) > g.refusesOver {
		return out, resourcev2.NewError("RESOURCE_LIMIT", "Graph result delivery limit reached.")
	}
	var cut error
	if g.cutAfter > 0 && len(request.Roots) > g.cutAfter {
		request.Roots, cut, g.cutAfter = request.Roots[:g.cutAfter], errors.New("broken"), 0
	}
	for _, root := range request.Roots {
		slot := graphquery.LinkedRoot{Found: true, Nodes: []graphquery.Node{}, Edges: nil, Count: graphquery.Count{N: 0, AtLeast: false}}
		if machine, ok := g.on[request.Target.Route.Connection+"/"+root.Address.ID]; ok {
			route := request.Target.Route
			if g.answerAs != "" {
				route.Connection = g.answerAs
			}
			slot.Nodes = append(slot.Nodes, graphquery.Node{
				Depth: 1,
				Resource: graphquery.Resource{
					PluginID: plugin, Subject: resourcev2.Subject{Route: route, Reference: &machine, Part: nil},
				},
			})
			slot.Count.N = 1
		}
		out.Roots = append(out.Roots, slot)
	}
	return out, cut
}

func (g *graph) asked() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

type host struct {
	store *checks.Store
	mu    sync.Mutex
	gone  map[string]bool
}

func (h *host) Connected(_, connection string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.gone[connection]
}

func (h *host) Findings(_, connection string, q checks.Query) checks.Snapshot {
	q.Connection = connection
	return h.store.Findings(q)
}

func (h *host) Coverage(string, string) resource.CheckConnectionCoverage {
	return resource.CheckConnectionCoverage{}
}

func (h *host) TypeNames(string, string, string) [3]string { return [3]string{} }

func (h *host) TypeNamed(string, string, string) string { return "" }

func (h *host) Suggestible(string, string, string, string) []string { return nil }

// rig is the linker between a store of findings, a graph and the list.
type rig struct {
	t      *testing.T
	host   *host
	graph  *graph
	list   *problems.Registry
	source *problemsource.Source
	linker *causes.Linker
}

func newRig(t *testing.T, follow ...check.Hop) *rig {
	t.Helper()
	compiled, issues := eval.Compile(plugin, pack(follow...))
	require.Empty(t, issues)
	r := &rig{
		t: t, list: problems.New(nil), graph: &graph{on: map[string]resourcev2.ResourceReference{}},
		host: &host{store: checks.NewStore(t.Context(), checks.SystemClock(), nil), gone: map[string]bool{}},
	}
	r.linker = causes.New(t.Context(), causes.Config{
		Host: r.host, Checks: &library{compiled}, Graph: r.graph, Links: r.list,
		Read: func(pluginID, connection string) { r.source.Changed(pluginID, connection) },
	})
	r.source = problemsource.New(problemsource.Config{
		Host: r.host, Registry: r.list, Checks: func() []checks.LoadedCheck { return nil },
		Damaged: func(string, string) bool { return false }, Background: func() bool { return true },
		Holding: r.linker.Holding,
	})
	t.Cleanup(func() {
		r.linker.Close()
		r.source.Close()
		r.list.Close()
	})
	return r
}

// told says to both that the findings of a connection are others, as the check host does.
func (r *rig) told(connection string) {
	r.source.Changed(plugin, connection)
	r.linker.Changed(plugin, connection)
}

// apply has a check fire on an object, or clear.
func (r *rig) apply(connection, id, typ, name, incarnation string, fires bool) {
	r.verdict(connection, id, typ, name, incarnation, name, fires)
	r.told(connection)
}

// verdict changes the findings and tells nobody yet.
func (r *rig) verdict(connection, id, typ, name, incarnation, message string, fires bool) {
	ref := reference(typ, name, incarnation)
	result := check.Result{
		Outcome: check.OutcomeClear,
	}
	if fires {
		result = check.Result{Outcome: check.OutcomeFire, Message: message}
		if id == causeCheck {
			result.Reasons = []string{"it runs on " + name}
		}
	}
	r.host.store.Apply([]checks.Verdict{{
		Subject: &checks.Subject{
			Connection: connection, Provider: plugin, Type: typ, Key: typ + "/" + name, Durable: true, Reference: ref,
		},
		Check:       checks.FindingCheck{Plugin: plugin, ID: id, Version: "1.0.0", Major: 1, Severity: severity.Error, Declared: ""},
		Evaluations: []eval.Evaluation{{Check: id, Part: nil, Result: result}},
	}})
}

func (r *rig) down(connection, machine string) {
	r.apply(connection, causeCheck, machineType, machine, "1", true)
}

// stuck has a job fire that runs on a machine.
func (r *rig) stuck(connection, job, machine string) {
	r.graph.mu.Lock()
	r.graph.on[connection+"/"+job] = reference(machineType, machine, "1")
	r.graph.mu.Unlock()
	r.apply(connection, jobCheck, jobType, job, "1", true)
}

// rows are the rows of the list: the message of each, and how many are under it.
func (r *rig) rows() []string {
	q, err := query.Parse("", time.Now(), time.UTC)
	require.NoError(r.t, err)
	q.Causes = true
	all := query.Access{Record: func(*problems.Record) bool { return true }, Source: func(problems.Source) bool { return true }}
	answer, err := query.Search(r.list.Snapshot(), all, q, "", 500)
	require.NoError(r.t, err)
	out := []string{}
	for i, row := range answer.Rows {
		text := row.Title
		if under := answer.Folds[i].Under; under > 0 {
			text += " +" + strconv.Itoa(under)
		}
		out = append(out, text)
	}
	slices.Sort(out)
	return out
}

func (r *rig) unread() map[string]int {
	return r.list.Snapshot().Unread(func(problems.Source) bool { return true })
}

func wait(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func bubble(t *testing.T, body func(t *testing.T, r *rig), follow ...check.Hop) {
	t.Helper()
	if len(follow) == 0 {
		follow = []check.Hop{direct()}
	}
	synctest.Test(t, func(t *testing.T) { body(t, newRig(t, follow...)) })
}

func TestProblemsAreLinkedUnderTheirCause(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		r.stuck("c1", "j2", "m1")
		wait(time.Second)
		assert.Equal(t, []string{"m1 +2"}, r.rows())
		assert.Empty(t, r.unread())
		assert.Equal(t, 1, r.graph.asked())
		assert.Equal(t, graphquery.LinksOff, r.graph.lastRequest.Links, "only what the objects declare is followed")
		links := problems.CausesOf(r.list.Snapshot(), func(*problems.Record) bool { return true })
		for _, record := range r.list.Snapshot().Records {
			if cause, ok := links.Of(record); ok {
				assert.Equal(t, "it runs on m1", cause.Reason)
			}
		}
	})
}

func TestNoGraphIsReadWithNoOpenCause(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.stuck("c1", "j1", "m1")
		wait(time.Minute)
		assert.Equal(t, []string{"j1"}, r.rows())
		assert.Zero(t, r.graph.asked())
	})
}

func TestAGraphThatFailsLeavesTheCauseAndSaysWhatWasNotRead(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.graph.err = errors.New("broken")
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		assert.Equal(t, []string{"j1", "m1"}, r.rows())
		assert.Equal(t, map[string]int{"not read": 1}, r.unread())

		// It is asked again, and what it then says is linked.
		r.graph.mu.Lock()
		r.graph.err = nil
		r.graph.mu.Unlock()
		wait(31 * time.Second)
		assert.Equal(t, []string{"m1 +1"}, r.rows())
		assert.Empty(t, r.unread())
	})
}

func TestOneReadThatFailsTakesNoLinkApart(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		require.Equal(t, []string{"m1 +1"}, r.rows())
		r.graph.mu.Lock()
		r.graph.err = errors.New("broken")
		r.graph.mu.Unlock()
		wait(5*time.Minute + 5*time.Second)
		require.Equal(t, 2, r.graph.asked())
		assert.Equal(t, []string{"m1 +1"}, r.rows())
		assert.Empty(t, r.unread())

		// A link that is not read again stands no longer: it may be of an object that has moved.
		wait(time.Minute)
		assert.Equal(t, []string{"j1", "m1"}, r.rows())
		assert.Equal(t, map[string]int{"not read": 1}, r.unread())
	})
}

// The linker's own look may come after a finding cleared and before the list was told.
func TestARecoveryThatTheListHearsLateKeepsItsGroup(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		r.stuck("c1", "j2", "m1")
		wait(time.Second)
		require.Equal(t, []string{"m1 +2"}, r.rows())
		r.verdict("c1", causeCheck, machineType, "m1", "1", "m1", false)
		wait(1050 * time.Millisecond)
		r.told("c1")
		wait(500 * time.Millisecond)
		assert.Equal(t, []string{"m1 +2"}, r.rows())
		wait(3 * time.Minute)
		assert.Equal(t, []string{"j1", "j2"}, r.rows())
	})
}

func TestAListThatHoldsAProblemBackIsBehind(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.graph.wait = make(chan struct{})
		r.down("c1", "m1")
		wait(time.Second)
		require.False(t, r.source.Behind(plugin, "c1"))
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		assert.True(t, r.source.Behind(plugin, "c1"))
		wait(2 * time.Second)
		assert.False(t, r.source.Behind(plugin, "c1"))
	})
}

func TestAProblemWhoseObjectKeepsChangingIsNotReadEverySecond(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		require.Equal(t, 1, r.graph.asked())
		for i := range 20 {
			r.verdict("c1", jobCheck, jobType, "j1", "1", "restart "+strconv.Itoa(i), true)
			r.told("c1")
			wait(time.Second)
		}
		assert.Equal(t, 1, r.graph.asked())
		// What changed is read once the answer is old enough.
		wait(15 * time.Second)
		assert.Equal(t, 2, r.graph.asked())
	})
}

func TestACauseThatIsMadeAgainIsReadAtOnce(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		// Another cause keeps the walk, and so what was read of it.
		r.down("c1", "m9")
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		require.Equal(t, []string{"m1 +1", "m9"}, r.rows())
		r.apply("c1", causeCheck, machineType, "m1", "1", false)
		wait(3 * time.Minute)
		r.graph.mu.Lock()
		r.graph.on["c1/j1"] = reference(machineType, "m1", "2")
		r.graph.mu.Unlock()
		r.apply("c1", causeCheck, machineType, "m1", "2", true)
		wait(time.Second)
		assert.Equal(t, []string{"m1 +1", "m9"}, r.rows())
	})
}

func TestAnAnswerThatMayMissObjectsSaysSo(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.graph.partial = true
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m2")
		wait(time.Second)
		assert.Equal(t, []string{"j1", "m1"}, r.rows())
		assert.Equal(t, map[string]int{"not observed": 1}, r.unread())
	})
}

func TestAnotherIncarnationOfTheSameNameIsNotLinked(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.apply("c1", causeCheck, machineType, "m1", "2", true)
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		assert.Equal(t, []string{"j1", "m1"}, r.rows())
	})
}

func TestTwoConnectionsNeverMix(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.down("c1", "m1")
		r.stuck("c2", "j1", "m1")
		wait(time.Second)
		assert.Equal(t, []string{"j1", "m1"}, r.rows())

		// Nor does a graph that names the machine through the other connection link it.
		r.graph.answerAs = "c2"
		r.stuck("c1", "j2", "m1")
		wait(3 * time.Second)
		assert.Equal(t, []string{"j1", "j2", "m1"}, r.rows())
	})
}

func TestNothingIsLinkedForAConnectionThatClosedWhileItWasRead(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		release := make(chan struct{})
		r.graph.wait = release
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		require.Equal(t, 1, r.graph.asked())
		r.host.mu.Lock()
		r.host.gone["c1"] = true
		r.host.mu.Unlock()
		close(release)
		r.told("c1")
		wait(time.Second)
		assert.Empty(t, r.rows())
		assert.Empty(t, problems.Arrange(r.list.Snapshot(), func(*problems.Record) bool { return true }, 0).Groups)
	})
}

func TestACauseThatRecoversWhileItIsReadLinksNothing(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		release := make(chan struct{})
		r.graph.wait = release
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		require.Equal(t, 1, r.graph.asked())
		r.apply("c1", causeCheck, machineType, "m1", "1", false)
		close(release)
		wait(time.Second)
		// The cause cools down in the list, with nothing under it.
		assert.Equal(t, []string{"j1", "m1"}, r.rows())
		wait(3 * time.Minute)
		assert.Equal(t, []string{"j1"}, r.rows())
		assert.Empty(t, r.unread())
	})
}

func TestANewProblemWaitsForItsCauseNoLongerThanTwoSeconds(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.graph.wait = make(chan struct{})
		r.down("c1", "m1")
		wait(time.Second)
		r.stuck("c1", "j1", "m1")
		wait(1900 * time.Millisecond)
		assert.Equal(t, []string{"m1"}, r.rows(), "held back while its relation is out")
		wait(300 * time.Millisecond)
		assert.Equal(t, []string{"j1", "m1"}, r.rows())
		wait(time.Minute)
		assert.Equal(t, map[string]int{"late": 1}, r.unread())
	})
}

func TestManyChangesDuringOneReadMakeOneRoundAfterIt(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		release := make(chan struct{})
		r.graph.wait = release
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		require.Equal(t, 1, r.graph.asked())
		for i := range 20 {
			r.stuck("c1", "more"+strconv.Itoa(i), "m1")
			wait(100 * time.Millisecond)
		}
		close(release)
		wait(time.Second)
		assert.Equal(t, []string{"m1 +21"}, r.rows())
		assert.Equal(t, 2, r.graph.asked())
		assert.Equal(t, 1, r.graph.most)
	})
}

func TestTwoThousandProblemsAreReadInOneWalk(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.down("c1", "m1")
		for i := range 2000 {
			r.stuck("c1", "j"+strconv.Itoa(i), "m1")
		}
		wait(time.Second)
		assert.Equal(t, []string{"m1 +2000"}, r.rows())
		assert.Equal(t, 1, r.graph.asked())
		assert.Equal(t, 2000, r.graph.roots)
		// Nothing of what has not changed is read again.
		wait(time.Minute)
		assert.Equal(t, 1, r.graph.asked())
	})
}

func TestAGraphThatHangsIsAskedOnceForARound(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.graph.wait = make(chan struct{})
		r.down("c1", "m1")
		for i := range 120 {
			r.stuck("c1", "j"+strconv.Itoa(i), "m1")
		}
		wait(20 * time.Second)
		assert.Equal(t, 1, r.graph.asked())
		assert.Equal(t, map[string]int{"late": 120}, r.unread())
	})
}

// A binding of two hops is walked back one at a time, and what several problems reach on the way is read once.
func TestACauseTwoStepsAwayIsReached(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		batch := reference("fixture::v1::Batch", "b1", "1")
		r.graph.on["c1/b1"] = reference(machineType, "m1", "1")
		r.down("c1", "m1")
		for _, job := range []string{"j1", "j2", "j3"} {
			r.graph.mu.Lock()
			r.graph.on["c1/"+job] = batch
			r.graph.mu.Unlock()
			r.apply("c1", jobCheck, jobType, job, "1", true)
		}
		wait(time.Second)
		assert.Equal(t, []string{"m1 +3"}, r.rows())
		assert.Equal(t, 2, r.graph.asked())
		assert.Equal(t, 4, r.graph.roots, "three jobs and their one batch")
	}, check.Hop{Rel: "runs_on", Dir: check.DirectionIn, Type: "fixture::v1::Batch"},
		check.Hop{Rel: "member_of", Dir: check.DirectionIn, Type: jobType})
}

func TestABindingThatCannotBeWalkedBackSaysSo(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		assert.Equal(t, []string{"j1", "m1"}, r.rows())
		assert.Equal(t, map[string]int{"cannot be read backwards": 1}, r.unread())
		assert.Zero(t, r.graph.asked())
	}, check.Hop{Rel: "runs_on", Dir: check.DirectionIn, Type: ""}, check.Hop{Rel: "member_of", Dir: check.DirectionIn, Type: jobType})
}

// A live read fails where what it walks changes under it, which a cluster in trouble does: it is read again soon.
func TestAReadThatTheClusterChangedUnderIsReadAgainSoon(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.graph.err = graphquery.ReadPopulationChanged.Wrap(errors.New("changed"))
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		require.Equal(t, []string{"j1", "m1"}, r.rows())
		r.graph.mu.Lock()
		r.graph.err = nil
		r.graph.mu.Unlock()
		wait(3 * time.Second)
		assert.Equal(t, []string{"m1 +1"}, r.rows())
	})
}

// A recorded round is many reads under one limit: what was read before one of them failed is kept.
func TestWhatWasReadBeforeAReadFailedIsLinked(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.graph.cutAfter = 1000
		r.down("c1", "m1")
		for i := range 2000 {
			r.stuck("c1", "j"+strconv.Itoa(i), "m1")
		}
		wait(time.Second)
		assert.Equal(t, map[string]int{"not read": 1000}, r.unread())
		assert.Contains(t, r.rows(), "m1 +1000")
		wait(31 * time.Second)
		assert.Equal(t, []string{"m1 +2000"}, r.rows())
		assert.Equal(t, 3000, r.graph.roots, "only what was not read is read again")
	})
}

func TestAReadThatPassesALimitIsHalved(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.graph.refusesOver = 600
		r.down("c1", "m1")
		for i := range 2000 {
			r.stuck("c1", "j"+strconv.Itoa(i), "m1")
		}
		wait(time.Second)
		assert.Equal(t, []string{"m1 +2000"}, r.rows())
		assert.Empty(t, r.unread())
	})
}

// The graph can lag behind: it still answers the machine that was there before.
func TestACauseThatTheGraphDoesNotYetKnowIsNotSaidToBeNone(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.down("c1", "m9")
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		r.apply("c1", causeCheck, machineType, "m1", "1", false)
		wait(3 * time.Minute)
		r.apply("c1", causeCheck, machineType, "m1", "2", true)
		wait(time.Second)
		assert.Equal(t, map[string]int{"changed while read": 1}, r.unread())
		r.graph.mu.Lock()
		r.graph.on["c1/j1"] = reference(machineType, "m1", "2")
		r.graph.mu.Unlock()
		wait(3 * time.Second)
		assert.Empty(t, r.unread())
		assert.Equal(t, []string{"m1 +1", "m9"}, r.rows())
	})
}

// Each read lists what it walks: objects that change all the time are read again together, not each when its own
// answer is old enough.
func TestChangingObjectsAreReadAgainTogether(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.down("c1", "m1")
		for i := range 30 {
			r.stuck("c1", "j"+strconv.Itoa(i), "m1")
			wait(time.Second)
		}
		before := r.graph.asked()
		for tick := range 120 {
			for i := range 30 {
				r.verdict("c1", jobCheck, jobType, "j"+strconv.Itoa(i), "1", "restart "+strconv.Itoa(tick), true)
			}
			r.told("c1")
			wait(time.Second)
		}
		assert.LessOrEqual(t, r.graph.asked()-before, 5)
	})
}

// A connection that is lost leaves its findings stale: what they were under stays.
func TestStaleFindingsKeepTheirLinksWhileNothingCanBeRead(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.down("c1", "m1")
		r.stuck("c1", "j1", "m1")
		wait(time.Second)
		require.Equal(t, []string{"m1 +1"}, r.rows())
		r.graph.mu.Lock()
		r.graph.err = errors.New("broken")
		r.graph.mu.Unlock()
		r.host.store.Apply([]checks.Verdict{{
			Subject: &checks.Subject{
				Connection: "c1", Provider: plugin, Type: jobType, Key: jobType + "/j1", Durable: true,
				Reference: reference(jobType, "j1", "1"),
			},
			Check:       checks.FindingCheck{Plugin: plugin, ID: jobCheck, Version: "1.0.0", Major: 1, Severity: severity.Error, Declared: ""},
			Evaluations: []eval.Evaluation{{Check: jobCheck, Part: nil, Result: check.Result{Outcome: check.OutcomeUnknown}}},
		}})
		r.told("c1")
		wait(20 * time.Minute)
		assert.Equal(t, []string{"m1 +1"}, r.rows())
	})
}

// since has a check fire on an object, saying when its fault began, or not where the time is zero.
func (r *rig) since(connection, id, typ, name string, began time.Time) {
	var evidence []check.EvidenceItem
	if !began.IsZero() {
		value, err := json.Marshal(began.UTC().Format(time.RFC3339Nano))
		require.NoError(r.t, err)
		evidence = []check.EvidenceItem{{Name: "since", Value: value}}
	}
	r.verdictWith(connection, id, typ, name, evidence)
}

func (r *rig) verdictWith(connection, id, typ, name string, evidence []check.EvidenceItem) {
	r.host.store.Apply([]checks.Verdict{{
		Subject: &checks.Subject{
			Connection: connection, Provider: plugin, Type: typ, Key: typ + "/" + name, Durable: true,
			Reference: reference(typ, name, "1"),
		},
		Check: checks.FindingCheck{Plugin: plugin, ID: id, Version: "1.0.0", Major: 1, Severity: severity.Error, Declared: ""},
		Evaluations: []eval.Evaluation{{Check: id, Part: nil, Result: check.Result{
			Outcome: check.OutcomeFire, Message: name, Evidence: evidence,
		}}},
	}})
	r.told(connection)
}

func (r *rig) runs(job string) {
	r.graph.mu.Lock()
	defer r.graph.mu.Unlock()
	r.graph.on["c1/"+job] = reference(machineType, "m1", "1")
}

// Nothing that was broken before its machine was lost is said to be so because of the machine.
func TestAFaultThatBeganBeforeItsCauseIsNotUnderIt(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		for _, job := range []string{"loop", "image", "probe", "after", "close"} {
			r.runs(job)
		}
		lost := time.Now().Add(6 * time.Minute)
		// Two that say no time and opened five minutes before the machine was lost.
		r.since("c1", jobCheck, jobType, "loop", time.Time{})
		r.since("c1", jobCheck, jobType, "image", time.Time{})
		wait(7 * time.Minute)
		r.since("c1", causeCheck, machineType, "m1", lost)
		// A loop says when it last stopped, which moves with every stop: its finding opened long before.
		r.since("c1", jobCheck, jobType, "loop", lost.Add(30*time.Second))
		// One whose finding opens after the machine's, of a probe that failed long before.
		r.since("c1", jobCheck, jobType, "probe", lost.Add(-7*time.Minute))
		r.since("c1", jobCheck, jobType, "after", lost.Add(40*time.Second))
		// Within the minute of grace for clocks and order.
		r.since("c1", jobCheck, jobType, "close", lost.Add(-50*time.Second))
		wait(3 * time.Second)
		assert.Equal(t, []string{"image", "loop", "m1 +2", "probe"}, r.rows())
		assert.Empty(t, r.unread())
	})
}

// A cause is often said minutes after its fault began: where no time is said, the order of the findings says nothing.
func TestWithNoTimeSaidAProblemThatOpenedFirstIsStillLinked(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.runs("j1")
		r.since("c1", jobCheck, jobType, "j1", time.Time{})
		wait(15 * time.Minute)
		r.since("c1", causeCheck, machineType, "m1", time.Time{})
		wait(3 * time.Second)
		assert.Equal(t, []string{"m1 +1"}, r.rows())
	})
}

// Some limits count all that a walk lists, and no smaller read passes them.
func TestAReadThatNoHalvingHelpsIsNotHalvedForEver(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.graph.err = resourcev2.NewError("RESOURCE_LIMIT", "Graph population limit reached.")
		r.down("c1", "m1")
		for i := range 2000 {
			r.stuck("c1", "j"+strconv.Itoa(i), "m1")
		}
		wait(time.Second)
		assert.LessOrEqual(t, r.graph.asked(), 17)
		assert.Equal(t, map[string]int{"not read": 2000}, r.unread())
	})
}

// A cause that says no time is often found long after its fault began.
func TestWithNoTimeSaidOfTheCauseAProblemThatSaysAnEarlierOneIsStillLinked(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.runs("j1")
		r.since("c1", causeCheck, machineType, "m1", time.Time{})
		r.since("c1", jobCheck, jobType, "j1", time.Now().Add(-time.Hour))
		wait(3 * time.Second)
		assert.Equal(t, []string{"m1 +1"}, r.rows())
	})
}

func TestATimeThatIsNoneIsNotSaid(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.runs("j1")
		r.since("c1", causeCheck, machineType, "m1", time.Now())
		r.verdictWith("c1", jobCheck, jobType, "j1", []check.EvidenceItem{{Name: "since", Value: json.RawMessage("null")}})
		wait(3 * time.Second)
		assert.Equal(t, []string{"m1 +1"}, r.rows())
	})
}

// A thing that is lost twice over says when it last changed: it was the cause from when it was found.
func TestACauseWhoseTimeMovesLaterKeepsWhatIsUnderIt(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.runs("j1")
		r.since("c1", causeCheck, machineType, "m1", time.Now())
		r.since("c1", jobCheck, jobType, "j1", time.Now())
		wait(3 * time.Second)
		require.Equal(t, []string{"m1 +1"}, r.rows())
		wait(5 * time.Minute)
		r.since("c1", causeCheck, machineType, "m1", time.Now())
		wait(3 * time.Second)
		assert.Equal(t, []string{"m1 +1"}, r.rows())
	})
}

// Answers that only grow old are read together too.
func TestOldAnswersAreReadAgainTogether(t *testing.T) {
	bubble(t, func(t *testing.T, r *rig) {
		r.down("c1", "m1")
		for i := range 30 {
			r.stuck("c1", "j"+strconv.Itoa(i), "m1")
			wait(time.Second)
		}
		before := r.graph.asked()
		wait(11 * time.Minute)
		assert.LessOrEqual(t, r.graph.asked()-before, 6)
		assert.Equal(t, []string{"m1 +30"}, r.rows())
	})
}
