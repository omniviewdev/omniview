package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// dependentCounterFunc is a counter whose answer a test writes.
type dependentCounterFunc func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts

func (f dependentCounterFunc) CountDependents(ctx context.Context, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts {
	return f(ctx, plugin, route, reference)
}

func widgetReference(request resourcev2.ActionRequest) resourcev2.ResourceReference {
	return resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
		Provider: request.TypeTarget.Provider, Authority: request.TypeTarget.Authority, Type: request.TypeTarget.Type, ID: "widget-1",
		Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}},
	}, Incarnation: nil}
}

func countedDependents(n int, partial bool, types ...access.DependentCount) access.DependentCounts {
	return access.DependentCounts{Total: &access.DependentNumber{N: n, AtLeast: false}, ByType: types, OmittedTypes: 0, Partial: partial, Reason: ""}
}

func dependentsOf(typ string, n int) access.DependentCount {
	return access.DependentCount{Type: typ, DependentNumber: access.DependentNumber{N: n, AtLeast: false}}
}

// A question that carries counts is one that a person is asked about a destructive action on one resource. The counts are those of the target of the run, read as the window that asks, and no
// other effect gets a member: the question of a write is what it always was.
func TestOnlyADestructiveWindowRunsQuestionCarriesWhatDependsOnItsTarget(t *testing.T) {
	for _, test := range []struct {
		effect  sdkaction.Effect
		counted bool
	}{
		{sdkaction.EffectRead, false},
		{sdkaction.EffectWrite, false},
		{sdkaction.EffectDestructive, true},
	} {
		t.Run(string(test.effect), func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			requireActionConsent(fixture, false, test.effect)
			fixture.list[0].Scope = sdkaction.ScopeInstance
			fixture.list[0].ParamsSchema = nil
			hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
			usePipelineGuardRecorder(t, hub)
			var reads atomic.Int32
			var asked resourcev2.ResourceReference
			hub.SetDependents(dependentCounterFunc(func(_ context.Context, plugin string, _ resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts {
				reads.Add(1)
				require.Equal(t, pipelineGuardPlugin, plugin)
				asked = reference
				return countedDependents(5, false, dependentsOf("widgets", 3), dependentsOf("gadgets", 2))
			}))
			presented := make(chan access.Confirmation, 1)
			hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
				presented <- req
				return false, nil
			})))
			request := pipelineGuardRequest(fixture)
			request.Reference = widgetReference(request)
			request.TypeTarget = nil

			_, err := hub.Action(ctx, pipelineGuardPlugin, request)

			requirePipelineCode(t, err, "DECLINED")
			confirmation := receiveConsentTest(t, presented)
			require.Zero(t, provider.dispatches.Load())
			wire, err := json.Marshal(confirmation)
			require.NoError(t, err)
			var fields map[string]any
			require.NoError(t, json.Unmarshal(wire, &fields))
			if !test.counted {
				require.Nil(t, confirmation.DependentCounts)
				require.NotContains(t, fields, "dependentCounts", "the question of an effect that is not destructive is what it always was")
				require.Zero(t, reads.Load(), "and the graph is not read for it")
				return
			}
			require.Equal(t, int32(1), reads.Load())
			require.Equal(t, request.Reference, asked)
			require.Equal(t, new(countedDependents(5, false, dependentsOf("gadgets", 2), dependentsOf("widgets", 3))), confirmation.DependentCounts, "the types are listed in order")
			require.Equal(t, map[string]any{
				"total": map[string]any{"n": float64(5)},
				"byType": []any{
					map[string]any{"type": "gadgets", "n": float64(2)},
					map[string]any{"type": "widgets", "n": float64(3)},
				},
			}, fields["dependentCounts"])
		})
	}
}

// Whatever kept the graph from counting, the question says that it gave no count: it never carries zero for a graph that did not answer.
func TestADestructiveQuestionWithoutACounterSaysNothingWasCounted(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectDestructive)
	fixture.list[0].Scope = sdkaction.ScopeInstance
	fixture.list[0].ParamsSchema = nil
	hub, _, ctx := newPipelineGuardHub(t, fixture, nil)
	usePipelineGuardRecorder(t, hub)
	presented := make(chan access.Confirmation, 1)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
		presented <- req
		return false, nil
	})))
	request := pipelineGuardRequest(fixture)
	request.Reference = widgetReference(request)
	request.TypeTarget = nil

	_, err := hub.Action(ctx, pipelineGuardPlugin, request)

	requirePipelineCode(t, err, "DECLINED")
	confirmation := receiveConsentTest(t, presented)
	require.Equal(t, new(access.NotCounted()), confirmation.DependentCounts)
	require.Nil(t, confirmation.DependentCounts.Total)
}

