package logsv2

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// A session belongs to the window that made it: the strings a window passes (a plugin and a connection) are not who it is, and any window can pass any. The realm of the host knows its windows and tells when one is
// gone, and a session that outlives its window runs at the plugin until the plugin stops.

func requireSessionNotFound(t *testing.T, err error, what string) {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app, what)
	assert.Equal(t, apperror.TypeSessionNotFound, app.Type, what)
}

func listedBy(ctx context.Context, t *testing.T, h *host) []string {
	t.Helper()
	sessions, err := h.ctrl.ListSessions(ctx, testPlugin, testConnection)
	require.NoError(t, err)
	ids := make([]string, 0, len(sessions))
	for _, s := range sessions {
		ids = append(ids, s.ID)
	}
	return ids
}

func TestASessionBelongsToTheWindowThatMadeItAndNoOtherWindowCanReachIt(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	elsewhere := newFrontWindow(2)
	mine := h.create()
	theirs := h.createFor(elsewhere, testPlugin, testConnection)
	before := h.provider.callCount()

	type call func(ctx context.Context, session string) error
	calls := map[string]call{
		"UpdateSelection": func(ctx context.Context, session string) error {
			_, err := h.ctrl.UpdateSelection(ctx, testPlugin, testConnection, session, sdklogs.DefaultSelection(), 0)
			return err
		},
		"ListSources": func(ctx context.Context, session string) error {
			_, err := h.ctrl.ListSources(ctx, testPlugin, testConnection, session, sdklogs.ListSourcesRequest{})
			return err
		},
		"ListFacetValues": func(ctx context.Context, session string) error {
			_, err := h.ctrl.ListFacetValues(ctx, testPlugin, testConnection, session, sdklogs.FacetValuesRequest{Key: "pod"})
			return err
		},
		"GetSession": func(ctx context.Context, session string) error {
			_, err := h.ctrl.GetSession(ctx, testPlugin, testConnection, session)
			return err
		},
		"CloseSession": func(ctx context.Context, session string) error {
			return h.ctrl.CloseSession(ctx, testPlugin, testConnection, session)
		},
	}
	// Another window names the session by the same plugin and connection, as every window can: a window that no window made it for does not exist at all.
	for name, do := range calls {
		requireSessionNotFound(t, do(elsewhere.calling(t.Context()), mine), name+" by another window")
		requireSessionNotFound(t, do(t.Context(), mine), name+" by a caller that is no window")
	}
	assert.Equal(t, before, h.provider.callCount(), "no plugin was called for a session its caller does not own")
	assert.True(t, h.indexed(mine), "a refused close leaves the session of its window alone")

	assert.Equal(t, []string{mine}, listedBy(h.ctx(), t, h), "a window lists its own sessions")
	assert.Equal(t, []string{theirs}, listedBy(elsewhere.calling(t.Context()), t, h), "and no one else's, of the same plugin and connection")
	assert.Empty(t, listedBy(t.Context(), t, h), "a caller that is no window has none")

	// A window that reloads is the same window to the host: its new runtime finds the sessions of the old one, and can close them.
	reloaded := h.front.calling(t.Context())
	assert.Equal(t, []string{mine}, listedBy(reloaded, t, h))
	for name, do := range calls {
		if name != "CloseSession" {
			require.NoError(t, do(reloaded, mine), name)
		}
	}
	require.NoError(t, calls["CloseSession"](reloaded, mine))
	assert.False(t, h.indexed(mine))
}

func TestASessionIsMadeForAWindowAndForNoOtherCaller(t *testing.T) {
	h := newHost(t)
	h.startPlugin()

	_, err := h.ctrl.CreateSession(t.Context(), testPlugin, testConnection, sdklogs.CreateSessionOptions{})

	assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), "a session with no window to own it would outlive everything")
	assert.Empty(t, h.provider.callsOf("CreateSession"))
	assert.Empty(t, h.ctrl.sessions)
}

func TestWhenTheRealmRetiresAWindowItsSessionsAreClosedAtThePluginAndThoseOfOtherWindowsStay(t *testing.T) {
	h := newHost(t)
	h.provider.strictClose = true
	h.startPlugin()
	w := wrapperOf(h)
	leaving, staying := newFrontWindow(2), newFrontWindow(3)
	create := func(window *frontWindow) string {
		session, err := w.CreateSession(window.calling(t.Context()), testPlugin, testConnection, `{"origins": [{"resource_key": "workload", "resource_id": "w1"}]}`)
		require.NoError(t, err)
		return session.ID
	}
	first, second, kept := create(leaving), create(leaving), create(staying)
	h.provider.send(batchOf(first, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "held")))
	h.provider.settle()

	leaving.close()

	for _, id := range []string{first, second} {
		assert.False(t, h.provider.holds(id), "the plugin is asked to close the sessions of a window that is gone, or they run until the plugin stops")
		assert.False(t, h.indexed(id))
	}
	assert.True(t, h.provider.holds(kept))
	assert.True(t, h.indexed(kept))
	closed := map[string]bool{}
	for _, call := range h.provider.callsOf("CloseSession") {
		closed[call.session] = true
		assert.Equal(t, testConnection, call.connection, "the close names the connection of the session")
		require.NoError(t, call.ctxErr)
	}
	assert.Equal(t, map[string]bool{first: true, second: true}, closed)
	h.clock.Advance(time.Hour)
	assert.Empty(t, h.window.all(), "there is no window left to tell: what a session held for it is dropped, and no end is sent")
}

