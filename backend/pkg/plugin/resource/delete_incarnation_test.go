package resource

import (
	"context"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// deleteWorld is a cluster under a delete question: what the provider reads changes while the person answers.
type deleteWorld struct {
	ctrl       *controller
	version    atomic.Int32
	dependents atomic.Int64
	finalizer  atomic.Bool
	finalizers atomic.Value // the finalizers the plugin names, when a test names many
	warnings   atomic.Value // the warnings the plugin gives
	refused    atomic.Bool  // the plugin refuses to read the object
	unreadable atomic.Value // the id of the one object the plugin refuses to read
	uncounted  atomic.Bool  // the graph gives no count
	replaced   atomic.Value // the id of the object that another took the place of
	gone       atomic.Value // the id of the object that is no longer there
	sent       []resourcev2.MutationRequest
	asked      []access.Confirmation
}

func newDeleteWorld(t *testing.T, answer func(w *deleteWorld, question int) bool) *deleteWorld {
	t.Helper()
	w := &deleteWorld{}
	w.ctrl, _ = newTestControllerWithEmitter(t)
	newTestActionRecorder(t, w.ctrl)
	provider := finiteTestProvider("native")
	catalog := canonicalTestCatalog("native", "pods")
	catalog.Types[0].Facts = []resourcev2.FactField{
		{Name: "delete.finalizers", Kind: resourcev2.FactKindStrings}, {Name: "delete.warnings", Kind: resourcev2.FactKindStrings},
	}
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		id := req.Reference.Address.ID
		if gone, _ := w.gone.Load().(string); gone == id {
			return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "no such object")
		}
		if unreadable, _ := w.unreadable.Load().(string); w.refused.Load() || unreadable == id {
			return resourcev2.Record{}, resourcev2.NewError("FORBIDDEN", "no")
		}
		record := batchDeleteRecord(req)
		record.SourceRevision = new("version-" + strconv.Itoa(int(w.version.Load())))
		if replaced, _ := w.replaced.Load().(string); replaced == id {
			record.Reference.Incarnation = new("another")
		}
		if w.finalizer.Load() {
			record.Derived = &resourcev2.DerivedFacts{
				Facts: map[string]resourcev2.FactValue{"delete.finalizers": resourcev2.StringsFact([]string{"example.org/wait"})},
				Parts: nil, Links: nil,
			}
		}
		facts := map[string]resourcev2.FactValue{}
		if names, ok := w.finalizers.Load().([]string); ok {
			facts["delete.finalizers"] = resourcev2.StringsFact(names)
		}
		if said, ok := w.warnings.Load().([]string); ok {
			facts["delete.warnings"] = resourcev2.StringsFact(said)
		}
		if len(facts) != 0 {
			record.Derived = &resourcev2.DerivedFacts{Facts: facts, Parts: nil, Links: nil}
		}
		return record, nil
	}
	provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		w.sent = append(w.sent, req)
		return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
	}
	registerMockPlugin(w.ctrl, "p1", provider)
	w.ctrl.SetDependents(dependentCounterFunc(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts {
		if w.uncounted.Load() {
			return access.NotCounted()
		}
		return countedOf(int(w.dependents.Load()), false)
	}))
	w.ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
		w.asked = append(w.asked, confirmation)
		return answer(w, len(w.asked)), nil
	})))
	return w
}

func (w *deleteWorld) delete(t *testing.T, ids ...string) (actions.DeleteBatchResult, error) {
	t.Helper()
	input := nativeDeleteBatchRequest(t, w.ctrl, ids...)
	return w.ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)
}

func TestPersonsDeleteFollowsTheObjectThroughItsVersions(t *testing.T) {
	w := newDeleteWorld(t, func(w *deleteWorld, _ int) bool {
		for range 50 {
			w.version.Add(1)
		}
		return true
	})
	// The page showed an older version than the host reads before it asks.
	w.version.Store(7)

	result, err := w.delete(t, "one")

	require.NoError(t, err)
	require.Len(t, w.asked, 1)
	require.Len(t, w.sent, 1)
	require.Equal(t, "uid-one", *w.sent[0].Reference.Incarnation)
	require.Nil(t, w.sent[0].ExpectedRevision, "the incarnation decides, not the version")
	require.Equal(t, "accepted", result.Outcomes[0].Status)
}

