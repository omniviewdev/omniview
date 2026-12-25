package desktop_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// pageForm is the form of the page's tests (ui-next/shell/data-sources-page/testing.ts).
func pageForm() signals.Form {
	field := func(name string, kind signals.SettingType, required bool) signals.SettingField {
		return signals.SettingField{Name: name, Display: name, Type: kind, Required: required}
	}
	return signals.Form{
		Fields: []signals.SettingField{
			field("url", signals.SettingURL, true), field("username", signals.SettingText, false),
			field("datasource_uid", signals.SettingText, false), field("allow_insecure_http", signals.SettingBoolean, false),
		},
		CredentialSlots: []signals.CredentialSlot{{Name: "token"}},
		Types: []signals.SourceType{{
			ID: "metrics", Name: "Metrics server", Description: "A server.", Icon: "database", Kinds: []signals.Kind{signals.KindSeries},
			Fields: []signals.SourceField{{Name: "url", Required: true}, {Name: "username"}}, TriesSignIn: true,
		}},
	}
}

// Every request that the Data sources page sends is one the service and the SDK take as it is: the page's test holds the page to
// testdata/page_requests.json (ui-next/shell/data-sources-page/hostRequests.test.tsx), and this holds the service to it.
func TestTheServiceTakesWhatTheDataSourcesPageSends(t *testing.T) {
	encoded, err := os.ReadFile("testdata/page_requests.json")
	require.NoError(t, err)
	var sent []struct {
		Call    string          `json:"call"`
		Request json.RawMessage `json:"request"`
	}
	require.NoError(t, json.Unmarshal(encoded, &sent))

	windows, asked := newRealm(), &person{yes: true}
	fake := hubtest.NewConfigFake(pageForm(), signals.Datasource{
		ID: "ds-1", Name: "Main", Type: "metrics", CredentialSlot: "token", Values: []signals.SettingValue{{Name: "url", Value: "https://a.example"}},
	})
	saved, err := hub.NewSaved(documents{})
	require.NoError(t, err)
	h, err := hub.New(hub.Config{
		Providers: hubtest.Providers{hubtest.Alpha: fake, hubtest.Beta: hubtest.NewFake()}, Policy: hubtest.Policy(nil), Approver: asked, Saved: saved,
	})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	h.SetSignIns(t.Context(), &lender{})
	service, err := desktop.New(desktop.Config{
		Hub: h, Windows: windows,
		Admit: func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, nil
		},
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
		Current: func(context.Context) error { return nil },
		Emit:    func(string, string) {},
		Retired: windows.onRetire,
		Names: func(_ context.Context, plugin, connection string) (string, string, error) {
			return plugin, connection, nil
		},
	})
	require.NoError(t, err)
	ctx, _ := windows.window(t)
	calls := map[string]func(string) error{
		"TestDatasource":   func(r string) error { _, refused := service.TestDatasource(ctx, r); return refused },
		"TrySource":        func(r string) error { _, refused := service.TrySource(ctx, r); return refused },
		"SetUpSource":      func(r string) error { _, refused := service.SetUpSource(ctx, r); return refused },
		"SaveDatasource":   func(r string) error { _, refused := service.SaveDatasource(ctx, r); return refused },
		"AddBinding":       func(r string) error { return service.AddBinding(ctx, r) },
		"SetPreference":    func(r string) error { return service.SetPreference(ctx, r) },
		"DeleteDatasource": func(r string) error { return service.DeleteDatasource(ctx, r) },
	}
	for _, each := range sent {
		call, known := calls[each.Call]
		require.True(t, known, each.Call)
		require.NoError(t, call(string(each.Request)), "%s %s", each.Call, each.Request)
	}
	// The question about the delete names the connection that the page had just bound to the datasource.
	removal := slices.IndexFunc(asked.asked, func(q hub.ConfigQuestion) bool { return q.Operation == hub.ConfigDelete })
	require.GreaterOrEqual(t, removal, 0)
	assert.Equal(t, []hub.NamedConnection{{Plugin: hubtest.Beta, PluginName: hubtest.Beta, Connection: "b-1", ConnectionName: "b-1"}}, asked.asked[removal].Stops)
}

// A no is remembered for a while, and the same question is not put again: the page says to wait rather than that it was refused once more.
func TestARepeatOfARefusedQuestionIsToldToWait(t *testing.T) {
	d := newDatasources(t)
	d.person.cannot = hub.ErrAskedTooSoon
	ctx, _ := d.windows.window(t)
	code, detail := problem(t, d.service.DeleteDatasource(ctx, `{`+onConnection+`,"id":"ds-1"}`))
	assert.Equal(t, "FORBIDDEN", code)
	assert.Equal(t, "Omniview did not ask: this was refused or not answered a moment ago. Wait a minute, then try again.", detail)
}