// Only a window that a person is at is shown the count; the rule is the kind of the caller, never what the request says of itself.
func TestOnlyAWindowIsAskedWithADependentCount(t *testing.T) {
	destructive := &sdkaction.Descriptor{Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectDestructive}
	write := &sdkaction.Descriptor{Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite}
	connection := &sdkaction.Descriptor{Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectDestructive}
	window := invocation.ForWindow(func(string) application.Window { return nil }, "", nil)
	allow := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	for kind, scope := range map[invocation.Kind]*invocation.Scope{
		invocation.KindWindow:     window,
		invocation.KindHost:       invocation.NewScope(invocation.KindHost),
		invocation.KindAgent:      invocation.ForAgent("session-1"),
		invocation.KindAutomation: invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "plugin-a", "connection-a")),
		invocation.KindPlugin:     invocation.ForPlugin("plugin-a"),
		invocation.KindPluginUI:   invocation.ForPluginUI("plugin-a", window.Principal()),
	} {
		t.Run(string(kind), func(t *testing.T) {
			ctx, err := allow.Admit(scope.Context(t.Context()), "resource.Action", invocation.Target{})
			require.NoError(t, err)
			require.Equal(t, kind == invocation.KindWindow, asksDependents(ctx, destructive))
			require.False(t, asksDependents(ctx, write), "a write has no count")
			require.False(t, asksDependents(ctx, connection), "only an action on one resource instance has a target to count")
		})
	}
}

func TestCountDependentsSaysNothingWasCountedWhenTheCounterDidNotAnswerInTime(t *testing.T) {
	hub := New(diagnosticHost{}, nil)
	var route resourcev2.AccessRoute
	var reference resourcev2.ResourceReference
	require.Equal(t, access.NotCounted(), hub.Evidence(t.Context(), "acme", route, reference).Counts, "a hub with no counter says so")

	ctx, cancel := context.WithCancel(t.Context())
	hub.SetDependents(dependentCounterFunc(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts {
		cancel()
		return countedDependents(0, false)
	}))
	require.Equal(t, access.NotCounted(), hub.Evidence(ctx, "acme", route, reference).Counts, "an answer that came after the question was given up is not shown")
}

func TestDependentCountsAreCutToWhatAQuestionMayCarry(t *testing.T) {
	var many []access.DependentCount
	for i := range access.MaxDependentTypes + 4 {
		many = append(many, dependentsOf(fmt.Sprintf("type-%02d", i), 1))
	}
	bounded := boundDependentCounts(countedDependents(len(many), true, many...))
	require.Len(t, bounded.ByType, access.MaxDependentTypes)
	require.Equal(t, 4, bounded.OmittedTypes)
	require.True(t, bounded.Partial)
	require.Equal(t, len(many), bounded.Total.N, "what the list leaves out stays in the total")

	odd := boundDependentCounts(countedDependents(4, false,
		dependentsOf("widgets", 1), dependentsOf("bad\u202etype", 1), dependentsOf(strings.Repeat("t", maxDependentTypeBytes+1), 1), dependentsOf("gadgets", 0)))
	require.Equal(t, []access.DependentCount{dependentsOf("widgets", 1)}, odd.ByType, "a type named in words that are not plain text, or too long, is not drawn")
	require.Equal(t, 2, odd.OmittedTypes, "and the question says that it left some out; a type with none is not one")

	negative := countedDependents(-1, false)
	require.Equal(t, access.NotCounted(), boundDependentCounts(negative))
	require.Equal(t, access.NotCounted(), boundDependentCounts(access.NotCounted()))
	require.Equal(t, access.NotCounted(), boundDependentCounts(access.DependentCounts{Total: nil, ByType: many, OmittedTypes: 0, Partial: true, Reason: ""}), "a count with no total is not a count")
}