func TestPersonsDeleteSaysThatTheObjectWasReplacedOrIsGone(t *testing.T) {
	for _, tc := range []struct {
		name, code, detail string
		change             func(w *deleteWorld)
	}{
		{"replaced", "RESET_REQUIRED", "This resource was replaced by another one with the same name. It was not deleted.",
			func(w *deleteWorld) { w.replaced.Store("one") }},
		{"gone", "NOT_FOUND", "This resource is gone. It was not deleted.",
			func(w *deleteWorld) { w.gone.Store("one") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newDeleteWorld(t, func(w *deleteWorld, _ int) bool {
				tc.change(w)
				return true
			})

			_, err := w.delete(t, "one")

			problem := requireAppError(t, err)
			require.Equal(t, tc.code, problem.Code)
			require.Equal(t, tc.detail, problem.Detail)
			require.Equal(t, "Resource "+tc.name, problem.Title, "the window knows the finding by its title")
			require.True(t, problem.NotDispatched)
			require.Len(t, w.asked, 1)
			require.Empty(t, w.sent)
		})
	}
}

func TestPersonsDeleteAsksAgainForWhatTheQuestionDidNotShow(t *testing.T) {
	for _, tc := range []struct {
		name, changed string
		change        func(w *deleteWorld)
	}{
		{"new dependents", "New dependents: 2 more.", func(w *deleteWorld) { w.dependents.Store(2) }},
		{"a finalizer", "New finalizer: example.org/wait.", func(w *deleteWorld) { w.finalizer.Store(true) }},
	} {
		for _, approve := range []bool{true, false} {
			t.Run(tc.name+"/"+strconv.FormatBool(approve), func(t *testing.T) {
				w := newDeleteWorld(t, func(w *deleteWorld, question int) bool {
					if question == 1 {
						tc.change(w)
						return true
					}
					return approve
				})

				_, err := w.delete(t, "one")

				require.Len(t, w.asked, 2)
				require.Equal(t, "Changed since you were asked", w.asked[1].Title)
				require.Equal(t, tc.changed+" Deleting this resource cannot be undone. Acceptance does not mean removal is complete.", w.asked[1].Message)
				require.NotEqual(t, w.asked[0].ArgumentsJSON, w.asked[1].ArgumentsJSON, "the second question shows the new evidence")
				if approve {
					require.NoError(t, err)
					require.Len(t, w.sent, 1)
				} else {
					require.Equal(t, "DECLINED", requireAppError(t, err).Code)
					require.Empty(t, w.sent)
				}
			})
		}
	}
}

func TestPersonsDeleteDoesNotAskAgainForFewerDependents(t *testing.T) {
	w := newDeleteWorld(t, func(w *deleteWorld, _ int) bool {
		w.dependents.Store(1)
		return true
	})
	w.dependents.Store(2)

	_, err := w.delete(t, "one")

	require.NoError(t, err)
	require.Len(t, w.asked, 1)
	require.Len(t, w.sent, 1)
}

func TestPersonsBulkDeleteDecidesForEachObject(t *testing.T) {
	w := newDeleteWorld(t, func(w *deleteWorld, _ int) bool {
		w.version.Add(1)
		w.replaced.Store("two")
		return true
	})

	result, err := w.delete(t, "one", "two", "three")

	require.NoError(t, err)
	require.Len(t, w.asked, 1)
	require.Len(t, w.sent, 2)
	require.Equal(t, "one", w.sent[0].Reference.Address.ID)
	require.Equal(t, "three", w.sent[1].Reference.Address.ID)
	require.Equal(t, "accepted", result.Outcomes[0].Status)
	require.Equal(t, "skipped", result.Outcomes[1].Status)
	require.True(t, result.Outcomes[1].Error.NotDispatched)
	require.Equal(t, "This resource was replaced by another one with the same name. It was not deleted.", result.Outcomes[1].Error.Detail)
	require.Equal(t, "accepted", result.Outcomes[2].Status)
}

