package viewdata

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The schema arm (schema.go): one upstream for each key, one read for every reader of it, and a read again only when the catalog says its revision changed. Every test runs in a
// bubble with the arm's clock and the delivery's clock moved by hand: nothing waits for time, and what the goroutines of the arm made is settled with synctest.Wait.

// fakeSchemaOwner is the catalog of a test: it admits, makes readers, and counts what it was asked.
type fakeSchemaOwner struct {
	boundary *invocation.Boundary

	mu      sync.Mutex
	refused map[string]error
	script  func(read int) (SchemaPayload, error)
	made    []*fakeSchemaReader
	opening chan struct{}
}

// schemaAuthorizer is the host's policy in a test: it refuses the owners that the test says it refuses.
type schemaAuthorizer struct{ owner *fakeSchemaOwner }

func (a schemaAuthorizer) Authorize(principal invocation.Principal, _ string, _ invocation.Target) error {
	a.owner.mu.Lock()
	defer a.owner.mu.Unlock()
	return a.owner.refused[principal.Owner()]
}

func newFakeSchemaOwner() *fakeSchemaOwner {
	o := &fakeSchemaOwner{refused: make(map[string]error), script: func(int) (SchemaPayload, error) { return widgetAnswer("a"), nil }}
	o.boundary = invocation.NewBoundary(schemaAuthorizer{owner: o})
	return o
}

func (o *fakeSchemaOwner) Admit(ctx context.Context, binding SchemaBinding) (context.Context, error) {
	return o.boundary.Admit(ctx, "resource.ResolveEditorSchema", invocation.Target{Provider: binding.Plugin, Connection: binding.Connection, ResourceType: binding.Type})
}

func (o *fakeSchemaOwner) Reader(_ context.Context, audience access.Audience, binding SchemaBinding) (SchemaReader, error) {
	if o.opening != nil {
		<-o.opening
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	reader := &fakeSchemaReader{owner: o, binding: binding, audience: audience}
	o.made = append(o.made, reader)
	return reader, nil
}

func (o *fakeSchemaOwner) refuse(owner string, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err == nil {
		delete(o.refused, owner)
		return
	}
	o.refused[owner] = err
}

func (o *fakeSchemaOwner) answers(script func(read int) (SchemaPayload, error)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.script = script
}

func (o *fakeSchemaOwner) readers() []*fakeSchemaReader {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]*fakeSchemaReader(nil), o.made...)
}

type fakeSchemaReader struct {
	owner    *fakeSchemaOwner
	binding  SchemaBinding
	audience access.Audience

	mu      sync.Mutex
	reads   int
	ctxs    []context.Context
	changed func()
	retired func()
	stopped bool
	closed  bool
}

func (r *fakeSchemaReader) Read(ctx context.Context, _ bool) (SchemaPayload, error) {
	r.mu.Lock()
	r.reads++
	read := r.reads
	r.ctxs = append(r.ctxs, ctx)
	r.mu.Unlock()
	r.owner.mu.Lock()
	script := r.owner.script
	r.owner.mu.Unlock()
	return script(read)
}

func (r *fakeSchemaReader) Current() bool { return true }

func (r *fakeSchemaReader) Follow(changed, retired func()) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.changed, r.retired = changed, retired
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.stopped = true
	}
}

func (r *fakeSchemaReader) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
}

// catalogChanged is the catalog telling the reader that the revision of the plugin's catalog changed.
func (r *fakeSchemaReader) catalogChanged() {
	r.mu.Lock()
	changed := r.changed
	r.mu.Unlock()
	changed()
}

func (r *fakeSchemaReader) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads
}

func (r *fakeSchemaReader) ended() (bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopped, r.closed
}

func widgetAnswer(observation string) SchemaPayload {
	var answer SchemaPayload
	answer.Type, answer.Observation, answer.Status, answer.Root = "widgets", observation, SchemaAvailable, "#/definitions/n1"
	answer.Target = resourcev2.SchemaTarget{Representation: &resourcev2.Representation{ID: "yaml", Revision: "1"}, Auxiliary: nil}
	answer.Document = &SchemaDocument{DocumentID: observation, Schema: json.RawMessage(`{"type":"object"}`)}
	return answer
}

func acmeSchema(path string) SchemaBinding {
	return SchemaBinding{Plugin: "acme", Connection: "c1", Type: "widgets", Path: path}
}

type schemaTestWindow struct {
	application.Window
	id uint
}

func (w *schemaTestWindow) ID() uint { return w.id }

