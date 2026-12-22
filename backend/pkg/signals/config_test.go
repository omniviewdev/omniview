package signals_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const (
	pinned    = "https://metrics.example"
	mainURL   = pinned + "/api"
	mirrorURL = "https://mirror.example/x"
	secret    = "ghp_0123456789abcdef0123456789abcdef"
)

func alphaKey() access.Key { return access.Key{Plugin: hubtest.Alpha, Connection: connection} }

func settingsForm() signals.Form {
	return signals.Form{
		Fields: []signals.SettingField{
			{Name: "url", Display: "URL", Help: "", Type: signals.SettingURL, Required: true, Choices: nil},
			{Name: "mirror", Display: "Mirror", Help: "", Type: signals.SettingText, Required: false, Choices: nil},
			{Name: "note", Display: "Note", Help: "", Type: signals.SettingText, Required: false, Choices: nil},
		},
		CredentialSlots: []signals.CredentialSlot{{Name: "pinned", Origins: []string{pinned}}, {Name: "open", Origins: nil}},
	}
}

func settings(pairs ...string) []signals.SettingValue {
	out := make([]signals.SettingValue, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, signals.SettingValue{Name: pairs[i], Value: pairs[i+1]})
	}
	return out
}

func stored() signals.Datasource {
	return signals.Datasource{ID: "ds-1", Name: "main", Values: settings("url", mainURL), CredentialSlot: "pinned"}
}

func newSource() *signals.Datasource {
	return &signals.Datasource{ID: "", Name: "new", Values: settings("url", mainURL), CredentialSlot: "pinned"}
}

func preview(datasource, expression string) *signals.PreviewRequest {
	return &signals.PreviewRequest{
		Datasource: datasource,
		Recipe: signals.Recipe{
			ID: "recipe", Evaluator: hubtest.Alpha, Expression: expression, Params: []signals.RecipeParam{{Name: "window", Value: "5m"}},
		},
		Subject: hubtest.Subject(hubtest.Alpha, connection, "things", "a"),
		Window:  signals.ReadWindow{Current: &signals.CurrentRead{At: 1, MaxSampleAge: 0}, Range: nil, Rows: nil},
	}
}

func discovery(datasource string) *signals.DiscoverRequest {
	return &signals.DiscoverRequest{
		Datasource: datasource, Metric: "up", Label: "job", Matchers: []signals.Label{{Key: "zone", Value: "a"}}, From: 1, To: 2, Limit: 10,
	}
}

// asked is each operation that a person is asked about, with a request that is good.
func asked() map[string]signals.ConfigureRequest {
	return map[string]signals.ConfigureRequest{
		"save":            {Save: newSource()},
		"delete":          {Delete: &signals.DeleteDatasource{ID: "ds-1"}},
		"test saved":      {Test: &signals.Datasource{ID: "ds-1", Name: "", Values: nil, CredentialSlot: ""}},
		"test unsaved":    {Test: newSource()},
		"discovery":       {Discover: discovery("ds-1")},
		"discovery own":   {Discover: discovery("")},
		"preview":         {Preview: preview("ds-1", "up")},
		"preview own":     {Preview: preview("", "up")},
		"save of a saved": {Save: &signals.Datasource{ID: "ds-1", Name: "renamed", Values: settings("url", mainURL), CredentialSlot: "pinned"}},
	}
}

// read says whether a request reads the settings only, which no person is asked about.
func read(request signals.ConfigureRequest) bool {
	return request.Settings != nil || request.List != nil
}

func sent(fake *hubtest.ConfigFake) []signals.ConfigureRequest {
	var out []signals.ConfigureRequest
	for _, request := range fake.Requests() {
		if !read(request) {
			out = append(out, request)
		}
	}
	return out
}

// person is the approver of a test: it answers what it is told to, after running what the test does while the question stands.
type person struct {
	yes    bool
	during func(context.Context, hub.ConfigQuestion)
	got    []hub.ConfigQuestion
}

func (p *person) ApproveConfig(ctx context.Context, question hub.ConfigQuestion) bool {
	p.got = append(p.got, question)
	if p.during != nil {
		p.during(ctx, question)
	}
	return p.yes
}

// registry counts the lookups of providers, and lets a test replace one.
type registry struct {
	providers hubtest.Providers
	lookups   int
}

func (r *registry) Provider(plugin string) (signals.Provider, bool) {
	r.lookups++
	return r.providers.Provider(plugin)
}

