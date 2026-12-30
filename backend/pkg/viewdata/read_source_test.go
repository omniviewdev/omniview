package viewdata

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The read arm (read_source.go): what it runs, for whom, when, and what it tells. Every test runs in a bubble whose clock moves only when everything waits, so that a timer is never waited for
// and the count of runs after any span of time is exact.

type fakeFollow struct {
	changed func(error)
	stopped bool
	record  *FollowRecord
	changes *graphquery.WatchChanges
	// owner is the owner of the principal that the follow was asked for, as the host would admit it: the one that its context carries.
	owner string
	// ctx is the context that the follow was asked under: a test reads whether it has ended.
	ctx context.Context
}

// readHostFake is the host of a read arm: it has the descriptors and the catalog a test gives it, admits through a boundary that refuses the owners a test names, runs the action as a test
// scripts, and holds the follows that it was asked for.
type readHostFake struct {
	mu          sync.Mutex
	descriptors []sdkaction.Descriptor
	authority   string
	invalidFor  string
	catalog     resourcev2.Catalog
	boundary    *invocation.Boundary
	refused     map[string]bool
	admitted    []string
	upstreams   []access.Audience
	issued      []string // the owners of the principals that the upstreams run under, in the order that they were issued
	audit       []ReadAudit
	runs        []resourcev2.ActionRequest
	answer      func(n int) (resourcev2.Value, error)
	// hold, when it is not nil, is what every run waits for.
	hold    chan struct{}
	follows []*fakeFollow
	// followErr is what a follow answers when it is asked to start.
	followErr error
	// checkGate and upstreamGate, when they are not nil, are what a check of a reader and the issue of an upstream wait for, with no lock held: a test holds an open at the host, does what it wants
	// to the window meanwhile, and lets the open go on.
	checkGate, upstreamGate chan struct{}
}

func newReadHost() *readHostFake {
	h := &readHostFake{refused: make(map[string]bool)}
	h.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, _ string, _ invocation.Target) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.refused[p.Owner()] {
			return errors.New("refused")
		}
		return nil
	}))
	h.answer = func(int) (resourcev2.Value, error) { return textValue("first"), nil }
	return h
}

func textValue(text string) resourcev2.Value {
	value, err := resourcev2.ValueFromNative(text)
	if err != nil {
		panic(err)
	}
	return value
}

func targetOf(plugin string, request resourcev2.ActionRequest) invocation.Target {
	return invocation.Target{Provider: plugin, Connection: request.Route.Connection, ResourceType: "", Object: "", Action: request.Action, Scope: nil}
}

func (h *readHostFake) Actions(_ context.Context, _ string, _ resourcev2.AccessRoute, _ string) ([]sdkaction.Descriptor, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.descriptors), nil
}

func (h *readHostFake) Catalog(context.Context, string, resourcev2.AccessRoute) (resourcev2.Catalog, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.catalog, nil
}

func (h *readHostFake) Admit(ctx context.Context, operation, plugin string, request resourcev2.ActionRequest) (context.Context, error) {
	h.mu.Lock()
	h.admitted = append(h.admitted, operation)
	h.mu.Unlock()
	return h.boundary.Admit(ctx, operation, targetOf(plugin, request))
}

func (h *readHostFake) CheckRead(ctx context.Context, _ string, request resourcev2.ActionRequest) error {
	h.mu.Lock()
	gate := h.checkGate
	h.mu.Unlock()
	if gate != nil {
		<-gate
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	caller, _ := invocation.FromContext(ctx)
	if h.invalidFor != "" && h.invalidFor == caller.Principal().Owner() {
		return resourcev2.NewError(codeInvalid, "This reader's request is no longer valid.")
	}
	if h.authority != "" && request.Reference.Address.Authority != h.authority {
		return resourcev2.NewError(codeResetRequired, "The authority changed.")
	}
	if request.ExpectedDescriptor == nil {
		return resourcev2.NewError(codeInvalid, "A pin is required.")
	}
	return resourcev2.ValidateActionInput(*request.ExpectedDescriptor, request.Input)
}

func (h *readHostFake) Upstream(ctx context.Context, audience access.Audience, plugin string, request resourcev2.ActionRequest) (context.Context, error) {
	h.mu.Lock()
	h.upstreams = append(h.upstreams, audience)
	gate := h.upstreamGate
	h.mu.Unlock()
	scope := invocation.NewScope(invocation.KindWindow)
	issued, err := h.boundary.Admit(scope.Context(ctx), readRunOperation, targetOf(plugin, request))
	h.mu.Lock()
	h.issued = append(h.issued, scope.Principal().Owner())
	h.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return issued, err
}

func (h *readHostFake) AuditRead(_ context.Context, record ReadAudit) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.audit = append(h.audit, record)
}

func (h *readHostFake) Run(ctx context.Context, _ string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	h.mu.Lock()
	h.runs = append(h.runs, request)
	n, hold, answer := len(h.runs), h.hold, h.answer
	h.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return resourcev2.Value{}, ctx.Err()
		}
	}
	return answer(n)
}

func (h *readHostFake) follow(ctx context.Context, record *FollowRecord, changes *graphquery.WatchChanges, changed func(error)) (func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.followErr != nil {
		return nil, h.followErr
	}
	asked, _ := invocation.FromContext(ctx)
	f := &fakeFollow{changed: changed, stopped: false, record: record, changes: changes, owner: asked.Principal().Owner(), ctx: ctx}
	h.follows = append(h.follows, f)
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		f.stopped = true
	}, nil
}

func (h *readHostFake) FollowRecord(ctx context.Context, follow FollowRecord, changed func(error)) (func(), error) {
	return h.follow(ctx, &follow, nil, changed)
}

func (h *readHostFake) FollowChanges(ctx context.Context, changes graphquery.WatchChanges, changed func(error)) (func(), error) {
	return h.follow(ctx, nil, &changes, changed)
}

func (h *readHostFake) runCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.runs)
}

func (h *readHostFake) followOf(i int) *fakeFollow {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.follows[i]
}

func (h *readHostFake) isStopped(i int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.follows[i].stopped
}

func (h *readHostFake) refuse(owner string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refused[owner] = true
}

func (h *readHostFake) setDescriptors(descriptors ...sdkaction.Descriptor) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.descriptors = descriptors
}

const (
	readPlugin = "acme"
	readAction = "acme.inspect"
)

func widgetReference() *resourcev2.ResourceReference {
	return &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
		Provider: "acme", Authority: "authority", Type: "widgets", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "ns1"}}, ID: "w1",
	}}
}

func instanceTarget() ActionTarget {
	return ActionTarget{Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: widgetReference(), TypeTarget: nil}
}

func inspectBinding(target ActionTarget) ReadBinding {
	return ReadBinding{Plugin: readPlugin, Action: readAction, Target: target, Params: resourcev2.Value{}}
}

