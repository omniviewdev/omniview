package desktop_test

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func TestAWindowIsToldOfTheHealthAndNobodyElse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		windows := newRealm()
		fake := hubtest.NewConfigFake(
			signals.Form{
				Fields:          []signals.SettingField{{Name: "url", Display: "URL", Type: signals.SettingURL, Required: true}},
				CredentialSlots: []signals.CredentialSlot{{Name: "token", Origins: []string{"https://metrics.example"}}},
			},
			signals.Datasource{ID: "ds-1", Name: "main", CredentialSlot: "token", Values: []signals.SettingValue{{Name: "url", Value: savedURL}}},
		)
		fake.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
			var out signals.ConfigureResponse
			if request.Test != nil {
				out.Test = &signals.TestResult{Issues: []signals.SettingIssue{{Code: signals.IssueUnauthorized}}}
			}
			return out, nil
		})
		h, err := hub.New(hub.Config{Providers: hubtest.Providers{hubtest.Alpha: fake}, Policy: hubtest.Policy(nil), Approver: &person{yes: true}})
		require.NoError(t, err)
		defer h.Close()
		var sent [][2]string
		service, err := desktop.New(desktop.Config{
			Hub: h, Windows: windows,
			Admit: func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
				return ctx, nil
			},
			Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
			Current: func(context.Context) error { return nil },
			Emit:    func(topic, payload string) { sent = append(sent, [2]string{topic, payload}) },
			Retired: windows.onRetire,
		})
		require.NoError(t, err)
		one, _ := windows.window(t)
		other, _ := windows.window(t)

		none, err := service.SourceHealth(one)
		require.NoError(t, err)
		encoded, err := json.Marshal(none)
		require.NoError(t, err)
		assert.JSONEq(t, `{"sources":[]}`, string(encoded))

		start := time.Now().UnixMicro()
		_, err = service.TestDatasource(one, `{`+onConnection+`,"datasource":{"id":"ds-1"}}`)
		require.NoError(t, err)
		time.Sleep(hub.HealthEventInterval)
		synctest.Wait()

		assert.Equal(t, [][2]string{{"signals/health", "{}"}}, sent, "the event says nothing of what changed")
		for caller, ctx := range map[string]context.Context{
			"no principal":    t.Context(),
			"an agent":        invocation.ForAgent("session").Context(t.Context()),
			"a plugin window": invocation.NewScope(invocation.KindPluginUI).Context(t.Context()),
			"a plugin":        invocation.ForPlugin(hubtest.Alpha).Context(t.Context()),
			"the host":        invocation.HostContext(t.Context()),
		} {
			answer, refused := service.SourceHealth(ctx)
			requireRefusal(t, refused, "FORBIDDEN", hub.ClassDenied)
			assert.Nil(t, answer, caller)
		}

		first, err := service.SourceHealth(one)
		require.NoError(t, err)
		second, err := service.SourceHealth(other)
		require.NoError(t, err)
		assert.Equal(t, first, second)
		assert.Equal(t, &desktop.SourceHealthAnswer{Sources: []desktop.SourceHealth{{
			PluginID: "alpha", Connection: "a", ProviderID: "", Datasource: "ds-1", LastGood: 0, Since: start, Class: "denied", Failures: 1,
			Stopped: []desktop.SavedConnection{}, StoppedCut: false, UnansweredSince: 0, Unanswered: 0,
		}}}, first)
	})
}