func TestTenReloadsOfAWindowLeaveOneSessionAndThoseOfAnotherWindowStay(t *testing.T) {
	h := newHost(t)
	h.provider.strictClose = true
	h.startPlugin()
	w := wrapperOf(h)
	reloading, other := newFrontWindow(2), newFrontWindow(3)
	create := func(window *frontWindow) string {
		session, err := w.CreateSession(window.calling(t.Context()), testPlugin, testConnection, `{"origins": [{"resource_key": "workload", "resource_id": "w1"}]}`)
		require.NoError(t, err)
		return session.ID
	}
	kept, last := create(other), create(reloading)
	for range 10 {
		h.realm.EndPage(reloading)
		assert.False(t, h.indexed(last), "the host has let go of the session when the next page begins")
		last = create(reloading)
	}

	require.Eventually(t, func() bool { return len(h.provider.callsOf("CloseSession")) == 10 }, 10*time.Second, time.Millisecond, "the plugin is asked to close each")
	assert.Len(t, h.ctrl.sessions, 2)
	for _, id := range []string{kept, last} {
		assert.True(t, h.provider.holds(id))
		assert.True(t, h.indexed(id))
	}
}

func TestAPluginThatDoesNotAnswerACloseDoesNotHoldBackTheNextPage(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	w := wrapperOf(h)
	window := newFrontWindow(2)
	session, err := w.CreateSession(window.calling(t.Context()), testPlugin, testConnection, `{"origins": [{"resource_key": "workload", "resource_id": "w1"}]}`)
	require.NoError(t, err)
	answer, done := make(chan struct{}), make(chan struct{})
	h.provider.closeSession = func(*sdktypes.PluginContext, string) error {
		defer close(done)
		<-answer
		return nil
	}

	h.realm.EndPage(window)

	assert.False(t, h.indexed(session.ID))
	close(answer)
	<-done
}

func TestAWindowThatIsRetiredLosesItsSessionsEvenWhenThePluginCannotCloseThem(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	w := wrapperOf(h)
	window := newFrontWindow(2)
	var ids []string
	for range 2 {
		session, err := w.CreateSession(window.calling(t.Context()), testPlugin, testConnection, `{"origins": [{"resource_key": "workload", "resource_id": "w1"}]}`)
		require.NoError(t, err)
		ids = append(ids, session.ID)
	}
	h.provider.closeSession = func(*sdktypes.PluginContext, string) error {
		return resourcev2.NewError("CONNECTION_ERROR", "The plugin is not answering.")
	}

	window.close()

	assert.Len(t, h.provider.callsOf("CloseSession"), 2, "a close that failed does not keep the host from closing the others")
	for _, id := range ids {
		assert.False(t, h.indexed(id), "the host forgets the sessions of a window that is gone, whatever the plugin answered")
	}
}

func TestAWindowThatIsRetiredWhileItsSessionIsBeingMadeIsNotLeftASession(t *testing.T) {
	h := newHost(t)
	h.provider.strictClose = true
	h.startPlugin()
	w := wrapperOf(h)
	window := newFrontWindow(2)
	// The admission of the reference is the last step before the session is indexed. The realm retires the window there: its retirement finds no session, and the session that is made after it has no window.
	h.ctrl.SetUIReferenceAdmitter(func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
		window.close()
		return ctx, nil
	})
	reference, route := aReference(), resourcev2.AccessRoute{Connection: testConnection}
	encoded, err := json.Marshal(map[string]any{
		"origins": []any{map[string]any{"resource_key": "workload", "resource_id": "w1", "reference": reference, "route": route}},
	})
	require.NoError(t, err)

	_, err = w.CreateSession(window.calling(t.Context()), testPlugin, testConnection, string(encoded))

	assert.Equal(t, "CANCELLED", resourcev2.ErrorCode(err), "a window that is gone made no session")
	made := h.provider.callsOf("CreateSession")
	require.Len(t, made, 1)
	assert.False(t, h.provider.holds(made[0].session), "the session the plugin made for a window that was gone is closed")
	assert.False(t, h.indexed(made[0].session))
}

func TestAWindowTheRealmDoesNotKnowMakesNoSession(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	w := wrapperOf(h)
	retired := newFrontWindow(2)
	h.realm.ScopeForWindow(retired)
	retired.close()

	for name, ctx := range map[string]context.Context{
		"no window":                  t.Context(),
		"a window the realm retired": retired.calling(t.Context()),
	} {
		_, err := w.CreateSession(ctx, testPlugin, testConnection, `{}`)
		require.Error(t, err, name)
		assert.Empty(t, h.provider.callsOf("CreateSession"), name)
	}
	_, err := w.CreateSession(t.Context(), testPlugin, testConnection, `{}`)
	assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), "a call that no window made")
	_, err = w.CreateSession(retired.calling(t.Context()), testPlugin, testConnection, `{}`)
	assert.Equal(t, "CANCELLED", resourcev2.ErrorCode(err), "a window that closed")
}
