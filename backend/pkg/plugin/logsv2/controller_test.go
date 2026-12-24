package logsv2

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

func workloadResources() []sdklogs.ResourceInfo {
	return []sdklogs.ResourceInfo{{
		Resource:     "workload",
		Dimensions:   []sdklogs.SourceDimension{{Key: "pod", Label: "Pod"}, {Key: "container", Label: "Container"}},
		LimitCeiling: 100,
		Options:      []sdklogs.LogOption{{Kind: sdklogs.OptionSince, Label: "Since"}},
	}}
}

func TestAPluginThatServesV2HasItsResourcesKnownAndItsStreamOpenedOnce(t *testing.T) {
	h := newHost(t)
	h.provider.resources = workloadResources()

	h.startPlugin()

	assert.True(t, h.ctrl.HasPlugin(testPlugin))
	plugins, err := h.ctrl.ListPlugins()
	require.NoError(t, err)
	assert.Equal(t, []string{testPlugin}, plugins)
	assert.Equal(t, workloadResources(), h.ctrl.GetSupportedResources(testPlugin))
	assert.Nil(t, h.ctrl.GetSupportedResources("another"), "a plugin the controller does not hold supports nothing")
	assert.Equal(t, 1, h.provider.streamsOpened(), "a plugin has one stream and the controller opens it when the plugin starts")
	assert.False(t, h.ctrl.HasPlugin("another"))
}

func TestThePluginIsRetiredWithItsStreamAndCanStartAgain(t *testing.T) {
	h := newHost(t)
	h.provider.resources = workloadResources()
	h.startPlugin()

	require.NoError(t, h.ctrl.OnPluginStop(testPlugin, config.PluginMeta{ID: testPlugin}))

	assert.False(t, h.ctrl.HasPlugin(testPlugin))
	assert.Nil(t, h.ctrl.GetSupportedResources(testPlugin), "a plugin that stopped does not advertise what it supported")
	assert.True(t, h.provider.streamEnded(), "the stream ends with the plugin")

	// A provider refuses a second stream while one is open, so a start that finds the old one over is one that retired it.
	h.startPlugin()
	assert.Equal(t, 2, h.provider.streamsOpened())
	assert.True(t, h.ctrl.HasPlugin(testPlugin))
}

func TestAPluginIsRestartedOverItsPreviousGeneration(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	first := h.create()

	// A second start without a stop: the previous generation is retired before its replacement is published.
	h.startPlugin()

	assert.Equal(t, 2, h.provider.streamsOpened())
	assert.False(t, h.indexed(first), "a session of the previous generation does not outlive it")
}

func TestAPluginThatDoesNotServeV2ProperlyIsNotStarted(t *testing.T) {
	t.Run("what it dispenses is not a provider of contract v2", func(t *testing.T) {
		h := newHost(t)
		err := h.ctrl.OnPluginStart(testPlugin, config.PluginMeta{ID: testPlugin}, backendOf(struct{}{}))
		require.Error(t, err)
		assert.False(t, h.ctrl.HasPlugin(testPlugin))
	})
	t.Run("it dispenses nothing under the capability", func(t *testing.T) {
		h := newHost(t)
		err := h.ctrl.OnPluginStart(testPlugin, config.PluginMeta{ID: testPlugin},
			backendWithout(capability.LogV2))
		require.Error(t, err)
		assert.False(t, h.ctrl.HasPlugin(testPlugin))
	})
	t.Run("it cannot say what it supports", func(t *testing.T) {
		h := newHost(t)
		h.provider.resourcesErr = resourcev2.NewError("PROVIDER_ERROR", "no")
		err := h.ctrl.OnPluginStart(testPlugin, config.PluginMeta{ID: testPlugin}, backendOf(h.provider))
		require.Error(t, err)
		assert.False(t, h.ctrl.HasPlugin(testPlugin))
		assert.Zero(t, h.provider.streamsOpened(), "no stream is opened for a plugin that did not start")
	})
	t.Run("its stream cannot be opened", func(t *testing.T) {
		h := newHost(t)
		h.provider.streamErr = resourcev2.NewError("CONFLICT", "A log stream is already open.")
		err := h.ctrl.OnPluginStart(testPlugin, config.PluginMeta{ID: testPlugin}, backendOf(h.provider))
		require.Error(t, err)
		assert.False(t, h.ctrl.HasPlugin(testPlugin), "a plugin whose sessions could never send a line is not held")
	})
}