// A batch of a destructive action carries the count of each of its targets with the target; a batch that is not destructive carries none.
func TestABulkQuestionCarriesTheCountOfEachTargetOfADestructiveAction(t *testing.T) {
	for _, effect := range []sdkaction.Effect{sdkaction.EffectWrite, sdkaction.EffectDestructive} {
		t.Run(string(effect), func(t *testing.T) {
			f := newBulkTestFixture(t, 2, false, nil)
			descriptor := &f.catalog.list[0]
			descriptor.Effect = effect
			descriptor.Confirmation = &sdkaction.Confirmation{Title: "Confirm batch", Message: "Check the selected resources.", Label: "Continue"}
			for i := range f.input.Requests {
				f.input.Requests[i].ExpectedDescriptor = new(descriptor.Clone())
			}
			f.hub.SetDependents(dependentCounterFunc(func(_ context.Context, _ string, _ resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts {
				if reference.Address.ID == "deployment-0" {
					return countedDependents(2, false, dependentsOf("widgets", 2))
				}
				return access.NotCounted()
			}))
			arguments := make(chan string, 1)
			f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
				arguments <- req.ArgumentsJSON
				return false, nil
			})))

			_, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)

			requirePipelineCode(t, err, "DECLINED")
			var shown batchConsentArguments
			require.NoError(t, json.Unmarshal([]byte(receiveConsentTest(t, arguments)), &shown))
			require.Len(t, shown.Targets, 2)
			if effect != sdkaction.EffectDestructive {
				require.Nil(t, shown.Targets[0].DependentCounts)
				require.Nil(t, shown.Targets[1].DependentCounts)
				return
			}
			require.Equal(t, new(countedDependents(2, false, dependentsOf("widgets", 2))), shown.Targets[0].DependentCounts)
			require.Equal(t, new(access.NotCounted()), shown.Targets[1].DependentCounts)
		})
	}
}

// The caller's wait ends at the bound whatever the counter does. A counter that never looks at its context holds nothing of the caller: the question is asked with the word that the graph gave
// none, the counter is told to stop, and it is still there to give back what it holds when it does.
func TestACounterThatIgnoresItsContextDoesNotHoldTheQuestion(t *testing.T) {
	hub := New(diagnosticHost{}, nil)
	hub.dependentsBound = time.Hour
	started, release, exited := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var asked atomic.Int32
	hub.SetDependents(dependentCounterFunc(func(ctx context.Context, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) access.DependentCounts {
		defer close(exited)
		asked.Add(1)
		close(started)
		<-release
		require.Error(t, ctx.Err(), "the counter was told to stop")
		return countedDependents(7, false)
	}))
	targets := make([]DependentTarget, 6)

	// The question ends once the count has started, not at a bound that may pass before it did.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-started
		cancel()
	}()

	evidence := hub.EvidenceEach(ctx, "acme", targets)

	for i, one := range evidence {
		require.Equal(t, access.NotCounted(), one.Counts, "target %d", i)
	}
	require.Equal(t, int32(1), asked.Load(), "one bound is shared by every target: none after the one that ran out of it is counted")
	select {
	case <-exited:
		t.Fatal("the counter is still running: what it holds is held until it returns")
	default:
	}
	close(release)
	<-exited
}

// The counts of a batch end with the window that is asked.
func TestClosingTheWindowStopsTheCountsOfABatch(t *testing.T) {
	f := newBulkTestFixture(t, 2, false, nil)
	descriptor := &f.catalog.list[0]
	descriptor.Effect = sdkaction.EffectDestructive
	descriptor.Confirmation = &sdkaction.Confirmation{Title: "Confirm batch", Message: "Check the selected resources.", Label: "Continue"}
	for i := range f.input.Requests {
		f.input.Requests[i].ExpectedDescriptor = new(descriptor.Clone())
	}
	windows := newTestWindows(t)
	ctx := windows.caller(1)
	started, stopped := make(chan struct{}), make(chan struct{})
	f.hub.SetDependents(dependentCounterFunc(func(ctx context.Context, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) access.DependentCounts {
		close(started)
		<-ctx.Done()
		close(stopped)
		return access.NotCounted()
	}))
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return false, nil })))
	done := make(chan error, 1)
	go func() {
		_, err := f.hub.RunBulk(ctx, pipelineGuardPlugin, f.input)
		done <- err
	}()

	<-started
	windows.closeWindow(1)
	<-stopped
	require.Error(t, <-done, "the question is not asked of a window that is gone")
}