type broker struct {
	hub    *hub.Hub
	alpha  *hubtest.ConfigFake
	person *person
	policy *rules
	found  *registry
}

func newBroker(t *testing.T) broker {
	t.Helper()
	out := broker{alpha: hubtest.NewConfigFake(settingsForm(), stored()), person: &person{yes: true}, policy: &rules{}}
	out.found = &registry{providers: hubtest.Providers{hubtest.Alpha: out.alpha}}
	out.hub = configured(t, hub.Config{Providers: out.found, Policy: out.policy, Approver: out.person})
	return out
}

func call(request signals.ConfigureRequest) hub.ConfigCall {
	request.Connection = connection
	return hub.ConfigCall{Plugin: hubtest.Alpha, Request: request, Current: nil}
}

func (b broker) do(t *testing.T, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
	t.Helper()
	return b.hub.Configure(t.Context(), window(), call(request))
}

func TestOnlyAWindowMayConfigure(t *testing.T) {
	principals := map[string]invocation.Principal{
		"host":       invocation.NewScope(invocation.KindHost).Principal(),
		"plugin ui":  invocation.NewScope(invocation.KindPluginUI).Principal(),
		"plugin":     invocation.ForPlugin(hubtest.Alpha).Principal(),
		"agent":      invocation.ForAgent("session").Principal(),
		"automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", hubtest.Alpha, connection)).Principal(),
		"nobody":     {},
	}
	requests := asked()
	requests["settings"] = signals.ConfigureRequest{Settings: &signals.ReadSettings{}}
	requests["list"] = signals.ConfigureRequest{List: &signals.ListDatasources{}}
	for kind, caller := range principals {
		for name, request := range requests {
			t.Run(kind+" "+name, func(t *testing.T) {
				b := newBroker(t)
				_, err := b.hub.Configure(t.Context(), caller, call(request))
				require.Equal(t, hub.ClassDenied, hub.ClassOf(err))
				require.Zero(t, b.found.lookups, "no provider is looked for")
				require.Empty(t, b.alpha.Requests())
				require.Empty(t, b.person.got)
			})
		}
	}
	t.Run("a window that the rules refuse", func(t *testing.T) {
		b := newBroker(t)
		caller := window()
		b.policy.refuse(caller, alphaKey())
		_, err := b.hub.Configure(t.Context(), caller, call(signals.ConfigureRequest{List: &signals.ListDatasources{}}))
		require.Equal(t, hub.ClassDenied, hub.ClassOf(err))
		require.Zero(t, b.found.lookups)
		require.Empty(t, b.alpha.Requests())
	})
}

func TestAWindowReadsTheFormAndTheListWithNoQuestion(t *testing.T) {
	b := newBroker(t)
	form, err := b.do(t, signals.ConfigureRequest{Settings: &signals.ReadSettings{}})
	require.NoError(t, err)
	require.Equal(t, settingsForm(), *form.Settings)
	list, err := b.do(t, signals.ConfigureRequest{List: &signals.ListDatasources{}})
	require.NoError(t, err)
	require.Equal(t, []signals.Datasource{stored()}, list.List.Datasources)
	require.Empty(t, b.person.got)
	for _, request := range b.alpha.Requests() {
		require.Equal(t, connection, request.Connection)
		require.Equal(t, hub.RowsDeadline, request.Deadline, "the deadline is the hub's")
	}
}

func TestNothingIsSentWithoutAYes(t *testing.T) {
	for name, request := range asked() {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t)
			b.person.yes = false
			_, err := b.do(t, request)
			require.ErrorIs(t, err, hub.ErrNotConfirmed)
			require.Len(t, b.person.got, 1)
			require.Empty(t, sent(b.alpha))
		})
		t.Run(name+" with nobody to ask", func(t *testing.T) {
			b := newBroker(t)
			b.hub = configured(t, hub.Config{Providers: b.found, Policy: b.policy})
			_, err := b.do(t, request)
			require.ErrorIs(t, err, hub.ErrNotConfirmed)
			require.Empty(t, sent(b.alpha))
		})
	}
}

