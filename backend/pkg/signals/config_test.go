package signals_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	otelcodes "go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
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

// pointers are the addresses that a value holds its mutable parts at.
func pointers(value reflect.Value, out map[uintptr]bool) map[uintptr]bool {
	switch value.Kind() { //nolint:exhaustive // Only the kinds that hold other values.
	case reflect.Pointer:
		if !value.IsNil() && value.Elem().Type().Size() != 0 {
			out[value.Pointer()] = true
			pointers(value.Elem(), out)
		}
	case reflect.Slice:
		if value.Len() != 0 {
			out[value.Pointer()] = true
		}
		for i := range value.Len() {
			pointers(value.Index(i), out)
		}
	case reflect.Map:
		if value.Len() != 0 {
			out[value.Pointer()] = true
		}
	case reflect.Struct:
		for i := range value.NumField() {
			pointers(value.Field(i), out)
		}
	}
	return out
}

// person is the approver of a test: it answers what it is told to, after running what the test does while the question stands.
type person struct {
	yes    bool
	cannot error
	during func(context.Context, hub.ConfigQuestion)
	got    []hub.ConfigQuestion
}

func (p *person) ApproveConfig(ctx context.Context, question hub.ConfigQuestion) error {
	p.got = append(p.got, question)
	if p.during != nil {
		p.during(ctx, question)
	}
	switch {
	case p.cannot != nil:
		return p.cannot
	case p.yes:
		return nil
	}
	return hub.ErrNotConfirmed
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

func stillThere() error { return nil }

func call(request signals.ConfigureRequest) hub.ConfigCall {
	request.Connection = connection
	return hub.ConfigCall{Plugin: hubtest.Alpha, Request: request, Current: stillThere}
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
			question.Settings[0].Value = "https://elsewhere.example"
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
	t.Run("nothing of the caller's is shared", func(t *testing.T) {
		ranged, rows := preview("ds-1", "up"), preview("ds-1", "up")
		ranged.Window = signals.ReadWindow{Current: nil, Range: &signals.Window{From: 1, To: 2000001, Step: 1000000}, Rows: nil}
		rows.Window = signals.ReadWindow{Current: nil, Range: nil, Rows: &signals.RowsRead{Since: 1, Until: 2, Limit: 1, Cursor: "", Order: signals.OrderNewestFirst}}
		everything := preview("ds-1", "up")
		everything.Subject.Subject.Reference.Incarnation = new("one")
		everything.Subject.Subject.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "zone", Value: "a"}}
		everything.Subject.Subject.Part = &resourcev2.Part{Kind: "piece", Name: "a"}
		for _, request := range []signals.ConfigureRequest{
			{Preview: everything}, {Preview: ranged}, {Preview: rows}, {Discover: discovery("ds-1")}, {Save: newSource()}, {Test: newSource()},
			{Delete: &signals.DeleteDatasource{ID: "ds-1"}},
		} {
			b := newBroker(t)
			_, err := b.do(t, request)
			require.NoError(t, err)
			theirs := pointers(reflect.ValueOf(request), map[uintptr]bool{})
			for pointer := range pointers(reflect.ValueOf(sent(b.alpha)[0]), map[uintptr]bool{}) {
				require.False(t, theirs[pointer], "the request that was sent shares memory with the caller's")
			}
		}
	})
	t.Run("preview", func(t *testing.T) {
		b := newBroker(t)
		input := preview("ds-1", "up")
		input.Subject.Subject.Reference.Incarnation = new("one")
		b.person.during = func(context.Context, hub.ConfigQuestion) {
			*input.Subject.Subject.Reference.Incarnation = "another"
			input.Recipe.Expression, input.Recipe.Params[0].Value = "other", "1h"
			input.Subject.Subject.Reference.Address.ID = "b"
			input.Window.Current.At = 2
		}
		_, err := b.do(t, signals.ConfigureRequest{Preview: input})
		require.NoError(t, err)
		want := preview("ds-1", "up")
		want.Subject.Subject.Reference.Incarnation = new("one")
		require.Equal(t, want, sent(b.alpha)[0].Preview)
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

// A write's answer that is refused may follow a write that was done.
func TestASaveWithAnAnswerThatIsRefusedRetiresTheConnection(t *testing.T) {
	b := newBroker(t)
	caller := window()
	b.alpha.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		if request.Save == nil {
			return signals.ConfigureResponse{}, nil
		}
		other := *request.Save
		other.ID = "another"
		return signals.ConfigureResponse{Saved: &other}, nil
	})
	describe := func() {
		_, err := b.hub.Catalog(t.Context(), caller, hub.CatalogRequest{Subject: thing(connection), Current: nil, Window: nil, Live: false})
		require.NoError(t, err)
	}
	describe()
	_, err := b.hub.Configure(t.Context(), caller, call(asked()["save"]))
	require.Error(t, err)
	describe()
	require.Len(t, b.alpha.Describes(), 2)
}