func TestAPluginThatAlsoServesV1StartsWhenItsV2DoesNotStart(t *testing.T) {
	for name, fail := range map[string]func(h *host){
		"it cannot say what it supports": func(h *host) { h.provider.resourcesErr = resourcev2.NewError("PROVIDER_ERROR", "no") },
		"its stream cannot be opened": func(h *host) {
			h.provider.streamErr = resourcev2.NewError("CONFLICT", "A log stream is already open.")
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			id := h.create()
			fail(h)

			// The plugin starts as a plugin of contract v1: the failure of v2 is the log's, and the previous generation of v2 is retired.
			declared := config.PluginMeta{ID: testPlugin, Capabilities: []string{capability.Log.String(), capability.LogV2.String()}}
			require.NoError(t, h.ctrl.OnPluginStart(testPlugin, declared, backendOfBoth(h.provider)))

			assert.False(t, h.ctrl.HasPlugin(testPlugin))
			plugins, err := h.ctrl.ListPlugins()
			require.NoError(t, err)
			assert.Empty(t, plugins)
			assert.Nil(t, h.ctrl.GetSupportedResources(testPlugin))
			assert.False(t, h.indexed(id), "a session of the previous generation does not outlive it")
			events := h.awaitEnded(id)
			assert.Equal(t, []theEnd{{cause: "plugin-stopped", message: "The plugin stopped."}}, endsOf(t, events, id))
			assert.True(t, h.provider.streamEnded(), "the stream of the previous generation ends")
			failed := false
			for _, record := range h.logged.Records() {
				failed = failed || record.Level == logging.LevelError
			}
			assert.True(t, failed, "the failure of v2 is logged")
		})
	}
}

// The host starts contract v1 only for a plugin whose manifest declares `log` and whose process reports it. A plugin
// that declares only `log.v2` and reports both has no v1 running, so a failure of its v2 is the plugin's failure and
// is not answered by a fallback to a contract that is not active.
func TestAPluginThatDeclaresOnlyV2AndReportsBothFailsWhenItsV2DoesNotStart(t *testing.T) {
	for name, declared := range map[string][]string{
		"declares only v2":         {capability.LogV2.String()},
		"declares nothing of logs": nil,
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.provider.resourcesErr = resourcev2.NewError("PROVIDER_ERROR", "no")

			err := h.ctrl.OnPluginStart(testPlugin, config.PluginMeta{ID: testPlugin, Capabilities: declared}, backendOfBoth(h.provider))

			require.Error(t, err)
			assert.False(t, h.ctrl.HasPlugin(testPlugin))
		})
	}
}

func TestASessionIsInTheIndexBeforeThePluginIsCalledToCreateIt(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	var indexedAtTheCall bool
	h.provider.create = func(_ *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		// The frames of a session can reach the host on the stream before the reply to its creation does, so the place they go is made first.
		indexedAtTheCall = h.indexed(opts.SessionID)
		return &sdklogs.Session{ID: opts.SessionID}, nil
	}

	id := uuid.NewString()
	_, err := h.ctrl.CreateSession(h.ctx(), testPlugin, testConnection, sdklogs.CreateSessionOptions{SessionID: id})

	require.NoError(t, err)
	assert.True(t, indexedAtTheCall)
	assert.True(t, h.indexed(id))
}

func TestCreateSessionGivesTheProviderTheIDItsConnectionAndTheReplayMarkersItAsksFor(t *testing.T) {
	h := newHost(t)
	h.startPlugin()

	// The window sets neither the ID it did not choose nor the replay markers: the lane asks for them itself.
	session, err := h.ctrl.CreateSession(h.ctx(), testPlugin, testConnection, sdklogs.CreateSessionOptions{
		Origins: []sdklogs.SourceOrigin{{ResourceKey: "workload", ResourceID: "w1"}},
		Options: sdklogs.LogSessionOptions{Follow: true, ReplayMarkers: false},
	})

	require.NoError(t, err)
	_, parseErr := uuid.Parse(session.ID)
	require.NoError(t, parseErr, "the controller gives a session the ID the window did not choose")
	calls := h.provider.callsOf("CreateSession")
	require.Len(t, calls, 1)
	opts, ok := calls[0].arg.(sdklogs.CreateSessionOptions)
	require.True(t, ok)
	assert.Equal(t, session.ID, opts.SessionID)
	assert.True(t, opts.Options.ReplayMarkers, "the lane asks the plugin for replay markers")
	assert.True(t, opts.Options.Follow, "the rest of the options are the window's")
	assert.Equal(t, testConnection, calls[0].connection, "the call carries the connection the session is on")
	assert.True(t, h.indexed(session.ID))
}

