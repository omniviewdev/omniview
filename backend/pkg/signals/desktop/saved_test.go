package desktop_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const (
	aboutAlpha = `"about":{"pluginId":"alpha","connection":"a"}`
	toldBeta   = `"provider":{"pluginId":"beta","connection":"b"}`
	toBeta     = `"source":{"pluginId":"beta","connection":"b"}`
)

// settingsDocuments is the settings store of a test.
type settingsDocuments map[string][]byte

func (d settingsDocuments) LoadSignalDocument(name string, limit int) ([]byte, error) {
	if len(d[name]) > limit {
		return nil, errors.New("too large")
	}
	return slices.Clone(d[name]), nil
}

func (d settingsDocuments) SaveSignalDocument(name string, document []byte) error {
	d[name] = slices.Clone(document)
	return nil
}

type routesWindow struct {
	service *desktop.Service
	windows *realm
	person  *person
}

func newRoutesWindow(t *testing.T, documents desktop.Documents) *routesWindow {
	t.Helper()
	w := &routesWindow{windows: newRealm(), person: &person{yes: true}}
	saved, err := hub.NewSaved(desktop.SavedStore(documents))
	require.NoError(t, err)
	beta := struct {
		*hubtest.Fake
		*hubtest.ConfigFake
	}{hubtest.NewFake(), hubtest.NewConfigFake(signals.Form{}, signals.Datasource{ID: "ds-1", Name: "main"})}
	providers := hubtest.Providers{hubtest.Alpha: hubtest.NewFake(), "beta": beta}
	h, err := hub.New(hub.Config{Providers: providers, Policy: hubtest.Policy(nil), Approver: w.person, Saved: saved})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	w.service, err = desktop.New(desktop.Config{
		Hub: h, Windows: w.windows,
		Admit: func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, nil
		},
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
		Current: func(context.Context) error { return nil },
		Emit:    func(string, string) {},
		Retired: w.windows.onRetire,
		Names: func(_ context.Context, plugin, connection string) (string, string, error) {
			return "The " + plugin, "the " + connection, nil
		},
	})
	require.NoError(t, err)
	return w
}

func (w *routesWindow) calls(ctx context.Context) map[string]func() (any, error) {
	return map[string]func() (any, error){
		"AddBinding": func() (any, error) {
			return nil, w.service.AddBinding(ctx, `{`+aboutAlpha+`,`+toldBeta+`,"datasource":"ds-1"}`)
		},
		"RemoveBinding": func() (any, error) {
			return nil, w.service.RemoveBinding(ctx, `{`+aboutAlpha+`,`+toldBeta+`,"datasource":"ds-1"}`)
		},
		"ListBindings": func() (any, error) { return w.service.ListBindings(ctx, `{`+aboutAlpha+`}`) },
		"SetPreference": func() (any, error) {
			return nil, w.service.SetPreference(ctx, `{`+aboutAlpha+`,"signal":"cpu",`+toBeta+`}`)
		},
		"ListSaved": func() (any, error) { return w.service.ListSaved(ctx) },
	}
}

func listed(ctx context.Context, t *testing.T, w *routesWindow, method string) string {
	t.Helper()
	answer, err := w.calls(ctx)[method]()
	require.NoError(t, err)
	encoded, err := json.Marshal(answer)
	require.NoError(t, err)
	return string(encoded)
}

func TestAWindowSavesListsAndRemovesRoutes(t *testing.T) {
	documents := settingsDocuments{}
	w := newRoutesWindow(t, documents)
	ctx, _ := w.windows.window(t)
	calls := w.calls(ctx)
	assert.JSONEq(t, `{"bindings":[]}`, listed(ctx, t, w, "ListBindings"))
	assert.JSONEq(t, `{"bindings":[],"preferences":[]}`, listed(ctx, t, w, "ListSaved"))
	for _, name := range []string{"AddBinding", "SetPreference"} {
		_, err := calls[name]()
		require.NoError(t, err, name)
	}
	require.Len(t, w.person.asked, 1, "only the binding is asked")
	assert.Equal(t, "The beta", w.person.asked[0].Binding.Told.PluginName)
	assert.Equal(t, "the a", w.person.asked[0].Binding.About.ConnectionName)
	assert.JSONEq(t, `{"bindings":[{"provider":{"pluginId":"beta","connection":"b"},"datasource":"ds-1","values":[]}]}`, listed(ctx, t, w, "ListBindings"))

	// The same in one look, of every connection.
	assert.JSONEq(t, `{"bindings":[{"about":{"pluginId":"alpha","connection":"a"},"provider":{"pluginId":"beta","connection":"b"},"datasource":"ds-1","values":[]}],`+
		`"preferences":[{"about":{"pluginId":"alpha","connection":"a"},"signal":"cpu","source":{"pluginId":"beta","connection":"b"},"datasource":""}]}`,
		listed(ctx, t, w, "ListSaved"))

	again := newRoutesWindow(t, documents)
	restarted, _ := again.windows.window(t)
	assert.JSONEq(t, listed(ctx, t, w, "ListBindings"), listed(restarted, t, again, "ListBindings"))

	_, err := calls["RemoveBinding"]()
	require.NoError(t, err)
	require.NoError(t, w.service.SetPreference(ctx, `{`+aboutAlpha+`,"signal":"cpu","source":null}`))
	assert.JSONEq(t, `{"bindings":[]}`, listed(ctx, t, w, "ListBindings"))
	assert.JSONEq(t, `{"bindings":[],"preferences":[]}`, listed(ctx, t, w, "ListSaved"))
}

