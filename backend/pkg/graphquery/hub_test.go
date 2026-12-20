package graphquery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// updateGoldenEnv names the environment variable that rewrites the golden files from what the hub answers: GRAPHQUERY_UPDATE_GOLDEN=1 go test ./backend/pkg/graphquery/.
// Read the difference before it is committed: the files are what a window is sent, and the runtime holds its hand-written types to them.
const updateGoldenEnv = "GRAPHQUERY_UPDATE_GOLDEN"

func codeOf(err error) string { return apperror.ForResource(err, "").Code }

// calls is every read the hub makes of a connection or one pod of the fixture, so that a property of every read is one loop.
func calls(f *fixture) map[string]func() error { return callsAs(f.ctx, f, f.principal) }

// callsAs is every read of the hub made for a principal, in the context of a call.
func callsAs(ctx context.Context, f *fixture, p invocation.Principal) map[string]func() error {
	return map[string]func() error{
		"info": func() error {
			_, err := f.hub.Info(ctx, p, InfoRequest{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}})
			return err
		},
		"history": func() error { _, err := f.hub.History(ctx, p, HistoryRequest{Target: f.pod("web-0")}); return err },
		"actionRuns": func() error {
			_, err := f.hub.ActionRuns(ctx, p, ActionRunsRequest{Target: f.pod("web-0")}, DetailFull)
			return err
		},
		"neighbourhood": func() error {
			_, err := f.hub.Neighbourhood(ctx, p, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1})
			return err
		},
		"find": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Type: "pods"})
			return err
		},
		"changes": func() error { _, err := f.hub.Changes(ctx, p, ChangesRequest{Target: f.pod("web-0")}); return err },
		"path": func() error {
			_, err := f.hub.Path(ctx, p, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny})
			return err
		},
		"explain": func() error {
			_, err := f.hub.Explain(ctx, p, ExplainRequest{From: f.pod("web-0"), To: f.pod("web-1")})
			return err
		},
		"diff": func() error {
			_, err := f.hub.Diff(ctx, p, DiffRequest{Target: f.pod("web-0"), From: Instant(f.began)})
			return err
		},
		"findFiltered": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Labels: map[string]string{"rev": "1"}})
			return err
		},
		"changesOfPopulations": func() error {
			_, err := f.hub.Changes(ctx, p, ChangesRequest{Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "c1", Types: nil}}})
			return err
		},
		"actionRunsOfPopulations": func() error {
			_, err := f.hub.ActionRuns(ctx, p, ActionRunsRequest{Target: f.connection()}, DetailFull)
			return err
		},
		"coverage": func() error { _, err := f.hub.Coverage(ctx, p, CoverageRequest{Target: f.connection()}); return err },
		"statement": func() error {
			_, err := f.hub.Statement(ctx, p, StatementRequest{Target: f.connection(), Text: "MATCH (p:pods) RETURN p.name"})
			return err
		},
		"catalog": func() error { _, err := f.hub.Catalog(ctx, p, CatalogRequest{Target: f.connection()}); return err },
		"linked": func() error {
			_, err := f.hub.Linked(ctx, p, LinkedRequest{Target: f.connection(), Roots: f.linkedRoots(), Types: []string{"nodes", "pods"}})
			return err
		},
		"dependents": func() error { _, err := f.hub.Dependents(ctx, p, DependentsRequest{Target: f.node()}); return err },
		"findCounts": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Count: &FindCount{Types: []string{"pods"}}})
			return err
		},
		"linkedResource": func() error {
			_, err := f.hub.Linked(ctx, p, LinkedRequest{Target: f.pod("web-0"), Types: []string{"nodes", "replicasets"}})
			return err
		},
		"neighbourhoodCounts": func() error {
			_, err := f.hub.Neighbourhood(ctx, p, NeighbourhoodRequest{Target: f.pod("web-0"), Down: 1, Attributes: []string{"ready"}, Counts: true})
			return err
		},
		"historyCount": func() error {
			_, err := f.hub.History(ctx, p, HistoryRequest{Target: f.pod("web-0"), Count: true})
			return err
		},
	}
}

func TestEveryReadComputesTheReachBeforeItAsksTheHistory(t *testing.T) {
	builders := map[string]func(*testing.T, bool) *fixture{"a window": newFixture}
	maps.Copy(builders, pluginFixtures())
	for caller, build := range builders {
		for name := range calls(build(t, false)) {
			t.Run(caller+"/"+name, func(t *testing.T) {
				f := build(t, false)
				f.reachErr = resourcev2.NewError("UNAVAILABLE", "The connection is not connected.")

				err := calls(f)[name]()

				reaches := 1
				switch {
				case name == "info":
					require.NoError(t, err, "Info answers for a connection that reaches nothing")
				case caller != "a window" && (name == "linked" || name == "linkedResource" || name == "dependents"):
					assert.Equal(t, "FORBIDDEN", codeOf(err), "a kind of caller that reads no list of links and no dependents is refused before its reach is read")
					assert.Zero(t, f.reader.callCount())
					reaches = 0
				case name == "statement" && refusesStatements(f.principal):
					assert.Equal(t, "FORBIDDEN", codeOf(err), "a kind of caller that runs no statement is refused before its reach is read")
					reaches = 0
				default:
					assert.Equal(t, "UNAVAILABLE", codeOf(err))
				}
				assert.Zero(t, f.reader.readCount(), "the history is asked nothing of a caller that reaches nothing")
				assert.Equal(t, reaches, f.reaches)
			})
		}
	}
}