func TestAValueTheFormRefusesAsksNobody(t *testing.T) {
	bad := map[string]*signals.Datasource{
		"a URL that is none": {Name: "n", Values: settings("url", "ftp://metrics.example")},
		"a required setting": {Name: "n", Values: settings("note", "x")},
		"an unknown setting": {Name: "n", Values: settings("url", mainURL, "other", "x")},
		"an unknown slot":    {Name: "n", Values: settings("url", mainURL), CredentialSlot: "nowhere"},
		"no name":            {Name: "", Values: settings("url", mainURL)},
	}
	for name, datasource := range bad {
		for operation, request := range map[string]signals.ConfigureRequest{"save": {Save: datasource}, "test": {Test: datasource}} {
			if name == "no name" && operation == "test" {
				continue // A test of settings that are not saved needs no name.
			}
			if name == "an unknown slot" && operation == "test" {
				continue // A test of settings that are not saved sends no slot.
			}
			t.Run(operation+" "+name, func(t *testing.T) {
				b := newBroker(t)
				_, err := b.do(t, request)
				require.Equal(t, hub.ClassInvalid, hub.ClassOf(err))
				require.Empty(t, b.person.got)
				require.Empty(t, sent(b.alpha))
			})
		}
	}
}

func TestTheSnapshotAskedIsTheSnapshotSent(t *testing.T) {
	t.Run("save", func(t *testing.T) {
		b := newBroker(t)
		input := newSource()
		b.person.during = func(_ context.Context, question hub.ConfigQuestion) {
			input.Name, input.CredentialSlot, input.Values[0].Value = "other", "open", "https://elsewhere.example"
			question.URLs[0].Value = "https://elsewhere.example"
			question.Origins[0] = "https://elsewhere.example"
		}
		saved, err := b.do(t, signals.ConfigureRequest{Save: input})
		require.NoError(t, err)
		requests := sent(b.alpha)
		require.Len(t, requests, 1)
		require.Equal(t, "new", requests[0].Save.Name)
		require.Equal(t, "pinned", requests[0].Save.CredentialSlot)
		require.Equal(t, settings("url", mainURL), requests[0].Save.Values)
		require.Equal(t, requests[0].Save.ID, saved.Saved.ID)
	})
	t.Run("discovery", func(t *testing.T) {
		b := newBroker(t)
		input := discovery("ds-1")
		b.person.during = func(context.Context, hub.ConfigQuestion) {
			input.Datasource, input.Metric, input.Matchers[0].Value = "ds-2", "other", "b"
		}
		_, err := b.do(t, signals.ConfigureRequest{Discover: input})
		require.NoError(t, err)
		require.Equal(t, discovery("ds-1"), sent(b.alpha)[0].Discover)
	})
	t.Run("preview", func(t *testing.T) {
		b := newBroker(t)
		input := preview("ds-1", "up")
		b.person.during = func(context.Context, hub.ConfigQuestion) {
			input.Recipe.Expression, input.Recipe.Params[0].Value = "other", "1h"
			input.Subject.Subject.Reference.Address.ID = "b"
			input.Window.Current.At = 2
		}
		_, err := b.do(t, signals.ConfigureRequest{Preview: input})
		require.NoError(t, err)
		require.Equal(t, preview("ds-1", "up"), sent(b.alpha)[0].Preview)
	})
}