func TestDeleteWithoutAnIncarnationIsRefusedAsBefore(t *testing.T) {
	w := newDeleteWorld(t, func(*deleteWorld, int) bool { return true })
	input := nativeDeleteBatchRequest(t, w.ctrl, "one")
	input.Targets[0].Reference.Incarnation = nil

	_, err := w.ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)

	require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
	require.Empty(t, w.asked)
	require.Empty(t, w.sent)
}

// numbered is n values of one list, more than a question shows.
func numbered(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = prefix + strconv.Itoa(i)
	}
	return out
}

func TestPersonsDeleteComparesWhatTheQuestionCouldNotShow(t *testing.T) {
	for _, tc := range []struct {
		name, said    string
		before, after func(w *deleteWorld)
	}{
		{"a finalizer past the list", "Finalizers changed.",
			func(w *deleteWorld) { w.finalizers.Store(numbered("example.org/f", 20)) },
			func(w *deleteWorld) { w.finalizers.Store(append(numbered("example.org/f", 19), "example.org/other")) }},
		{"the same finalizers in another order", "",
			func(w *deleteWorld) { w.finalizers.Store(numbered("example.org/f", 20)) },
			func(w *deleteWorld) {
				reversed := numbered("example.org/f", 20)
				slices.Reverse(reversed)
				w.finalizers.Store(reversed)
			}},
		{"the same warnings in another order", "",
			func(w *deleteWorld) { w.warnings.Store(numbered("Warning ", 20)) },
			func(w *deleteWorld) {
				reversed := numbered("Warning ", 20)
				slices.Reverse(reversed)
				w.warnings.Store(reversed)
			}},
		{"a warning past the list", "Warnings changed.",
			func(w *deleteWorld) { w.warnings.Store(numbered("Warning ", 20)) },
			func(w *deleteWorld) { w.warnings.Store(append(numbered("Warning ", 19), "Warning more")) }},
		{"an object that cannot be read again", "The resource could not be read again.",
			func(*deleteWorld) {}, func(w *deleteWorld) { w.refused.Store(true) }},
		{"a graph that no longer counts", "The dependents could not be counted again.",
			func(*deleteWorld) {}, func(w *deleteWorld) { w.uncounted.Store(true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newDeleteWorld(t, func(w *deleteWorld, question int) bool {
				if question == 1 {
					tc.after(w)
				}
				return true
			})
			tc.before(w)

			_, err := w.delete(t, "one")

			require.NoError(t, err)
			require.Len(t, w.sent, 1)
			if tc.said == "" {
				require.Len(t, w.asked, 1)
				return
			}
			require.Len(t, w.asked, 2)
			require.Contains(t, w.asked[1].Message, tc.said)
		})
	}
}

// An object that a delete once found replaced stays left alone, whatever a later read of the same delete says of it.
func TestPersonsDeleteKeepsWhatItFoundReplaced(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later func(w *deleteWorld)
	}{
		{"then cannot be read", func(w *deleteWorld) {
			w.replaced.Store("")
			w.unreadable.Store("one")
		}},
		{"then is found again", func(w *deleteWorld) {
			w.replaced.Store("")
			w.dependents.Store(3)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newDeleteWorld(t, func(w *deleteWorld, question int) bool {
				switch question {
				case 1:
					w.replaced.Store("one")
					w.dependents.Store(2)
				case 2:
					tc.later(w)
				}
				return true
			})

			result, err := w.delete(t, "one", "two")

			require.NoError(t, err)
			require.Len(t, w.sent, 1)
			require.Equal(t, "two", w.sent[0].Reference.Address.ID)
			require.Equal(t, "skipped", result.Outcomes[0].Status)
			require.Equal(t, "Resource replaced", result.Outcomes[0].Error.Title)
			require.Equal(t, "accepted", result.Outcomes[1].Status)
			for _, question := range w.asked[1:] {
				require.Contains(t, question.ArgumentsJSON, "This resource was replaced by another one with the same name.", "every later question says so")
			}
		})
	}
}