func (*schemaTestWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

// schemaRig is an arm on the delivery of a test, with the windows that read it.
type schemaRig struct {
	t       *testing.T
	d       *deliveryUnderTest
	owner   *fakeSchemaOwner
	arm     *SchemaArm
	service *Service
	windows invocation.AuthenticatedWindows
}

func newSchemaRig(t *testing.T, options ...AnswerOption) *schemaRig {
	t.Helper()
	d := newDeliveryUnderTest()
	owner := newFakeSchemaOwner()
	arm := NewSchemaArm(owner, d.Delivery, append([]AnswerOption{WithAnswerClock(d.clock.Now)}, options...)...)
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	return &schemaRig{t: t, d: d, owner: owner, arm: arm, service: NewService(windows, &fakePuller{}, arm), windows: windows}
}

// schemaWindow is a native window of a test: the context of its calls, its owner, and what it was told.
type schemaWindow struct {
	ctx       context.Context
	principal invocation.Principal
	owner     string
	told      *deliveredWindow
}

func (r *schemaRig) window(id uint) *schemaWindow {
	r.t.Helper()
	window := &schemaTestWindow{Window: nil, id: id}
	base := invocation.WithNativeWindowID(context.WithValue(r.t.Context(), application.WindowKey, window), window.ID())
	_, scope, err := r.windows.AdmitCaller(base)
	require.NoError(r.t, err)
	told, principal := newDeliveredWindow(), scope.Principal()
	r.d.windows.reach(principal.Owner(), told)
	return &schemaWindow{ctx: scope.Context(base), principal: principal, owner: principal.Owner(), told: told}
}

// forbidden is the host's refusal of a caller.
func forbidden() error { return apperror.Forbidden("Access denied", "The operation is not permitted.") }

// open opens a view for the window and asks it to sync, as the runtime does.
func (r *schemaRig) open(w *schemaWindow, binding SchemaBinding) Opened {
	r.t.Helper()
	opened, err := r.service.Open(w.ctx, OpenRequest{Binding: encode(r.t, binding)})
	require.NoError(r.t, err)
	require.NoError(r.t, r.service.Sync(w.ctx, opened.ViewID))
	return opened
}

// events are what the window was told of a view, in order.
func (w *schemaWindow) events(view string) []Event {
	w.told.mu.Lock()
	defer w.told.mu.Unlock()
	var told []Event
	for _, batch := range w.told.batches {
		for _, event := range batch {
			if event.ViewID == view {
				told = append(told, event)
			}
		}
	}
	return told
}

// answers are the observations of the answers that the window was told of a view: one for each event that carried one.
func (w *schemaWindow) answers(view string) []string {
	var told []string
	for _, event := range w.events(view) {
		if event.Schema != nil {
			told = append(told, event.Schema.Observation)
		}
	}
	return told
}

func (w *schemaWindow) lastState(view string) DataState {
	events := w.events(view)
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].State != nil {
			return *events[i].State
		}
	}
	return DataState{}
}

func TestSchemaWindowRetiredWhileOpening(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		w := rig.window(1)
		rig.owner.opening = make(chan struct{})
		result := make(chan error, 1)
		go func() {
			_, err := rig.arm.Open(w.ctx, acmeSchema(""), Reader{})
			result <- err
		}()
		synctest.Wait()
		rig.arm.RetireOwner(w.owner)
		close(rig.owner.opening)
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(<-result))
		require.Zero(t, rig.arm.Upstreams())
		readers := rig.owner.readers()
		require.Len(t, readers, 1)
		_, closed := readers[0].ended()
		require.True(t, closed)
		require.Zero(t, readers[0].count())
		_, err := rig.arm.Open(w.ctx, acmeSchema(""), Reader{})
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	})
}

func TestSchemaRetirementDropsQueuedAndInFlightAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		w := rig.window(1)
		rig.d.windows.reach(w.owner, &deliveredPage{deliveredWindow: w.told})
		view := rig.open(w, acmeSchema(""))
		synctest.Wait()
		first := rig.d.pageBatch(w.owner, view.ViewID, view.PullCursor)
		require.Equal(t, "a", first.Events[len(first.Events)-1].Schema.Observation)
		reader := rig.owner.readers()[0]
		release := make(chan struct{})
		rig.owner.answers(func(int) (SchemaPayload, error) {
			<-release
			return widgetAnswer("late"), nil
		})
		reader.catalogChanged()
		synctest.Wait()
		reader.retired()
		close(release)
		synctest.Wait()
		cursor := view.PullCursor // Retry the lost reply, then acknowledge the retirement before syncing again.
		for _, sync := range []bool{false, true} {
			if sync {
				require.NoError(t, rig.arm.Sync(w.ctx, view.ViewID))
				synctest.Wait()
			}
			batch := rig.d.pageBatch(w.owner, view.ViewID, cursor)
			cursor = batch.Cursors[view.ViewID]
			events := batch.Events
			require.NotEmpty(t, events)
			for _, event := range events {
				require.Nil(t, event.Schema)
			}
			last := events[len(events)-1]
			require.NotNil(t, last.State)
			require.Equal(t, PhaseUnavailable, last.State.Phase)
			require.True(t, last.State.AsOf.IsZero())
		}
	})
}

func TestSchemaJoinRetriesFailedReadOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		first, second := rig.window(1), rig.window(2)
		release := make(chan struct{})
		rig.owner.answers(func(read int) (SchemaPayload, error) {
			if read == 1 {
				return SchemaPayload{}, resourcev2.NewError("UNAVAILABLE", "down")
			}
			<-release
			return widgetAnswer("back"), nil
		})
		one := rig.open(first, acmeSchema(""))
		synctest.Wait()
		require.Equal(t, PhaseUnavailable, first.lastState(one.ViewID).Phase)
		reader := rig.owner.readers()[0]
		rig.d.clock.advance(time.Hour)
		require.Equal(t, 1, reader.count(), "no retry timer")
		two := rig.open(second, acmeSchema(""))
		synctest.Wait()
		rig.open(second, acmeSchema(""))
		close(release)
		synctest.Wait()
		require.Equal(t, 2, reader.count(), "joins during the retry share it")
		require.Equal(t, []string{"back"}, first.answers(one.ViewID))
		require.Equal(t, []string{"back"}, second.answers(two.ViewID))
	})
}

func TestSchemaFirstDeliveryRefusedIsTerminalControl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		w := rig.window(1)
		rig.d.windows.reach(w.owner, &deliveredPage{deliveredWindow: w.told})
		view, err := rig.arm.Open(w.ctx, acmeSchema(""), Reader{})
		require.NoError(t, err)
		synctest.Wait()
		require.NoError(t, rig.arm.Sync(w.ctx, view.ViewID))
		synctest.Wait()
		rig.owner.refuse(w.owner, forbidden())
		events := rig.d.pageBatch(w.owner, view.ViewID, view.PullCursor).Events
		synctest.Wait()
		if len(events) == 0 {
			events = rig.d.pageBatch(w.owner, view.ViewID, view.PullCursor).Events
		}
		require.Len(t, events, 1)
		require.Nil(t, events[0].Schema)
		require.Equal(t, PhaseDenied, events[0].State.Phase)
		require.Equal(t, "0", events[0].Sequence)
		require.Zero(t, rig.arm.Upstreams())
	})
}

func TestTwoWindowsOfOneAudienceShareOneUpstreamAndOneRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		first, second := rig.window(1), rig.window(2)
		one, two := rig.open(first, acmeSchema("")), rig.open(second, acmeSchema(""))
		synctest.Wait()

		require.Equal(t, 1, rig.arm.Upstreams())
		require.Len(t, rig.owner.readers(), 1)
		require.Equal(t, 1, rig.owner.readers()[0].count(), "one read serves every reader of the key")
		require.NotEqual(t, one.ViewID, two.ViewID)
		for window, opened := range map[*schemaWindow]Opened{first: one, second: two} {
			require.Equal(t, []string{"a"}, window.answers(opened.ViewID))
			state := window.lastState(opened.ViewID)
			require.Equal(t, PhaseReady, state.Phase)
			require.Equal(t, FreshnessLive, state.Freshness)
			require.Equal(t, CoverageComplete, state.Coverage)
			require.Equal(t, OwnerCatalog, state.Source.Owner)
			require.Equal(t, schemaKeyOf(t, window, acmeSchema("")), state.Source.Key)
			events := window.events(opened.ViewID)
			generation := events[0].ViewGeneration
			for i, event := range events {
				require.Equal(t, KindSchema, event.Kind)
				require.Equal(t, generation, event.ViewGeneration)
				require.Equal(t, i+1, mustCount(t, event.Sequence), "the events of a delivery count up from one")
			}
		}
		require.Zero(t, rig.d.timers(), "nothing waits on a timer once the views are told")
	})
}

func mustCount(t *testing.T, sequence string) int {
	t.Helper()
	var n int
	require.NoError(t, json.Unmarshal([]byte(sequence), &n))
	return n
}

func schemaKeyOf(t *testing.T, w *schemaWindow, binding SchemaBinding) string {
	t.Helper()
	return keyOf(t, access.AudienceOf(w.principal), binding).String()
}