func TestAWindowGivesAndListsTheValuesOfABinding(t *testing.T) {
	w := newRoutesWindow(t, settingsDocuments{})
	ctx, _ := w.windows.window(t)
	add := func(values string) error {
		return w.service.AddBinding(ctx, `{`+aboutAlpha+`,`+toldBeta+`,"datasource":"ds-1","values":`+values+`}`)
	}

	require.NoError(t, add(`[{"name":"cluster","value":"east"}]`))

	require.Len(t, w.person.asked, 1)
	assert.Equal(t, []hub.BindingValue{{Name: "cluster", Value: "east"}}, w.person.asked[0].Binding.Values)
	assert.JSONEq(t,
		`{"bindings":[{"provider":{"pluginId":"beta","connection":"b"},"datasource":"ds-1","values":[{"name":"cluster","value":"east"}]}]}`,
		listed(ctx, t, w, "ListBindings"))
	for values, code := range map[string]string{
		`[{"name":"cluster","value":"` + strings.Repeat("v", hub.MaxBindingValueBytes+1) + `"}]`:              "RESOURCE_LIMIT",
		`[` + strings.Repeat(`{"name":"a","value":"b"},`, hub.MaxBindingValues) + `{"name":"z","value":"b"}]`: "INVALID_REQUEST",
		`[{"name":"a","Value":"b"}]`: "INVALID_REQUEST",
	} {
		err := add(values)
		require.Error(t, err)
		got, detail := problem(t, err)
		assert.Equal(t, code, got, detail)
	}
	require.Len(t, w.person.asked, 1)
}

func TestOnlyAnAuthenticatedWindowReachesRoutes(t *testing.T) {
	w := newRoutesWindow(t, settingsDocuments{})
	for name, call := range w.calls(t.Context()) {
		_, err := call()
		require.Error(t, err, name)
		code, _ := problem(t, err)
		assert.Equal(t, "FORBIDDEN", code, name)
	}
	assert.Empty(t, w.person.asked)
}

func TestABindingRefusalIsTheHostsSentence(t *testing.T) {
	documents := settingsDocuments{}
	w := newRoutesWindow(t, documents)
	ctx, scope := w.windows.window(t)
	add := func() (string, string) {
		_, err := w.calls(ctx)["AddBinding"]()
		require.Error(t, err)
		return problem(t, err)
	}
	w.person.yes = false
	code, detail := add()
	assert.Equal(t, "FORBIDDEN", code)
	assert.Equal(t, "The change was not confirmed.", detail)
	w.person.cannot = hub.ErrQuestionTooLong
	code, detail = add()
	assert.Equal(t, "RESOURCE_LIMIT", code)
	assert.Equal(t, "The names of these connections, or the values, are too long to show whole in a question, so nothing was bound.", detail)

	w.person.cannot, w.person.yes = nil, true
	w.person.during = func() { w.windows.retire(scope) }
	add()
	assert.Empty(t, documents, "a window that closed while the question stood saves nothing")
}