func TestCreateSessionRefusesAnIDThatIsInUseOrIsNotAUUID(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	taken := h.create()

	for name, id := range map[string]string{"in use": taken, "not a UUID": "session-1"} {
		t.Run(name, func(t *testing.T) {
			before := len(h.provider.callsOf("CreateSession"))
			_, err := h.ctrl.CreateSession(h.ctx(), testPlugin, testConnection, sdklogs.CreateSessionOptions{SessionID: id})
			require.Error(t, err)
			assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
			assert.Len(t, h.provider.callsOf("CreateSession"), before, "the plugin is not called for an ID the controller refused")
		})
	}
	assert.True(t, h.indexed(taken), "refusing a second session of an ID leaves the first in the index")
}

func TestCreateSessionOfAPluginTheControllerDoesNotHoldIsNotFound(t *testing.T) {
	h := newHost(t)

	_, err := h.ctrl.CreateSession(h.ctx(), "missing", testConnection, sdklogs.CreateSessionOptions{})

	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	assert.Equal(t, apperror.TypePluginNotFound, app.Type)
}

type admittedKey struct{}

func aReference() resourcev2.ResourceReference {
	return resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
		Provider: "provider", Authority: "authority", Type: "workload", Scope: []resourcev2.ScopeEntry{}, ID: "w1",
	}}
}

func originWith(reference *resourcev2.ResourceReference, route *resourcev2.AccessRoute) []sdklogs.SourceOrigin {
	return []sdklogs.SourceOrigin{{ResourceKey: "workload", ResourceID: "w1", Reference: reference, Route: route}}
}

func TestCreateSessionAdmitsTheReferenceOfEveryOriginAsTheLogLaneDoes(t *testing.T) {
	reference := aReference()
	route := resourcev2.AccessRoute{Connection: testConnection}
	elsewhere := resourcev2.AccessRoute{Connection: "elsewhere"}

	t.Run("a reference needs the admission of the window", func(t *testing.T) {
		h := newHost(t)
		h.startPlugin()
		_, err := h.ctrl.CreateSession(h.ctx(), testPlugin, testConnection, sdklogs.CreateSessionOptions{Origins: originWith(&reference, &route)})
		assert.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
		assert.Empty(t, h.provider.callsOf("CreateSession"))
	})
	for name, origin := range map[string][]sdklogs.SourceOrigin{
		"a reference with no route":              originWith(&reference, nil),
		"a route of another connection":          originWith(&reference, &elsewhere),
		"a second origin whose route is another": append(originWith(&reference, &route), originWith(&reference, &elsewhere)...),
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			h.ctrl.SetUIReferenceAdmitter(func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
				return ctx, nil
			})
			_, err := h.ctrl.CreateSession(h.ctx(), testPlugin, testConnection, sdklogs.CreateSessionOptions{Origins: origin})
			assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
			assert.Empty(t, h.provider.callsOf("CreateSession"))
			assert.Empty(t, h.ctrl.sessions)
		})
	}
	t.Run("a refusal of the admission ends the creation", func(t *testing.T) {
		h := newHost(t)
		h.startPlugin()
		refusal := resourcev2.NewError("FORBIDDEN", "No.")
		h.ctrl.SetUIReferenceAdmitter(func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, refusal
		})
		_, err := h.ctrl.CreateSession(h.ctx(), testPlugin, testConnection, sdklogs.CreateSessionOptions{Origins: originWith(&reference, &route)})
		assert.Same(t, refusal, err)
		assert.Empty(t, h.provider.callsOf("CreateSession"))
		assert.Empty(t, h.ctrl.sessions)
	})
	t.Run("the plugin is called with the context the admission made", func(t *testing.T) {
		h := newHost(t)
		h.startPlugin()
		var operation, plugin string
		var admittedRoute resourcev2.AccessRoute
		h.ctrl.SetUIReferenceAdmitter(func(ctx context.Context, op, pluginID string, r resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			operation, plugin, admittedRoute = op, pluginID, r
			return context.WithValue(ctx, admittedKey{}, "admitted"), nil
		})
		_, err := h.ctrl.CreateSession(h.ctx(), testPlugin, testConnection, sdklogs.CreateSessionOptions{Origins: originWith(&reference, &route)})
		require.NoError(t, err)
		assert.Equal(t, "logs.CreateSession", operation, "the operation of a log session, the one the authorisation policy is written for")
		assert.Equal(t, testPlugin, plugin)
		assert.Equal(t, route, admittedRoute)
		calls := h.provider.callsOf("CreateSession")
		require.Len(t, calls, 1)
		assert.Equal(t, "admitted", calls[0].ctx.Value(admittedKey{}))
	})
}

