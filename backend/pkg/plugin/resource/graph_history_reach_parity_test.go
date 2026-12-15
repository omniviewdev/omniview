package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The words a window is shown for what a read of a connection reaches, and what the history is asked, are what they were when the ingest decided the reach of a read by
// itself: one table says them for every read, for the situations a connection can be in. A read that answers is "answered", and the history was asked for the populations
// the situation lists; a read that does not answers with the class and the sentence a window is shown, and the history is asked nothing.
const (
	parityAnswered          = "answered"
	parityNotConnected      = "UNAVAILABLE: The connection is not connected."
	parityNotReadNow        = "UNAVAILABLE: The history of this kind is not being read just now."
	parityNeverRecorded     = "NOT_FOUND: No history is recorded for this connection."
	parityNothingFound      = "NOT_FOUND: No history was found for this request."
	parityHistory           = "history"
	parityNeighbourhood     = "neighbourhood"
	parityChanges           = "changes"
	parityFind              = "find"
	parityFindNodes         = "find of the nodes"
	parityCoverage          = "coverage that discovers"
	parityCoverageOfAUnit   = "coverage of a unit"
	parityStatement         = "statement"
	parityCatalog           = "catalog"
	parityHistoryOfASecret  = "history of a secret"
	parityHistoryOfANode    = "history of a node"
	parityHistoryUnlisted   = "history in a scope that was not listed"
	parityFindUnlisted      = "find in a scope that was not listed"
	parityConnectionUnknown = "conn-unknown"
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

// parityReads is every read of a connection that the situations ask, by name.
func (r *reachRig) parityReads(connection string, scope ...resourcev2.ScopeEntry) map[string]func() error {
	reads := r.reads(connection)
	ctx := context.Background()
	secret := reachPod(connection, "key")
	secret.Reference.Address.Type = "secrets"
	node := reachPod(connection, "node-1")
	node.Reference.Address.Type = "nodes"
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
			_, err := r.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(connection), Type: "pods", Scope: scope})
			return err
		}
	}
	return reads
}

func TestGraphHistoryEveryReadOfAConnectionIsAnsweredAsItWasWhenTheIngestDecidedItsReach(t *testing.T) {
	both := []graphhistory.Population{{Environment: "env-1", Type: "nodes", Scope: ""}, {Environment: "env-1", Type: "pods", Scope: ""}}
	podsOnly := []graphhistory.Population{{Environment: "env-1", Type: "pods", Scope: ""}}
	listedA := graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "a"}, {Dimension: "zone", Value: "z"}})
	inB := []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "b"}, {Dimension: "zone", Value: "z"}}
	everyRead := func(answer string, except map[string]string) map[string]string {
		expected := map[string]string{
			parityFind: answer, parityFindNodes: answer, parityHistory: answer, parityNeighbourhood: answer, parityChanges: answer, parityCoverage: answer,
			parityCoverageOfAUnit: answer, parityStatement: answer, parityCatalog: answer, parityHistoryOfASecret: parityNeverRecorded, parityHistoryOfANode: answer,
		}
		for name, other := range except {
			expected[name] = other
		}
		return expected
	}
	for name, situation := range map[string]struct {
		build    func(t *testing.T) (*reachRig, string, []resourcev2.ScopeEntry)
		expected map[string]string
		allowed  []graphhistory.Population
	}{
		"a connection that observes every type it plans": {
			build: func(t *testing.T) (*reachRig, string, []resourcev2.ScopeEntry) {
				rig := newReachRig(t, resourcev2.QueryScope{})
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
			build: func(t *testing.T) (*reachRig, string, []resourcev2.ScopeEntry) {
				rig := newReachRig(t, resourcev2.QueryScope{})
				rig.refuseFor(reachRestricted)
				rig.recordFull(t)
				rig.ingest.connectionReady("p1", reachRestricted)
				rig.stopped(t, reachRestricted)
				return rig, reachRestricted, nil
			},
			expected: everyRead(parityNeverRecorded, map[string]string{
				parityHistory: parityNotReadNow, parityNeighbourhood: parityNotReadNow, parityChanges: parityNotReadNow, parityHistoryOfANode: parityNotReadNow,
			}),
		},
		"a connection that lists the pods and not the nodes": {
			build: func(t *testing.T) (*reachRig, string, []resourcev2.ScopeEntry) {
				rig := newReachRig(t, resourcev2.QueryScope{})
				rig.refuseFor(reachRestricted, "nodes")
				rig.recordFull(t)
				rig.ingest.connectionReady("p1", reachRestricted)
				pods := rig.session(t, reachRestricted, "pods")
				ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-p1", ingestNodeName("node-1"), map[string]string{"app": "web"}))
				rig.observes(t, reachRestricted, "pods")
				return rig, reachRestricted, nil
			},
			expected: everyRead(parityAnswered, map[string]string{
				parityFindNodes: parityNothingFound, parityHistoryOfANode: parityNotReadNow,
			}),
			allowed: podsOnly,
		},
		"a connection that is not connected": {
			build: func(t *testing.T) (*reachRig, string, []resourcev2.ScopeEntry) {
				rig := newReachRig(t, resourcev2.QueryScope{})
				rig.recordFull(t)
				return rig, parityConnectionUnknown, nil
			},
			expected: everyRead(parityNotConnected, map[string]string{parityHistoryOfASecret: parityNotConnected}),
		},
		"a type that is written by the scopes its members name": {
			build: func(t *testing.T) (*reachRig, string, []resourcev2.ScopeEntry) {
				selected := []string{"a", "b"}
				scope := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &selected}, {Dimension: "zone", Match: resourcev2.ScopeAny, Values: nil}}
				rig := newReachRig(t, scope, "namespace", "zone")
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
	} {
		t.Run(name, func(t *testing.T) {
			rig, connection, scope := situation.build(t)
			reads := rig.parityReads(connection, scope...)
			asked := rig.history.readCount()

			for read, expected := range situation.expected {
				assert.Equal(t, expected, answerOf(t, reads[read]()), read)
			}

			if situation.allowed == nil {
				assert.Equal(t, asked, rig.history.readCount(), "a read that reaches nothing is never asked of the history")
				return
			}
			for _, read := range []string{"find", "history", "neighbourhood", "changes", "catalog", "statement"} {
				if situation.expected[read] == parityAnswered {
					assert.ElementsMatch(t, situation.allowed, rig.history.allowOf(read), "what the history is asked for by a "+read)
				}
			}
		})
	}
}