func TestEveryReadRefusesWhatTheHistoryCannotServeBeforeItReaches(t *testing.T) {
	for _, off := range []string{"history off", "connection off"} {
		for name, call := range calls(newFixture(t, false)) {
			t.Run(off+"/"+name, func(t *testing.T) {
				f := newFixture(t, false)
				f.gate.set(func(g *scriptedGate) { g.off, g.disabled = off == "history off", off == "connection off" })
				call = calls(f)[name]

				err := call()

				if name == "info" {
					require.NoError(t, err)
				} else {
					assert.Equal(t, "UNAVAILABLE", codeOf(err))
				}
				assert.Zero(t, f.reader.readCount())
				assert.Equal(t, 1, f.reaches, "what the caller may read is decided first: a caller that may not read it is refused before it is told that the history is off")
			})
		}
	}
}

func TestInfoSaysWhyTheHistoryCannotBeRead(t *testing.T) {
	f := newFixture(t, false)
	f.gate.set(func(g *scriptedGate) { g.off = true })

	info, err := f.hub.Info(f.ctx, f.principal, InfoRequest{})

	require.NoError(t, err)
	assert.Equal(t, unavailableInfo(ReasonOff), info)
	assert.Empty(t, f.reader.readCount())

	f.gate.set(func(g *scriptedGate) { g.off = false })
	info, err = f.hub.Info(f.ctx, f.principal, InfoRequest{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}})
	require.NoError(t, err)
	assert.True(t, info.Available)
	assert.Equal(t, 2, info.NeighbourhoodDepth)
	assert.NotEmpty(t, info.HistoryStart, "a connection that reaches the history is told when it starts")
}

func TestARequestThatBreaksABoundNeverReachesTheHistory(t *testing.T) {
	f := newFixture(t, false)
	p, ctx := f.principal, f.ctx
	for name, call := range map[string]func() error{
		"a plugin without a connection": func() error {
			_, err := f.hub.Neighbourhood(ctx, p, NeighbourhoodRequest{Target: Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: ""}, Reference: f.pod("web-0").Reference}})
			return err
		},
		"a depth over the limit": func() error {
			_, err := f.hub.Neighbourhood(ctx, p, NeighbourhoodRequest{Target: f.pod("web-0"), Up: MaxNeighbourhoodDepth + 1})
			return err
		},
		"a page over the limit": func() error {
			_, err := f.hub.History(ctx, p, HistoryRequest{Target: f.pod("web-0"), Limit: MaxHistoryVersions + 1})
			return err
		},
		"a window that ends before it starts": func() error {
			_, err := f.hub.Changes(ctx, p, ChangesRequest{Target: f.pod("web-0"), From: "20", To: "10"})
			return err
		},
		"an instant that is not canonical": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Type: "pods", At: "0123"})
			return err
		},
		"a statement over the limit": func() error {
			_, err := f.hub.Statement(ctx, p, StatementRequest{Target: f.connection(), Text: strings.Repeat("x", MaxStatementBytes+1)})
			return err
		},
		"action runs without an incarnation": func() error {
			target := f.pod("web-0")
			target.Reference.Incarnation = nil
			_, err := f.hub.ActionRuns(ctx, p, ActionRunsRequest{Target: target}, DetailFull)
			return err
		},
		"a linked read of no resources": func() error {
			_, err := f.hub.Linked(ctx, p, LinkedRequest{Target: f.connection(), Types: []string{"pods"}})
			return err
		},
		"a linked read of more resources than it may": func() error {
			_, err := f.hub.Linked(ctx, p, LinkedRequest{Target: f.connection(), Roots: slices.Repeat(f.linkedRoots(), MaxLinkedRoots), Types: []string{"pods"}})
			return err
		},
		"a linked read of no far types": func() error {
			_, err := f.hub.Linked(ctx, p, LinkedRequest{Target: f.connection(), Roots: f.linkedRoots()})
			return err
		},
		"a linked read that lists more for each root than it may": func() error {
			_, err := f.hub.Linked(ctx, p, LinkedRequest{Target: f.connection(), Roots: f.linkedRoots(), Types: []string{"pods"}, PerRoot: MaxLinkedPerRoot + 1})
			return err
		},
		"a read of more facts than it may name": func() error {
			_, err := f.hub.Neighbourhood(ctx, p, NeighbourhoodRequest{Target: f.pod("web-0"), Attributes: slices.Repeat([]string{"ready"}, MaxAttributeNames+1)})
			return err
		},
		"a fact that is not a name": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Type: "pods", Attributes: []string{"Ready"}})
			return err
		},
		"counts by a fact that were not asked for": func() error {
			_, err := f.hub.Neighbourhood(ctx, p, NeighbourhoodRequest{Target: f.pod("web-0"), CountBy: "ready"})
			return err
		},
		"a count of versions that takes a page": func() error {
			_, err := f.hub.History(ctx, p, HistoryRequest{Target: f.pod("web-0"), Count: true, Limit: 10})
			return err
		},
		"a find that counts and lists": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Type: "pods", Count: &FindCount{Types: []string{"pods"}}})
			return err
		},
		"a find that counts no types": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Count: &FindCount{}})
			return err
		},
		"dependents deeper than they are counted": func() error {
			_, err := f.hub.Dependents(ctx, p, DependentsRequest{Target: f.node(), Depth: MaxDependentsDepth + 1})
			return err
		},
		"coverage of units and a type": func() error {
			_, err := f.hub.Coverage(ctx, p, CoverageRequest{Target: f.connection(), Type: "pods", Units: []Unit{{Type: "pods"}}})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, "INVALID_REQUEST", codeOf(call()))
		})
	}
	assert.Zero(t, f.reader.readCount())
	assert.Zero(t, f.reaches)
}

