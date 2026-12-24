package desktop

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// nativeWindow is a window of the host, as far as the realm and the service ask it.
type nativeWindow struct {
	application.Window
	id    uint
	name  string
	close func(*application.WindowEvent)
}

func (w *nativeWindow) ID() uint     { return w.id }
func (w *nativeWindow) Name() string { return w.name }
func (w *nativeWindow) OnWindowEvent(_ events.WindowEventType, callback func(*application.WindowEvent)) func() {
	w.close = callback
	return func() {}
}

// call is the context of a bound call of the page of the window, as the native transport makes it.
func call(window *nativeWindow) context.Context {
	return invocation.WithNativeWindowID(context.WithValue(context.Background(), application.WindowKey, application.Window(window)), window.id)
}

type rig struct {
	realm   invocation.AuthenticatedWindows
	create  func(application.Window)
	store   *agentcontext.Store
	service *Service
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := new(rig)
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(fn func(application.Window)) { r.create = fn }))
	r.realm = invocation.NewAuthenticatedWindows(realm)
	r.store = agentcontext.NewStore()
	r.store.SetSharing(agentcontext.SharingSelection)
	r.service = New(r.realm, r.store)
	return r
}

func (r *rig) open(id uint) *nativeWindow {
	window := &nativeWindow{id: id, name: fmt.Sprintf("window-%d", id)}
	r.create(window)
	return window
}

func (r *rig) holds(name string) string {
	record, ok := r.store.Get(name)
	if !ok {
		return ""
	}
	return record.Page.Title
}

func recordOf(title string) string {
	return `{"v":1,"visit":1,"unsaved":false,"page":{"plugin":"fixture-plugin","contribution":"widgets","kind":"custom","title":"` +
		title + `","crumbs":[]}}`
}

func code(t *testing.T, err error) string {
	t.Helper()
	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	return refused.Code
}

func TestAWindowPublishesItsOwnRecordAndNoOther(t *testing.T) {
	r := newRig(t)
	first, second := r.open(1), r.open(2)
	require.NoError(t, r.service.Publish(call(first), "a", recordOf("one")))
	require.NoError(t, r.service.Publish(call(second), "b", recordOf("two")))

	assert.Equal(t, "one", r.holds("window-1"))
	assert.Equal(t, "two", r.holds("window-2"))

	// A record that names a window is refused whole, and takes the caller's own with it.
	named := `{"window":"window-1",` + recordOf("intruder")[1:]
	require.ErrorIs(t, r.service.Publish(call(second), "b", named), agentcontext.ErrInvalid)

	assert.Equal(t, "one", r.holds("window-1"))
	assert.Empty(t, r.holds("window-2"))
}

func TestOnlyAWindowThatTheHostCreatedPublishes(t *testing.T) {
	r := newRig(t)
	window := r.open(1)
	for name, ctx := range map[string]context.Context{
		"no window":                                   context.Background(),
		"a window that the realm did not see":         call(&nativeWindow{id: 7, name: "window-1"}),
		"another window's id":                         invocation.WithNativeWindowID(context.WithValue(context.Background(), application.WindowKey, application.Window(window)), 2),
		"a browser page":                              invocation.WithPage(context.WithValue(context.Background(), application.WindowKey, application.Window(window)), "page-1"),
		"a call that carries a session and no window": invocation.NewScope(invocation.KindAgent).Context(context.Background()),
	} {
		t.Run(name, func(t *testing.T) {
			// Refused before the record is read: a record that does not decode is not what is said.
			assert.NotEmpty(t, code(t, r.service.Publish(ctx, "a", "not a record")))
			assert.NotEmpty(t, code(t, r.service.Publish(ctx, "a", recordOf("intruder"))))
			level, err := r.service.Wants(ctx, "a")
			assert.NotEmpty(t, code(t, err))
			assert.Empty(t, level)
			assert.Empty(t, r.holds("window-1"))
		})
	}
}