func TestACatalogRevisionChangeReadsAgainAndAnEqualAnswerIsToldToNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		first, second := rig.window(1), rig.window(2)
		one, two := rig.open(first, acmeSchema("")), rig.open(second, acmeSchema(""))
		synctest.Wait()
		reader := rig.owner.readers()[0]
		told := len(first.events(one.ViewID))

		reader.catalogChanged()
		synctest.Wait()
		require.Equal(t, 2, reader.count(), "a change of the catalog's revision reads again")
		require.Len(t, first.events(one.ViewID), told, "an answer equal by the bytes of its JSON is told to nobody")

		rig.owner.answers(func(int) (SchemaPayload, error) { return widgetAnswer("b"), nil })
		reader.catalogChanged()
		reader.catalogChanged()
		synctest.Wait()
		require.LessOrEqual(t, reader.count(), 4)
		require.Equal(t, []string{"a", "b"}, first.answers(one.ViewID))
		require.Equal(t, []string{"a", "b"}, second.answers(two.ViewID))
		require.Len(t, first.events(one.ViewID), told+1, "a view is told a different answer once")
		require.Equal(t, 1, rig.arm.Upstreams())
	})
}

func TestAReaderTheHostRefusesNeverJoinsAndNothingIsMadeForIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		first, second := rig.window(1), rig.window(2)
		rig.owner.refuse(first.owner, forbidden())
		_, err := rig.service.Open(first.ctx, OpenRequest{Binding: encode(t, acmeSchema(""))})
		require.ErrorContains(t, err, "FORBIDDEN")
		require.Empty(t, rig.owner.readers(), "a reader that the host refuses makes no upstream")
		require.Zero(t, rig.arm.Upstreams())

		// The host asks about each reader that joins, as it asks about the one that makes the upstream.
		rig.owner.refuse(first.owner, nil)
		rig.open(first, acmeSchema(""))
		synctest.Wait()
		rig.owner.refuse(second.owner, forbidden())
		_, err = rig.service.Open(second.ctx, OpenRequest{Binding: encode(t, acmeSchema(""))})
		require.ErrorContains(t, err, "FORBIDDEN")
		require.Equal(t, 1, rig.arm.Upstreams())
		require.Equal(t, 1, rig.owner.readers()[0].count())
	})
}

func TestNoTwoAudiencesShareAnUpstream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		window := windowPrincipal()
		callers := map[string]context.Context{
			"person":       rig.window(1).ctx,
			"person again": rig.window(2).ctx,
			"agent one":    invocation.ForAgent("s1").Context(t.Context()),
			"agent two":    invocation.ForAgent("s2").Context(t.Context()),
			"acme ui":      invocation.ForPluginUI("acme", window).Context(t.Context()),
			"acme backend": invocation.ForPlugin("acme").Context(t.Context()),
			"other ui":     invocation.ForPluginUI("other", window).Context(t.Context()),
		}
		for name, ctx := range callers {
			_, err := rig.arm.Open(ctx, acmeSchema(""), Reader{})
			require.NoError(t, err, name)
		}
		synctest.Wait()
		// A window and an agent, two agents and the UI of two plugins read apart. Two windows are the person's, and a plugin's UI and its backend read what the plugin reads.
		require.Equal(t, 5, rig.arm.Upstreams())
		require.Len(t, rig.owner.readers(), 5)
		seen := make(map[access.Audience]bool)
		for _, reader := range rig.owner.readers() {
			require.False(t, seen[reader.audience], "one upstream for each audience")
			seen[reader.audience] = true
		}
	})
}

func TestAReaderWhoseAccessLapsesIsRetiredAloneAndTheOtherKeepsFollowing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		first, second := rig.window(1), rig.window(2)
		one, two := rig.open(first, acmeSchema("")), rig.open(second, acmeSchema(""))
		synctest.Wait()

		rig.owner.refuse(first.owner, forbidden())
		rig.owner.answers(func(int) (SchemaPayload, error) { return widgetAnswer("b"), nil })
		rig.owner.readers()[0].catalogChanged()
		synctest.Wait()

		require.Equal(t, []string{"a"}, first.answers(one.ViewID), "a window the host refuses is not given the answer it asked nothing for")
		refusal := first.events(one.ViewID)[len(first.events(one.ViewID))-1]
		require.Nil(t, refusal.Schema, "the refusal holds no answer")
		require.Equal(t, PhaseDenied, refusal.State.Phase)
		require.Equal(t, "FORBIDDEN", refusal.State.Error.Code)
		require.False(t, refusal.carriesData(), "a refusal holds no data, so it outlives the view and is told without a question")
		require.Equal(t, []string{"a", "b"}, second.answers(two.ViewID), "the other reader keeps following")
		require.Equal(t, 1, rig.arm.Upstreams())
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(rig.service.Sync(first.ctx, one.ViewID)))
	})
}