func TestAResourceOutsideTheAllowListIsAnsweredAsOneThatWasNeverRecorded(t *testing.T) {
	f := newFixture(t, true)
	secret := f.pod("token")
	secret.Reference.Address.Type = "secrets"

	_, err := f.hub.History(f.ctx, f.principal, HistoryRequest{Target: secret})

	assert.Equal(t, "NOT_FOUND", codeOf(err))
	assert.Zero(t, f.reader.readCount(), "the history is not asked about a resource the caller may not read")
}

// newPluginFixture is newFixture for the backend of the plugin that serves the connection of the fixture, or for the UI of that plugin in a window: the hub reads for it through the same
// populations and the same history, and every read is made as a call of that principal. What each of them is told of a resource carries a handle.
func newPluginFixture(t *testing.T, withOutside bool, ui bool) *fixture {
	t.Helper()
	f := newFixture(t, withOutside)
	scope := invocation.ForPlugin("kubernetes")
	if ui {
		scope = invocation.ForPluginUI("kubernetes", invocation.ForWindow(nil, "", nil).Principal())
	}
	f.principal = scope.Principal()
	admitAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	var err error
	f.ctx, err = invocation.NewBoundary(admitAll).Admit(scope.Context(context.Background()), OperationActionRuns, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(t, err)
	f.hub, _ = New(Config{Reader: f.reader, Policy: access.New(f), Admit: f.admit, WholePopulation: f.wholePopulation, Gate: f.gate, Depth: func() int { return 2 }, Report: f.reporter})
	return f
}

// pluginFixtures builds the fixtures of the callers that are told handles: the backend of the plugin that serves the connection of the fixture, and the UI of that plugin in a window.
func pluginFixtures() map[string]func(*testing.T, bool) *fixture {
	return map[string]func(*testing.T, bool) *fixture{
		"the backend of the plugin": func(t *testing.T, withOutside bool) *fixture { return newPluginFixture(t, withOutside, false) },
		"the UI of the plugin":      func(t *testing.T, withOutside bool) *fixture { return newPluginFixture(t, withOutside, true) },
	}
}

func TestOperationKindsBeforeGraphReach(t *testing.T) {
	window := invocation.ForWindow(nil, "", nil)
	for name, scope := range map[string]*invocation.Scope{
		"host":       invocation.NewScope(invocation.KindHost),
		"window":     window,
		"plugin":     invocation.ForPlugin("kubernetes"),
		"plugin UI":  invocation.ForPluginUI("kubernetes", window.Principal()),
		"automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "kubernetes", "c1")),
		"agent":      invocation.ForAgent("session-1"),
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentFixture(t, false)
			everyRead := name == "host" || name == "window"
			// An agent reads the resources its roots are linked to, through the one tool that declares the operation, and counts no dependents. A plugin and an automation have neither read.
			readsLinked := everyRead || name == "agent"
			refused := func(err error, reaches, reads int) {
				t.Helper()
				require.Error(t, err)
				assert.Equal(t, "FORBIDDEN", codeOf(err))
				assert.Equal(t, resourcev2.NewError("FORBIDDEN", "Graph history is not read by this kind of caller.").Error(), err.Error())
				assert.Equal(t, reaches, f.reaches, "a refused kind costs the host nothing")
				assert.Equal(t, reads, f.reader.callCount(), "a refused kind asks the history nothing")
			}
			ctx, principal := admittedAs(t, scope, OperationLinked)
			_, batch := f.hub.Linked(ctx, principal, LinkedRequest{Target: f.connection(), Roots: f.linkedRoots()[:1], Types: []string{"pods"}})
			_, single := f.hub.Linked(ctx, principal, LinkedRequest{Target: f.node(), Types: []string{"pods"}})
			for _, err := range []error{batch, single} {
				if readsLinked {
					require.NoError(t, err)
				} else {
					refused(err, 0, 0)
				}
			}
			reaches, reads := f.reaches, f.reader.callCount()
			ctx, principal = admittedAs(t, scope, OperationDependents)
			_, deps := f.hub.Dependents(ctx, principal, DependentsRequest{Target: f.node()})
			if everyRead {
				require.NoError(t, deps)
			} else {
				refused(deps, reaches, reads)
			}
		})
	}
}