func inspectDescriptor(follows *sdkaction.Follows, intervalMs uint32) sdkaction.Descriptor {
	return sdkaction.Descriptor{ID: readAction, Label: "Inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead, Follows: follows, MinIntervalMs: intervalMs}
}

func widgetCatalog(dimensions ...string) resourcev2.Catalog {
	query := make([]resourcev2.Dimension, len(dimensions))
	for i, name := range dimensions {
		query[i] = resourcev2.Dimension{Name: name, AllowEmpty: false}
	}
	return resourcev2.Catalog{Types: []resourcev2.ResourceType{{Type: "widgets", QueryDimensions: query}, {Type: "gadgets", QueryDimensions: nil}}}
}

// caller is a window, or the UI of a plugin in one, with the context that a call of it carries into the service.
type caller struct {
	scope *invocation.Scope
	ctx   context.Context
	owner string
}

func windowCaller(t *testing.T) caller {
	t.Helper()
	scope := invocation.NewScope(invocation.KindWindow)
	return caller{scope: scope, ctx: scope.Context(t.Context()), owner: scope.Principal().Owner()}
}

// pluginCaller is a caller of the audience of a plugin: the pages of a plugin, whose principal the arm tells apart from a window's, and from the pages of another plugin, by audience alone.
func pluginCaller(t *testing.T, plugin string) caller {
	t.Helper()
	scope := invocation.ForPlugin(plugin)
	return caller{scope: scope, ctx: scope.Context(t.Context()), owner: scope.Principal().Owner()}
}

// messageOf is the sentence of a refusal: what the host says, as the page reads it.
func messageOf(t *testing.T, err error) string {
	t.Helper()
	var refusal *resourcev2.ResourceOperationError
	require.ErrorAs(t, err, &refusal)
	return refusal.Message
}

type readRig struct {
	t        *testing.T
	host     *readHostFake
	delivery *Delivery
	windows  *deliveryWindows
	arm      *ReadArm
	told     map[string]*deliveredWindow
}

func newReadRig(t *testing.T) *readRig {
	t.Helper()
	r := &readRig{t: t, host: newReadHost(), windows: newDeliveryWindows(), told: make(map[string]*deliveredWindow)}
	r.delivery = NewDelivery(func(string) {}, func(string) {})
	r.delivery.SetWindows(r.windows)
	r.arm = NewReadArm(r.host, r.delivery)
	t.Cleanup(r.shutdown)
	return r
}

// shutdown closes every view that is left, so that no worker of the arm outlives the test's bubble.
func (r *readRig) shutdown() {
	r.arm.mu.Lock()
	views := make([]*readView, 0, len(r.arm.views))
	for _, v := range r.arm.views {
		views = append(views, v)
	}
	r.arm.mu.Unlock()
	for _, v := range views {
		r.arm.detach(v, detachRetired)
	}
	synctest.Wait()
}

// window makes a window that is told what its views hold.
func (r *readRig) window() caller {
	r.t.Helper()
	c := windowCaller(r.t)
	r.attach(c)
	return c
}

func (r *readRig) attach(c caller) {
	if _, ok := r.told[c.owner]; ok {
		return
	}
	window := newDeliveredWindow()
	r.told[c.owner] = window
	r.windows.reach(c.owner, window)
}

func (r *readRig) open(c caller, binding ReadBinding) Opened {
	r.t.Helper()
	opened, err := r.arm.Open(c.ctx, binding, Reader{})
	require.NoError(r.t, err)
	return opened
}

// sync asks for the snapshot of a view, and lets everything that follows settle.
func (r *readRig) sync(c caller, id string) {
	r.t.Helper()
	require.NoError(r.t, r.arm.Sync(c.ctx, id))
	synctest.Wait()
}

// events are the events that a window was told of a view, in order.
func (r *readRig) events(c caller, id string) []Event {
	r.t.Helper()
	window := r.told[c.owner]
	window.mu.Lock()
	defer window.mu.Unlock()
	var out []Event
	for _, batch := range window.batches {
		for _, event := range batch {
			if event.ViewID == id {
				out = append(out, event)
			}
		}
	}
	return out
}

func kindsOf(events []Event) []string {
	kinds := make([]string, len(events))
	for i, event := range events {
		kinds[i] = event.Kind
	}
	return kinds
}

// upstream is the upstream that the caller reads the binding through: its window's own when the action follows types, and the audience's otherwise.
func (r *readRig) upstream(binding ReadBinding, c caller) *readUpstream {
	r.t.Helper()
	key := keyOf(r.t, access.AudienceOf(c.scope.Principal()), binding)
	r.arm.mu.Lock()
	defer r.arm.mu.Unlock()
	g := r.arm.groups[key]
	if g == nil {
		return nil
	}
	if g.windowed {
		return g.byWindow[c.owner]
	}
	return g.byWindow[""]
}

func valueText(t *testing.T, event Event) string {
	t.Helper()
	require.NotNil(t, event.Read)
	return event.Read.Value.String
}

func TestReadOneRunServesEveryReaderOfOneKeyAndEachIsToldTheSnapshotInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		first, second := r.window(), r.window()
		binding := inspectBinding(instanceTarget())

		a, b, c := r.open(first, binding), r.open(first, binding), r.open(second, binding)
		synctest.Wait()
		for _, id := range []string{a.ViewID, b.ViewID} {
			r.sync(first, id)
		}
		r.sync(second, c.ViewID)

		assert.Equal(t, 1, r.host.runCount(), "one run serves three readers of one key, in two windows")
		assert.Len(t, r.host.upstreams, 1, "one upstream, under one principal, whatever the number of readers")
		assert.Equal(t, "snapshot", a.Mode, "an action that follows nothing reads a snapshot")
		for _, test := range []struct {
			who caller
			id  string
		}{{first, a.ViewID}, {first, b.ViewID}, {second, c.ViewID}} {
			events := r.events(test.who, test.id)
			require.Equal(t, []string{kindSnapshot, kindSnapshotEnd}, kindsOf(events))
			assert.Equal(t, "1", events[0].Sequence)
			assert.Equal(t, "2", events[1].Sequence)
			assert.Equal(t, events[0].ViewGeneration, events[1].ViewGeneration)
			assert.Equal(t, "first", valueText(t, events[0]))
			require.NotNil(t, events[1].State)
			assert.Equal(t, PhaseReady, events[1].State.Phase)
			assert.Equal(t, FreshnessStale, events[1].State.Freshness, "nothing follows: the answer is the last that a run confirmed")
			assert.Equal(t, OwnerActions, events[1].State.Source.Owner)
			assert.Equal(t, SessionFinished, SessionState(events[1].Status.State))
		}
		assert.Zero(t, r.delivery.Timers(), "nothing waits once the readers are told")
	})
}