func TestAFailedCreationLeavesNoSessionBehindAndTheProviderIsAskedToCloseWhateverItMadeOfIt(t *testing.T) {
	for name, hook := range map[string]func(*host){
		"the plugin refuses": func(h *host) {
			h.provider.create = func(*sdktypes.PluginContext, sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
				return nil, resourcev2.NewError("PROVIDER_ERROR", "no")
			}
		},
		"the plugin answers for another session": func(h *host) {
			h.provider.create = func(*sdktypes.PluginContext, sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
				return &sdklogs.Session{ID: uuid.NewString()}, nil
			}
		},
		"the plugin answers with no session": func(h *host) {
			h.provider.create = func(*sdktypes.PluginContext, sdklogs.CreateSessionOptions) (*sdklogs.Session, error) { return nil, nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			hook(h)

			id := uuid.NewString()
			session, err := h.ctrl.CreateSession(h.ctx(), testPlugin, testConnection, sdklogs.CreateSessionOptions{SessionID: id})

			require.Error(t, err)
			assert.Nil(t, session)
			assert.False(t, h.indexed(id))
			closed := h.provider.callsOf("CloseSession")
			require.Len(t, closed, 1, "the reply may have been lost after the plugin made the session, so the plugin is asked to close it")
			assert.Equal(t, id, closed[0].session)
		})
	}
}

func TestACreationThatTheCallerAbandonedIsClosedAtThePlugin(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	ctx, cancel := context.WithCancel(h.ctx())
	h.provider.create = func(_ *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		cancel() // the window gave up while the plugin was answering
		return &sdklogs.Session{ID: opts.SessionID}, nil
	}

	id := uuid.NewString()
	_, err := h.ctrl.CreateSession(ctx, testPlugin, testConnection, sdklogs.CreateSessionOptions{SessionID: id})

	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, h.indexed(id))
	closed := h.provider.callsOf("CloseSession")
	require.Len(t, closed, 1, "a session nobody will use is not left running at the plugin")
	assert.NoError(t, closed[0].ctxErr, "the close is not cancelled with the creation it cleans up")
}

func TestACreationOnAConnectionThatIsGoneNeverReachesThePlugin(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.conns.missing = map[string]bool{testConnection: true}

	id := uuid.NewString()
	_, err := h.ctrl.CreateSession(h.ctx(), testPlugin, testConnection, sdklogs.CreateSessionOptions{SessionID: id})

	require.Error(t, err)
	assert.False(t, h.indexed(id))
	assert.Empty(t, h.provider.callsOf("CreateSession"))
}

