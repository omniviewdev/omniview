package logsv2

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// The calls the window makes are JSON in and typed values out, as contract v1's are: a request that carries structure is a string of JSON that the host decodes strictly (a field the contract does not have is
// refused), and the answer is a value whose JSON the tests below write out, from doc.go.

func wrapperOf(h *host) *ServiceWrapper { return &ServiceWrapper{Ctrl: h.ctrl, Realm: h.realm} }

// ownerOf is the owner that the host's realm issued to the window a call was made by, as the context of the plugin's call carries it: only a boundary reads it. The call is over, and so is its context.
func ownerOf(ctx context.Context, t testing.TB) string {
	t.Helper()
	var owner string
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(principal invocation.Principal, _ string, _ invocation.Target) error {
		owner = principal.Owner()
		return nil
	}))
	_, err := boundary.Admit(context.WithoutCancel(ctx), "test", invocation.Target{})
	require.NoError(t, err, "the call carries a principal that the host issued")
	return owner
}

// asJSON is a value as the window receives it.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	return string(data)
}

// requireInvalidRequest asserts the class INVALID_REQUEST, whether the error is the host's (a request that was not valid JSON) or a classified error of the controller.
func requireInvalidRequest(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var app *apperror.AppError
	if errors.As(err, &app) {
		assert.Equal(t, "INVALID_REQUEST", app.Code)
		return
	}
	assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
}

func TestCreateSessionDecodesTheRequestAndAnswersTheSession(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := uuid.NewString()
	since := time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC)

	session, err := wrapperOf(h).CreateSession(h.ctx(), testPlugin, testConnection, `{
		"session_id": "`+id+`",
		"origins": [{"resource_key": "workload", "resource_id": "w1"}],
		"selection": {
			"rules": [{"defaults_only": true}, {"text": "api", "where": [{"key": "pod", "values": ["a", "b"], "not": true}]}],
			"include": [{"origin": 0, "id": "x"}],
			"exclude": [{"origin": 0, "id": "y"}]
		},
		"limit": 30,
		"options": {"follow": true, "tail_budget": 200, "since_time": "2030-01-01T00:00:00Z", "previous": true}
	}`)

	require.NoError(t, err)
	calls := h.provider.callsOf("CreateSession")
	require.Len(t, calls, 1)
	assert.Equal(t, sdklogs.CreateSessionOptions{
		SessionID: id,
		Origins:   []sdklogs.SourceOrigin{{ResourceKey: "workload", ResourceID: "w1"}},
		Selection: sdklogs.SourceSelection{
			Rules: []sdklogs.SourceRule{
				{DefaultsOnly: true},
				{Text: "api", Where: []sdklogs.DimensionFilter{{Key: "pod", Values: []string{"a", "b"}, Not: true}}},
			},
			Include: []sdklogs.SourceRef{{Origin: 0, ID: "x"}},
			Exclude: []sdklogs.SourceRef{{Origin: 0, ID: "y"}},
		},
		Limit:   30,
		Options: sdklogs.LogSessionOptions{Follow: true, TailBudget: 200, SinceTime: &since, Previous: true, ReplayMarkers: true},
	}, calls[0].arg)
	assert.Equal(t, h.realm.ScopeForWindow(h.front).Principal().Owner(), ownerOf(calls[0].ctx, t), "the creation runs as the window that asked for it")
	assert.JSONEq(t, `{
		"id": "`+id+`", "plugin_id": "logs-plugin", "connection_id": "route", "origins": [],
		"options": {"follow": true, "tail_budget": 200, "since_time": "2030-01-01T00:00:00Z", "previous": true},
		"status": "active", "summary": {"streaming": 0, "limit": 0, "ceiling": 0, "revision": 0},
		"sources": [], "replay_markers": true, "created_at": "2030-01-01T00:00:00Z"
	}`, asJSON(t, session))
}