func TestReadJoinRequiresCurrentTargetDescriptorAndInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		desc := inspectDescriptor(nil, 0)
		r.host.setDescriptors(desc)
		first, joining := r.window(), r.window()
		binding := inspectBinding(instanceTarget())
		binding.Params = textValue("old input")
		opened := r.open(first, binding)
		r.sync(first, opened.ViewID)
		require.Equal(t, "first", valueText(t, r.events(first, opened.ViewID)[0]))

		refused := func() error {
			t.Helper()
			view, err := r.arm.Open(joining.ctx, binding, Reader{})
			require.Error(t, err)
			require.Empty(t, view.ViewID)
			return err
		}
		r.host.authority = "rotated"
		require.Equal(t, codeResetRequired, resourcev2.ErrorCode(refused()))
		r.host.authority = ""
		desc.ParamsSchema = &sdkaction.Schema{}
		r.host.setDescriptors(desc)
		require.Equal(t, codeInvalid, resourcev2.ErrorCode(refused()))
		require.Equal(t, 1, r.host.runCount())
	})
}

func TestReadJoinRepinsImmediatelyAndRechecksExistingReaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		desc := inspectDescriptor(nil, 0)
		r.host.setDescriptors(desc)
		r.host.answer = func(n int) (resourcev2.Value, error) { return textValue(strconv.Itoa(n)), nil }
		first, invalid, joining := r.window(), r.window(), r.window()
		binding := inspectBinding(instanceTarget())
		binding.Params = textValue("input")
		a, b := r.open(first, binding), r.open(invalid, binding)
		r.sync(first, a.ViewID)
		r.sync(invalid, b.ViewID)
		require.Equal(t, "1", valueText(t, r.events(first, a.ViewID)[0]))

		desc.Label = "Revised"
		r.host.setDescriptors(desc)
		r.host.invalidFor = invalid.owner
		hold := make(chan struct{})
		r.host.hold = hold
		c := r.open(joining, binding)
		r.sync(joining, c.ViewID)
		require.Empty(t, r.events(joining, c.ViewID), "the previous answer is not a snapshot of this pin")
		require.Equal(t, 2, r.host.runCount(), "no refresh, follow or timer is needed")
		require.Equal(t, desc.Label, r.host.runs[1].ExpectedDescriptor.Label)
		require.Equal(t, PhaseDenied, r.events(invalid, b.ViewID)[2].State.Phase)
		require.Equal(t, codeNotFound, resourcev2.ErrorCode(r.arm.Sync(invalid.ctx, b.ViewID)))
		close(hold)
		synctest.Wait()
		require.Equal(t, "2", valueText(t, r.events(joining, c.ViewID)[0]))
		events := r.events(first, a.ViewID)
		require.Len(t, events, 5)
		require.Equal(t, resetResync, events[2].Reset.Reason)
		require.NotEqual(t, events[0].ViewGeneration, events[3].ViewGeneration)
		require.Equal(t, "2", valueText(t, events[3]))
		require.Len(t, r.host.upstreams, 1)
	})
}

func TestReadJoinRepinRetiresQueuedAnswersEvenIfTheNewRunFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		desc := inspectDescriptor(nil, 0)
		r.host.setDescriptors(desc)
		r.host.answer = func(n int) (resourcev2.Value, error) {
			if n == 1 {
				return textValue("obsolete"), nil
			}
			return resourcev2.Value{}, resourcev2.NewError("UNAVAILABLE", "unavailable")
		}
		page, joining := r.window(), r.window()
		r.windows.reach(page.owner, &deliveredPage{deliveredWindow: r.told[page.owner]})
		binding := inspectBinding(instanceTarget())
		old := r.open(page, binding)
		r.sync(page, old.ViewID)
		desc.Label = "New"
		r.host.setDescriptors(desc)
		current := r.open(joining, binding)
		r.sync(joining, current.ViewID)
		reply := r.delivery.Pull(page.owner, []string{old.ViewID}, map[string]string{old.ViewID: old.PullCursor})
		require.Len(t, reply.Events, 3)
		require.Equal(t, resetResync, reply.Events[0].Reset.Reason)
		require.Nil(t, reply.Events[1].Read)
		require.Equal(t, PhaseUnavailable, reply.Events[2].State.Phase)
		events := r.events(joining, current.ViewID)
		require.Nil(t, events[0].Read)
		require.Equal(t, PhaseUnavailable, events[1].State.Phase)
	})
}

func TestReadJoinDuringOldRunDropsObsoleteCompletionAndReplacesFollow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Self: true}, 250))
		hold := make(chan struct{})
		r.host.hold = hold
		r.host.answer = func(n int) (resourcev2.Value, error) { return textValue(strconv.Itoa(n)), nil }
		first, other := r.window(), r.window()
		binding := inspectBinding(instanceTarget())
		a := r.open(first, binding)
		r.sync(first, a.ViewID)
		require.Equal(t, 1, r.host.runCount())
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		b, c := r.open(other, binding), r.open(other, binding)
		r.sync(other, b.ViewID)
		r.sync(other, c.ViewID)
		require.Equal(t, 1, r.host.runCount(), "only one run in flight")
		close(hold)
		synctest.Wait()
		require.Equal(t, 2, r.host.runCount(), "the new pin is run once for both joiners")
		require.True(t, r.host.isStopped(0))
		require.Nil(t, r.host.runs[1].ExpectedDescriptor.Follows)
		require.Equal(t, "2", valueText(t, r.events(first, a.ViewID)[0]))
		for _, id := range []string{b.ViewID, c.ViewID} {
			events := r.events(other, id)
			require.Equal(t, []string{kindSnapshot, kindSnapshotEnd}, kindsOf(events))
			require.Equal(t, "2", valueText(t, events[0]))
			require.Equal(t, FreshnessStale, events[1].State.Freshness)
		}
	})
}

func TestReadRetryRepinDeniesAnInvalidRequestBeforeRerunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		r.host.answer = func(int) (resourcev2.Value, error) {
			next := inspectDescriptor(nil, 0)
			next.ParamsSchema = &sdkaction.Schema{}
			r.host.setDescriptors(next)
			return resourcev2.Value{}, resourcev2.NewError(codeResetRequired, "rediscover")
		}
		reader := r.window()
		binding := inspectBinding(instanceTarget())
		binding.Params = textValue("no longer accepted")
		opened := r.open(reader, binding)
		synctest.Wait()
		require.Equal(t, 1, r.host.runCount())
		require.Equal(t, codeNotFound, resourcev2.ErrorCode(r.arm.Sync(reader.ctx, opened.ViewID)))
		require.Equal(t, PhaseDenied, r.events(reader, opened.ViewID)[1].State.Phase)
	})
}

func TestReadFailedFirstRunIsReadmittedBeforePull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		r.host.answer = func(int) (resourcev2.Value, error) {
			return resourcev2.Value{}, resourcev2.NewError("UNAVAILABLE", "private")
		}
		page := r.window()
		r.windows.reach(page.owner, &deliveredPage{deliveredWindow: r.told[page.owner]})
		opened := r.open(page, inspectBinding(instanceTarget()))
		r.sync(page, opened.ViewID)
		r.host.refuse(page.owner)
		reply := r.delivery.Pull(page.owner, []string{opened.ViewID}, map[string]string{opened.ViewID: opened.PullCursor})
		for _, event := range reply.Events {
			if event.State != nil {
				require.Equal(t, PhaseDenied, event.State.Phase, "even an undated failure is private")
			}
		}
		require.Error(t, r.arm.Sync(page.ctx, opened.ViewID))
	})
}