func TestAnswersWithAndWithoutAPopulationOutsideTheAllowListAreIdentical(t *testing.T) {
	builders := map[string]func(*testing.T, bool) *fixture{"a window": newFixture, "an agent whose session reads the connection": newAgentFixture}
	maps.Copy(builders, pluginFixtures())
	for name, build := range builders {
		t.Run(name, func(t *testing.T) {
			left, right := build(t, false), build(t, true)
			// Compare the same process-local names for the runs the caller is allowed to read.
			right.hub.rows = left.hub.rows
			// Statements give the wall clock as well as the visible watermark.
			now, _ := left.ref.Clock().Micros()
			later, _ := right.ref.Clock().Micros()
			left.ref.Advance(time.Duration(later-now) * time.Microsecond)
			without, with := left.answers(), right.answers()

			require.Len(t, with, len(without))
			for read, answer := range without {
				assert.JSONEq(t, withoutHandles(t, answer), withoutHandles(t, with[read]), read)
			}
		})
	}
}

// No answer of any read shows an environment handle, whatever the handle is made of: the bytes of the handles that the history issued for the two environments of the
// fixture are looked for in everything a window is sent, on every page of the reads that page, in references, in values, in cursors and in the words of every refusal.
// The cursor of the history names the environment, so the test has something to find if a cursor were passed on.
func TestNoEnvironmentHandleReachesAWindow(t *testing.T) {
	// The same check holds for what a plugin and the UI of a plugin are told, which carries handles of its own beside the references.
	builders := map[string]func(*testing.T, bool) *fixture{"a window": pagedFixture}
	for caller, build := range pluginFixtures() {
		builders[caller] = func(t *testing.T, outside bool) *fixture {
			t.Helper()
			f := build(t, outside)
			f.recordSecondRun()
			return f
		}
	}
	for caller, build := range builders {
		for _, outside := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, with a population the caller may not read: %t", caller, outside), func(t *testing.T) { noEnvironmentHandleReaches(t, build(t, outside)) })
		}
	}
}

func noEnvironmentHandleReaches(t *testing.T, f *fixture) {
	t.Helper()
	handles := []string{string(f.env), string(f.other)}
	require.NotEqual(t, handles[0], handles[1])
	require.Contains(t, pagedReads[0].seam(f), handles[0], "the cursor of the history names the environment: what the hub gives instead is held to it")

	answers := f.answers()
	for _, read := range pagedReads {
		pages := pagesOf(t, f, read)
		require.Greater(t, len(pages), 1, "%s: a page of one is followed by another", read.name)
		for i, page := range pages {
			answers[fmt.Sprintf("%s, page %d", read.name, i+1)] = page.body + page.next
		}
	}
	for name, answer := range answers {
		assert.NotContains(t, answer, `"env"`, name)
		assert.NotContains(t, answer, `"environment"`, name)
	}
	for name, words := range errorsOf(f) {
		answers["error: "+name] = words
	}
	requireNoHandle(t, answers, handles)
}

// requireNoHandle looks for each handle in each of the things a window was shown.
func requireNoHandle(t *testing.T, shown map[string]string, handles []string) {
	t.Helper()
	for name, answer := range shown {
		for _, handle := range handles {
			assert.NotContains(t, answer, handle, name)
		}
	}
}

func TestAStatementRefusesReservedHandlesInsideAndOutsideReach(t *testing.T) {
	for name, handleOf := range map[string]func(*fixture) graphhistory.Environment{
		"the environment of the call":        func(f *fixture) graphhistory.Environment { return f.env },
		"another environment of the history": func(f *fixture) graphhistory.Environment { return f.other },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, false)
			handle := handleOf(f)
			f.hub.reader = &liar{Reader: f.reader, statement: statementOf(f, func(document map[string]any) {
				rows, _ := document["rows"].([]any)
				require.NotEmpty(t, rows, "the statement returns a row to put the handle in")
				row, _ := rows[0].([]any)
				require.GreaterOrEqual(t, len(row), 1)
				row[0] = map[string]string{"string": string(handle)}
			})}

			result, err := f.hub.Statement(f.ctx, f.principal, StatementRequest{Target: f.connection(), Text: "MATCH (p:pods)-[r]->(d) RETURN p.name, r, d.name ORDER BY p.name"})

			require.Error(t, err, "a reserved handle is never answered")
			assert.Equal(t, "INTERNAL", codeOf(err))
			assert.Contains(t, err.Error(), "Graph history returned an answer that cannot be shown.")
			assert.Nil(t, result.Envelope)
			requireNoHandle(t, map[string]string{"the words of the refusal": err.Error()}, []string{string(f.env), string(f.other)})
		})
	}
}

func TestTheStatementEnvelopeIsVersionThreeAndNamesEveryNodeAsAResource(t *testing.T) {
	f := newFixture(t, true)

	result, err := f.hub.Statement(f.ctx, f.principal, StatementRequest{Target: f.connection(), Text: "MATCH (p:pods)-[r]->(d) RETURN p.name, r, d.name ORDER BY p.name"})

	require.NoError(t, err)
	assert.Equal(t, StatementEnvelopeVersion, result.EnvelopeVersion)
	envelope, err := ReadEnvelope(result.Envelope)
	require.NoError(t, err)
	require.NotEmpty(t, envelope.Graph.Nodes)
	require.NotEmpty(t, envelope.Graph.Edges)
	for _, node := range envelope.Graph.Nodes {
		assert.Equal(t, "c1", node.Resource.Route.Connection)
		assert.Equal(t, "kubernetes", node.Resource.PluginID)
		require.NotNil(t, node.Resource.Reference)
		key, keyErr := resourcev2.AddressKey(node.Resource.Reference.Address)
		require.NoError(t, keyErr)
		assert.Equal(t, key, node.Resource.AddressKey, "a statement's node carries the key of its address, as a neighbourhood's does")
		assert.Empty(t, node.Resource.Handle, "a window is told no handle")
	}
	for _, edge := range envelope.Graph.Edges {
		assert.Equal(t, OriginStored, edge.Origin)
		assert.Nil(t, edge.Via)
	}
	for _, handle := range []string{string(f.env), string(f.other)} {
		assert.NotContains(t, string(result.Envelope), handle)
	}
}