func TestTheCallsOnASessionGoToItsPluginOnTheConnectionOfTheSession(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	ctx := h.ctx()
	selection := sdklogs.SourceSelection{Rules: []sdklogs.SourceRule{{Text: "api"}}}

	result, err := h.ctrl.UpdateSelection(ctx, testPlugin, testConnection, id, selection, 30)
	require.NoError(t, err)
	assert.Equal(t, sdklogs.SelectionResult{Revision: 7, Limit: 30}, result)

	page, err := h.ctrl.ListSources(ctx, testPlugin, testConnection, id, sdklogs.ListSourcesRequest{Text: "api", Cursor: "c1", Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, "after:c1", page.Next)

	facets, err := h.ctrl.ListFacetValues(ctx, testPlugin, testConnection, id, sdklogs.FacetValuesRequest{Key: "pod", Cursor: "c2"})
	require.NoError(t, err)
	assert.Equal(t, "after:c2", facets.Next)

	session, err := h.ctrl.GetSession(ctx, testPlugin, testConnection, id)
	require.NoError(t, err)
	assert.Equal(t, id, session.ID)

	for _, name := range []string{"UpdateSelection", "ListSources", "ListFacetValues", "GetSession"} {
		calls := h.provider.callsOf(name)
		require.Len(t, calls, 1, name)
		assert.Equal(t, id, calls[0].session, name)
		assert.Equal(t, testConnection, calls[0].connection, name)
	}
	assert.Equal(t, selection, h.provider.callsOf("UpdateSelection")[0].arg)
	assert.Equal(t, sdklogs.ListSourcesRequest{Text: "api", Cursor: "c1", Limit: 10}, h.provider.callsOf("ListSources")[0].arg)
	assert.Len(t, h.conns.looked, 1, "the connection is looked up to create a session, and a session carries it from then on")
}

func TestCloseSessionClearsTheIndexEvenWhenThePluginErrors(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	broken := resourcev2.NewError("CONNECTION_ERROR", "The plugin is not answering.")
	h.provider.closeSession = func(*sdktypes.PluginContext, string) error { return broken }

	err := h.ctrl.CloseSession(h.ctx(), testPlugin, testConnection, id)

	assert.Same(t, broken, err, "the caller is told what the plugin said")
	assert.False(t, h.indexed(id), "the host forgets a session it was asked to close, whatever the plugin answered")
	_, getErr := h.ctrl.GetSession(h.ctx(), testPlugin, testConnection, id)
	var app *apperror.AppError
	require.ErrorAs(t, getErr, &app)
	assert.Equal(t, apperror.TypeSessionNotFound, app.Type)
}

func TestCloseSessionOfASessionThePluginDoesNotKnowIsDone(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	h.provider.closeSession = func(*sdktypes.PluginContext, string) error {
		return resourcev2.NewError("NOT_FOUND", "Log session was not found.")
	}

	require.NoError(t, h.ctrl.CloseSession(h.ctx(), testPlugin, testConnection, id), "a session that is gone is what a close asks for")
	assert.False(t, h.indexed(id))
}

func TestCloseSessionIsNotCancelledWithTheCallerThatAskedForIt(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	ctx, cancel := context.WithCancel(h.ctx())
	cancel()

	require.NoError(t, h.ctrl.CloseSession(ctx, testPlugin, testConnection, id))

	closed := h.provider.callsOf("CloseSession")
	require.Len(t, closed, 1)
	require.NoError(t, closed[0].ctxErr, "the plugin is asked to close the session even when the window that asked has gone")
	assert.False(t, h.indexed(id))
}

func TestACallerOnlyTouchesTheSessionsOfItsOwnPluginAndConnection(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	other := h.startOther("other-plugin")
	mine := h.create()
	elsewhere := h.createIn(testPlugin, "other-connection")
	theirs := h.createIn("other-plugin", testConnection)
	ctx := h.ctx()
	before := h.provider.callCount() + other.callCount()

	type call func(plugin, connection, session string) error
	calls := map[string]call{
		"UpdateSelection": func(p, c, s string) error {
			_, err := h.ctrl.UpdateSelection(ctx, p, c, s, sdklogs.DefaultSelection(), 0)
			return err
		},
		"ListSources": func(p, c, s string) error {
			_, err := h.ctrl.ListSources(ctx, p, c, s, sdklogs.ListSourcesRequest{})
			return err
		},
		"ListFacetValues": func(p, c, s string) error {
			_, err := h.ctrl.ListFacetValues(ctx, p, c, s, sdklogs.FacetValuesRequest{Key: "pod"})
			return err
		},
		"GetSession":   func(p, c, s string) error { _, err := h.ctrl.GetSession(ctx, p, c, s); return err },
		"CloseSession": func(p, c, s string) error { return h.ctrl.CloseSession(ctx, p, c, s) },
	}
	for name, do := range calls {
		for who, args := range map[string][3]string{
			"another connection":            {testPlugin, "other-connection", mine},
			"another plugin":                {"other-plugin", testConnection, mine},
			"the session of another plugin": {testPlugin, testConnection, theirs},
			"a session that does not exist": {testPlugin, testConnection, uuid.NewString()},
		} {
			err := do(args[0], args[1], args[2])
			var app *apperror.AppError
			require.ErrorAs(t, err, &app, "%s by %s", name, who)
			assert.Equal(t, apperror.TypeSessionNotFound, app.Type, "%s by %s: a session of another caller is not found, as one that does not exist", name, who)
		}
	}
	assert.Equal(t, before, h.provider.callCount()+other.callCount(), "no plugin was called for a session its caller does not own")
	for _, id := range []string{mine, elsewhere, theirs} {
		assert.True(t, h.indexed(id), "a refused close leaves the session of the other caller alone")
	}
}

func TestListSessionsListsTheSessionsOfTheCallerOnly(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.startOther("other-plugin")
	first := h.create()
	second := h.create()
	h.createIn(testPlugin, "other-connection")
	h.createIn("other-plugin", testConnection)

	sessions, err := h.ctrl.ListSessions(h.ctx(), testPlugin, testConnection)
	require.NoError(t, err)

	var ids []string
	for _, s := range sessions {
		ids = append(ids, s.ID)
	}
	assert.ElementsMatch(t, []string{first, second}, ids)
	none, err := h.ctrl.ListSessions(h.ctx(), "missing", testConnection)
	assert.Empty(t, none)
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	assert.Equal(t, apperror.TypePluginNotFound, app.Type)
}