func TestReadHandoffDeniesOnlyRefusedReader(t *testing.T) {
	for _, page := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			r := newReadRig(t)
			r.host.setDescriptors(inspectDescriptor(nil, 0))
			reader, other := r.window(), r.window()
			if page {
				r.windows.reach(reader.owner, &deliveredPage{deliveredWindow: r.told[reader.owner]})
			}
			binding := inspectBinding(instanceTarget())
			opened, kept := r.open(reader, binding), r.open(other, binding)
			r.sync(other, kept.ViewID)
			var events []Event
			if page {
				r.sync(reader, opened.ViewID)
				r.host.refuse(reader.owner)
				cursor := opened.PullCursor
				for range 2 {
					reply := r.delivery.Pull(reader.owner, []string{opened.ViewID}, map[string]string{opened.ViewID: cursor})
					events = append(events, reply.Events...)
					if next := reply.Cursors[opened.ViewID]; next != "" {
						cursor = next
					}
					synctest.Wait()
				}
			} else {
				r.host.refuse(reader.owner)
				r.arm.mu.Lock()
				view := r.arm.views[opened.ViewID]
				r.arm.mu.Unlock()
				require.NoError(t, view.sync())
				synctest.Wait()
				events = r.events(reader, opened.ViewID)
			}
			require.NotEmpty(t, events)
			for _, event := range events {
				require.Nil(t, event.Read)
			}
			require.GreaterOrEqual(t, len(events), 2)
			require.Equal(t, PhaseDenied, events[len(events)-2].State.Phase)
			require.Equal(t, resetClosed, events[len(events)-1].Reset.Reason)
			require.Equal(t, codeNotFound, resourcev2.ErrorCode(r.arm.Sync(reader.ctx, opened.ViewID)))
			r.sync(other, kept.ViewID)
			require.Equal(t, "first", valueText(t, r.events(other, kept.ViewID)[2]))
		})
	}
}

func TestReadABurstOfFiftyNudgesInOneIntervalMakesOneRunNowAndOneOwedAndNothingPolls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Types: []string{"widgets"}, Where: sdkaction.FollowEverywhere}, 1000))
		reader := r.window()
		binding := inspectBinding(instanceTarget())
		opened := r.open(reader, binding)
		synctest.Wait()
		require.Equal(t, 1, r.host.runCount(), "the first run does not wait for the interval")
		require.Equal(t, "snapshotAndUpdates", opened.Mode)
		follow := r.host.followOf(0)
		require.NotNil(t, follow.changes)
		up := r.upstream(binding, reader)

		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Equal(t, 1, r.host.runCount(), "nothing runs on a timer: the action is run again by a change of what it follows, and by nothing else")
		assert.Zero(t, r.delivery.Timers())

		hold := make(chan struct{})
		r.host.mu.Lock()
		r.host.hold = hold
		r.host.mu.Unlock()
		follow.changed(nil)
		synctest.Wait()
		assert.Equal(t, 2, r.host.runCount(), "a change after the interval runs at once")
		for range 49 {
			follow.changed(nil)
		}
		synctest.Wait()
		assert.Equal(t, 2, r.host.runCount(), "fifty changes while a run is in flight make no run of their own")

		close(hold)
		synctest.Wait()
		assert.Equal(t, 2, r.host.runCount(), "the run that is owed waits for the interval that began with the last run")
		up.mu.Lock()
		assert.NotNil(t, up.timer, "one timer waits for the run that is owed")
		up.mu.Unlock()

		time.Sleep(999 * time.Millisecond)
		synctest.Wait()
		assert.Equal(t, 2, r.host.runCount(), "not before the interval")
		time.Sleep(time.Millisecond)
		synctest.Wait()
		assert.Equal(t, 3, r.host.runCount(), "one run for the fifty changes")

		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Equal(t, 3, r.host.runCount())
		up.mu.Lock()
		assert.Nil(t, up.timer, "the timer ended with the run it waited for")
		up.mu.Unlock()
	})
}

func TestReadAnEqualAnswerIsNotToldAndADifferentOneIsNeverHeldBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Self: true}, 250))
		r.host.answer = func(n int) (resourcev2.Value, error) {
			return textValue([]string{"a", "a", "b", "b", "a"}[n-1]), nil
		}
		reader := r.window()
		binding := inspectBinding(instanceTarget())
		opened := r.open(reader, binding)
		r.sync(reader, opened.ViewID)
		follow := r.host.followOf(0)
		require.NotNil(t, follow.record, "a follow of the target's own record")
		assert.Equal(t, "w1", follow.record.Reference.Address.ID)

		told := func() int { return len(r.events(reader, opened.ViewID)) }
		before := told()
		for range 4 {
			time.Sleep(250 * time.Millisecond)
			follow.changed(nil)
			synctest.Wait()
		}
		events := r.events(reader, opened.ViewID)
		assert.Equal(t, 5, r.host.runCount())
		require.Equal(t, []string{KindChanges, KindChanges}, kindsOf(events[before:]), "the run that answered the same told nothing, and each that answered another was told")
		assert.Equal(t, "b", valueText(t, events[before]))
		assert.Equal(t, "a", valueText(t, events[before+1]))
		assert.Equal(t, []string{"3", "4"}, []string{events[before].Sequence, events[before+1].Sequence}, "the sequence counts what was told")
	})
}

func TestReadAnEqualAnswerIsToldAfterAFailedRunAndNotWhileSteadyARefreshIncluded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Self: true}, 250))
		r.host.answer = func(n int) (resourcev2.Value, error) {
			if n == 3 {
				return resourcev2.Value{}, resourcev2.NewError(codeForbidden, "private refusal")
			}
			return textValue("a"), nil
		}
		reader := r.window()
		opened := r.open(reader, inspectBinding(instanceTarget()))
		r.sync(reader, opened.ViewID)
		follow := r.host.followOf(0)
		require.NotNil(t, follow.record)
		changes := func() int {
			count := 0
			for _, event := range r.events(reader, opened.ViewID) {
				if event.Kind == KindChanges {
					count++
				}
			}
			return count
		}
		run := func() {
			time.Sleep(250 * time.Millisecond)
			follow.changed(nil)
			synctest.Wait()
		}

		run()
		assert.Equal(t, 0, changes(), "the same answer while steady is told to nobody")
		run()
		events := r.events(reader, opened.ViewID)
		require.Equal(t, PhaseFailed, events[len(events)-1].State.Phase)
		assert.Equal(t, 0, changes(), "a failed run tells a state, and no answer")
		run()
		assert.Equal(t, 1, changes(), "after a failed run the next answer is told, equal as it is")
		run()
		assert.Equal(t, 1, changes(), "and steady again")
		time.Sleep(ReadRefreshInterval)
		require.NoError(t, r.arm.Refresh(reader.ctx, opened.ViewID))
		synctest.Wait()
		assert.Equal(t, 1, changes(), "a refresh that the host takes, in steady state, tells an equal answer to nobody")
	})
}