func TestCountsAreNeverInconsistent(t *testing.T) {
	for name, counts := range map[string]access.DependentCounts{
		"exact zero with a type":       countedDependents(0, false, dependentsOf("widgets", 1)),
		"types over an exact total":    countedDependents(2, false, dependentsOf("widgets", 2), dependentsOf("gadgets", 1)),
		"a bounded type under a total": countedDependents(2, false, access.DependentCount{Type: "widgets", DependentNumber: access.DependentNumber{N: 2, AtLeast: true}}),
		"more omitted than is left":    {Total: &access.DependentNumber{N: 3}, ByType: []access.DependentCount{dependentsOf("widgets", 3)}, OmittedTypes: 1},
	} {
		t.Run(name, func(t *testing.T) {
			require.False(t, counts.Consistent())
			require.Equal(t, access.NotCounted(), boundDependentCounts(counts), "the host never sends what the window refuses")
		})
	}
	twice := countedDependents(4, false, dependentsOf("widgets", 2), dependentsOf("widgets", 2))
	require.False(t, twice.Consistent())
	require.Len(t, boundDependentCounts(twice).ByType, 1, "a type that is named twice is listed once, and the other is left out and said to be")
	// What the host does send is always consistent, however the answer was cut.
	require.True(t, boundDependentCounts(twice).Consistent())
	unplain := []access.DependentCount{dependentsOf("widgets", 1), dependentsOf("bad\u202etype", 2), dependentsOf("gadgets", 3)}
	for _, counts := range []access.DependentCounts{
		countedDependents(6, false, unplain...),
		countedDependents(9, true, unplain...),
		countedDependents(0, false),
		access.DependentCounts{Total: &access.DependentNumber{N: 5, AtLeast: true}, ByType: []access.DependentCount{{Type: "widgets", DependentNumber: access.DependentNumber{N: 5, AtLeast: true}}}},
	} {
		require.True(t, boundDependentCounts(counts).Consistent())
	}
	require.True(t, access.NotCounted().Consistent())
}

// A count that never returns keeps what it holds, which is a place of the pool that every read of a view shares. The hub caps the reads that are still outstanding, for each window and in all,
// below that pool: past the cap a count is the word that the graph gave none, at once, and the counter is not asked. A count that returns gives its place back.
func TestCountsThatNeverReturnCannotTakeThePoolOfTheViews(t *testing.T) {
	hub := New(diagnosticHost{}, nil)
	hub.dependentsBound = time.Millisecond
	release := make(chan struct{})
	var asked, running atomic.Int32
	exited := make(chan struct{}, 16)
	hub.SetDependents(dependentCounterFunc(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts {
		asked.Add(1)
		running.Add(1)
		<-release
		running.Add(-1)
		exited <- struct{}{}
		return countedDependents(0, false)
	}))
	windows := newTestWindows(t)
	boundary := invocation.NewBoundary(nil)
	admitted := map[uint]context.Context{}
	count := func(window uint) access.DependentCounts {
		if admitted[window] == nil {
			ctx, err := boundary.Admit(windows.caller(window), "resource.Mutate", invocation.Target{})
			require.NoError(t, err)
			admitted[window] = ctx
		}
		return hub.Evidence(admitted[window], "acme", resourcev2.AccessRoute{}, resourcev2.ResourceReference{}).Counts
	}

	for range 6 {
		require.Equal(t, access.NotCounted(), count(1))
	}
	require.Equal(t, int32(maxOutstandingCountsPerWindow), asked.Load(), "one window's repeated slow counts stop at its cap, and the rest are never asked")

	for window := uint(2); window <= 5; window++ {
		count(window)
		count(window)
	}
	require.Equal(t, int32(maxOutstandingCounts), asked.Load(), "all the windows together stop at the cap of the hub")
	require.Equal(t, int32(maxOutstandingCounts), running.Load())
	require.Less(t, maxOutstandingCounts, 16, "below the pool that the views share")
	require.Less(t, maxOutstandingCountsPerWindow, 8, "and below the quota of a window")

	close(release)
	for range maxOutstandingCounts {
		<-exited
	}
	hub.dependentsBound = time.Minute
	require.Equal(t, countedDependents(0, false), count(1), "what the counts that ended gave back can be taken again")
}

// A count lists so many types. One that moves between the types it leaves out must still make the next count differ.
func TestACutCountStillDiffersByTheTypesItLeavesOut(t *testing.T) {
	counted := func(last string) access.DependentCounts {
		var types []access.DependentCount
		for i := range access.MaxDependentTypes {
			types = append(types, dependentsOf(fmt.Sprintf("type-%02d", i), 1))
		}
		return boundDependentCounts(countedDependents(len(types)+1, false, append(types, dependentsOf(last, 1))...))
	}

	require.Equal(t, counted("zz-first").ByType, counted("zz-second").ByType)
	require.NotEqual(t, counted("zz-first"), counted("zz-second"))
}