// The hub asks the window and the rules last, and either may be where a retirement comes: the answer is then of what no longer stands.
func TestARetirementWhileTheCallerIsAskedAboutWithholdsTheAnswer(t *testing.T) {
	for name, during := range map[string]func(b broker, made *hub.ConfigCall){
		"the window": func(b broker, made *hub.ConfigCall) {
			made.Current = func() error {
				if len(b.alpha.Requests()) != 0 {
					b.hub.Retire(hubtest.Alpha, connection)
				}
				return nil
			}
		},
		"the rules": func(b broker, _ *hub.ConfigCall) {
			b.alpha.OnConfigure(func(context.Context, signals.ConfigureRequest) (signals.ConfigureResponse, error) {
				b.policy.onAsk(func() { b.hub.Retire(hubtest.Alpha, connection) })
				return signals.ConfigureResponse{}, nil
			})
		},
	} {
		for operation, request := range map[string]signals.ConfigureRequest{"list": {List: &signals.ListDatasources{}}, "save": asked()["save"]} {
			t.Run(name+", "+operation, func(t *testing.T) {
				b := newBroker(t)
				made := call(request)
				during(b, &made)
				got, err := b.hub.Configure(t.Context(), window(), made)
				require.Equal(t, hub.ClassUnavailable, hub.ClassOf(err), err)
				require.Error(t, err)
				require.Zero(t, got)
			})
		}
	}
}

// A new datasource has an id that only the hub knows until the plugin answers. A caller that is not told whether it was saved is told the id, to look for in the list.
func TestAnUncertainNewSaveNamesItsID(t *testing.T) {
	for name, test := range map[string]struct {
		request signals.ConfigureRequest
		answer  error
		lose    bool
		unsure  bool
	}{
		"a failure":                 {asked()["save"], grpcstatus.Error(codes.Internal, "x"), false, true},
		"a timeout":                 {asked()["save"], context.DeadlineExceeded, false, true},
		"saved, and access is lost": {asked()["save"], nil, true, true},
		"refused as it is":          {asked()["save"], grpcstatus.Error(codes.InvalidArgument, "x"), false, false},
		"a save of a saved one":     {asked()["save of a saved"], grpcstatus.Error(codes.Internal, "x"), false, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t)
			caller := window()
			b.alpha.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
				if read(request) {
					return signals.ConfigureResponse{}, nil
				}
				if test.lose {
					b.policy.refuse(caller, alphaKey())
				}
				return signals.ConfigureResponse{}, test.answer
			})
			_, err := b.hub.Configure(t.Context(), caller, call(test.request))
			require.Error(t, err)
			var unsure *hub.UncertainSaveError
			require.Equal(t, test.unsure, errors.As(err, &unsure), err)
			if test.unsure {
				require.Equal(t, sent(b.alpha)[0].Save.ID, unsure.DatasourceID)
			}
		})
	}
}

func TestAnAskedOperationNeedsAWindowToAskAfterwards(t *testing.T) {
	for name, request := range asked() {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t)
			made := call(request)
			made.Current = nil
			_, err := b.hub.Configure(t.Context(), window(), made)
			require.Equal(t, hub.ClassInvalid, hub.ClassOf(err))
			require.Error(t, err)
			require.Empty(t, b.alpha.Requests())
			require.Empty(t, b.person.got)
		})
	}
	b := newBroker(t)
	made := call(signals.ConfigureRequest{List: &signals.ListDatasources{}})
	made.Current = nil
	_, err := b.hub.Configure(t.Context(), window(), made)
	require.NoError(t, err, "a read asks nobody")
}