func TestAPluginRetiredDuringTheQuestionGetsNothing(t *testing.T) {
	type meanwhile struct {
		do    func(b *broker, caller invocation.Principal, call *hub.ConfigCall, cancel context.CancelFunc, other *hubtest.ConfigFake, current *error)
		class hub.Class
	}
	for name, test := range map[string]meanwhile{
		"the plugin is retired": {func(b *broker, _ invocation.Principal, _ *hub.ConfigCall, _ context.CancelFunc, _ *hubtest.ConfigFake, _ *error) {
			b.hub.Retire(hubtest.Alpha, "")
		}, hub.ClassUnavailable},
		"the connection is retired": {func(b *broker, _ invocation.Principal, _ *hub.ConfigCall, _ context.CancelFunc, _ *hubtest.ConfigFake, _ *error) {
			b.hub.Retire(hubtest.Alpha, connection)
		}, hub.ClassUnavailable},
		"everything is retired": {func(b *broker, _ invocation.Principal, _ *hub.ConfigCall, _ context.CancelFunc, _ *hubtest.ConfigFake, _ *error) {
			b.hub.Retire("", "")
		}, hub.ClassUnavailable},
		"the hub closes": {func(b *broker, _ invocation.Principal, _ *hub.ConfigCall, _ context.CancelFunc, _ *hubtest.ConfigFake, _ *error) {
			go b.hub.Close()
			synctest.Wait()
		}, hub.ClassUnavailable},
		"the plugin is reloaded": {func(b *broker, _ invocation.Principal, _ *hub.ConfigCall, _ context.CancelFunc, other *hubtest.ConfigFake, _ *error) {
			b.found.providers[hubtest.Alpha] = other
		}, hub.ClassUnavailable},
		"the plugin is gone": {func(b *broker, _ invocation.Principal, _ *hub.ConfigCall, _ context.CancelFunc, _ *hubtest.ConfigFake, _ *error) {
			delete(b.found.providers, hubtest.Alpha)
		}, hub.ClassUnavailable},
		"the caller loses access": {func(b *broker, caller invocation.Principal, _ *hub.ConfigCall, _ context.CancelFunc, _ *hubtest.ConfigFake, _ *error) {
			b.policy.refuse(caller, alphaKey())
		}, hub.ClassDenied},
		"the window is gone": {func(_ *broker, _ invocation.Principal, _ *hub.ConfigCall, _ context.CancelFunc, _ *hubtest.ConfigFake, current *error) {
			*current = errors.New("the window closed")
		}, hub.ClassUnavailable},
	} {
		for operation, request := range asked() {
			t.Run(name+", "+operation, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					b := newBroker(t)
					caller, other := window(), hubtest.NewConfigFake(settingsForm(), stored())
					var gone error
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					made := call(request)
					made.Current = func() error { return gone }
					b.person.during = func(context.Context, hub.ConfigQuestion) { test.do(&b, caller, &made, cancel, other, &gone) }

					_, err := b.hub.Configure(ctx, caller, made)

					require.Equal(t, test.class, hub.ClassOf(err), err)
					require.NotErrorIs(t, err, hub.ErrNotConfirmed)
					require.Empty(t, sent(b.alpha))
					require.Empty(t, other.Requests(), "what replaced the provider is told nothing")
				})
			})
		}
	}
	t.Run("retired while access is asked again", func(t *testing.T) {
		b := newBroker(t)
		b.person.during = func(context.Context, hub.ConfigQuestion) {
			b.policy.onAsk(func() { b.hub.Retire(hubtest.Alpha, connection) })
		}
		_, err := b.do(t, asked()["save"])
		require.Equal(t, hub.ClassUnavailable, hub.ClassOf(err))
		require.Empty(t, sent(b.alpha))
	})
	t.Run("the caller gives up", func(t *testing.T) {
		b := newBroker(t)
		ctx, cancel := context.WithCancel(t.Context())
		b.person.during = func(context.Context, hub.ConfigQuestion) { cancel() }
		_, err := b.hub.Configure(ctx, window(), call(asked()["save"]))
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, sent(b.alpha))
	})
	t.Run("a retirement ends the question", func(t *testing.T) {
		b := newBroker(t)
		var ended error
		b.person.during = func(ctx context.Context, _ hub.ConfigQuestion) {
			b.hub.Retire(hubtest.Alpha, "")
			ended = ctx.Err()
		}
		_, err := b.do(t, asked()["save"])
		require.Error(t, err)
		require.ErrorIs(t, ended, context.Canceled)
	})
	t.Run("a retirement during the call ends it", func(t *testing.T) {
		b := newBroker(t)
		b.alpha.OnConfigure(func(ctx context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
			if request.Save == nil {
				return signals.ConfigureResponse{}, nil
			}
			b.hub.Retire(hubtest.Alpha, connection)
			return signals.ConfigureResponse{}, ctx.Err()
		})
		_, err := b.do(t, asked()["save"])
		require.Equal(t, hub.ClassUnavailable, hub.ClassOf(err))
	})
}

// What a provider answers is the connection's, so the caller is asked about again before it is given the answer.
func TestAnAnswerIsGivenOnlyToACallerThatMayStillHaveIt(t *testing.T) {
	for name, test := range map[string]struct {
		lose  func(b broker, caller invocation.Principal, gone *error)
		class hub.Class
	}{
		"access is lost":        {func(b broker, caller invocation.Principal, _ *error) { b.policy.refuse(caller, alphaKey()) }, hub.ClassDenied},
		"the window is gone":    {func(_ broker, _ invocation.Principal, gone *error) { *gone = errors.New("the window closed") }, hub.ClassUnavailable},
		"the plugin is retired": {func(b broker, _ invocation.Principal, _ *error) { b.hub.Retire(hubtest.Alpha, "") }, hub.ClassUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t)
			caller := window()
			var gone error
			b.alpha.OnConfigure(func(context.Context, signals.ConfigureRequest) (signals.ConfigureResponse, error) {
				test.lose(b, caller, &gone)
				return signals.ConfigureResponse{}, nil
			})
			made := call(signals.ConfigureRequest{List: &signals.ListDatasources{}})
			made.Current = func() error { return gone }
			got, err := b.hub.Configure(t.Context(), caller, made)
			require.Error(t, err)
			require.Equal(t, test.class, hub.ClassOf(err))
			require.Zero(t, got)
		})
	}
}