func TestReadARefusesAnActionThatIsNotAFiniteReadWithNoQuestionAndNamesTheField(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for name, mutate := range map[string]func(*sdkaction.Descriptor){
			"a write":       func(d *sdkaction.Descriptor) { d.Effect = sdkaction.EffectWrite },
			"a destructive": func(d *sdkaction.Descriptor) { d.Effect = sdkaction.EffectDestructive },
			"a stream":      func(d *sdkaction.Descriptor) { d.Streaming = true },
			"a confirmed read": func(d *sdkaction.Descriptor) {
				d.Confirmation = &sdkaction.Confirmation{Title: "Sure?", Message: "", Label: "Yes"}
			},
		} {
			r := newReadRig(t)
			desc := inspectDescriptor(nil, 0)
			mutate(&desc)
			r.host.setDescriptors(desc)
			reader := r.window()
			_, err := r.arm.Open(reader.ctx, inspectBinding(instanceTarget()), Reader{})
			require.Error(t, err, name)
			assert.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err), name)
			assert.Contains(t, messageOf(t, err), "\"action\"", name)
			assert.NotContains(t, messageOf(t, err), readAction, name+": the refusal never repeats a value of the binding")
			assert.Empty(t, r.host.upstreams, name+": nothing is run and no upstream is made")
			assert.Zero(t, r.host.runCount(), name)
		}
		r := newReadRig(t)
		reader := r.window()
		_, err := r.arm.Open(reader.ctx, inspectBinding(instanceTarget()), Reader{})
		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err), "an action that the target does not offer")
		_, err = r.arm.Open(reader.ctx, inspectBinding(instanceTarget()), Reader{TargetID: "label"})
		assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "a read binding holds no resolved target")
	})
}

func TestReadFollowedTypesMustBeInTheConnectionsCatalogAndScopeIsWhatTheDeclarationSays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scopeOf := func(dimension string, values ...string) resourcev2.QueryScope {
			return resourcev2.QueryScope{{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: &values}}
		}
		for name, test := range map[string]struct {
			catalog resourcev2.Catalog
			follows *sdkaction.Follows
			target  ActionTarget
			want    resourcev2.QueryScope
			refused bool
		}{
			"everywhere": {widgetCatalog(), &sdkaction.Follows{Types: []string{"widgets", "gadgets"}, Where: sdkaction.FollowEverywhere}, instanceTarget(), nil, false},
			"the scope of the instance": {
				widgetCatalog("namespace"), &sdkaction.Follows{Types: []string{"widgets"}, Where: sdkaction.FollowTarget}, instanceTarget(), scopeOf("namespace", "ns1"), false,
			},
			"the scope that the target names": {
				widgetCatalog("namespace"), &sdkaction.Follows{Types: []string{"widgets"}, Where: sdkaction.FollowNamed, Dimension: "namespace"}, instanceTarget(), scopeOf("namespace", "w1"), false,
			},
			"a type the connection does not have": {widgetCatalog(), &sdkaction.Follows{Types: []string{"widgets", "doodads"}, Where: sdkaction.FollowEverywhere}, instanceTarget(), nil, true},
			"a type that has not the dimension":   {widgetCatalog(), &sdkaction.Follows{Types: []string{"widgets"}, Where: sdkaction.FollowNamed, Dimension: "namespace"}, instanceTarget(), nil, true},
		} {
			r := newReadRig(t)
			r.host.catalog = test.catalog
			r.host.setDescriptors(inspectDescriptor(test.follows, 0))
			reader := r.window()
			_, err := r.arm.Open(reader.ctx, inspectBinding(test.target), Reader{})
			if test.refused {
				require.Error(t, err, name)
				assert.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err), name)
				assert.Contains(t, messageOf(t, err), "\"action\"", name)
				assert.Empty(t, r.host.upstreams, name)
				assert.Empty(t, r.host.follows, name)
				continue
			}
			require.NoError(t, err, name)
			synctest.Wait()
			require.Len(t, r.host.follows, 1, name)
			changes := r.host.followOf(0).changes
			require.NotNil(t, changes, name)
			require.Len(t, changes.Connections, 1, name)
			assert.Equal(t, "c1", changes.Connections[0].Connection, name)
			assert.Equal(t, test.follows.Types, changes.Connections[0].Types, name)
			assert.Equal(t, test.want, changes.Connections[0].Scope, name)
		}
	})
}

func TestReadTheOpenerClosingFirstKeepsTheBindingForTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Self: true}, 250))
		r.host.answer = func(n int) (resourcev2.Value, error) { return textValue([]string{"a", "b"}[min(n, 2)-1]), nil }
		opener, other := r.window(), r.window()
		binding := inspectBinding(instanceTarget())
		first, second := r.open(opener, binding), r.open(other, binding)
		r.sync(opener, first.ViewID)
		r.sync(other, second.ViewID)

		r.arm.RetireOwner(opener.owner)
		_, err := r.arm.Open(opener.ctx, binding, Reader{})
		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err), "a window that was retired opens nothing")
		synctest.Wait()
		assert.False(t, r.host.isStopped(0), "the follow is the upstream's, and the upstream stays for the reader that is left")

		time.Sleep(time.Second)
		r.host.followOf(0).changed(nil)
		synctest.Wait()
		events := r.events(other, second.ViewID)
		require.Equal(t, []string{kindSnapshot, kindSnapshotEnd, KindChanges}, kindsOf(events), "the reader that is left hears the next answer")
		assert.Equal(t, "b", valueText(t, events[2]))
		assert.Equal(t, 2, r.host.runCount(), "the run did not end with the window that opened the upstream")

		require.NoError(t, r.arm.Close(other.ctx, second.ViewID))
		synctest.Wait()
		assert.True(t, r.host.isStopped(0), "the last reader to leave ends the follow")
		assert.Nil(t, r.upstream(binding, other), "and the upstream")
		assert.Zero(t, r.delivery.Timers())
	})
}

func TestReadRefusesPluginAudiencesBeforeIssuingAnUpstream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		ui := invocation.ForPluginUI(readPlugin, invocation.ForWindow(nil, "", nil).Principal())
		for _, ctx := range []context.Context{pluginCaller(t, readPlugin).ctx, ui.Context(t.Context())} {
			_, err := r.arm.Open(ctx, inspectBinding(instanceTarget()), Reader{})
			require.Equal(t, codeForbidden, resourcev2.ErrorCode(err))
			require.Equal(t, "Read bindings are not opened for this caller.", messageOf(t, err))
		}
		require.Empty(t, r.host.upstreams)
		require.Empty(t, r.host.audit)
	})
}