// The spans of a call are ended however it ends.
func TestAPanicOfAPortEndsTheSpans(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	defer otel.SetTracerProvider(previous)
	ended := func() []string {
		var names []string
		for _, span := range recorder.Ended() {
			names = append(names, span.Name())
		}
		return names
	}

	b := newBroker(t)
	b.person.during = func(context.Context, hub.ConfigQuestion) { panic("the approver") }
	require.Panics(t, func() { _, _ = b.do(t, asked()["save"]) })
	require.Contains(t, ended(), "signals.configure")

	recorder.Reset()
	b.person.during = nil
	b.alpha.OnConfigure(func(context.Context, signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		panic("the provider")
	})
	require.Panics(t, func() { _, _ = b.do(t, signals.ConfigureRequest{List: &signals.ListDatasources{}}) })
	require.Contains(t, ended(), "signals.configure.call")
}

// The frames of a preview are held to what was asked, as a read's are, and a provider's words are not shown.
func TestAPreviewIsAdmittedByTheHost(t *testing.T) {
	subject := hubtest.Subject(hubtest.Alpha, connection, "things", "a")
	source := func(plugin, datasource string) signals.Source {
		return signals.Source{PluginID: plugin, ConnectionID: connection, ProviderID: plugin, DatasourceUID: datasource, DatasourceKind: "", Native: false}
	}
	numeric := func(from signals.Source) signals.Frame {
		return hubtest.NumericFrame(from, "cpu", []signals.QuerySubject{subject}, []float64{1}, 1)
	}
	worded := signals.NoData(signals.KindNumeric, signals.StatusFailed, "the provider's words")
	series := func(at int64) signals.Frame {
		builder := signals.NewSeries(signals.SeriesSpec{Source: source(hubtest.Alpha, "ds-1"), Stream: nil, Rows: 1, Signal: "cpu"})
		_, err := builder.AddSubject(subject.PluginID, subject.Subject)
		require.NoError(t, err)
		builder.Point(at, 1)
		frame, err := builder.Frame()
		require.NoError(t, err)
		return frame
	}
	ranged := preview("ds-1", "up")
	ranged.Window = signals.ReadWindow{Current: nil, Range: &signals.Window{From: 10, To: 20, Step: 0}, Rows: nil}
	for name, test := range map[string]struct {
		request *signals.PreviewRequest
		frame   signals.Frame
		kept    bool
	}{
		"what was asked":          {preview("ds-1", "up"), numeric(source(hubtest.Alpha, "ds-1")), true},
		"another datasource":      {preview("ds-1", "up"), numeric(source(hubtest.Alpha, "ds-2")), false},
		"another plugin":          {preview("ds-1", "up"), numeric(source(hubtest.Beta, "ds-1")), false},
		"another kind":            {preview("ds-1", "up"), series(15), false},
		"a series of its window":  {ranged, series(15), true},
		"a series outside of it":  {ranged, series(25), false},
		"a failure with its text": {preview("ds-1", "up"), worded, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t)
			b.alpha.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
				if request.Preview == nil {
					return signals.ConfigureResponse{}, nil
				}
				return signals.ConfigureResponse{Preview: &signals.QueryResponse{Frames: []signals.Frame{test.frame}, NextCursor: ""}}, nil
			})
			got, err := b.do(t, signals.ConfigureRequest{Preview: test.request})
			require.NoError(t, err)
			require.Len(t, got.Preview.Frames, 1)
			frame := got.Preview.Frames[0]
			require.NotContains(t, frame.Meta.Message, "the provider's words")
			require.Equal(t, test.kept, frame.Meta.Status == signals.StatusOK, frame.Meta.Message)
			if !test.kept {
				require.Zero(t, frame.Rows)
			}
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
		_, err := b.hub.Configure(t.Context(), caller, hub.ConfigCall{Plugin: plugin, Request: request, Current: stillThere})
		return err
	}
	list := signals.ConfigureRequest{List: &signals.ListDatasources{}}
	var during []error
	b.person.during = func(context.Context, hub.ConfigQuestion) {
		b.person.during = nil
		before := len(b.alpha.Requests())
		during = append(during, other(hubtest.Alpha, connection, asked()["delete"]), other(hubtest.Alpha, connection, list))
		require.Len(t, b.alpha.Requests(), before, "nothing of a busy call reaches the provider")
		require.NoError(t, other(hubtest.Beta, connection, list), "another plugin is not held up")
		require.NoError(t, other(hubtest.Alpha, "another", list), "nor is another connection of the plugin")
	}
	_, err := b.hub.Configure(t.Context(), caller, call(asked()["save"]))
	require.NoError(t, err)
	require.Len(t, during, 2)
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
	named, namedParam := discovery("ds-1"), preview("ds-1", "up")
	named.Matchers[0].Key, namedParam.Recipe.Params[0].Name = "token", "password"
	for name, request := range map[string]signals.ConfigureRequest{
		"a name":                  {Save: &signals.Datasource{Name: secret, Values: settings("url", mainURL)}},
		"a value":                 {Save: &signals.Datasource{Name: "n", Values: settings("url", mainURL, "note", secret)}},
		"a URL with a user":       {Save: &signals.Datasource{Name: "n", Values: settings("url", "https://u:p@metrics.example")}},
		"a URL with a query":      {Test: &signals.Datasource{Name: "n", Values: settings("url", mainURL+"?key=v")}},
		"the slot":                {Save: &signals.Datasource{Name: "n", Values: settings("url", mainURL), CredentialSlot: secret}},
		"the id of a save":        {Save: &signals.Datasource{ID: secret, Name: "n", Values: settings("url", mainURL)}},
		"the id of a delete":      {Delete: &signals.DeleteDatasource{ID: secret}},
		"after a colon":           {Preview: preview("ds-1", "x:"+secret)},
		"after an equals sign":    {Preview: preview("ds-1", "x="+secret)},
		"in a path":               {Preview: preview("ds-1", "a/"+secret+"/b")},
		"after an ampersand":      {Preview: preview("ds-1", "a&"+secret)},
		"a matcher named for it":  {Discover: named},
		"a param named for it":    {Preview: namedParam},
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

// A write that was sent retires the connection unless the plugin said it refused it before doing it: a failure that came later says nothing of what was saved.
func TestASaveRetiresTheConnection(t *testing.T) {
	save, remove := signals.ConfigureRequest{Save: newSource()}, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}}
	for name, test := range map[string]struct {
		request signals.ConfigureRequest
		answer  error
		retired bool
	}{
		"a save":                      {save, nil, true},
		"a delete":                    {remove, nil, true},
		"a test":                      {signals.ConfigureRequest{Test: &signals.Datasource{ID: "ds-1"}}, nil, false},
		"a save that failed":          {save, grpcstatus.Error(codes.Internal, "the provider's words"), true},
		"a delete that failed":        {remove, grpcstatus.Error(codes.Unavailable, "gone"), true},
		"a save that ran out of time": {save, context.DeadlineExceeded, true},
		"a save refused as it is":     {save, grpcstatus.Error(codes.InvalidArgument, "no"), false},
		"a save that is unsupported":  {save, grpcstatus.Error(codes.Unimplemented, "no"), false},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t)
			caller := window()
			describe := func() {
				_, err := b.hub.Catalog(t.Context(), caller, hub.CatalogRequest{Subject: thing(connection), Current: nil, Window: nil, Live: false})
				require.NoError(t, err)
			}
			b.alpha.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
				if read(request) {
					return signals.ConfigureResponse{}, nil
				}
				return signals.ConfigureResponse{}, test.answer
			})
			describe()
			describe()
			require.Len(t, b.alpha.Describes(), 1, "the catalog is kept")
			_, err := b.hub.Configure(t.Context(), caller, call(test.request))
			require.Equal(t, test.answer != nil, err != nil, err)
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
	requests["list"] = signals.ConfigureRequest{List: &signals.ListDatasources{}}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			_, err := b.do(t, request)
			require.Equal(t, hub.ClassUnsupported, hub.ClassOf(err))
			require.Empty(t, b.person.got)
		})
	}
	answer, err := b.do(t, readSettings())
	require.NoError(t, err)
	require.Nil(t, answer.Settings)
}

