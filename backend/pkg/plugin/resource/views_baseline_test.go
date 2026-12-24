package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The composable views plan (section 12) states budgets against today's code. These runs measure the host half of that baseline and print one
// "VIEWS-BASELINE" line for each number. They assert nothing about speed or counts and skip unless OMNIVIEW_VIEWS_BASELINE is set:
//
//	OMNIVIEW_VIEWS_BASELINE=1 GOWORK=off GOTOOLCHAIN=local go test ./backend/pkg/plugin/resource -run '^TestViewsBaseline' -count=1 -v
//
// The numbers are recorded in docs/ui-next/optimisations.md, section 17.
func viewsBaselineOnly(t *testing.T) {
	t.Helper()
	if os.Getenv("OMNIVIEW_VIEWS_BASELINE") == "" {
		t.Skip("measurement run: set OMNIVIEW_VIEWS_BASELINE=1")
	}
}

func viewsBaselineLinef(t *testing.T, format string, args ...any) {
	t.Helper()
	t.Logf("VIEWS-BASELINE %s", fmt.Sprintf(format, args...))
}

// baselineArrival is one view event as the Wails bridge would carry it: the time the host handed it to the emitter, and its encoded size.
type baselineArrival struct {
	topic string
	at    time.Time
	event viewdata.Event
	bytes int
}

type baselineEmitter struct {
	mu      sync.Mutex
	arrived []baselineArrival
	wake    chan struct{}
	// sized asks for the encoded size of each event, which costs time inside Emit.
	sized bool
}

func newBaselineEmitter() *baselineEmitter { return &baselineEmitter{wake: make(chan struct{}, 1)} }

func (e *baselineEmitter) Emit(key string, data ...any) {
	at := time.Now()
	if len(data) != 1 {
		return
	}
	event, ok := data[0].(viewdata.Event)
	if !ok {
		return
	}
	size := 0
	if e.sized {
		encoded, err := json.Marshal(event)
		if err != nil {
			return
		}
		size = len(encoded)
	}
	e.mu.Lock()
	e.arrived = append(e.arrived, baselineArrival{topic: key, at: at, event: event, bytes: size})
	e.mu.Unlock()
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// await returns, for each wanted topic, the first arrival from index start on that satisfies match. It fails after the deadline.
func (e *baselineEmitter) await(t *testing.T, start int, topics []string, match func(viewdata.Event) bool) map[string]baselineArrival {
	t.Helper()
	found := make(map[string]baselineArrival, len(topics))
	deadline := time.After(30 * time.Second)
	next := start
	for len(found) < len(topics) {
		e.mu.Lock()
		batch := slices.Clone(e.arrived[min(next, len(e.arrived)):])
		next = len(e.arrived)
		e.mu.Unlock()
		for _, arrival := range batch {
			if _, done := found[arrival.topic]; !done && slices.Contains(topics, arrival.topic) && match(arrival.event) {
				found[arrival.topic] = arrival
			}
		}
		if len(found) == len(topics) {
			break
		}
		select {
		case <-e.wake:
		case <-deadline:
			e.mu.Lock()
			for _, arrival := range e.arrived {
				status := ""
				if arrival.event.Status != nil {
					status = arrival.event.Status.State
				}
				t.Logf("seen: %s kind=%s status=%s reset=%+v", arrival.topic, arrival.event.Kind, status, arrival.event.Reset)
			}
			e.mu.Unlock()
			t.Fatalf("view events did not arrive: have %d of %d", len(found), len(topics))
		}
	}
	return found
}

func (e *baselineEmitter) mark() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.arrived)
}

// viewsBaselineFixture is a controller with one plugin whose Pod type declares a namespace dimension and live updates, so that one list can be
// opened for several namespaces and each is its own binding.
func viewsBaselineFixture(t *testing.T) (*controller, *baselineEmitter, *scriptedSourceProvider) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	emitter := newBaselineEmitter()
	ctrl.emitter = emitter
	tellViewsTo(ctrl.sources, emitter)
	base := &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog := canonicalTestCatalog("p1", "native::Pod")
			catalog.Types[0].QueryDimensions = []resourcev2.Dimension{{Name: "namespace"}}
			catalog.Types[0].Capabilities = append(catalog.Types[0].Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Guarantee: resourcev2.ContinuityBestEffort})
			for i := range catalog.Types[0].Capabilities {
				catalog.Types[0].Capabilities[i].Scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
			}
			return catalog, nil
		},
	}
	provider := &scriptedSourceProvider{mockProvider: base, opens: make(chan scriptedSourceOpen, 4096)}
	registerMockPlugin(ctrl, "p1", provider)
	return ctrl, emitter, provider
}

