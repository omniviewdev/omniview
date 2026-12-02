package logsv2

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// The SDK's manager lists the catalog of a session's origin first and registers the session only when it replies to the creation. A close, a stop of the plugin or a break of its stream can come in between, and
// none of them reaches a session that is not registered yet: the host must not take the reply for a success, or the session keeps running at the plugin with nobody to reach it. The plugin here registers its session
// at the moment it replies.

// slowCreation makes the plugin of the host register a session only when it replies. The channel tells that the plugin was asked to create one, and reply lets it answer.
func (h *host) slowCreation() (asked <-chan struct{}, reply func()) {
	h.t.Helper()
	h.provider.strictClose = true
	begun, release := make(chan struct{}), make(chan struct{})
	h.provider.create = func(_ *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		close(begun)
		<-release
		return h.provider.register(opts), nil
	}
	return begun, func() { close(release) }
}

// creating starts the creation of a session the way the window does, and returns what it answers.
func (h *host) creating(id string) <-chan error {
	h.t.Helper()
	created := make(chan error, 1)
	go func() {
		_, err := h.ctrl.CreateSession(h.t.Context(), testPlugin, testConnection, sdklogs.CreateSessionOptions{SessionID: id})
		created <- err
	}()
	return created
}

// awaitAsked returns once the plugin was asked to create the session. The bound is the failure of a test and never an outcome.
func awaitAsked(t *testing.T, asked <-chan struct{}) {
	t.Helper()
	select {
	case <-asked:
	case <-time.After(awaitLimit):
		t.Fatal("the plugin was not asked to create a session")
	}
}

// awaitOutcome returns what the creation answered.
func awaitOutcome(t *testing.T, created <-chan error) error {
	t.Helper()
	select {
	case err := <-created:
		return err
	case <-time.After(awaitLimit):
		t.Fatal("the creation did not answer")
	}
	return nil
}

func TestACreationThatIsOvertakenIsRefusedAndLeavesNothingRunningAtThePlugin(t *testing.T) {
	for name, interrupt := range map[string]func(h *host, id string){
		"the window closes the session": func(h *host, id string) {
			// The session is in the index, so the close finds it; the plugin does not hold it yet, and answers that it is not found.
			require.NoError(h.t, h.ctrl.CloseSession(h.t.Context(), testPlugin, testConnection, id))
		},
		"the plugin stops": func(h *host, id string) {
			require.NoError(h.t, h.ctrl.OnPluginStop(testPlugin, config.PluginMeta{ID: testPlugin}))
			h.awaitEnded(id)
		},
		"its stream breaks": func(h *host, id string) {
			h.provider.breakStream(resourcev2.NewError("CONNECTION_ERROR", "the stream broke"))
			h.awaitEnded(id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			asked, reply := h.slowCreation()
			id := uuid.NewString()
			created := h.creating(id)
			awaitAsked(t, asked)

			interrupt(h, id)
			reply()

			err := awaitOutcome(t, created)
			var app *apperror.AppError
			require.ErrorAs(t, err, &app, "a creation that was overtaken did not make a session the window can use")
			assert.Equal(t, apperror.TypeSessionNotFound, app.Type)
			assert.False(t, h.indexed(id))
			assert.False(t, h.provider.holds(id), "the session the plugin made after the host let go of it is closed there, or it runs with nobody to reach it")
		})
	}
}

func TestASessionIsNotReservedForAStreamThatIsNotThePluginsCurrentOne(t *testing.T) {
	// A creation looks the stream of its plugin up and reserves its session a moment later. A stop, a start or a break of the stream in between leaves a session in the index that no line of it could ever reach: the
	// window would wait for it as it initialises.
	for name, interrupt := range map[string]func(h *host){
		"the plugin stopped": func(h *host) {
			require.NoError(h.t, h.ctrl.OnPluginStop(testPlugin, config.PluginMeta{ID: testPlugin}))
		},
		"the plugin started again": func(h *host) { h.startPlugin() },
		"its stream broke": func(h *host) {
			id := h.create()
			h.provider.breakStream(resourcev2.NewError("CONNECTION_ERROR", "the stream broke"))
			h.awaitEnded(id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			found, err := h.ctrl.openStream(testPlugin)
			require.NoError(t, err)
			interrupt(h)

			id := uuid.NewString()
			s := &session{id: id, pluginID: testPlugin, connectionID: testConnection, headless: false, sink: newWindowSink(h.ctrl, testPlugin, id)}
			err = h.ctrl.reserve(s, found)

			assert.Equal(t, "CONNECTION_ERROR", resourcev2.ErrorCode(err))
			assert.False(t, h.indexed(id))
		})
	}
}
