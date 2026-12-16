package resource

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What each kind of caller is told of each read of a connection, in each situation the connection can be in, and what the history is asked, is what the host decided before every
// read took its reach from the access policy (see 60d700777: GraphIngest.reach and notObservedError of graph_history_reach.go, and the tests of graph_history_reach_test.go and
// graph_history_service_test.go). The table is written out, not computed from either side: it is over every kind the invocation package exports, so a kind that is added there
// and has no row fails it; over every read of the service; and over the situations. Only a window read the graph, and every other kind was refused by the service before the host or
// the history was asked anything. A read that answers is "answered", and the history was asked for the populations the situation lists; a read that does not answers with the
// class and the sentence a window is shown, and the history is asked nothing.
const (
	parityAnswered           = "answered"
	parityNotConnected       = "UNAVAILABLE: The connection is not connected."
	parityNotReadNow         = "UNAVAILABLE: The history of this kind is not being read just now."
	parityNeverRecorded      = "NOT_FOUND: No history is recorded for this connection."
	parityNotRecorded        = "UNAVAILABLE: No history is recorded for connection "
	parityNothingFound       = "NOT_FOUND: No history was found for this request."
	parityBindingFails       = "RESET_REQUIRED: Reference authority is not current for this route."
	parityRefusedKind        = "FORBIDDEN"
	parityInfo               = "info"
	parityHistory            = "history"
	parityActionRuns         = "action runs"
	parityNeighbourhood      = "neighbourhood"
	parityChanges            = "changes"
	parityFind               = "find"
	parityFindNodes          = "find of the nodes"
	parityCoverage           = "coverage that discovers"
	parityCoverageOfAUnit    = "coverage of a unit"
	parityStatement          = "statement"
	parityCatalog            = "catalog"
	parityStatementOfEvery   = "statement of every connection"
	parityCatalogOfEvery     = "catalog of every connection"
	parityHistoryOfASecret   = "history of a secret"
	parityHistoryOfANode     = "history of a node"
	parityHistoryUnlisted    = "history in a scope that was not listed"
	parityFindUnlisted       = "find in a scope that was not listed"
	parityConnectionUnknown  = "conn-unknown"
	parityIncarnationOfAPod  = "uid-p1"
	parityStatementText      = "MATCH (n) RETURN n"
	parityBindingFailureText = "Reference authority is not current for this route."
)

// answerOf is what a window is shown of the outcome of a read: "answered", or the class and the sentence of the refusal.
func answerOf(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		return parityAnswered
	}
	var shown *apperror.AppError
	require.ErrorAs(t, err, &shown, "a window is sent the host's error, never a raw one")
	return shown.Code + ": " + shown.Detail
}

// everyKind returns every kind the invocation package exports, sorted: it is read from the source of the package, so that a kind that is added has to have a row below.
func everyKind(t *testing.T) []invocation.Kind {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "../../invocation/invocation.go", nil, 0)
	require.NoError(t, err)
	var kinds []invocation.Kind
	ast.Inspect(file, func(node ast.Node) bool {
		spec, isSpec := node.(*ast.ValueSpec)
		if !isSpec {
			return true
		}
		if typed, named := spec.Type.(*ast.Ident); named && typed.Name == "Kind" {
			for _, value := range spec.Values {
				if literal, isLiteral := value.(*ast.BasicLit); isLiteral {
					text, unquoteErr := strconv.Unquote(literal.Value)
					require.NoError(t, unquoteErr)
					kinds = append(kinds, invocation.Kind(text))
				}
			}
		}
		return true
	})
	require.NotEmpty(t, kinds, "the kinds were not found in the invocation package")
	slices.Sort(kinds)
	return kinds
}

// parityRealm is the scope the calls of a kind are made in. An automation's is for a grant of the connection that the situations read, so that what it is refused
// is the kind and not the connection.
func parityRealm(t *testing.T, kind invocation.Kind) invocation.ContextScope {
	t.Helper()
	window := invocation.ForWindow(nil, "", nil).Principal()
	switch kind {
	case invocation.KindHost, invocation.KindWindow:
		return invocation.NewScope(kind)
	case invocation.KindPluginUI:
		return invocation.ForPluginUI("p1", window)
	case invocation.KindPlugin:
		return invocation.ForPlugin("p1")
	case invocation.KindAgent:
		return invocation.ForAgent("session-1")
	case invocation.KindAutomation:
		return invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "p1", "conn-1"))
	}
	t.Fatalf("the kind %q has no row of the parity table", kind)
	return nil
}