func readSettings() signals.ConfigureRequest {
	return signals.ConfigureRequest{Settings: &signals.ReadSettings{}}
}

// newUndeclared puts a client of a plugin that keeps no datasources in the place of alpha: it has the method, as the SDK's client does, and its catalog does not declare it.
func newUndeclared(b broker) *hubtest.ConfigFake {
	plugin := hubtest.NewConfigFake(signals.Form{})
	plugin.SetCatalog(signals.Catalog{})
	plugin.OnConfigure(func(context.Context, signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		return signals.ConfigureResponse{}, grpcstatus.Error(codes.Unimplemented, "no settings")
	})
	b.found.providers[hubtest.Alpha] = plugin
	return plugin
}

func TestAPluginThatDeclaresNoSettingsIsNotAskedForThem(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	defer otel.SetTracerProvider(previous)

	b := newBroker(t)
	plugin := newUndeclared(b)
	answer, err := b.do(t, readSettings())
	require.NoError(t, err)
	require.Nil(t, answer.Settings, "it takes no source")
	require.Empty(t, plugin.Requests(), "what the plugin declared is not asked")
	require.NotEmpty(t, recorder.Ended())
	for _, span := range recorder.Ended() {
		assert.NotEqual(t, otelcodes.Error, span.Status().Code, span.Name())
	}

	// What it is asked to do all the same is refused as it was.
	_, err = b.do(t, asked()["save"])
	require.Equal(t, hub.ClassUnsupported, hub.ClassOf(err))
}