func TestARequestWithASinceTimeAndNoTailBudgetReachesTheProviderWithNoLimitOnTheTail(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	since := time.Date(2030, time.January, 1, 9, 0, 0, 0, time.UTC)

	// What a window sends for a range: a tail budget of 0 or none at all is no limit, and the time is the range.
	for name, options := range map[string]string{
		"a tail budget of 0": `{"follow": true, "tail_budget": 0, "since_time": "2030-01-01T09:00:00Z"}`,
		"no tail budget":     `{"follow": true, "since_time": "2030-01-01T09:00:00Z"}`,
	} {
		t.Run(name, func(t *testing.T) {
			before := len(h.provider.callsOf("CreateSession"))
			_, err := wrapperOf(h).CreateSession(h.ctx(), testPlugin, testConnection, `{
				"origins": [{"resource_key": "workload", "resource_id": "w1"}],
				"options": `+options+`
			}`)

			require.NoError(t, err)
			calls := h.provider.callsOf("CreateSession")
			require.Len(t, calls, before+1)
			opts, ok := calls[before].arg.(sdklogs.CreateSessionOptions)
			require.True(t, ok)
			assert.Zero(t, opts.Options.TailBudget, "no tail budget is no limit: the plugin reads the whole range")
			require.NotNil(t, opts.Options.SinceTime)
			assert.True(t, since.Equal(*opts.Options.SinceTime))
			assert.True(t, opts.Options.Follow)
		})
	}
}

func TestARequestThatNamesNoSelectionSelectsNothing(t *testing.T) {
	h := newHost(t)
	h.startPlugin()

	_, err := wrapperOf(h).CreateSession(h.ctx(), testPlugin, testConnection, `{"origins": [{"resource_key": "workload", "resource_id": "w1"}]}`)

	require.NoError(t, err)
	opts, ok := h.provider.callsOf("CreateSession")[0].arg.(sdklogs.CreateSessionOptions)
	require.True(t, ok)
	assert.Equal(t, sdklogs.SourceSelection{}, opts.Selection, "an absent selection is the one that selects nothing, as the contract says: the window sends the default selection when it wants one")
	assert.Zero(t, opts.Limit)
}