func TestTheHostMakesTheID(t *testing.T) {
	b := newBroker(t)
	var ids []string
	for range 2 {
		saved, err := b.do(t, signals.ConfigureRequest{Save: newSource()})
		require.NoError(t, err)
		ids = append(ids, saved.Saved.ID)
	}
	for i, id := range ids {
		require.Regexp(t, `^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, id)
		require.Equal(t, id, sent(b.alpha)[i].Save.ID)
		require.Equal(t, id, b.person.got[i].DatasourceID)
	}
	require.NotEqual(t, ids[0], ids[1])
}

func TestAnUnknownIDIsNotSaved(t *testing.T) {
	for name, request := range map[string]signals.ConfigureRequest{
		"save":      {Save: &signals.Datasource{ID: "ds-404", Name: "n", Values: settings("url", mainURL)}},
		"delete":    {Delete: &signals.DeleteDatasource{ID: "ds-404"}},
		"test":      {Test: &signals.Datasource{ID: "ds-404"}},
		"discovery": {Discover: discovery("ds-404")},
		"preview":   {Preview: preview("ds-404", "up")},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t)
			_, err := b.do(t, request)
			require.Equal(t, hub.ClassNotFound, hub.ClassOf(err))
			require.Empty(t, b.person.got)
			require.Empty(t, sent(b.alpha))
		})
	}
}

func TestASecondOperationIsBusy(t *testing.T) {
	b := newBroker(t)
	beta := hubtest.NewConfigFake(settingsForm())
	b.found.providers[hubtest.Beta] = beta
	caller := window()
	other := func(plugin, connectionID string, request signals.ConfigureRequest) error {
		request.Connection = connectionID
		_, err := b.hub.Configure(t.Context(), caller, hub.ConfigCall{Plugin: plugin, Request: request, Current: nil})
		return err
	}
	list := signals.ConfigureRequest{List: &signals.ListDatasources{}}
	var during []error
	b.person.during = func(context.Context, hub.ConfigQuestion) {
		b.person.during = nil
		before := len(b.alpha.Requests())
		during = append(during, other(hubtest.Alpha, connection, asked()["delete"]), other(hubtest.Alpha, connection, list),
			other(hubtest.Alpha, "another", list))
		require.Len(t, b.alpha.Requests(), before, "nothing of a busy call reaches the provider")
		require.NoError(t, other(hubtest.Beta, connection, list), "another plugin is not held up")
	}
	_, err := b.hub.Configure(t.Context(), caller, call(asked()["save"]))
	require.NoError(t, err)
	require.Len(t, during, 3)
	for _, err := range during {
		require.ErrorIs(t, err, hub.ErrBusy)
		require.Equal(t, hub.ClassUnavailable, hub.ClassOf(err))
	}
	require.Len(t, b.person.got, 1, "nothing was queued")
	require.NoError(t, other(hubtest.Alpha, connection, list), "the plugin is free again")

	b.person.yes = false
	require.ErrorIs(t, other(hubtest.Alpha, connection, asked()["delete"]), hub.ErrNotConfirmed)
	require.NoError(t, other(hubtest.Alpha, connection, list), "also after an operation that failed")
}

func TestAQuestionNamesEveryURLTheSlotAndItsPins(t *testing.T) {
	question := func(t *testing.T, request signals.ConfigureRequest, list ...signals.Datasource) hub.ConfigQuestion {
		t.Helper()
		b := newBroker(t)
		if list != nil {
			b.alpha = hubtest.NewConfigFake(settingsForm(), list...)
			b.found.providers[hubtest.Alpha] = b.alpha
		}
		b.person.yes = false
		_, err := b.do(t, request)
		require.ErrorIs(t, err, hub.ErrNotConfirmed)
		return b.person.got[0]
	}
	two := settings("url", mainURL, "mirror", mirrorURL, "note", "plain words")
	urls := settings("url", mainURL, "mirror", mirrorURL)
	saved := signals.Datasource{ID: "ds-1", Name: "main", Values: two, CredentialSlot: "pinned"}
	full := hub.ConfigQuestion{
		Operation: hub.ConfigSave, Plugin: hubtest.Alpha, Connection: connection, DatasourceID: "ds-1", Datasource: "main",
		URLs: urls, CredentialSlot: "pinned", Origins: []string{pinned}, Recipe: "", RecipeBytes: 0,
	}
	assert.Equal(t, full, question(t, signals.ConfigureRequest{Save: &saved}, saved), "save")
	for _, stored := range []struct {
		operation hub.ConfigOperation
		request   signals.ConfigureRequest
	}{
		{hub.ConfigDelete, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}}},
		{hub.ConfigTest, signals.ConfigureRequest{Test: &signals.Datasource{ID: "ds-1"}}},
		{hub.ConfigDiscover, signals.ConfigureRequest{Discover: discovery("ds-1")}},
	} {
		want := full
		want.Operation = stored.operation
		assert.Equal(t, want, question(t, stored.request, saved), stored.operation)
	}

	unsaved := full
	unsaved.Operation, unsaved.DatasourceID, unsaved.CredentialSlot, unsaved.Origins = hub.ConfigTest, "", "", nil
	assert.Equal(t, unsaved, question(t, signals.ConfigureRequest{Test: &saved}), "a test of settings that are not saved names no slot")

	open := signals.Datasource{ID: "ds-1", Name: "main", Values: urls, CredentialSlot: "open"}
	got := question(t, signals.ConfigureRequest{Test: &signals.Datasource{ID: "ds-1"}}, open)
	assert.Equal(t, "open", got.CredentialSlot)
	assert.Empty(t, got.Origins, "a slot with no pins says none")

	long := "sum(" + strings.Repeat("é", hub.MaxQuestionRecipeBytes) + ")"
	got = question(t, signals.ConfigureRequest{Preview: preview("ds-1", long)}, saved)
	assert.Equal(t, hub.ConfigPreview, got.Operation)
	assert.Equal(t, urls, got.URLs)
	assert.Equal(t, len(long), got.RecipeBytes)
	assert.LessOrEqual(t, len(got.Recipe), hub.MaxQuestionRecipeBytes)
	assert.Equal(t, "sum("+strings.Repeat("é", (hub.MaxQuestionRecipeBytes-4)/2), got.Recipe, "cut between characters")

	got = question(t, signals.ConfigureRequest{Discover: discovery("")})
	assert.Equal(t, hub.ConfigQuestion{
		Operation: hub.ConfigDiscover, Plugin: hubtest.Alpha, Connection: connection, DatasourceID: "", Datasource: "",
		URLs: nil, CredentialSlot: "", Origins: nil, Recipe: "", RecipeBytes: 0,
	}, got, "the connection's own source")
}

// A destination or a slot that the host cannot name is not one that a person can be asked about, so nothing is sent with its credential.
func TestADestinationThatCannotBeNamedIsNotAskedAbout(t *testing.T) {
	for name, list := range map[string]struct {
		datasource signals.Datasource
		dropped    int
	}{
		"a value that the answer left out": {signals.Datasource{ID: "ds-1", Name: "main", CredentialSlot: "pinned", Values: settings("note", secret)}, 1},
		"a slot that the form lacks":       {signals.Datasource{ID: "ds-1", Name: "main", CredentialSlot: "gone", Values: settings("url", mainURL)}, 0},
	} {
		for operation, request := range map[string]signals.ConfigureRequest{
			"test":      {Test: &signals.Datasource{ID: "ds-1"}},
			"discovery": {Discover: discovery("ds-1")},
			"preview":   {Preview: preview("ds-1", "up")},
		} {
			t.Run(name+", "+operation, func(t *testing.T) {
				b := newBroker(t)
				b.alpha = hubtest.NewConfigFake(settingsForm(), list.datasource)
				b.found.providers[hubtest.Alpha] = b.alpha
				_, err := b.do(t, request)
				require.Error(t, err)
				require.Equal(t, hub.ClassFailed, hub.ClassOf(err))
				require.Empty(t, b.person.got)
				require.Empty(t, sent(b.alpha))
			})
		}
		t.Run(name+", delete", func(t *testing.T) {
			b := newBroker(t)
			b.alpha = hubtest.NewConfigFake(settingsForm(), list.datasource)
			b.found.providers[hubtest.Alpha] = b.alpha
			_, err := b.do(t, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}})
			require.NoError(t, err, "a datasource that cannot be used can still be removed")
		})
	}
}

func TestASecretIsRefusedAndNeverForwarded(t *testing.T) {
	quoted := `up{job="` + secret + `"}`
	param := preview("ds-1", "up")
	param.Recipe.Params[0].Value = secret
	subject := preview("ds-1", "up")
	subject.Subject.Subject.Reference.Address.ID = secret
	recipeID := preview("ds-1", "up")
	recipeID.Recipe.ID = secret
	metric, matcher, matcherKey := discovery("ds-1"), discovery("ds-1"), discovery("ds-1")
	metric.Metric, matcher.Matchers[0].Value, matcherKey.Matchers[0].Key = secret, secret, secret
	for name, request := range map[string]signals.ConfigureRequest{
		"a name":                  {Save: &signals.Datasource{Name: secret, Values: settings("url", mainURL)}},
		"a value":                 {Save: &signals.Datasource{Name: "n", Values: settings("url", mainURL, "note", secret)}},
		"a URL with a user":       {Save: &signals.Datasource{Name: "n", Values: settings("url", "https://u:p@metrics.example")}},
		"a URL with a query":      {Test: &signals.Datasource{Name: "n", Values: settings("url", mainURL+"?key=v")}},
		"the slot":                {Save: &signals.Datasource{Name: "n", Values: settings("url", mainURL), CredentialSlot: secret}},
		"the id of a save":        {Save: &signals.Datasource{ID: secret, Name: "n", Values: settings("url", mainURL)}},
		"the id of a delete":      {Delete: &signals.DeleteDatasource{ID: secret}},
		"a metric":                {Discover: metric},
		"a matcher":               {Discover: matcher},
		"a matcher key":           {Discover: matcherKey},
		"an expression":           {Preview: preview("ds-1", secret)},
		"inside an expression":    {Preview: preview("ds-1", quoted)},
		"a password it assigns":   {Preview: preview("ds-1", `connect("password=hunter2hunter2")`)},
		"a param of a recipe":     {Preview: param},
		"the id of a recipe":      {Preview: recipeID},
		"the subject of a recipe": {Preview: subject},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t)
			_, err := b.do(t, request)
			require.Equal(t, hub.ClassInvalid, hub.ClassOf(err))
			require.NotContains(t, err.Error(), secret)
			require.NotContains(t, err.Error(), "hunter2")
			require.Empty(t, b.alpha.Requests())
			require.Empty(t, b.person.got)
		})
	}
}

// A preview tells the provider of a subject. The rules were asked about the provider's connection only, so a subject of another plugin is not one of it.
func TestAPreviewOfAnotherPluginsSubjectTellsNothing(t *testing.T) {
	b := newBroker(t)
	foreign := preview("ds-1", "up")
	foreign.Subject = hubtest.Subject(hubtest.Beta, connection, "things", "a")
	_, err := b.do(t, signals.ConfigureRequest{Preview: foreign})
	require.Equal(t, hub.ClassInvalid, hub.ClassOf(err))
	require.Empty(t, b.alpha.Requests())
	require.Empty(t, b.person.got)
}

func TestAnUnsavedTestSendsNoIDAndNoSlot(t *testing.T) {
	b := newBroker(t)
	_, err := b.do(t, signals.ConfigureRequest{Test: &signals.Datasource{ID: "ds-1", Name: "edited", Values: settings("url", mainURL), CredentialSlot: "pinned"}})
	require.NoError(t, err)
	require.Equal(t, &signals.Datasource{ID: "", Name: "edited", Values: settings("url", mainURL), CredentialSlot: ""}, sent(b.alpha)[0].Test)
}

func TestASaveRetiresTheConnection(t *testing.T) {
	for name, test := range map[string]struct {
		request signals.ConfigureRequest
		fail    bool
		retired bool
	}{
		"a save":          {signals.ConfigureRequest{Save: newSource()}, false, true},
		"a delete":        {signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}}, false, true},
		"a test":          {signals.ConfigureRequest{Test: &signals.Datasource{ID: "ds-1"}}, false, false},
		"a failed save":   {signals.ConfigureRequest{Save: newSource()}, true, false},
		"a failed delete": {signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}}, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t)
			caller := window()
			describe := func() {
				_, err := b.hub.Catalog(t.Context(), caller, hub.CatalogRequest{Subject: thing(connection), Current: nil})
				require.NoError(t, err)
			}
			if test.fail {
				b.alpha.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
					if read(request) {
						return signals.ConfigureResponse{}, nil
					}
					return signals.ConfigureResponse{}, grpcstatus.Error(codes.Internal, "the provider's words")
				})
			}
			describe()
			describe()
			require.Len(t, b.alpha.Describes(), 1, "the catalog is kept")
			_, err := b.hub.Configure(t.Context(), caller, call(test.request))
			require.Equal(t, test.fail, err != nil, err)
			describe()
			want := 1
			if test.retired {
				want = 2
			}
			require.Len(t, b.alpha.Describes(), want)
		})
	}
}

func TestAPluginWithoutConfigureIsUnsupported(t *testing.T) {
	b := newBroker(t)
	plain := hubtest.NewFake()
	b.found.providers[hubtest.Alpha] = plain
	requests := asked()
	requests["settings"] = signals.ConfigureRequest{Settings: &signals.ReadSettings{}}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			_, err := b.do(t, request)
			require.Equal(t, hub.ClassUnsupported, hub.ClassOf(err))
			require.Empty(t, b.person.got)
		})
	}
}

func TestAProvidersAnswerAndItsErrorsAreTheHosts(t *testing.T) {
	answer := func(t *testing.T, script func(signals.ConfigureRequest) (signals.ConfigureResponse, error), request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		t.Helper()
		b := newBroker(t)
		b.alpha.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
			return script(request)
		})
		return b.do(t, request)
	}
	list := signals.ConfigureRequest{List: &signals.ListDatasources{}}

	got, err := answer(t, func(signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		leaked := stored()
		leaked.Values = settings("url", mainURL, "note", secret)
		return signals.ConfigureResponse{List: &signals.DatasourceList{Datasources: []signals.Datasource{leaked}}}, nil
	}, list)
	require.NoError(t, err)
	assert.Equal(t, settings("url", mainURL), got.List.Datasources[0].Values, "a secret that a provider echoes is left out")
	assert.Equal(t, 1, got.DroppedValues)

	_, err = answer(t, func(signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		return signals.ConfigureResponse{List: &signals.DatasourceList{Datasources: []signals.Datasource{stored(), stored()}}}, nil
	}, list)
	require.Error(t, err)
	require.Equal(t, hub.ClassFailed, hub.ClassOf(err), "an answer over its contract")

	_, err = answer(t, func(request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		if request.Save == nil {
			return signals.ConfigureResponse{}, nil
		}
		other := *request.Save
		other.ID = "chosen-by-the-provider"
		return signals.ConfigureResponse{Saved: &other}, nil
	}, signals.ConfigureRequest{Save: newSource()})
	require.Error(t, err)
	require.Equal(t, hub.ClassFailed, hub.ClassOf(err))

	_, err = answer(t, func(signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		return signals.ConfigureResponse{}, grpcstatus.Error(codes.Unavailable, "dial "+secret)
	}, list)
	require.Equal(t, hub.ClassUnavailable, hub.ClassOf(err))
	require.NotContains(t, err.Error(), secret)
}

func TestAnOperationHasItsOwnDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBroker(t)
		b.alpha.OnConfigure(func(ctx context.Context, _ signals.ConfigureRequest) (signals.ConfigureResponse, error) {
			<-ctx.Done()
			return signals.ConfigureResponse{}, ctx.Err()
		})
		started := time.Now()
		_, err := b.do(t, signals.ConfigureRequest{List: &signals.ListDatasources{}})
		require.Equal(t, hub.ClassDeadline, hub.ClassOf(err))
		require.Equal(t, hub.RowsDeadline, time.Since(started))
	})
}

func TestARequestThatIsNotOneOperationOfAConnectionIsInvalid(t *testing.T) {
	for name, made := range map[string]hub.ConfigCall{
		"no operation":   call(signals.ConfigureRequest{}),
		"two operations": call(signals.ConfigureRequest{Settings: &signals.ReadSettings{}, List: &signals.ListDatasources{}}),
		"no plugin":      {Plugin: "", Request: signals.ConfigureRequest{Connection: connection, List: &signals.ListDatasources{}}},
		"no connection":  {Plugin: hubtest.Alpha, Request: signals.ConfigureRequest{List: &signals.ListDatasources{}}},
		"a subject of another connection": call(signals.ConfigureRequest{Preview: func() *signals.PreviewRequest {
			out := preview("", "up")
			out.Subject.Subject.Route = resourcev2.AccessRoute{Connection: "another"}
			return out
		}()}),
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t)
			_, err := b.hub.Configure(t.Context(), window(), made)
			require.Contains(t, []hub.Class{hub.ClassInvalid, hub.ClassDenied}, hub.ClassOf(err))
			require.Empty(t, b.alpha.Requests())
		})
	}
}