// parityReads is every read of a connection that the situations ask, by name: the nine reads of the service about the pod of the connection, and the ones that name no
// connection.
func (r *reachRig) parityReads(connection string, scope ...resourcev2.ScopeEntry) map[string]func() error {
	reads := r.reads(connection)
	ctx := context.Background()
	target := reachTarget(connection)
	secret := reachPod(connection, "key")
	secret.Reference.Address.Type = "secrets"
	node := reachPod(connection, "node-1")
	node.Reference.Address.Type = "nodes"
	incarnated := reachPod(connection, "pod-1")
	incarnation := parityIncarnationOfAPod
	incarnated.Reference.Incarnation = &incarnation
	reads[parityInfo] = func() error {
		_, err := r.service.Info(ctx, graphquery.InfoRequest{PluginID: target.PluginID, Route: target.Route})
		return err
	}
	reads[parityActionRuns] = func() error {
		_, err := r.service.ActionRuns(ctx, graphquery.ActionRunsRequest{Target: incarnated})
		return err
	}
	reads[parityStatementOfEvery] = func() error {
		_, err := r.service.Statement(ctx, graphquery.StatementRequest{Target: graphquery.Target{}, Text: parityStatementText})
		return err
	}
	reads[parityCatalogOfEvery] = func() error {
		_, err := r.service.Catalog(ctx, graphquery.CatalogRequest{Target: graphquery.Target{}})
		return err
	}
	reads[parityHistoryOfASecret] = func() error {
		_, err := r.service.History(ctx, graphquery.HistoryRequest{Target: secret})
		return err
	}
	reads[parityHistoryOfANode] = func() error {
		_, err := r.service.History(ctx, graphquery.HistoryRequest{Target: node})
		return err
	}
	if len(scope) > 0 {
		reads[parityHistoryUnlisted] = func() error {
			_, err := r.service.History(ctx, graphquery.HistoryRequest{Target: reachPod(connection, "pod-b", scope...)})
			return err
		}
		reads[parityFindUnlisted] = func() error {
			_, err := r.service.Find(ctx, graphquery.FindRequest{Target: target, Type: "pods", Scope: scope})
			return err
		}
	}
	return reads
}

// paritySituation is a connection in one of the situations it can be in: how the rig is built for the calls of a kind, what a window was told of each read, and the populations
// the history was asked for by a read that answered, none when no read of the situation reaches it.
type paritySituation struct {
	build    func(t *testing.T, realm invocation.ContextScope) (*reachRig, string, []resourcev2.ScopeEntry)
	expected map[string]string
	allowed  []graphhistory.Population
	stalled  bool
}