func viewsBaselineTarget(t *testing.T, ctrl *controller, namespace string) ResolvedTarget {
	t.Helper()
	scope := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
	if namespace != "" {
		values := []string{namespace}
		scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &values}}
	}
	catalog, err := ctrl.Catalog(testInvocationContext(), "p1", resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: "conn-1"}})
	require.NoError(t, err)
	target, err := ctrl.ResolveTarget(testInvocationContext(), "p1", ResolveTargetRequest{
		Route: resourcev2.AccessRoute{Connection: "conn-1"}, Type: "native::Pod", Representation: catalog.Types[0].Representations[0].ID, Scope: scope,
	})
	require.NoError(t, err)
	return target
}

// viewsBaselineOpen opens a live view for the window and syncs it, as the runtime's openSourceView does.
func viewsBaselineOpen(ctx context.Context, t *testing.T, ctrl *controller, target ResolvedTarget) viewdata.Opened {
	t.Helper()
	opened, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	require.NoError(t, ctrl.syncView(ctx, "p1", opened.ViewID))
	return opened
}

func viewsBaselineSettle(t *testing.T, emitter *baselineEmitter, provider *scriptedSourceProvider, topics ...string) scriptedSourceOpen {
	t.Helper()
	open := sourceNextOpen(t, provider)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	emitter.await(t, 0, topics, func(e viewdata.Event) bool {
		return e.Kind == "snapshotEnd" && e.Status != nil && e.Status.State == "following"
	})
	return open
}

// drainOpens counts the plugin source opens until none has arrived for a quiet period: the coordinator opens its streams on goroutines of its own.
func drainOpens(provider *scriptedSourceProvider) int {
	n := 0
	for {
		select {
		case <-provider.opens:
			n++
		case <-time.After(500 * time.Millisecond):
			return n
		}
	}
}

func percentile(samples []time.Duration, p float64) time.Duration {
	sorted := slices.Clone(samples)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	rank := int(float64(len(sorted))*p+0.999999) - 1
	return sorted[max(0, min(rank, len(sorted)-1))]
}