func TestForeignAndAbsentViewsAreNotFoundAlike(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		first, second := rig.window(1), rig.window(2)
		one := rig.open(first, acmeSchema(""))
		synctest.Wait()
		told := len(first.events(one.ViewID))

		for name, call := range map[string]func(context.Context, string) error{
			"sync":    rig.service.Sync,
			"refresh": func(ctx context.Context, id string) error { return refreshErr(rig.service.Refresh(ctx, id)) },
			"visible": func(ctx context.Context, id string) error { return rig.service.Visible(ctx, id, false) },
		} {
			foreign, absent := call(second.ctx, one.ViewID), call(second.ctx, "absent")
			require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(foreign), name)
			require.EqualError(t, foreign, absent.Error(), name)
		}
		require.NoError(t, rig.service.Close(second.ctx, one.ViewID), "a window closes only its own")
		rig.owner.answers(func(int) (SchemaPayload, error) { return widgetAnswer("b"), nil })
		rig.owner.readers()[0].catalogChanged()
		synctest.Wait()
		require.Len(t, first.events(one.ViewID), told+1, "the view that another window tried to close is open")
	})
}

func TestASchemaPanelThatStaysHiddenHasItsViewClosedAndTheUpstreamGoesWithItsLastView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		w := rig.window(1)
		opened := rig.open(w, acmeSchema(""))
		synctest.Wait()
		reader := rig.owner.readers()[0]
		require.Equal(t, 1, rig.d.slots[w.owner])

		require.NoError(t, rig.service.Visible(w.ctx, opened.ViewID, false))
		time.Sleep(HiddenPause - time.Nanosecond)
		rig.owner.answers(func(int) (SchemaPayload, error) { return widgetAnswer("b"), nil })
		reader.catalogChanged()
		synctest.Wait()
		require.Equal(t, []string{"a", "b"}, w.answers(opened.ViewID), "a panel that has been hidden for less than the pause is told what changes")

		time.Sleep(time.Nanosecond)
		synctest.Wait()
		require.Zero(t, rig.arm.Upstreams(), "the pause ended: the view is closed, and its upstream with it, which was its last view")
		stopped, closed := reader.ended()
		require.True(t, stopped && closed, "the follow of the catalog is let go of")
		require.Zero(t, rig.d.slots[w.owner], "and the window gets back its place")

		told := len(w.events(opened.ViewID))
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Len(t, w.events(opened.ViewID), told, "a view that was closed for its hidden panel is told nothing, and is told no word of its close")
		for name, call := range map[string]func(context.Context, string) error{
			"visible": func(ctx context.Context, id string) error { return rig.service.Visible(ctx, id, true) },
			"sync":    rig.service.Sync,
			"refresh": func(ctx context.Context, id string) error { return refreshErr(rig.service.Refresh(ctx, id)) },
		} {
			require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(call(w.ctx, opened.ViewID)), "%s: a reader that is shown again asks for a view again", name)
		}
		require.NoError(t, rig.service.Close(w.ctx, opened.ViewID), "and its own close closes nothing twice")
		require.Zero(t, rig.d.slots[w.owner])
	})
}

func TestASchemaPanelThatIsShownAgainWithinThePauseKeepsItsViewAndAHiddenOneLeavesTheUpstreamToTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		first, second := rig.window(1), rig.window(2)
		one, two := rig.open(first, acmeSchema("")), rig.open(second, acmeSchema(""))
		synctest.Wait()

		require.NoError(t, rig.service.Visible(first.ctx, one.ViewID, false))
		time.Sleep(HiddenPause - time.Nanosecond)
		require.NoError(t, rig.service.Visible(first.ctx, one.ViewID, true))
		time.Sleep(10 * HiddenPause)
		synctest.Wait()
		require.Equal(t, 1, rig.d.slots[first.owner], "the pause that was ended by showing the panel closes nothing")

		require.NoError(t, rig.service.Visible(first.ctx, one.ViewID, false))
		time.Sleep(HiddenPause)
		synctest.Wait()
		require.Zero(t, rig.d.slots[first.owner], "the panel that stayed hidden has its view closed")
		require.Equal(t, 1, rig.arm.Upstreams(), "and the upstream stays for the reader that is shown")
		rig.owner.answers(func(int) (SchemaPayload, error) { return widgetAnswer("b"), nil })
		rig.owner.readers()[0].catalogChanged()
		synctest.Wait()
		require.Equal(t, []string{"a", "b"}, second.answers(two.ViewID))
	})
}