// paritySituations are the situations a connection can be in, and what a window was told of every read of it. A read of a connection that observes a type is answered; one about
// a type of its plan that it does not observe now is told to ask again; any other is about a type that was never recorded; a connection that is not open is not connected. The
// reads that name no connection are the one thing the cutover changes: they were answered as the call of a connection that is not connected (the reach of the ingest looked
// the connection up by its name, and none is named), and every connection the caller may read is read now (Step 2 - G2).
// A catalog that outlasts its observation now leaves that connection out, explicitly, rather than timing out the whole read.
func paritySituations() map[string]paritySituation {
	both := []graphhistory.Population{{Environment: "env-1", Type: "nodes", Scope: ""}, {Environment: "env-1", Type: "pods", Scope: ""}}
	podsOnly := []graphhistory.Population{{Environment: "env-1", Type: "pods", Scope: ""}}
	listedA := graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "a"}, {Dimension: "zone", Value: "z"}})
	inB := []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "b"}, {Dimension: "zone", Value: "z"}}
	noBindingFailure := func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }
	everyRead := func(answer string, except map[string]string) map[string]string {
		expected := map[string]string{
			parityFind: answer, parityFindNodes: answer, parityHistory: answer, parityNeighbourhood: answer, parityChanges: answer, parityCoverage: answer,
			parityCoverageOfAUnit: answer, parityStatement: answer, parityCatalog: answer, parityHistoryOfASecret: parityNeverRecorded, parityHistoryOfANode: answer,
			parityActionRuns: answer, parityInfo: parityAnswered, parityStatementOfEvery: parityAnswered, parityCatalogOfEvery: parityAnswered,
		}
		for name, other := range except {
			expected[name] = other
		}
		return expected
	}
	return map[string]paritySituation{
		"a connection that observes every type it plans": {
			build: func(t *testing.T, realm invocation.ContextScope) (*reachRig, string, []resourcev2.ScopeEntry) {
				rig := newReachRigAs(t, realm, noBindingFailure, resourcev2.QueryScope{})
				rig.refuseFor(reachRestricted)
				rig.recordFull(t)
				rig.observes(t, reachFull, "pods")
				rig.observes(t, reachFull, "nodes")
				return rig, reachFull, nil
			},
			expected: everyRead(parityAnswered, nil),
			allowed:  both,
		},
		"a connection whose plugin refuses every session": {
			build: func(t *testing.T, realm invocation.ContextScope) (*reachRig, string, []resourcev2.ScopeEntry) {
				rig := newReachRigAs(t, realm, noBindingFailure, resourcev2.QueryScope{})
				rig.refuseFor(reachRestricted)
				rig.recordFull(t)
				rig.ingest.connectionReady("p1", reachRestricted)
				rig.stopped(t, reachRestricted)
				return rig, reachRestricted, nil
			},
			// The history holds nothing of it: every read of it is told so, with the connection named, whatever kind it is about.
			expected: everyRead(parityNotRecorded+reachRestricted+".", map[string]string{parityHistoryOfASecret: parityNotRecorded + reachRestricted + "."}),
		},
		"a connection that lists the pods and not the nodes": {
			build: func(t *testing.T, realm invocation.ContextScope) (*reachRig, string, []resourcev2.ScopeEntry) {
				rig := newReachRigAs(t, realm, noBindingFailure, resourcev2.QueryScope{})
				rig.refuseFor(reachRestricted, "nodes")
				rig.recordFull(t)
				rig.ingest.connectionReady("p1", reachRestricted)
				pods := rig.session(t, reachRestricted, "pods")
				ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-p1", ingestNodeName("node-1"), map[string]string{"app": "web"}))
				rig.observes(t, reachRestricted, "pods")
				return rig, reachRestricted, nil
			},
			expected: everyRead(parityAnswered, map[string]string{parityFindNodes: parityNothingFound, parityHistoryOfANode: parityNotReadNow}),
			allowed:  podsOnly,
		},
		"a connection whose catalog does not answer while another reads": {
			build: func(t *testing.T, realm invocation.ContextScope) (*reachRig, string, []resourcev2.ScopeEntry) {
				rig := newReachRigAs(t, realm, noBindingFailure, resourcev2.QueryScope{})
				rig.recordFull(t)
				rig.observes(t, reachFull, "pods")
				rig.ingest.connectionReady("p1", reachRestricted)
				pods := rig.session(t, reachRestricted, "pods")
				ingestSnapshot(pods, resourcev2.EnumerationExhausted)
				rig.observes(t, reachRestricted, "pods")
				return rig, reachRestricted, nil
			},
			expected: everyRead(parityNotReadNow, map[string]string{parityHistoryOfASecret: parityNotReadNow}),
			stalled:  true,
		},
		"a connection that is not connected": {
			build: func(t *testing.T, realm invocation.ContextScope) (*reachRig, string, []resourcev2.ScopeEntry) {
				rig := newReachRigAs(t, realm, noBindingFailure, resourcev2.QueryScope{})
				rig.recordFull(t)
				return rig, parityConnectionUnknown, nil
			},
			expected: everyRead(parityNotConnected, map[string]string{parityHistoryOfASecret: parityNotConnected}),
		},
		"a type that is written by the scopes its members name": {
			build: func(t *testing.T, realm invocation.ContextScope) (*reachRig, string, []resourcev2.ScopeEntry) {
				selected := []string{"a", "b"}
				scope := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &selected}, {Dimension: "zone", Match: resourcev2.ScopeAny, Values: nil}}
				rig := newReachRigAs(t, realm, noBindingFailure, scope, "namespace", "zone")
				rig.refuseFor(reachRestricted, "nodes")
				podIn := func(open scriptedSourceOpen, namespace, name string) resourcev2.SourceObservation {
					observation := ingestObservation(open, name, "uid-"+name, ingestNodeName("node-1"), nil)
					observation.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}, {Dimension: "zone", Value: "z"}}
					return observation
				}
				rig.ingest.connectionReady("p1", reachFull)
				nodes, pods := rig.session(t, reachFull, "nodes"), rig.session(t, reachFull, "pods")
				ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
				ingestSnapshot(pods, resourcev2.EnumerationExhausted, podIn(pods, "a", "pod-a"), podIn(pods, "b", "pod-b"))
				rig.observes(t, reachFull, "pods")
				rig.ingest.connectionReady("p1", reachRestricted)
				restricted := rig.session(t, reachRestricted, "pods")
				ingestSnapshot(restricted, resourcev2.EnumerationExhausted, podIn(restricted, "a", "pod-a"))
				rig.observes(t, reachRestricted, "pods")
				rig.history.lax = true
				return rig, reachRestricted, inB
			},
			expected: map[string]string{parityHistoryUnlisted: parityNothingFound, parityFindUnlisted: parityNothingFound},
			allowed:  []graphhistory.Population{{Environment: "env-1", Type: "pods", Scope: listedA}},
		},
		"a connection whose route the host cannot look the binding of up": {
			build: func(t *testing.T, realm invocation.ContextScope) (*reachRig, string, []resourcev2.ScopeEntry) {
				failing := func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error {
					return resourcev2.NewError("RESET_REQUIRED", parityBindingFailureText)
				}
				rig := newReachRigAs(t, realm, failing, resourcev2.QueryScope{})
				rig.refuseFor(reachRestricted)
				rig.recordFull(t)
				rig.observes(t, reachFull, "pods")
				rig.observes(t, reachFull, "nodes")
				return rig, reachFull, nil
			},
			expected: everyRead(parityAnswered, map[string]string{
				parityFind: parityBindingFails, parityFindNodes: parityBindingFails, parityHistory: parityBindingFails, parityNeighbourhood: parityBindingFails,
				parityChanges: parityBindingFails, parityActionRuns: parityBindingFails, parityHistoryOfASecret: parityBindingFails, parityHistoryOfANode: parityBindingFails,
				// A statement names every resource of its answer by the host's own route (envelope version 3), so it is refused as every other read that names one is.
				parityStatement: parityBindingFails, parityStatementOfEvery: parityBindingFails,
			}),
			allowed: both,
		},
	}
}