// Section 12.1: how many plugin watches today's host opens. Counts are exact.
func TestViewsBaselineSharing(t *testing.T) {
	viewsBaselineOnly(t)

	t.Run("one list in two windows", func(t *testing.T) {
		ctrl, _, provider := viewsBaselineFixture(t)
		target := viewsBaselineTarget(t, ctrl, "")
		first, second := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
		viewsBaselineOpen(first.Context(context.Background()), t, ctrl, target)
		viewsBaselineOpen(second.Context(context.Background()), t, ctrl, target)
		viewsBaselineLinef(t, "12.1 plugin watches for one list open in two windows = %d", drainOpens(provider))
		ctrl.RetireSourceOwner(first.Principal().Owner())
		ctrl.RetireSourceOwner(second.Principal().Owner())
	})

	t.Run("20 panels on 8 distinct bindings", func(t *testing.T) {
		ctrl, _, provider := viewsBaselineFixture(t)
		window := invocation.NewScope(invocation.KindWindow)
		ctx := window.Context(context.Background())
		targets := make([]ResolvedTarget, 8)
		for i := range targets {
			targets[i] = viewsBaselineTarget(t, ctrl, fmt.Sprintf("ns-%d", i))
		}
		for panel := range 20 {
			viewsBaselineOpen(ctx, t, ctrl, targets[panel%8])
		}
		ctrl.sources.mu.Lock()
		sessions := len(ctrl.sources.sessions)
		ctrl.sources.mu.Unlock()
		viewsBaselineLinef(t, "12.1 upstream sessions for 20 panels on 8 distinct bindings, one window = %d (plugin opens %d)", sessions, drainOpens(provider))
		ctrl.RetireSourceOwner(window.Principal().Owner())
	})

	t.Run("detail beside its list", func(t *testing.T) {
		ctrl, _, provider := viewsBaselineFixture(t)
		window := invocation.NewScope(invocation.KindWindow)
		ctx := window.Context(context.Background())
		viewsBaselineOpen(ctx, t, ctrl, viewsBaselineTarget(t, ctrl, ""))
		listOpens := drainOpens(provider)
		// The detail page opens a source view scoped to one object's namespace, as useKindObject does through the same view methods.
		viewsBaselineOpen(ctx, t, ctrl, viewsBaselineTarget(t, ctrl, "ns-0"))
		viewsBaselineLinef(t, "12.1 extra plugin watches for a detail page beside its list = %d (list opened %d)", drainOpens(provider), listOpens)
		ctrl.RetireSourceOwner(window.Principal().Owner())
	})

	t.Run("QueryOnce beside a live updating view", func(t *testing.T) {
		ctrl, emitter, provider := viewsBaselineFixture(t)
		window := invocation.NewScope(invocation.KindWindow)
		ctx := window.Context(context.Background())
		target := viewsBaselineTarget(t, ctrl, "")
		opened := viewsBaselineOpen(ctx, t, ctrl, target)
		viewsBaselineSettle(t, emitter, provider, opened.ViewID)
		// QueryOnce takes its source exactly like this (finite_query.go, openFiniteQuerySource): one-shot, update mode none.
		admitted, err := ctrl.admit(ctx, "viewdata.Open", readTarget("p1", target.Target))
		require.NoError(t, err)
		interest, err := ctrl.sources.acquire(admitted, "p1", target.Target, "none")
		require.NoError(t, err)
		viewsBaselineLinef(t, "12.1 plugin source opens a QueryOnce adds beside a synced live view (updates ifSupported) of the same list = %d", drainOpens(provider))
		ctrl.sources.releaseInterest(interest)
		ctrl.RetireSourceOwner(window.Principal().Owner())
	})

	t.Run("no readers", func(t *testing.T) {
		ctrl, emitter, provider := viewsBaselineFixture(t)
		window := invocation.NewScope(invocation.KindWindow)
		ctx := window.Context(context.Background())
		target := viewsBaselineTarget(t, ctrl, "")
		opened := viewsBaselineOpen(ctx, t, ctrl, target)
		open := viewsBaselineSettle(t, emitter, provider, opened.ViewID)
		require.NoError(t, ctrl.closeView(ctx, "p1", opened.ViewID))
		select {
		case <-open.stream.closed:
		case <-time.After(5 * time.Second):
			t.Fatal("the stream did not close")
		}
		ctrl.sources.mu.Lock()
		sessions := len(ctrl.sources.sessions)
		ctrl.sources.mu.Unlock()
		viewsBaselineLinef(t, "12.1 upstream sessions open after the last reader left, measured when the plugin stream had closed = %d (there is no linger)", sessions)
		ctrl.RetireSourceOwner(window.Principal().Owner())
	})
}