// A catalog that cannot be read says nothing: the plugin is asked, and what it answers is the answer.
func TestASettingsReadAsksWhereTheCatalogFails(t *testing.T) {
	b := newBroker(t)
	b.alpha.FailDescribe(grpcstatus.Error(codes.Internal, "broken"))
	answer, err := b.do(t, readSettings())
	require.NoError(t, err)
	require.NotNil(t, answer.Settings)

	plugin := newUndeclared(b)
	plugin.FailDescribe(grpcstatus.Error(codes.Internal, "broken"))
	answer, err = b.do(t, readSettings())
	require.NoError(t, err)
	require.Nil(t, answer.Settings, "a plugin that does not know the call takes no source")
	require.Len(t, plugin.Requests(), 1)
}

func TestAFailureToReadSettingsStaysAnError(t *testing.T) {
	for _, failure := range []struct {
		code  codes.Code
		class hub.Class
	}{{codes.Unavailable, hub.ClassUnavailable}, {codes.Internal, hub.ClassFailed}, {codes.PermissionDenied, hub.ClassDenied}, {codes.InvalidArgument, hub.ClassInvalid}} {
		b := newBroker(t)
		b.alpha.OnConfigure(func(context.Context, signals.ConfigureRequest) (signals.ConfigureResponse, error) {
			return signals.ConfigureResponse{}, grpcstatus.Error(failure.code, "no")
		})
		_, err := b.do(t, readSettings())
		require.Equal(t, failure.class, hub.ClassOf(err), failure.code.String())
	}
}

// A plugin that is replaced while its catalog is read has said nothing of the one that runs now.
func TestARetirementWhileTheCatalogIsReadIsNoAnswer(t *testing.T) {
	b := newBroker(t)
	plugin := newUndeclared(b)
	plugin.OnDescribe(func(context.Context, signals.DescribeRequest) (signals.Catalog, error) {
		b.hub.Retire(hubtest.Alpha, "")
		return signals.Catalog{}, nil
	})
	_, err := b.do(t, readSettings())
	require.Equal(t, hub.ClassUnavailable, hub.ClassOf(err))
	require.Empty(t, plugin.Requests())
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
		require.Equal(t, hub.RowsDeadline+hub.DeadlineGrace, time.Since(started))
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