func TestReadAuditPairsOneStartAndEndAcrossWindowsAndReruns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Self: true}, 250))
		first, other := r.window(), r.window()
		binding := inspectBinding(instanceTarget())
		binding.Params = textValue("private input")
		start := ReadAudit{Audience: access.AudienceOf(first.scope.Principal()), Window: first.owner, Plugin: readPlugin, Connection: "c1", Action: readAction, Started: true}
		end := start
		end.Started = false
		a, b := r.open(first, binding), r.open(other, binding)
		synctest.Wait()
		require.NoError(t, r.arm.Close(first.ctx, a.ViewID))
		time.Sleep(time.Second)
		r.host.followOf(0).changed(nil)
		synctest.Wait()
		require.Equal(t, 2, r.host.runCount())
		require.Equal(t, []ReadAudit{start}, r.host.audit)
		require.NoError(t, r.arm.Close(other.ctx, b.ViewID))
		require.Equal(t, []ReadAudit{start, end}, r.host.audit)
	})
}

func TestReadAReaderWhoseAccessLapsedIsRetiredAloneToldItWasDeniedAndNeverGivenTheNextAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Self: true}, 250))
		r.host.answer = func(n int) (resourcev2.Value, error) { return textValue([]string{"a", "b"}[min(n, 2)-1]), nil }
		kept, lapsed := r.window(), r.window()
		binding := inspectBinding(instanceTarget())
		keptView, lapsedView := r.open(kept, binding), r.open(lapsed, binding)
		r.sync(kept, keptView.ViewID)
		r.sync(lapsed, lapsedView.ViewID)

		r.host.refuse(lapsed.owner)
		time.Sleep(time.Second)
		r.host.followOf(0).changed(nil)
		synctest.Wait()

		events := r.events(lapsed, lapsedView.ViewID)
		require.Equal(t, []string{kindSnapshot, kindSnapshotEnd, kindStatus, KindReset}, kindsOf(events), "the reader is told that it was denied, and that its view closed")
		for _, event := range events[2:] {
			assert.Nil(t, event.Read, "it is given nothing of the answer it lost access to")
		}
		assert.Equal(t, PhaseDenied, events[2].State.Phase)
		assert.Equal(t, "FORBIDDEN", events[2].State.Error.Code)
		assert.Equal(t, resetClosed, events[3].Reset.Reason)
		keptEvents := r.events(kept, keptView.ViewID)
		require.Equal(t, []string{kindSnapshot, kindSnapshotEnd, KindChanges}, kindsOf(keptEvents), "the upstream stays for the others, who hear the answer")
		assert.Equal(t, "b", valueText(t, keptEvents[2]))
		assert.NotNil(t, r.upstream(binding, kept))
		assert.False(t, r.host.isStopped(0))
	})
}

func TestReadAForeignViewIdAnswersAsAnAbsentOneDoesAndAsksTheHostNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		owner, stranger := r.window(), r.window()
		opened := r.open(owner, inspectBinding(instanceTarget()))
		synctest.Wait()
		r.host.mu.Lock()
		asked := len(r.host.admitted)
		r.host.mu.Unlock()

		for name, call := range map[string]func(context.Context, string) error{
			"sync":    r.arm.Sync,
			"refresh": r.arm.Refresh,
			"visible": func(ctx context.Context, id string) error { return r.arm.Visible(ctx, id, true) },
		} {
			foreign, absent := call(stranger.ctx, opened.ViewID), call(stranger.ctx, "no-such-view")
			require.Error(t, foreign, name)
			assert.Equal(t, resourcev2.ErrorCode(absent), resourcev2.ErrorCode(foreign), name)
			assert.Equal(t, absent.Error(), foreign.Error(), name)
		}
		require.NoError(t, r.arm.Close(stranger.ctx, opened.ViewID), "an id that is another window's is no error and no effect")
		require.NoError(t, r.arm.Close(stranger.ctx, "no-such-view"))
		r.host.mu.Lock()
		assert.Len(t, r.host.admitted, asked, "the host was asked about no foreign id")
		r.host.mu.Unlock()
		assert.NotNil(t, r.upstream(inspectBinding(instanceTarget()), owner), "and the view is still the owner's")
		require.NoError(t, r.arm.Sync(owner.ctx, opened.ViewID))
	})
}

func TestReadAFailedRunKeepsTheLastAnswerSaysItFailedInTheHostsWordsAndARecoveryIsTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Types: []string{"widgets"}, Where: sdkaction.FollowEverywhere}, 250))
		secret := "dial tcp 10.1.2.3: secret path /etc/shadow"
		r.host.answer = func(n int) (resourcev2.Value, error) {
			switch n {
			case 2:
				return resourcev2.Value{}, resourcev2.NewError("UNAVAILABLE", secret)
			case 3:
				return resourcev2.Value{}, resourcev2.NewError("UNAVAILABLE", secret)
			}
			return textValue("a"), nil
		}
		reader := r.window()
		binding := inspectBinding(instanceTarget())
		opened := r.open(reader, binding)
		r.sync(reader, opened.ViewID)
		follow := r.host.followOf(0)

		time.Sleep(time.Second)
		follow.changed(nil)
		synctest.Wait()
		events := r.events(reader, opened.ViewID)
		require.Equal(t, []string{kindSnapshot, kindSnapshotEnd, kindStatus}, kindsOf(events), "the failure is a state, and no answer is told")
		state := events[2].State
		assert.Equal(t, PhaseUnavailable, state.Phase)
		assert.Equal(t, FreshnessStale, state.Freshness)
		assert.False(t, state.AsOf.IsZero(), "the answer the reader holds is dated")
		assert.Equal(t, "UNAVAILABLE", state.Error.Code)
		for _, event := range events {
			// What a page reads of an event: its state, its status and its answer.
			for _, told := range []any{event.State, event.Status, event.Read} {
				raw, err := json.Marshal(told)
				require.NoError(t, err)
				assert.NotContains(t, string(raw), "secret", "what a plugin wrote of a failure never reaches a page")
				assert.NotContains(t, string(raw), "10.1.2.3")
			}
		}

		time.Sleep(time.Second)
		follow.changed(nil)
		synctest.Wait()
		assert.Len(t, r.events(reader, opened.ViewID), 3, "the same failure again tells nothing")

		time.Sleep(time.Second)
		follow.changed(nil)
		synctest.Wait()
		events = r.events(reader, opened.ViewID)
		require.Equal(t, []string{kindSnapshot, kindSnapshotEnd, kindStatus, KindChanges, kindStatus}, kindsOf(events), "the answer after the recovery is told though it is the one the reader holds, and before the state that says ready")
		assert.Equal(t, PhaseReady, events[4].State.Phase)
		assert.Equal(t, FreshnessLive, events[4].State.Freshness)
	})
}