// Section 12.2: delivery from the plugin's frame to the host's emitter, in process. The Wails bridge and the runtime's own 100 ms throttle are not
// in this number.
func TestViewsBaselineDelivery(t *testing.T) {
	viewsBaselineOnly(t)
	const samples = 300

	change := func(target ResolvedTarget, id string) resourcev2.SourceFrame {
		return resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
			Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(target.Target, id, ""))},
		}}}}
	}
	measure := func(t *testing.T, idleViews int) []time.Duration {
		ctrl, emitter, provider := viewsBaselineFixture(t)
		window := invocation.NewScope(invocation.KindWindow)
		ctx := window.Context(context.Background())
		defer ctrl.RetireSourceOwner(window.Principal().Owner())
		target := viewsBaselineTarget(t, ctrl, "")
		opened := viewsBaselineOpen(ctx, t, ctrl, target)
		open := viewsBaselineSettle(t, emitter, provider, opened.ViewID)
		if idleViews > 0 {
			idle := viewsBaselineTarget(t, ctrl, "idle")
			var topics []string
			for range idleViews {
				topics = append(topics, viewsBaselineOpen(ctx, t, ctrl, idle).ViewID)
			}
			idleOpen := sourceNextOpen(t, provider)
			sourceSend(idleOpen.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{}})
			sourceSend(idleOpen.stream, sourceBoundary(resourcev2.EnumerationExhausted))
			emitter.await(t, 0, topics, func(e viewdata.Event) bool { return e.Kind == "snapshotEnd" })
		}
		latencies := make([]time.Duration, 0, samples)
		for i := range samples {
			id := fmt.Sprintf("row-%d", i)
			start := emitter.mark()
			sentAt := time.Now()
			sourceSend(open.stream, change(target, id))
			arrival := emitter.await(t, start, []string{opened.ViewID}, func(e viewdata.Event) bool { return e.Kind == "changes" && len(e.Upserts) == 1 })
			latencies = append(latencies, arrival[opened.ViewID].at.Sub(sentAt))
		}
		return latencies
	}

	quiet := measure(t, 0)
	viewsBaselineLinef(t, "12.2 frame to emitter, resources, no idle views, n=%d: p50=%s p95=%s", samples, percentile(quiet, 0.5), percentile(quiet, 0.95))
	busy := measure(t, 1000)
	viewsBaselineLinef(t, "12.2 frame to emitter, resources, with 1000 idle views on another binding, n=%d: p50=%s p95=%s", samples, percentile(busy, 0.5), percentile(busy, 0.95))
	viewsBaselineLinef(t, "12.2 cost of 1000 idle views per change elsewhere: p50 %s, p95 %s", percentile(busy, 0.5)-percentile(quiet, 0.5), percentile(busy, 0.95)-percentile(quiet, 0.95))
}

// Section 12.2: fan-out of 1,000 deltas to 4 readers. Today the readers of one session are its views; every window has a session of its own.
func TestViewsBaselineFanout(t *testing.T) {
	viewsBaselineOnly(t)
	const deltas, readers = 1000, 4
	ctrl, emitter, provider := viewsBaselineFixture(t)
	window := invocation.NewScope(invocation.KindWindow)
	ctx := window.Context(context.Background())
	defer ctrl.RetireSourceOwner(window.Principal().Owner())
	target := viewsBaselineTarget(t, ctrl, "")
	var topics []string
	for range readers {
		topics = append(topics, viewsBaselineOpen(ctx, t, ctrl, target).ViewID)
	}
	open := viewsBaselineSettle(t, emitter, provider, topics...)
	latencies := make([]time.Duration, 0, deltas)
	for i := range deltas {
		start := emitter.mark()
		sentAt := time.Now()
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
			Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(target.Target, fmt.Sprintf("row-%d", i), ""))},
		}}}})
		arrivals := emitter.await(t, start, topics, func(e viewdata.Event) bool { return e.Kind == "changes" && len(e.Upserts) == 1 })
		var last time.Time
		for _, arrival := range arrivals {
			if arrival.at.After(last) {
				last = arrival.at
			}
		}
		latencies = append(latencies, last.Sub(sentAt))
	}
	viewsBaselineLinef(t, "12.2 one session, %d views, %d single-record deltas, frame to the last view's emit: p50=%s p95=%s", readers, deltas, percentile(latencies, 0.5), percentile(latencies, 0.95))
}

