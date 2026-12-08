package graphhistory_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// A statement is given the allow list and reads nothing outside it. The host does not build the answer, so it holds what it can
// check of it to the list: the resources the graph holds, the ends of its relationships and the populations it says it did not
// observe. A cell of text or a number names no resource, so that part rests on the implementation.

func refOf(environment, kind, scope, name string) map[string]any {
	return map[string]any{"env": environment, "kind": kind, "scope": scope, "name": name}
}

// withinEnvelope is an answer of a graph of two pods of one namespace that one owns, and a population it did not observe.
func withinEnvelope(t *testing.T) map[string]any {
	t.Helper()
	document := envelope()
	graph := objectOf(t, document["graph"])
	graph["nodes"] = []any{
		map[string]any{"ref": refOf("environment-1", "pods", "namespace=shop", "web-1"), "labels": map[string]any{"app": "web"}},
		map[string]any{"ref": refOf("environment-1", "pods", "namespace=shop", "web-2"), "labels": map[string]any{"app": "web"}},
	}
	graph["edges"] = []any{map[string]any{
		"type": "owns", "label": "owned by", "inverse": true,
		"src_ref": refOf("environment-1", "pods", "namespace=shop", "web-1"), "dst_ref": refOf("environment-1", "pods", "namespace=shop", "web-2"),
	}}
	document["rows"] = []any{[]any{map[string]any{"string": "web-1"}, map[string]any{"withheld": true}, map[string]any{"node": 0}}}
	document["meta"] = map[string]any{"live": true, "complete": false, "unobserved": []any{refOf("environment-1", "replicasets", "", "")}}
	return document
}

func TestAStatementAnswerThatStaysWithinTheAllowListIsValid(t *testing.T) {
	for name, allow := range map[string][]graphhistory.Population{
		"populations of every scope": {{Environment: "environment-1", Type: "pods", Scope: ""}, {Environment: "environment-1", Type: "replicasets", Scope: ""}},
		"populations of the scope": {
			{Environment: "environment-1", Type: "pods", Scope: "namespace=shop"}, {Environment: "environment-1", Type: "replicasets", Scope: ""},
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, answerOf(t, withinEnvelope(t)).ValidateWithin(allow))
		})
	}
}

func TestAStatementAnswerThatReachesOutsideTheAllowListIsRefusedAsFaultOfTheImplementation(t *testing.T) {
	allow := []graphhistory.Population{{Environment: "environment-1", Type: "pods", Scope: "namespace=shop"}, {Environment: "environment-1", Type: "replicasets", Scope: ""}}
	damage := map[string]func(*testing.T, map[string]any){
		"a node of a type that the list does not hold": func(t *testing.T, d map[string]any) {
			nodeAt(t, d, 1)["ref"] = refOf("environment-1", "secrets", "namespace=shop", "web-2")
		},
		"a node of a scope that the list does not hold": func(t *testing.T, d map[string]any) {
			nodeAt(t, d, 1)["ref"] = refOf("environment-1", "pods", "namespace=other", "web-2")
		},
		"a node of another environment": func(t *testing.T, d map[string]any) {
			nodeAt(t, d, 0)["ref"] = refOf("environment-2", "pods", "namespace=shop", "web-1")
		},
		"a node that names no resource": func(t *testing.T, d map[string]any) {
			delete(nodeAt(t, d, 1), "ref")
		},
		"a node whose reference has no name": func(t *testing.T, d map[string]any) {
			nodeAt(t, d, 1)["ref"] = refOf("environment-1", "pods", "namespace=shop", "")
		},
		"a relationship whose source the list does not hold": func(t *testing.T, d map[string]any) {
			edgeAt(t, d, 0)["src_ref"] = refOf("environment-1", "secrets", "namespace=shop", "web-1")
		},
		"a relationship whose target the list does not hold": func(t *testing.T, d map[string]any) {
			edgeAt(t, d, 0)["dst_ref"] = refOf("environment-1", "nodes", "", "node-1")
		},
		"a relationship that names no ends": func(t *testing.T, d map[string]any) {
			delete(edgeAt(t, d, 0), "src_ref")
			delete(edgeAt(t, d, 0), "dst_ref")
		},
		"a population that was not observed and the list does not hold": func(t *testing.T, d map[string]any) {
			objectOf(t, d["meta"])["unobserved"] = []any{refOf("environment-1", "secrets", "", "")}
		},
		"a population of every scope that the list holds only in part": func(t *testing.T, d map[string]any) {
			objectOf(t, d["meta"])["unobserved"] = []any{refOf("environment-1", "pods", "", "")}
		},
	}
	require.NoError(t, answerOf(t, withinEnvelope(t)).ValidateWithin(allow), "the answer without the damage is within the list")

	for name, damaged := range damage {
		t.Run(name, func(t *testing.T) {
			document := withinEnvelope(t)
			damaged(t, document)

			err := answerOf(t, document).ValidateWithin(allow)

			require.ErrorIs(t, err, graphhistory.ErrStatementAnswer)
			for _, secret := range []string{"secrets", "node-1", "namespace=other", "environment-2"} {
				assert.NotContains(t, err.Error(), secret, "the text of the refusal says the rule and nothing of the answer")
			}
		})
	}
}

func TestAStatementAnswerThatNamesNoResourceIsValidWhenTheListIsNotAsked(t *testing.T) {
	document := withinEnvelope(t)
	delete(nodeAt(t, document, 1), "ref")
	delete(edgeAt(t, document, 0), "src_ref")

	require.NoError(t, answerOf(t, document).Validate(), "Validate holds the answer to the rules of the seam that need no list")
	require.Error(t, answerOf(t, document).ValidateWithin([]graphhistory.Population{{Environment: "environment-1", Type: "pods", Scope: ""}}))
}