func TestAStatementTheHistoryRefusesIsAnsweredWithItsDiagnostic(t *testing.T) {
	f := newFixture(t, false)

	result, err := f.hub.Statement(f.ctx, f.principal, StatementRequest{Target: f.connection(), Text: "MATCH ("})

	if err == nil {
		require.NotNil(t, result.Diagnostic)
		assert.Zero(t, result.EnvelopeVersion)
		assert.Nil(t, result.Envelope)
		return
	}
	assert.Equal(t, "INVALID_REQUEST", codeOf(err), "a refusal without a diagnostic is the host's error for an invalid request")
}

// What the reach cannot name for the caller, whichever way the answer reaches for it, fails the call: a resource, a population, the connection of a reference of a statement.
// The reach of a call holds every population it may read, so no answer of a history that kept to the list asks for a name that the reach has not: it is a history that
// returned another environment, or another type, that does.
func TestAHandleThatDoesNotLocateFailsTheCall(t *testing.T) {
	c := &call{reach: reachOfTypes("env-ref-1", "pods")}
	unnamed := graphhistory.Ref{Environment: "env-ref-2", Type: "pods", Scope: "", Name: "web-0"}
	otherType := graphhistory.Ref{Environment: "env-ref-1", Type: "secrets", Scope: "", Name: "token"}

	for name, ref := range map[string]graphhistory.Ref{"a resource of another environment": unnamed, "a resource of another type": otherType} {
		t.Run(name, func(t *testing.T) {
			_, err := c.locate(ref)
			assert.Equal(t, "RESET_REQUIRED", codeOf(err))
			_, err = c.connectionOf(graphhistory.Population{Environment: ref.Environment, Type: ref.Type, Scope: ref.Scope})
			assert.Equal(t, "RESET_REQUIRED", codeOf(err))
			_, err = c.populationOf(graphhistory.Population{Environment: ref.Environment, Type: ref.Type, Scope: ""})
			assert.Equal(t, "RESET_REQUIRED", codeOf(err))
		})
	}
	_, err := c.envelopeOf(context.Background(), []byte(`{"version":1,"graph":{"nodes":[{"ref":{"env":"env-ref-2","kind":"pods","scope":"","name":"web-0"}}],"edges":[]}}`))
	assert.Equal(t, "INTERNAL", codeOf(err), "a node of an environment the call does not read is a resource that the caller may not read: the history was given the list, and kept to none of it")
}

func TestEachResourceOfAnAnswerIsAdmittedOnceForTheCall(t *testing.T) {
	f := newFixture(t, false)

	hood, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1})

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"web-0", "rs-1", "node-1"}, f.admitted)
	assert.Len(t, hood.Nodes, 3)
}

func TestAResourceTheHostRefusesFailsTheWholeCall(t *testing.T) {
	f := newFixture(t, false)
	f.denied["rs-1"] = true

	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1})

	assert.Equal(t, "FORBIDDEN", codeOf(err))
}

func TestAnEdgeReadsFromItsSourceToItsTargetInTheSenseOfItsRelationship(t *testing.T) {
	f := newFixture(t, false)

	hood, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1})

	require.NoError(t, err)
	names := make([]string, len(hood.Nodes))
	for i, node := range hood.Nodes {
		names[i] = node.Resource.Reference.Address.ID
	}
	require.Equal(t, "web-0", names[0])
	for _, edge := range hood.Edges {
		switch edge.Type {
		case "owns":
			assert.Equal(t, SenseInverse, edge.Sense)
			assert.Equal(t, "rs-1", names[edge.Source], "the owner is the source of owns, though the pod holds the edge")
			assert.Equal(t, "web-0", names[edge.Target])
		case "runs_on":
			assert.Equal(t, SenseForward, edge.Sense)
			assert.Equal(t, "web-0", names[edge.Source])
			assert.Equal(t, "node-1", names[edge.Target])
		default:
			t.Fatalf("an edge the fixture did not record: %s", edge.Type)
		}
		assert.Equal(t, OriginStored, edge.Origin)
		assert.Nil(t, edge.Via)
	}
	assert.Len(t, hood.Edges, 2)
}

func TestAHistoryThatReturnsALinkItWasNotAskedForIsItsFault(t *testing.T) {
	f := newFixture(t, false)
	f.hub.reader = viaReader{Reader: f.reader}

	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1})

	assert.Equal(t, "INTERNAL", codeOf(err))
}

// viaReader answers a neighbourhood whose edges say that keys made them, which a read that asked for none never has.
type viaReader struct{ Reader }

func (r viaReader) Neighbourhood(ctx context.Context, query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	result, err := r.Reader.Neighbourhood(ctx, query)
	for i := range result.Links {
		result.Links[i].Via = &graphhistory.LinkVia{Kind: "aws.arn", Value: "arn", Rule: "rule", Strength: graphhistory.KeyStrong}
	}
	return result, err
}