// Section 12.2: bytes of a snapshot for 5,000 Pods, as the bridge carries it (the JSON of each view event), against the same records reduced to
// five columns and the key by this test. Since V3 PR 9 the host cuts a record to the fields a reader names itself: TestViewsBaselineProjectedSnapshotBytes measures that, under the same variable.
func TestViewsBaselineSnapshotBytes(t *testing.T) {
	viewsBaselineOnly(t)
	const pods = 5000
	ctrl, emitter, provider := viewsBaselineFixture(t)
	emitter.sized = true
	window := invocation.NewScope(invocation.KindWindow)
	ctx := window.Context(context.Background())
	defer ctrl.RetireSourceOwner(window.Principal().Owner())
	target := viewsBaselineTarget(t, ctrl, "")
	opened := viewsBaselineOpen(ctx, t, ctrl, target)
	open := sourceNextOpen(t, provider)
	for start := 0; start < pods; start += defaultSourceMaxBatchItems {
		count := min(defaultSourceMaxBatchItems, pods-start)
		observations := make([]resourcev2.SourceObservation, count)
		for i := range observations {
			observations[i] = hostSourceProfilePod(target.Target, start+i)
		}
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
	}
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	emitter.await(t, 0, []string{opened.ViewID}, func(e viewdata.Event) bool { return e.Kind == "snapshotEnd" })

	emitter.mu.Lock()
	events := slices.Clone(emitter.arrived)
	emitter.mu.Unlock()
	var full, projected, records int
	for _, arrival := range events {
		if arrival.topic != opened.ViewID {
			continue
		}
		full += arrival.bytes
		reduced := arrival.event
		reduced.Records = make([]viewdata.ViewRecord, len(arrival.event.Records))
		for i, record := range arrival.event.Records {
			records++
			reduced.Records[i] = record
			cut, err := viewdata.NewPlainRecord(resourcev2.Record{Body: podFiveColumns(viewdatatest.Exact(record.Record))})
			require.NoError(t, err)
			reduced.Records[i].Record.Body, reduced.Records[i].Record.BodyKinds = cut.Body, cut.BodyKinds
		}
		encoded, err := json.Marshal(reduced)
		require.NoError(t, err)
		projected += len(encoded)
	}
	require.Equal(t, pods, records)
	viewsBaselineLinef(t, "12.2 snapshot of %d Pods through the host's view events: %d bytes (%.0f B per Pod); the same records at 5 columns: %d bytes; ratio %.3f", pods, full, float64(full)/pods, projected, float64(projected)/float64(full))
}

// podFiveColumns keeps the five values a Pods table draws first: name, namespace, node, IP and the Ready condition.
func podFiveColumns(body resourcev2.Value) resourcev2.Value {
	text := func(path ...string) resourcev2.Value {
		at := body
		for _, key := range path {
			at = at.Map[key]
		}
		return at
	}
	ready := resourcev2.Value{Kind: "string", String: ""}
	if conditions := text("status", "conditions").List; len(conditions) > 0 {
		ready = conditions[0].Map["status"]
	}
	return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"name": text("metadata", "name"), "namespace": text("metadata", "namespace"), "node": text("spec", "nodeName"), "ip": text("status", "podIP"), "ready": ready,
	}}
}

// Section 12.1: plugin calls for QueryOnce while a live view of the same list is open. A view of the same update mode is joined; a live view of
// another mode is not.
func TestViewsBaselineQueryOnce(t *testing.T) {
	viewsBaselineOnly(t)
	fixture := newFiniteQueryFixture(t, finiteFixtureSchema, nil)
	selection := fixture.spec.Targets[0]
	request := HostSourceViewRequest{
		TargetID: selection.TargetID, Updates: "none",
		Target: resourcev2.ReadTarget{Provider: selection.Provider, Authority: selection.Authority, Type: selection.Type,
			Route: selection.AccessRoute, Scope: selection.Scope, Representation: selection.Representation.ID},
	}
	opened, err := fixture.ctrl.openView(fixture.wrapper.realmContext(fixture.ctx), finiteFixturePlugin, request)
	require.NoError(t, err)
	require.NoError(t, fixture.ctrl.syncView(fixture.wrapper.realmContext(fixture.ctx), finiteFixturePlugin, opened.ViewID))
	require.Eventually(t, func() bool { return fixture.pages.Load() == 3 }, 10*time.Second, time.Millisecond)
	beforeQuery := fixture.pages.Load()
	_, err = fixture.call(t)
	require.NoError(t, err)
	viewsBaselineLinef(t, "12.1 plugin enumerate calls: %d for the open view (updates none), %d more for QueryOnce on the same list in the same window", beforeQuery, fixture.pages.Load()-beforeQuery)
	require.NoError(t, fixture.ctrl.closeView(fixture.wrapper.realmContext(fixture.ctx), finiteFixturePlugin, opened.ViewID))
}