func TestTheWindowThatOpenedTheUpstreamClosingFirstKeepsItForTheOtherReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		first, second := rig.window(1), rig.window(2)
		one, two := rig.open(first, acmeSchema("")), rig.open(second, acmeSchema(""))
		synctest.Wait()
		reader := rig.owner.readers()[0]

		require.NoError(t, rig.service.Close(first.ctx, one.ViewID))
		rig.arm.RetireOwner(first.owner)
		rig.owner.answers(func(int) (SchemaPayload, error) { return widgetAnswer("b"), nil })
		reader.catalogChanged()
		synctest.Wait()
		require.Equal(t, 1, rig.arm.Upstreams())
		stopped, closed := reader.ended()
		require.False(t, stopped || closed)
		require.NoError(t, reader.ctxs[len(reader.ctxs)-1].Err(), "the upstream reads for its readers, and its read does not end with the window that opened it")
		require.Equal(t, []string{"a", "b"}, second.answers(two.ViewID))

		require.NoError(t, rig.service.Close(second.ctx, two.ViewID))
		synctest.Wait()
		stopped, closed = reader.ended()
		require.True(t, stopped && closed, "the last reader to leave closes the upstream")
		require.Zero(t, rig.arm.Upstreams())
		require.Zero(t, rig.d.timers())
	})
}

func TestARefreshWithinTheIntervalIsServedAndAFailedUpstreamIsReadAgainWheneverAReaderAsks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		window := rig.window(1)
		opened := rig.open(window, acmeSchema(""))
		synctest.Wait()
		reader := rig.owner.readers()[0]

		rig.d.clock.advance(time.Second)
		require.NoError(t, refreshErr(rig.service.Refresh(window.ctx, opened.ViewID)))
		synctest.Wait()
		require.Equal(t, 1, reader.count(), "a read that began within the interval serves the reader")
		rig.d.clock.advance(AnswerRefreshInterval)
		require.NoError(t, refreshErr(rig.service.Refresh(window.ctx, opened.ViewID)))
		synctest.Wait()
		require.Equal(t, 2, reader.count())

		rig.owner.answers(func(int) (SchemaPayload, error) { return SchemaPayload{}, resourcev2.NewError("UNAVAILABLE", "down") })
		reader.catalogChanged()
		synctest.Wait()
		rig.d.clock.advance(time.Second)
		require.NoError(t, refreshErr(rig.service.Refresh(window.ctx, opened.ViewID)))
		synctest.Wait()
		require.Equal(t, 4, reader.count(), "an upstream that failed is read again whenever a reader asks")
	})
}

func TestAnEqualSchemaAnswerIsToldAfterAFailedReadAndNotWhileSteadyARefreshIncluded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		window := rig.window(1)
		opened := rig.open(window, acmeSchema(""))
		synctest.Wait()
		reader := rig.owner.readers()[0]
		require.Equal(t, []string{"a"}, window.answers(opened.ViewID))

		reader.catalogChanged()
		synctest.Wait()
		require.Equal(t, []string{"a"}, window.answers(opened.ViewID), "the same answer while steady is told to nobody")

		rig.owner.answers(func(int) (SchemaPayload, error) { return SchemaPayload{}, resourcev2.NewError("UNAVAILABLE", "down") })
		reader.catalogChanged()
		synctest.Wait()
		rig.owner.answers(func(int) (SchemaPayload, error) { return widgetAnswer("a"), nil })
		rig.d.clock.advance(time.Second)
		require.NoError(t, refreshErr(rig.service.Refresh(window.ctx, opened.ViewID)))
		synctest.Wait()
		require.Equal(t, []string{"a", "a"}, window.answers(opened.ViewID), "after a failed read the next answer is told, equal as it is")

		reader.catalogChanged()
		synctest.Wait()
		require.Equal(t, []string{"a", "a"}, window.answers(opened.ViewID), "and steady again")
		rig.d.clock.advance(AnswerRefreshInterval)
		require.NoError(t, refreshErr(rig.service.Refresh(window.ctx, opened.ViewID)))
		synctest.Wait()
		require.Equal(t, []string{"a", "a"}, window.answers(opened.ViewID), "a refresh that the host takes, in steady state, tells an equal answer to nobody")
	})
}