func TestAnchorCapableReadsEnforceTheAgentOperation(t *testing.T) {
	f := newAgentFixture(t, false)
	ctx, caller := f.callAs(invocation.ForAgent("session-1"))
	pod := f.pod("web-0")
	_, err := f.hub.Neighbourhood(ctx, caller, NeighbourhoodRequest{Target: pod})
	require.EqualError(t, err, historyForbidden().Error())
	_, err = f.hub.Explain(ctx, caller, ExplainRequest{From: pod, To: f.pod("web-1")})
	require.EqualError(t, err, historyForbidden().Error())
	require.Zero(t, f.reader.callCount())
	require.Zero(t, f.reaches)

	hood, err := f.hub.Neighbourhood(agentRead(ctx, t, OperationNeighbourhood), caller, NeighbourhoodRequest{Target: pod})
	require.NoError(t, err)
	require.NotEmpty(t, hood.Nodes)
	require.Empty(t, hood.Nodes[0].Resource.Handle)
	require.Equal(t, pod.Reference.Address, hood.Nodes[0].Resource.Reference.Address)
}

func TestAgentHubRejectsAnotherAdmittedOperationBeforeReading(t *testing.T) {
	f := newAgentFixture(t, false)
	ctx, caller := f.callAs(invocation.ForAgent("session-1"))
	_, err := f.hub.ActionRuns(ctx, caller, ActionRunsRequest{Target: f.pod("web-0")}, DetailTrimmed)
	require.Error(t, err)
	require.Equal(t, "FORBIDDEN", codeOf(err))
	_, err = f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: f.pod("web-0"), Runs: true})
	require.Error(t, err)
	require.Equal(t, "FORBIDDEN", codeOf(err))
	require.Zero(t, f.reader.callCount())
	require.Zero(t, f.reaches)
}

func TestAgentActionRunsPageOnlyProvenTargets(t *testing.T) {
	f := newAgentFixture(t, true)
	request := ActionRunsRequest{Target: f.pod("web-0"), Limit: 1}
	stamp := f.ref.Clock()
	digest := strings.Repeat("b", 64)
	hidden := graphhistory.ActionRun{
		Environment: f.env, RunID: "private", PluginID: "kubernetes", ActionID: "private-operation", DescriptorDigest: digest, ParamsHash: digest,
		ActorKind: "person", Started: stamp, Finished: stamp, Outcome: "succeeded",
		Links: []graphhistory.ActionLink{
			{Node: graphhistory.Ref{Environment: f.env, Type: "secrets", Scope: namespaceDefault, Name: "token"}, Incarnation: "uid-token", Role: graphhistory.ActionRoleTarget},
			{Node: podRef(f.env, "web-0"), Incarnation: "uid-web-0", Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted},
		},
	}
	require.NoError(t, f.ref.RecordActionRun(f.ctx, hidden))
	first, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailFull)
	require.NoError(t, err)
	require.Len(t, first.Runs, 1)
	require.Equal(t, "restart", first.Runs[0].ActionID)
	require.Empty(t, first.Next, "an affected-only receipt must not consume a slot or leave a cursor")

	f.recordSecondRun()
	page, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailTrimmed)
	require.NoError(t, err)
	require.NotEmpty(t, page.Next)
	request.Cursor = page.Next
	last, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailTrimmed)
	require.NoError(t, err)
	require.Equal(t, first, last)
	request.Cursor, request.Limit = "", 2
	page, err = f.hub.ActionRuns(f.ctx, f.principal, request, DetailTrimmed)
	require.NoError(t, err)
	require.Len(t, page.Runs, 2)
	require.Equal(t, first.Runs[0], page.Runs[1])
	require.Empty(t, page.Next)
	request.Target = f.pod("web-1")
	hidden.RunID = "another"
	hidden.Links[1].Node, hidden.Links[1].Incarnation = podRef(f.env, "web-1"), "uid-web-1"
	require.NoError(t, f.ref.RecordActionRun(f.ctx, hidden))
	page, err = f.hub.ActionRuns(f.ctx, f.principal, request, DetailTrimmed)
	require.NoError(t, err)
	require.Empty(t, page.Runs)
	require.Empty(t, page.Next)
}