// requireEveryReadRefused holds a kind that is not a window to a refusal of every read, with nothing asked of the history. The sentence is the boundary's for a kind its authorizer
// does not admit, and the service's own for the rest: the class is what no kind may change.
func requireEveryReadRefused(t *testing.T, rig *reachRig, reads map[string]func() error, asked int) {
	t.Helper()
	for read, call := range reads {
		assert.Equal(t, parityRefusedKind, codeOf(t, call()), read)
	}
	assert.Equal(t, asked, rig.history.readCount(), "a kind that was refused reads nothing of the history")
}

// requireWindowAnswers holds a window to what it was told of every read in the situation: the reads that name a connection first, then what the history was asked for by the ones that
// answered, then the reads that name none.
func requireWindowAnswers(t *testing.T, rig *reachRig, situation *paritySituation, reads map[string]func() error, asked int) {
	t.Helper()
	everyConnection := []string{parityStatementOfEvery, parityCatalogOfEvery}
	for read, expected := range situation.expected {
		if !slices.Contains(everyConnection, read) {
			require.Contains(t, reads, read)
			assert.Equal(t, expected, answerOf(t, reads[read]()), read)
		}
	}
	if situation.allowed == nil {
		assert.Equal(t, asked, rig.history.readCount(), "a read that reaches nothing is never asked of the history")
	}
	for _, read := range []string{parityFind, parityHistory, parityNeighbourhood, parityChanges, parityCatalog, parityStatement} {
		if situation.expected[read] == parityAnswered {
			assert.ElementsMatch(t, situation.allowed, rig.history.allowOf(read), "what the history is asked for by a "+read)
		}
	}
	for _, read := range everyConnection {
		if expected, listed := situation.expected[read]; listed {
			assert.Equal(t, expected, answerOf(t, reads[read]()), read)
		}
	}
}

func TestGraphHistoryEveryKindOfCallerIsAnsweredEveryReadAsItWasBeforeTheCutover(t *testing.T) {
	for _, kind := range everyKind(t) {
		t.Run(string(kind), func(t *testing.T) {
			realm := parityRealm(t, kind)
			for name, situation := range paritySituations() {
				t.Run(name, func(t *testing.T) {
					rig, connection, scope := situation.build(t, realm)
					reads := rig.parityReads(connection, scope...)
					asked := rig.history.readCount()
					if kind != invocation.KindWindow {
						requireEveryReadRefused(t, rig, reads, asked)
						return
					}
					if situation.stalled {
						synctest.Test(t, func(t *testing.T) {
							// Leave the source observing, but make bindingOf wait on an outstanding catalog fetch.
							rig.ctrl.pluginsMu.Lock()
							delete(rig.ctrl.plugins["p1"].routeBindings, connection)
							rig.ctrl.pluginsMu.Unlock()
							release := make(chan struct{})
							defer close(release)
							rig.ctrl.bindingFlights.DoChan("p1\x00"+connection, func() (any, error) {
								<-release
								return nil, context.Canceled
							})
							requireWindowAnswers(t, rig, &situation, reads, asked)
							answer, err := rig.service.Statement(t.Context(), graphquery.StatementRequest{Text: parityStatementText})
							require.NoError(t, err)
							assert.Equal(t, []graphquery.Skipped{{Plugin: "p1", Connection: connection, Reason: graphquery.SkipNotObserved}}, answer.Skipped)
							assert.ElementsMatch(t, []graphhistory.Population{{Environment: "env-1", Type: "nodes"}, {Environment: "env-1", Type: "pods"}}, rig.history.allowOf(parityStatement))
						})
						return
					}
					requireWindowAnswers(t, rig, &situation, reads, asked)
				})
			}
		})
	}
}