func TestAReadThatMakesNoAnswerKeepsTheLastAnswerAndSaysSoUntilOneIsMade(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		window := rig.window(1)
		opened := rig.open(window, acmeSchema(""))
		synctest.Wait()
		confirmed := window.lastState(opened.ViewID).AsOf
		rig.d.clock.advance(time.Minute)

		rig.owner.answers(func(int) (SchemaPayload, error) { return SchemaPayload{}, resourcev2.NewError("UNAVAILABLE", "down") })
		rig.owner.readers()[0].catalogChanged()
		synctest.Wait()
		state := window.lastState(opened.ViewID)
		require.Equal(t, PhaseUnavailable, state.Phase)
		require.Equal(t, FreshnessStale, state.Freshness)
		require.Equal(t, CoverageUnknown, state.Coverage, "unknown coverage never reads as healthy")
		require.Equal(t, confirmed, state.AsOf, "the state says when the data it holds was last confirmed")
		require.Equal(t, "UNAVAILABLE", state.Error.Code)
		require.Equal(t, []string{"a"}, window.answers(opened.ViewID), "the window keeps what it holds, and is not told it again")

		rig.owner.answers(func(int) (SchemaPayload, error) { return widgetAnswer("a"), nil })
		rig.owner.readers()[0].catalogChanged()
		synctest.Wait()
		require.Equal(t, PhaseReady, window.lastState(opened.ViewID).Phase)
		require.Equal(t, []string{"a", "a"}, window.answers(opened.ViewID), "after a failed read the answer is told again, equal to the one the window holds: the window saw the state leave ready")
	})
}

func TestSchemaDeliversLargeWholeTypeDocument(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// A generated editor schema with about 200 KiB of named, documented properties.
		var document strings.Builder
		document.Grow(200 << 10)
		document.WriteString(`{"$schema":"http://json-schema.org/draft-07/schema#","$ref":"#/definitions/n1","definitions":{"n1":{"type":"object","properties":{`)
		for i := range 2048 {
			if i != 0 {
				document.WriteByte(',')
			}
			document.WriteString(`"setting` + strconv.Itoa(i) + `":{"type":"string","description":"The value of this optional configuration setting."}`)
		}
		document.WriteString(`}}}}`)
		answer := widgetAnswer("whole")
		answer.Document.Schema = json.RawMessage(document.String())
		rig := newSchemaRig(t)
		rig.owner.answers(func(int) (SchemaPayload, error) { return answer, nil })
		window := rig.window(1)
		opened := rig.open(window, acmeSchema(""))
		synctest.Wait()
		events := window.events(opened.ViewID)
		require.NotEmpty(t, events)
		last := events[len(events)-1]
		require.Equal(t, PhaseReady, last.State.Phase)
		require.NotNil(t, last.Schema)
		require.NotNil(t, last.Schema.Document)
		require.Equal(t, document.String(), string(last.Schema.Document.Schema))
	})
}

func TestSchemaAnswerLimitIsStateOnlyAndDoesNotBlockDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		window := rig.window(1)
		opened := rig.open(window, acmeSchema(""))
		synctest.Wait()
		reader := rig.owner.readers()[0]
		for _, field := range []string{"document", "target"} {
			rig.owner.answers(func(int) (SchemaPayload, error) {
				answer := widgetAnswer("big")
				if field == "target" {
					answer.Target.Representation.ID = strings.Repeat("x", BatchBytes+1)
				} else {
					// The document alone fits, but its target and other metadata put the projected answer over one event.
					answer.Document.Schema = json.RawMessage(`"` + strings.Repeat("x", BatchBytes-ControlBytes-StateBytes-2) + `"`)
				}
				return answer, nil
			})
			reader.catalogChanged()
			synctest.Wait()
			events := window.events(opened.ViewID)
			last := events[len(events)-1]
			require.Nil(t, last.Schema)
			require.Equal(t, PhaseFailed, last.State.Phase)
			require.Equal(t, "RESOURCE_LIMIT", last.State.Error.Code)
			require.Equal(t, "The description of this data is over a limit of the host's.", last.State.Error.Message)
			require.True(t, last.State.AsOf.IsZero())
			require.NoError(t, rig.arm.Sync(window.ctx, opened.ViewID))
			synctest.Wait()
			events = window.events(opened.ViewID)
			require.Nil(t, events[len(events)-1].Schema)
			rig.owner.answers(func(int) (SchemaPayload, error) { return widgetAnswer(field), nil })
			reader.catalogChanged()
			synctest.Wait()
			require.Equal(t, PhaseReady, window.lastState(opened.ViewID).Phase)
			require.Zero(t, rig.d.stats().Held)
		}
		require.Equal(t, []string{"a", "document", "target"}, window.answers(opened.ViewID))
	})
}

func TestAResyncTellsTheWindowToBuildTheViewAgainAndThenTheAnswerWholeAsANewDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		window := rig.window(1)
		opened := rig.open(window, acmeSchema(""))
		synctest.Wait()
		before := window.events(opened.ViewID)

		rig.arm.Resync(window.owner)
		synctest.Wait()
		events := window.events(opened.ViewID)
		require.Len(t, events, len(before)+2)
		reset, rebuilt := events[len(before)], events[len(before)+1]
		require.Equal(t, KindReset, reset.Kind)
		require.Equal(t, "resync", reset.Reset.Reason)
		require.Equal(t, KindSchema, rebuilt.Kind)
		require.NotEqual(t, before[0].ViewGeneration, rebuilt.ViewGeneration)
		require.Equal(t, "1", rebuilt.Sequence)
		require.NotNil(t, rebuilt.Schema, "a new delivery tells the answer whole")
		require.Equal(t, 1, rig.owner.readers()[0].count(), "building a view again asks nothing of the catalog")
	})
}