func TestReadRefreshAlsoFloorsFailedRunsAndRecovers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		r.host.answer = func(n int) (resourcev2.Value, error) {
			if n == 1 {
				return resourcev2.Value{}, resourcev2.NewError(codeForbidden, "private refusal")
			}
			return textValue("recovered"), nil
		}
		reader := r.window()
		opened := r.open(reader, inspectBinding(instanceTarget()))
		r.sync(reader, opened.ViewID)
		end := r.events(reader, opened.ViewID)[1]
		require.Equal(t, PhaseFailed, end.State.Phase)
		require.Equal(t, "PROVIDER_ERROR", end.Status.Error.Code)
		require.Equal(t, "The read action was refused.", end.Status.Error.Message)
		time.Sleep(ReadRefreshInterval - time.Nanosecond)
		require.NoError(t, r.arm.Refresh(reader.ctx, opened.ViewID))
		synctest.Wait()
		require.Equal(t, 1, r.host.runCount())
		time.Sleep(time.Nanosecond)
		require.NoError(t, r.arm.Refresh(reader.ctx, opened.ViewID))
		synctest.Wait()
		events := r.events(reader, opened.ViewID)
		require.Equal(t, "recovered", valueText(t, events[2]))
		require.Equal(t, PhaseReady, events[3].State.Phase)
	})
}

func TestReadNotFoundClearsTheAnswerAndRecoveryRepublishesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		r.host.answer = func(n int) (resourcev2.Value, error) {
			if n == 2 {
				return resourcev2.Value{}, resourcev2.NewError(codeNotFound, "private")
			}
			return textValue("same"), nil
		}
		reader := r.window()
		opened := r.open(reader, inspectBinding(instanceTarget()))
		r.sync(reader, opened.ViewID)
		refresh := func() {
			time.Sleep(ReadRefreshInterval)
			require.NoError(t, r.arm.Refresh(reader.ctx, opened.ViewID))
			synctest.Wait()
		}
		refresh()
		gone := r.events(reader, opened.ViewID)[2]
		require.Equal(t, PhaseNotFound, gone.State.Phase)
		require.Equal(t, string(SessionFailed), gone.Status.State)
		require.Equal(t, codeNotFound, gone.Status.Error.Code)
		r.sync(reader, opened.ViewID)
		require.Nil(t, r.events(reader, opened.ViewID)[3].Read)
		refresh()
		require.Equal(t, "same", valueText(t, r.events(reader, opened.ViewID)[5]))
	})
}

func TestReadARefreshIsServedByARunThatBeganLessThanFiveSecondsAgoAndOtherwiseRunsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		first, second := r.window(), r.window()
		binding := inspectBinding(instanceTarget())
		a, b := r.open(first, binding), r.open(second, binding)
		synctest.Wait()

		require.NoError(t, r.arm.Refresh(first.ctx, a.ViewID))
		synctest.Wait()
		assert.Equal(t, 1, r.host.runCount(), "a run that began a moment ago serves the reader that asks now")

		time.Sleep(ReadRefreshInterval)
		require.NoError(t, r.arm.Refresh(first.ctx, a.ViewID))
		require.NoError(t, r.arm.Refresh(second.ctx, b.ViewID))
		require.NoError(t, r.arm.Refresh(first.ctx, a.ViewID))
		synctest.Wait()
		assert.Equal(t, 2, r.host.runCount(), "after five seconds a refresh runs the action once, for every reader")
		assert.Zero(t, r.delivery.Timers())
	})
}

func TestReadAnActionThatDescribedItselfAgainIsFoundAgainAndNeverRunOnTheOldPin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		r.host.answer = func(n int) (resourcev2.Value, error) {
			if n == 1 {
				// The plugin changed what it says of the action after it was checked: the hub says so, and the host finds it again.
				changed := inspectDescriptor(nil, 0)
				changed.Label = "Inspect again"
				r.host.setDescriptors(changed)
				return resourcev2.Value{}, resourcev2.NewError(codeResetRequired, "the registry changed")
			}
			return textValue("second"), nil
		}
		reader := r.window()
		opened := r.open(reader, inspectBinding(instanceTarget()))
		r.sync(reader, opened.ViewID)

		require.Equal(t, 2, r.host.runCount(), "the run is made again on the description that is current")
		require.NotNil(t, r.host.runs[0].ExpectedDescriptor)
		assert.Equal(t, "Inspect", r.host.runs[0].ExpectedDescriptor.Label)
		assert.Equal(t, "Inspect again", r.host.runs[1].ExpectedDescriptor.Label, "pinned to what was found, never to what was first checked")
		assert.Equal(t, "second", valueText(t, r.events(reader, opened.ViewID)[0]))

		r2 := newReadRig(t)
		r2.host.setDescriptors(inspectDescriptor(nil, 0))
		r2.host.answer = func(int) (resourcev2.Value, error) {
			write := inspectDescriptor(nil, 0)
			write.Effect = sdkaction.EffectWrite
			r2.host.setDescriptors(write)
			return resourcev2.Value{}, resourcev2.NewError(codeResetRequired, "the registry changed")
		}
		reader2 := r2.window()
		opened2 := r2.open(reader2, inspectBinding(instanceTarget()))
		r2.sync(reader2, opened2.ViewID)
		assert.Equal(t, 1, r2.host.runCount(), "an action that became a write is never run by a binding")
		events := r2.events(reader2, opened2.ViewID)
		assert.Equal(t, PhaseFailed, events[1].State.Phase)
		assert.Equal(t, "UNSUPPORTED", events[1].State.Error.Code)
	})
}

func TestReadAnAnswerOverTheBoundFailsTheRunAndKeepsTheLastAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Types: []string{"widgets"}, Where: sdkaction.FollowEverywhere}, 250))
		r.host.answer = func(n int) (resourcev2.Value, error) {
			if n == 1 {
				return textValue("small"), nil
			}
			return textValue(strings.Repeat("x", MaxReadAnswerBytes)), nil
		}
		reader := r.window()
		opened := r.open(reader, inspectBinding(instanceTarget()))
		r.sync(reader, opened.ViewID)
		time.Sleep(time.Second)
		r.host.followOf(0).changed(nil)
		synctest.Wait()

		events := r.events(reader, opened.ViewID)
		require.Equal(t, []string{kindSnapshot, kindSnapshotEnd, kindStatus}, kindsOf(events))
		assert.Equal(t, PhaseFailed, events[2].State.Phase)
		assert.Equal(t, "RESOURCE_LIMIT", events[2].State.Error.Code)
		assert.Nil(t, events[2].Read, "the answer that was too long is told to no one")
		assert.Equal(t, "small", valueText(t, events[0]), "the reader still holds the answer of the run before")
	})
}

func TestReadAFollowThatEndsLeavesTheAnswerStaleAndARefreshReadsItAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Types: []string{"widgets"}, Where: sdkaction.FollowEverywhere}, 250))
		reader := r.window()
		opened := r.open(reader, inspectBinding(instanceTarget()))
		r.sync(reader, opened.ViewID)
		r.host.followOf(0).changed(errors.New("the watch ended"))
		synctest.Wait()

		events := r.events(reader, opened.ViewID)
		require.Equal(t, []string{kindSnapshot, kindSnapshotEnd, kindStatus}, kindsOf(events))
		assert.Equal(t, PhaseReady, events[2].State.Phase)
		assert.Equal(t, FreshnessStale, events[2].State.Freshness, "nothing keeps the answer current any more")
		assert.Equal(t, SessionFinished, SessionState(events[2].Status.State))
		assert.Equal(t, 1, r.host.runCount(), "a follow that ended owes no run: nothing polls")
	})
}