func TestAClosedWindowLeavesNoRecordAndOneThatTakesItsNumberInheritsNone(t *testing.T) {
	r := newRig(t)
	closed := r.open(1)
	require.NoError(t, r.service.Publish(call(closed), "a", recordOf("one")))

	closed.close(nil)
	assert.Empty(t, r.holds("window-1"))
	require.Error(t, r.service.Publish(call(closed), "a", recordOf("late")))
	assert.Empty(t, r.holds("window-1"))

	reused := r.open(1)
	assert.Empty(t, r.holds("window-1"))
	require.Error(t, r.service.Publish(call(closed), "a", recordOf("late")), "a call of the window that had the number")
	assert.Empty(t, r.holds("window-1"))

	require.NoError(t, r.service.Publish(call(reused), "a", recordOf("two")))
	require.Error(t, r.service.Publish(call(closed), "a", ""))
	assert.Equal(t, "two", r.holds("window-1"))
}

// closing closes the window once it has been admitted and named, before its record is held.
type closing struct {
	invocation.AuthenticatedWindows
	window *nativeWindow
}

func (c closing) WindowOf(owner string) (application.Window, error) {
	window, err := c.AuthenticatedWindows.WindowOf(owner)
	c.window.close(nil)
	return window, err
}

func TestAWindowThatClosesWhileItsCallIsServedLeavesNoRecord(t *testing.T) {
	r := newRig(t)
	window := r.open(1)
	service := New(closing{AuthenticatedWindows: r.realm, window: window}, r.store)

	require.Error(t, service.Publish(call(window), "a", recordOf("one")))

	assert.Empty(t, r.holds("window-1"))
}

func TestAReloadedWindowDropsWhatItsOldPageSentAndRefusesWhatItStillSends(t *testing.T) {
	r := newRig(t)
	window := r.open(1)
	level, err := r.service.Wants(call(window), "first")
	require.NoError(t, err)
	assert.Equal(t, agentcontext.SharingSelection, level)
	require.NoError(t, r.service.Publish(call(window), "first", recordOf("one")))

	_, err = r.service.Wants(call(window), "second")
	require.NoError(t, err)
	assert.Empty(t, r.holds("window-1"))
	require.Error(t, r.service.Publish(call(window), "first", recordOf("late")))
	assert.Empty(t, r.holds("window-1"))

	require.NoError(t, r.service.Publish(call(window), "second", recordOf("two")))
	assert.Equal(t, "two", r.holds("window-1"))
}

func TestADocumentThatIsNoNameIsRefused(t *testing.T) {
	r := newRig(t)
	window := r.open(1)
	for _, document := range []string{"", string(make([]byte, maxDocumentBytes+1))} {
		require.Error(t, r.service.Publish(call(window), document, recordOf("one")))
		_, err := r.service.Wants(call(window), document)
		require.Error(t, err)
	}
	assert.Empty(t, r.holds("window-1"))
}

func TestTheWindowsAreToldWhenWhatTheyAreToSendChanges(t *testing.T) {
	store := agentcontext.NewStore()
	var told []string
	wants := NewEvents(store, func(topic, payload string) { told = append(told, topic+" "+payload) }).SetSharing

	wants(agentcontext.SharingOff)
	require.Empty(t, told, "nothing was shared before")
	wants(agentcontext.SharingPage)
	wants(agentcontext.SharingPage)
	wants(agentcontext.SharingSelection)
	wants(agentcontext.SharingOff)

	assert.Equal(t, []string{
		`agentcontext:wants {"sharing":"page"}`, `agentcontext:wants {"sharing":"selection"}`, `agentcontext:wants {"sharing":"off"}`,
	}, told)
	assert.Equal(t, agentcontext.SharingOff, store.Sharing())
}

// The loaded callback can run after the page that it speaks of has published, and a page sends its record only when it
// changes: the windows are asked for it again.
func TestAPageLoadDropsTheRecordAndAsksTheWindowsForTheirs(t *testing.T) {
	r := newRig(t)
	window := r.open(1)
	var told []string
	events := NewEvents(r.store, func(topic, payload string) { told = append(told, topic+" "+payload) })
	require.NoError(t, r.service.Publish(call(window), "a", recordOf("one")))

	events.PageLoaded("window-1")

	assert.Empty(t, r.holds("window-1"))
	assert.Equal(t, []string{`agentcontext:wants {"sharing":"selection"}`}, told)
	require.NoError(t, r.service.Publish(call(window), "a", recordOf("one")))
	assert.Equal(t, "one", r.holds("window-1"))
}