func TestARequestIsDecodedStrictly(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	for name, encoded := range map[string]string{
		"a field the contract does not have":           `{"origins": [], "replay_markers": true}`,
		"a field of the options the window cannot set": `{"options": {"replay_markers": true}}`,
		"a field of contract v1":                       `{"options": {"tail_lines": 10}}`,
		"text that is not JSON":                        `not json`,
		"a time that is not a time":                    `{"options": {"since_time": "yesterday"}}`,
		"a limit that is not a number":                 `{"limit": "many"}`,
		"a second document after the first":            `{} {}`,
		"a selection with a field the contract lacks":  `{"selection": {"rules": [{"regex": "a"}]}}`,
		"a source reference with no place to be named": `{"selection": {"include": [{"origin": "first", "id": "x"}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := wrapperOf(h).CreateSession(h.ctx(), testPlugin, testConnection, encoded)
			requireInvalidRequest(t, err)
		})
	}
	assert.Empty(t, h.provider.callsOf("CreateSession"), "the plugin is not called for a request the host could not read")
	assert.Empty(t, h.ctrl.sessions, "and no session is made for it")
}

func TestASessionIsAnsweredWithItsStatusEndCauseSummaryAndSources(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	total, selected, waiting := 3, 2, 1
	h.provider.create = func(_ *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		return &sdklogs.Session{
			ID: opts.SessionID, Origins: []sdklogs.OriginInfo{{ResourceKey: "workload", ResourceID: "w1"}},
			Status: sdklogs.SessionEnded, EndCause: sdklogs.EndConnectionLost, EndMessage: "gone",
			Summary: sdklogs.Summary{Total: &total, Selected: &selected, Streaming: 1, Waiting: &waiting, Limit: 20, Ceiling: 100, Revision: 3},
			Sources: []sdklogs.SourceInfo{{
				Ref: sdklogs.SourceRef{ID: "a"}, Kind: "container", Label: "a", Labels: map[string]string{"pod": "a"}, Default: true,
				State: sdklogs.StateStreaming, Selected: true,
			}},
			CreatedAt: time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC),
		}, nil
	}
	id := uuid.NewString()

	session, err := wrapperOf(h).CreateSession(h.ctx(), testPlugin, testConnection, `{"session_id": "`+id+`"}`)

	require.NoError(t, err)
	assert.JSONEq(t, `{
		"id": "`+id+`", "plugin_id": "logs-plugin", "connection_id": "route",
		"origins": [{"resource_key": "workload", "resource_id": "w1"}],
		"options": {"follow": false, "tail_budget": 0, "previous": false},
		"status": "ended", "end_cause": "connection-lost", "end_message": "gone",
		"summary": {"total": 3, "selected": 2, "streaming": 1, "waiting": 1, "limit": 20, "ceiling": 100, "revision": 3},
		"sources": [{"origin": 0, "id": "a", "kind": "container", "label": "a", "labels": {"pod": "a"}, "default": true, "state": "streaming", "selected": true, "pinned": false}],
		"replay_markers": false, "created_at": "2030-01-01T00:00:00Z"
	}`, asJSON(t, session))
}

func TestUpdateSelectionDecodesTheSelectionAndTheLimit(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()

	result, err := wrapperOf(h).UpdateSelection(h.ctx(), testPlugin, testConnection, id, `{
		"selection": {"rules": [{"text": "api"}], "include": [{"origin": 0, "id": "x"}]}, "limit": 30
	}`)

	require.NoError(t, err)
	call := h.provider.callsOf("UpdateSelection")[0]
	assert.Equal(t, sdklogs.SourceSelection{Rules: []sdklogs.SourceRule{{Text: "api"}}, Include: []sdklogs.SourceRef{{ID: "x"}}}, call.arg)
	assert.JSONEq(t, `{"revision": 7, "limit": 30}`, asJSON(t, result))
	assert.Equal(t, h.realm.ScopeForWindow(h.front).Principal().Owner(), ownerOf(call.ctx, t))

	_, err = wrapperOf(h).UpdateSelection(h.ctx(), testPlugin, testConnection, id, `{"selection": {}, "limit": -1, "extra": 1}`)
	requireInvalidRequest(t, err)
}

func TestListSourcesDecodesTheFiltersTheStatesAndThePage(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()

	page, err := wrapperOf(h).ListSources(h.ctx(), testPlugin, testConnection, id, `{
		"text": "api", "where": [{"key": "pod", "values": ["a"], "not": true}],
		"states": ["streaming", "waiting", "failed"], "cursor": "c1", "limit": 10
	}`)

	require.NoError(t, err)
	assert.Equal(t, sdklogs.ListSourcesRequest{
		Text: "api", Where: []sdklogs.DimensionFilter{{Key: "pod", Values: []string{"a"}, Not: true}},
		States: []sdklogs.SourceState{sdklogs.StateStreaming, sdklogs.StateWaiting, sdklogs.StateFailed}, Cursor: "c1", Limit: 10,
	}, h.provider.callsOf("ListSources")[0].arg)
	assert.JSONEq(t, `{"sources": [], "next": "after:c1", "revision": 3}`, asJSON(t, page))

	_, err = wrapperOf(h).ListSources(h.ctx(), testPlugin, testConnection, id, `{"states": ["asleep"]}`)
	requireInvalidRequest(t, err)
}

func TestAPageOfSourcesCarriesItsCountsAndFacets(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	total, matching, count := 340, 12, 7
	h.provider.sourcePage = &sdklogs.SourcePage{
		Sources: []sdklogs.SourceInfo{{Ref: sdklogs.SourceRef{ID: "a"}, State: sdklogs.StateAvailable}},
		Next:    "n", Revision: 5, Total: &total, Matching: &matching,
		Facets: []sdklogs.Facet{{Key: "pod", Values: []sdklogs.FacetValue{{Value: "api-1", Count: &count}, {Value: "api-2"}}, More: true}},
	}

	page, err := wrapperOf(h).ListSources(h.ctx(), testPlugin, testConnection, id, `{}`)

	require.NoError(t, err)
	assert.JSONEq(t, `{
		"sources": [{"origin": 0, "id": "a", "kind": "", "label": "", "labels": {}, "default": false, "state": "available", "selected": false, "pinned": false}],
		"next": "n", "revision": 5, "total": 340, "matching": 12,
		"facets": [{"key": "pod", "values": [{"value": "api-1", "count": 7}, {"value": "api-2"}], "more": true}]
	}`, asJSON(t, page), "a count the plugin does not know is absent, never zero")
}

func TestListFacetValuesDecodesTheKeyTheTextAndThePage(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()

	page, err := wrapperOf(h).ListFacetValues(h.ctx(), testPlugin, testConnection, id, `{"key": "pod", "text": "api", "cursor": "c2", "limit": 5}`)

	require.NoError(t, err)
	assert.Equal(t, sdklogs.FacetValuesRequest{Key: "pod", Text: "api", Cursor: "c2", Limit: 5}, h.provider.callsOf("ListFacetValues")[0].arg)
	assert.JSONEq(t, `{"values": [], "next": "after:c2"}`, asJSON(t, page))
	_, err = wrapperOf(h).ListFacetValues(h.ctx(), testPlugin, testConnection, id, `{"key": "pod", "regex": "a"}`)
	requireInvalidRequest(t, err)
}

func TestTheOtherCallsPassThroughAndAnswerLists(t *testing.T) {
	h := newHost(t)
	h.provider.resources = []sdklogs.ResourceInfo{{
		Resource:     "workload",
		Dimensions:   []sdklogs.SourceDimension{{Key: "pod", Label: "Pod"}},
		LimitCeiling: 100,
		Options:      []sdklogs.LogOption{{Kind: sdklogs.OptionSince, Label: "Since"}, {Kind: sdklogs.OptionPrevious, Label: "Previous"}, {Kind: sdklogs.OptionTail, Label: "Tail"}, {Kind: sdklogs.OptionKind(9), Label: "?"}},
	}}
	h.startPlugin()
	id := h.create()
	w := wrapperOf(h)

	assert.JSONEq(t, `[{"resource": "workload", "dimensions": [{"key": "pod", "label": "Pod"}], "limit_ceiling": 100,
		"options": [{"kind": "since", "label": "Since"}, {"kind": "previous", "label": "Previous"}, {"kind": "tail", "label": "Tail"}, {"kind": "unknown", "label": "?"}]}]`,
		asJSON(t, w.GetSupportedResources(testPlugin)))
	assert.JSONEq(t, `[]`, asJSON(t, w.GetSupportedResources("missing")), "a plugin that supports nothing answers a list, not null")
	assert.True(t, w.HasPlugin(testPlugin))
	assert.False(t, w.HasPlugin("missing"))
	plugins, err := w.ListPlugins()
	require.NoError(t, err)
	assert.Equal(t, []string{testPlugin}, plugins)

	session, err := w.GetSession(h.ctx(), testPlugin, testConnection, id)
	require.NoError(t, err)
	assert.Equal(t, id, session.ID)
	assert.Equal(t, testPlugin, session.PluginID)
	assert.Equal(t, testConnection, session.ConnectionID)
	sessions, err := w.ListSessions(h.ctx(), testPlugin, testConnection)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.Equal(t, id, sessions[0].ID)
	none, err := w.ListSessions(h.ctx(), testPlugin, "other-connection")
	require.NoError(t, err)
	assert.JSONEq(t, `[]`, asJSON(t, none), "a caller with no session is answered a list, not null")

	require.NoError(t, w.CloseSession(h.ctx(), testPlugin, testConnection, id))
	assert.False(t, h.indexed(id))
}

func TestTheWrapperRefusesASessionOfAnotherCallerAsTheControllerDoes(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	w := wrapperOf(h)

	for name, err := range map[string]error{
		"GetSession":      func() error { _, err := w.GetSession(h.ctx(), testPlugin, "elsewhere", id); return err }(),
		"CloseSession":    w.CloseSession(h.ctx(), testPlugin, "elsewhere", id),
		"UpdateSelection": func() error { _, err := w.UpdateSelection(h.ctx(), testPlugin, "elsewhere", id, `{}`); return err }(),
		"ListSources":     func() error { _, err := w.ListSources(h.ctx(), testPlugin, "elsewhere", id, `{}`); return err }(),
		"ListFacetValues": func() error {
			_, err := w.ListFacetValues(h.ctx(), testPlugin, "elsewhere", id, `{"key":"pod"}`)
			return err
		}(),
	} {
		var app *apperror.AppError
		require.ErrorAs(t, err, &app, name)
		assert.Equal(t, apperror.TypeSessionNotFound, app.Type, name)
	}
	assert.True(t, h.indexed(id))
}

func TestCreateSessionRefusesWhatTheSDKWouldRefuseBeforeTheIndexOrThePluginIsTouched(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	for name, opts := range map[string]sdklogs.CreateSessionOptions{
		"a negative limit":      {Limit: -1},
		"a negative tail":       {Options: sdklogs.LogSessionOptions{TailBudget: -1}},
		"an origin with no key": {Origins: []sdklogs.SourceOrigin{{ResourceID: "w1"}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := h.ctrl.CreateSession(h.ctx(), testPlugin, testConnection, opts)
			assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
		})
	}
	assert.Empty(t, h.provider.callsOf("CreateSession"))
	assert.Empty(t, h.provider.callsOf("CloseSession"), "there is nothing to clean up after a request that was refused at the door")
	assert.Empty(t, h.ctrl.sessions)
}