func TestAViewIsToldNothingBeforeItsWindowSyncsAndItsFirstEventBeginsADelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		window := rig.window(1)
		opened, err := rig.service.Open(window.ctx, OpenRequest{Binding: encode(t, acmeSchema(""))})
		require.NoError(t, err)
		synctest.Wait()
		require.Empty(t, window.events(opened.ViewID), "the events of a view come once its window asks it to sync")
		require.Equal(t, answerMode, opened.Mode)
		require.NotEmpty(t, opened.PullCursor)

		require.NoError(t, rig.service.Sync(window.ctx, opened.ViewID))
		synctest.Wait()
		require.Equal(t, "1", window.events(opened.ViewID)[0].Sequence)
	})
}

func TestTheEventsOfTheArmCarryDataOnlyWhereTheyTellSomething(t *testing.T) {
	key := schemaKeyOfAudience(t)
	asOf := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		finding AnswerFinding
		asOf    time.Time
		data    bool
	}{
		"before the first read": {AnswerFinding{Pending: true, Status: "", Code: "", Truncation: ""}, time.Time{}, false},
		"an answer":             {AnswerFinding{Pending: false, Status: SchemaAvailable, Code: "", Truncation: ""}, asOf, true},
		"no answer, denied":     {AnswerFinding{Pending: false, Status: "", Code: "FORBIDDEN", Truncation: ""}, time.Time{}, false},
		"no answer, failed":     {AnswerFinding{Pending: false, Status: "", Code: "INTERNAL", Truncation: ""}, time.Time{}, false},
	} {
		state := StateOfSchema(key, test.finding, test.asOf, false)
		event := Event{State: &state}
		require.Equal(t, test.data, event.carriesData(), name)
	}
	answer := Event{Schema: &SchemaPayload{}}
	require.True(t, answer.carriesData(), "an answer is data whatever its state says")
}

func schemaKeyOfAudience(t *testing.T) Key {
	t.Helper()
	return keyOf(t, windowAudience(), acmeSchema(""))
}

func TestAListOpensNoSchemaAndTheSchemaArmReadsOnlyForTheViewsThatAskForIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		lists := newFakeArm(SourceResources)
		service := NewService(rig.windows, &fakePuller{}, lists, rig.arm)
		window := rig.window(1)

		opened, err := service.Open(window.ctx, OpenRequest{Binding: encode(t, resourcesBinding())})
		require.NoError(t, err)
		require.NoError(t, service.Sync(window.ctx, opened.ViewID))
		synctest.Wait()
		require.Empty(t, rig.owner.readers(), "opening a list makes no call for a schema")
		require.Zero(t, rig.arm.Upstreams())

		_, err = service.Open(window.ctx, OpenRequest{Binding: encode(t, acmeSchema(""))})
		require.NoError(t, err)
		synctest.Wait()
		require.Len(t, rig.owner.readers(), 1, "the editor opens one when it opens")
	})
}

func TestOneWindowHoldsNoMoreSchemaViewsThanAWindowMay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		window := rig.window(1)
		for range MaxWindowViews {
			_, err := rig.arm.Open(window.ctx, acmeSchema(""), Reader{})
			require.NoError(t, err)
		}
		_, err := rig.arm.Open(window.ctx, acmeSchema(""), Reader{})
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
		synctest.Wait()
		require.Equal(t, 1, rig.arm.Upstreams())
	})
}

func TestTheArmRefusesWhatItDoesNotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSchemaRig(t)
		window := rig.window(1)
		_, err := rig.arm.Open(window.ctx, resourcesBinding(), Reader{})
		require.Equal(t, "UNSUPPORTED", resourcesCode(err))
		label, provider := "label", "provider"
		_, err = rig.arm.Open(window.ctx, acmeSchema(""), Reader{TargetID: label, ExpectedProvider: &provider, ExpectedAuthority: &provider})
		require.Equal(t, "INVALID_REQUEST", resourcesCode(err), "a schema binding holds no resolved target")
		_, err = rig.arm.Open(context.Background(), acmeSchema(""), Reader{})
		require.Error(t, err, "a call that holds no admitted principal reads nothing")
		require.Empty(t, rig.owner.readers())
	})
}

func resourcesCode(err error) string { return resourcev2.ErrorCode(err) }