func TestReadAFollowThatCannotStartLeavesTheBindingRunningOnceAndStale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.followErr = errors.New("no watch")
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Types: []string{"widgets"}, Where: sdkaction.FollowEverywhere}, 250))
		reader := r.window()
		opened := r.open(reader, inspectBinding(instanceTarget()))
		r.sync(reader, opened.ViewID)
		events := r.events(reader, opened.ViewID)
		require.Len(t, events, 2)
		assert.Equal(t, FreshnessStale, events[1].State.Freshness)
		assert.Equal(t, PhaseReady, events[1].State.Phase)
	})
}

func TestReadFollowWithoutCoverageIsStaleWithAReason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Types: []string{"widgets", "gadgets"}, Where: sdkaction.FollowEverywhere}, 0))
		r.host.catalog = widgetCatalog()
		r.host.followErr = graphquery.ErrFollowNotCovered
		reader := r.window()
		opened := r.open(reader, inspectBinding(instanceTarget()))
		r.sync(reader, opened.ViewID)
		end := r.events(reader, opened.ViewID)[1]
		require.Equal(t, FreshnessStale, end.State.Freshness)
		require.Equal(t, "Changes to a followed resource type are not being recorded.", end.State.Error.Message)
		r.host.followErr = nil
		time.Sleep(ReadRefreshInterval)
		require.NoError(t, r.arm.Refresh(reader.ctx, opened.ViewID))
		synctest.Wait()
		events := r.events(reader, opened.ViewID)
		require.Equal(t, FreshnessLive, events[len(events)-1].State.Freshness)
		r.host.followOf(0).changed(graphquery.ErrFollowNotCovered)
		synctest.Wait()
		events = r.events(reader, opened.ViewID)
		require.Equal(t, end.State.Error, events[len(events)-1].State.Error)
	})
}

func TestReadOwnerShareCountsDistinctBindingsIncludingJoins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		first, other := r.window(), r.window()
		binding := func(n int) ReadBinding {
			b := inspectBinding(instanceTarget())
			b.Params = textValue(strconv.Itoa(n))
			return b
		}
		a := r.open(first, binding(0))
		b := r.open(first, binding(0))
		for i := 1; i < MaxReadUpstreamsOwner; i++ {
			r.open(first, binding(i))
		}
		next := binding(MaxReadUpstreamsOwner)
		refuse := func(reader caller, ask ReadBinding) string {
			t.Helper()
			_, err := r.arm.Open(reader.ctx, ask, Reader{})
			require.Equal(t, codeResourceLimit, resourcev2.ErrorCode(err))
			return messageOf(t, err)
		}
		reason := refuse(first, next)
		r.open(other, next)
		require.Equal(t, reason, refuse(first, next), "joining another window's binding still costs a slot")
		require.NoError(t, r.arm.Close(first.ctx, a.ViewID))
		require.Equal(t, reason, refuse(first, next))
		require.NoError(t, r.arm.Close(first.ctx, b.ViewID))
		r.open(first, next)
		r.arm.RetireOwner(first.owner)
		r.arm.RetireOwner(other.owner)
		// Four full shares exhaust the plugin's upstreams, but not the ability to join.
		for window := range 4 {
			other = r.window()
			for i := range MaxReadUpstreamsOwner {
				r.open(other, binding(window*MaxReadUpstreamsOwner+i))
			}
			require.Equal(t, reason, refuse(other, binding(-1)))
		}
		outsider := r.window()
		require.Equal(t, reason, refuse(outsider, binding(-1)))
		r.open(outsider, binding(0))
		r.arm.RetireOwner(other.owner)
		r.open(outsider, binding(-1))
	})
}

func TestReadDuplicateViewsStillCountAgainstTheWindowViewLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		reader := r.window()
		binding := inspectBinding(instanceTarget())
		var opened Opened
		for range MaxWindowViews {
			opened = r.open(reader, binding)
		}
		_, err := r.arm.Open(reader.ctx, binding, Reader{})
		require.Equal(t, codeResourceLimit, resourcev2.ErrorCode(err))
		require.NoError(t, r.arm.Close(reader.ctx, opened.ViewID))
		r.open(reader, binding)
		synctest.Wait()
		require.Equal(t, 1, r.host.runCount())
	})
}

func TestReadAPanelThatStaysHiddenHasItsViewClosedAndTheUpstreamGoesWithItsLastView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		reader := r.window()
		opened := r.open(reader, inspectBinding(instanceTarget()))
		require.Equal(t, 1, r.slotsHeld(reader))
		require.Equal(t, 1, r.upstreamCount())

		require.NoError(t, r.arm.Visible(reader.ctx, opened.ViewID, false))
		time.Sleep(HiddenPause - time.Nanosecond)
		synctest.Wait()
		assert.Equal(t, 1, r.viewCount(reader), "a panel that has been hidden for less than the pause keeps its view")
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		assert.Zero(t, r.viewCount(reader), "the pause ended: the view is closed")
		assert.Zero(t, r.upstreamCount(), "and its upstream with it, which was its last view")
		assert.Zero(t, r.slotsHeld(reader), "and the window gets back its place")

		told := len(r.events(reader, opened.ViewID))
		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Len(t, r.events(reader, opened.ViewID), told, "a view that was closed for its hidden panel is told nothing, and is told no word of its close")
		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(r.arm.Visible(reader.ctx, opened.ViewID, true)), "and a reader that is shown again asks for a view again")
		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(r.arm.Sync(reader.ctx, opened.ViewID)))
		require.NoError(t, r.arm.Close(reader.ctx, opened.ViewID), "and its own close closes nothing twice")
		assert.Zero(t, r.slotsHeld(reader))
	})
}

func TestReadAPanelThatIsShownAgainWithinThePauseKeepsItsViewAndAHiddenOneLeavesTheUpstreamToTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		reader := r.window()
		binding := inspectBinding(instanceTarget())
		hidden := r.open(reader, binding)
		shown := r.open(reader, binding)
		require.Equal(t, 1, r.upstreamCount(), "two views of one binding share an upstream")

		require.NoError(t, r.arm.Visible(reader.ctx, hidden.ViewID, false))
		time.Sleep(HiddenPause - time.Nanosecond)
		require.NoError(t, r.arm.Visible(reader.ctx, hidden.ViewID, true))
		time.Sleep(10 * HiddenPause)
		synctest.Wait()
		assert.Equal(t, 2, r.viewCount(reader), "the pause that was ended by showing the panel closes nothing")

		require.NoError(t, r.arm.Visible(reader.ctx, hidden.ViewID, false))
		time.Sleep(HiddenPause)
		synctest.Wait()
		assert.Equal(t, 1, r.viewCount(reader), "the panel that stayed hidden has its view closed")
		assert.Equal(t, 1, r.upstreamCount(), "and the upstream stays for the reader that is shown")
		require.NoError(t, r.arm.Visible(reader.ctx, shown.ViewID, true))
	})
}