func TestOnlyANullSourceClearsAPreference(t *testing.T) {
	w := newRoutesWindow(t, settingsDocuments{})
	ctx, _ := w.windows.window(t)
	require.NoError(t, w.service.SetPreference(ctx, `{`+aboutAlpha+`,"signal":"cpu",`+toBeta+`}`))
	for name, source := range map[string]string{
		"an empty object": `,"source":{}`, "no plugin": `,"source":{"connection":"b"}`, "no connection": `,"source":{"pluginId":"beta"}`, "no member": ``,
	} {
		err := w.service.SetPreference(ctx, `{`+aboutAlpha+`,"signal":"cpu"`+source+`}`)
		require.Error(t, err, name)
		code, _ := problem(t, err)
		assert.Equal(t, "INVALID_REQUEST", code, name)
	}
	assert.Contains(t, listed(ctx, t, w, "ListSaved"), `"cpu"`)
}

func TestAConnectionWithNoSignalsIsToldSoAndNotAsked(t *testing.T) {
	w := newRoutesWindow(t, settingsDocuments{})
	ctx, _ := w.windows.window(t)
	err := w.service.AddBinding(ctx, `{"about":{"pluginId":"gamma","connection":"a"},`+toldBeta+`}`)
	require.Error(t, err)
	code, detail := problem(t, err)
	assert.Equal(t, "UNSUPPORTED", code)
	assert.Equal(t, "This connection's plugin serves no signals, so sharing its names with another plugin would do nothing.", detail)
	assert.Empty(t, w.person.asked)
}

func TestARouteRequestIsHeldToItsBounds(t *testing.T) {
	w := newRoutesWindow(t, settingsDocuments{})
	ctx, _ := w.windows.window(t)
	long := func(limit int) string { return `"` + strings.Repeat("a", limit+1) + `"` }
	for name, c := range map[string]struct{ request, code string }{
		"about":      {`{"about":{"pluginId":"alpha","connection":` + long(signals.MaxIDBytes) + `},` + toldBeta + `}`, "RESOURCE_LIMIT"},
		"provider":   {`{` + aboutAlpha + `,"provider":{"pluginId":"beta","connection":` + long(signals.MaxIDBytes) + `}}`, "RESOURCE_LIMIT"},
		"datasource": {`{` + aboutAlpha + `,` + toldBeta + `,"datasource":` + long(signals.MaxDatasourceIDBytes) + `}`, "RESOURCE_LIMIT"},
		"a member":   {`{` + aboutAlpha + `,` + toldBeta + `,"confirmed":true}`, "INVALID_REQUEST"},
	} {
		err := w.service.AddBinding(ctx, c.request)
		require.Error(t, err, name)
		code, _ := problem(t, err)
		assert.Equal(t, c.code, code, name)
	}
	err := w.service.SetPreference(ctx, `{`+aboutAlpha+`,"signal":`+long(signals.MaxNameBytes)+`,`+toBeta+`}`)
	code, _ := problem(t, err)
	assert.Equal(t, "RESOURCE_LIMIT", code)
	assert.Empty(t, w.person.asked)
}

// What a built-in would refuse of a source as typed is answered with no question and nothing sent, for the page to say it at the field.
func TestAWindowAsksWhatIsRefusedOfASource(t *testing.T) {
	refusal := signals.TestResult{Issues: []signals.SettingIssue{{Field: "url", Code: signals.IssueInvalid}}}
	person := &person{yes: true}
	h, err := hub.New(hub.Config{
		Providers: hubtest.Providers{}, Policy: hubtest.Policy(nil), Approver: person,
		Refuses: func(plugin string, source signals.Datasource) *signals.TestResult {
			if plugin == hubtest.Alpha && source.Name == "plain" {
				return &refusal
			}
			return nil
		},
	})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	windows := newRealm()
	service, err := desktop.New(desktop.Config{
		Hub: h, Windows: windows,
		Admit: func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, nil
		},
		Batch: func(ctx context.Context) (context.Context, func()) { return ctx, func() {} }, Current: func(context.Context) error { return nil },
		Emit: func(string, string) {}, Retired: windows.onRetire,
	})
	require.NoError(t, err)
	ctx, _ := windows.window(t)
	asked := func(name string) string {
		answer, refusal := service.Refusal(ctx, `{`+onConnection+`,"datasource":{"name":"`+name+`","type":"","settings":[]}}`)
		return answered(t, answer, refusal)
	}
	assert.JSONEq(t, `{"ok":false,"issues":[{"field":"url","code":"invalid"}],"checks":[],"sample":null,"choices":null}`, asked("plain"))
	assert.Equal(t, "null", asked("fine"))
	assert.Empty(t, person.asked)
	_, err = service.Refusal(context.Background(), `{`+onConnection+`,"datasource":{"name":"plain","type":"","settings":[]}}`)
	require.Error(t, err, "no window, no answer")
}