func TestAgentRollbackCannotNameAnAffectedOnlyOriginal(t *testing.T) {
	f := newAgentFixture(t, true)
	digest := strings.Repeat("a", 64)
	pod := graphhistory.ActionLink{Node: podRef(f.env, "web-1"), Incarnation: "uid-web-1", Role: graphhistory.ActionRoleTarget}
	receipt := pod
	receipt.Role, receipt.Disposition = graphhistory.ActionRoleAffected, graphhistory.ActionDispositionAccepted
	secret := graphhistory.ActionLink{
		Node: graphhistory.Ref{Environment: f.env, Type: "secrets", Scope: namespaceDefault, Name: "token"}, Incarnation: "uid-token", Role: graphhistory.ActionRoleTarget,
	}
	stamp := f.ref.Clock()
	run := graphhistory.ActionRun{
		Environment: f.env, RunID: "hidden", PluginID: "kubernetes", ActionID: "original", DescriptorDigest: digest, ParamsHash: digest,
		ActorKind: "person", Outcome: "succeeded", Started: stamp, Finished: stamp, Links: []graphhistory.ActionLink{secret, receipt},
	}
	require.NoError(t, f.ref.RecordActionRun(f.ctx, run))
	f.ref.Advance(time.Second)
	run.Origin = &graphhistory.ActionOrigin{Kind: "rollback", CheckID: "check", CheckVersion: "1", FindingID: "finding", FixID: "repair", EvidenceHash: digest, OfRun: run.RunID}
	run.Started, run.Finished = f.ref.Clock(), f.ref.Clock()
	run.RunID, run.ActionID, run.Links = "undo", "rollback", []graphhistory.ActionLink{pod}
	require.NoError(t, f.ref.RecordActionRun(f.ctx, run))
	for _, target := range []Target{f.pod("web-1"), f.connection()} {
		page, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: target}, DetailFull)
		require.NoError(t, err)
		require.NotEmpty(t, page.Runs)
		rollback := page.Runs[len(page.Runs)-1]
		require.Equal(t, "rollback", rollback.ActionID)
		require.NotNil(t, rollback.Origin)
		require.Empty(t, rollback.Origin.OfRun, "the hidden run must not become joinable via its rollback")
		require.Empty(t, rollback.Origin.EvidenceHash)
	}
}

func TestActionRunsShowTheSessionOnlyToACallerThatIsShownThem(t *testing.T) {
	f := newFixture(t, false)
	request := ActionRunsRequest{Target: f.pod("web-0")}

	full, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailFull)
	require.NoError(t, err)
	trimmed, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailTrimmed)
	require.NoError(t, err)

	require.Len(t, full.Runs, 1)
	assert.Equal(t, "a1b2c3d4", full.Runs[0].SessionLabel)
	assert.Equal(t, strings.Repeat("a", 64), full.Runs[0].ParamsHash)
	require.Len(t, trimmed.Runs, 1)
	assert.Empty(t, trimmed.Runs[0].SessionLabel)
	assert.Empty(t, trimmed.Runs[0].ParamsHash)
	assert.NotEqual(t, full.Runs[0].RunID, trimmed.Runs[0].RunID, "nor the identifier of the record the host keeps of the run, which says which session made it")
	assert.True(t, trimmed.Trimmed)
	assert.False(t, full.Trimmed)
	trimmed.Trimmed = false
	trimmed.Runs[0].RunID, trimmed.Runs[0].SessionLabel, trimmed.Runs[0].ParamsHash = full.Runs[0].RunID, full.Runs[0].SessionLabel, full.Runs[0].ParamsHash
	assert.Equal(t, full, trimmed, "the same runs, and nothing else differs")
}

func TestRunOriginHasTheSameMembersAtEveryBoundary(t *testing.T) {
	members := func(typ reflect.Type) []string {
		fields := make([]string, typ.NumField())
		for i := range fields {
			fields[i] = typ.Field(i).Name
		}
		return fields
	}
	want := members(reflect.TypeFor[access.Origin]())
	require.Equal(t, want, members(reflect.TypeFor[graphhistory.ActionOrigin]()))
	require.Equal(t, want, members(reflect.TypeFor[ActionOrigin]()))
}

func TestRunOriginOnTheJournalAndBothViewsOfARollback(t *testing.T) {
	f := newFixture(t, false)
	request := ActionRunsRequest{Target: f.pod("web-0")}
	link := graphhistory.ActionLink{Node: podRef(f.env, "web-0"), Incarnation: *request.Target.Reference.Incarnation, Role: graphhistory.ActionRoleTarget}
	query := graphhistory.ActionRunsQuery{Node: link.Node, Incarnation: link.Incarnation, Allow: f.allow}
	origin := graphhistory.ActionOrigin{
		Kind: "rollback", CheckID: "fixture-check", CheckVersion: "1", FindingID: "finding-1", FixID: "repair",
		EvidenceHash: strings.Repeat("b", 64), OfRun: "run-1",
	}
	stamp := f.ref.Clock()
	require.NoError(t, f.ref.RecordActionRun(f.ctx, graphhistory.ActionRun{
		Environment: f.env, RunID: "rollback-1", PluginID: request.Target.PluginID, ActionID: "undo",
		DescriptorDigest: strings.Repeat("c", 64), ParamsHash: strings.Repeat("d", 64),
		ActorKind: "automation", SessionLabel: "grant-00", Origin: &origin, Outcome: "succeeded",
		Started: stamp, Finished: stamp, Links: []graphhistory.ActionLink{link},
	}))
	journal, err := f.ref.ActionRuns(f.ctx, query)
	require.NoError(t, err)
	require.Len(t, journal.Runs, 2)
	require.Equal(t, &origin, journal.Runs[0].Origin)
	require.Nil(t, journal.Runs[1].Origin)

	trimmed, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailTrimmed)
	require.NoError(t, err)
	require.Len(t, trimmed.Runs, 2)
	require.Equal(t, "automation", trimmed.Runs[0].ActorKind)
	require.Empty(t, trimmed.Runs[0].SessionLabel)
	want := ActionOrigin(origin)
	want.EvidenceHash, want.OfRun = "", trimmed.Runs[1].RunID
	require.Equal(t, &want, trimmed.Runs[0].Origin)
	wire, err := json.Marshal(trimmed)
	require.NoError(t, err)
	for _, private := range []string{"evidenceHash", origin.EvidenceHash, origin.OfRun, "grant-00"} {
		require.NotContains(t, string(wire), private)
	}

	full, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailFull)
	require.NoError(t, err)
	require.Len(t, full.Runs, 2)
	require.Equal(t, "grant-00", full.Runs[0].SessionLabel)
	require.Equal(t, new(ActionOrigin(origin)), full.Runs[0].Origin)
	require.Nil(t, full.Runs[1].Origin)

	// Even a window entitled to the full page must be able to ask for the plugin's
	// view. Both ends of the rollback use the very same names as any trimmed read.
	request.TrimRuns = true
	page, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailFull)
	require.NoError(t, err)
	require.True(t, page.Trimmed)
	require.Equal(t, trimmed, page)
	require.NotEqual(t, full.Runs[0].RunID, page.Runs[0].RunID)
	require.NotEqual(t, full.Runs[1].RunID, page.Runs[1].RunID)
	require.Equal(t, page.Runs[1].RunID, page.Runs[0].Origin.OfRun)
}

func TestActionRunsAreRefusedWhileTheHistoryIsBeingCleared(t *testing.T) {
	f := newFixture(t, false)
	f.gate.set(func(g *scriptedGate) { g.clearing = true })

	_, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: f.pod("web-0")}, DetailFull)

	assert.Equal(t, "UNAVAILABLE", codeOf(err))
	assert.Zero(t, f.reader.readCount())
}

func TestActionRunsReadWhileTheHistoryWasClearedAreNotShown(t *testing.T) {
	f := newFixture(t, false)
	f.hub.reader = clearingReader{Reader: f.reader, gate: f.gate}

	_, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: f.pod("web-0")}, DetailFull)

	assert.Equal(t, "UNAVAILABLE", codeOf(err))
}

// clearingReader has a clearing of the history begin and end while a read of action runs is under way.
type clearingReader struct {
	Reader
	gate *scriptedGate
}

func (r clearingReader) ActionRuns(ctx context.Context, query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
	r.gate.set(func(g *scriptedGate) { g.cleared = "1700000000000000" })
	return r.Reader.ActionRuns(ctx, query)
}

func TestPagingAskedForTheNextPageCostsTheSameWhateverThePosition(t *testing.T) {
	f := newFixture(t, false)
	cursor, pages := "", 0
	// The first page holds the root to the incarnation its reference names, with one read of its own (see [Hub.checkRoot]). The pages that follow continue the answer it began and cost no such read.
	const checks = 1
	var perPage, reaches int
	for {
		changes, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: f.pod("web-0"), Limit: 1, Cursor: cursor})
		require.NoError(t, err)
		pages++
		if pages == 1 {
			// A nonfinal page reads the changes and looks ahead for a visible successor.
			perPage = f.reader.readCount() - checks
		}
		if changes.Next != "" {
			assert.Equal(t, pages*perPage+checks, f.reader.readCount(), "the reads of the history for each page are the same, however far along it is")
		}
		assert.Equal(t, pages, f.reaches, "one computation of the reach for each page")
		reaches = f.reaches
		if changes.Next == "" {
			break
		}
		cursor = changes.Next
		require.Less(t, pages, 50)
	}
	assert.Greater(t, pages, 2)
	assert.Equal(t, pages, reaches)
}

func TestWordsOfAFailureCarryNoTextOfTheHistory(t *testing.T) {
	f := newFixture(t, false)
	secret := &os.PathError{Op: "open", Path: "/home/person/secret.db", Err: os.ErrPermission}

	err := f.hub.Words(f.ctx, OperationHistory, secret)

	assert.Equal(t, "INTERNAL", codeOf(err))
	assert.NotContains(t, err.Error(), "secret.db")
	assert.Equal(t, []error{secret}, f.reporter.failed, "the host is told, and decides what of it to log")
	assert.Equal(t, "UNAVAILABLE", codeOf(f.hub.Words(f.ctx, OperationHistory, graphhistory.Unavailable(graphhistory.ReasonFile))))
	assert.Equal(t, "NOT_FOUND", codeOf(f.hub.Words(f.ctx, OperationHistory, graphhistory.ErrNotFound)))
}

func TestPresenceSaysWhetherTheHistoryHoldsATypeOfAnEnvironment(t *testing.T) {
	f := newFixture(t, false)
	presence := NewPresence(f.reader)

	held, err := presence.Holds(f.ctx, f.env, "pods", "")
	require.NoError(t, err)
	assert.True(t, held)

	held, err = presence.Holds(f.ctx, f.env, "nothing", "")
	require.NoError(t, err)
	assert.False(t, held)
}

// requireGolden holds got to the file testdata/name, which ends with one line break that got does not have.
func requireGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if os.Getenv(updateGoldenEnv) != "" {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(path, []byte(got+"\n"), 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "run the tests with %s=1 to write the file", updateGoldenEnv)
	require.Equal(t, string(want), got+"\n", "%s", path)
}

// The nine reads, as a window is sent them, pinned byte for byte. The runtime reads the same files as its hand-written types, so that the two cannot drift.
func TestEveryReadKeepsItsShape(t *testing.T) {
	for name, answer := range newFixture(t, false).answers() {
		var indented bytes.Buffer
		require.NoError(t, json.Indent(&indented, []byte(answer), "", "  "))
		requireGolden(t, name+".json", indented.String())
	}
}
