package desktop_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// previewByBeta asks the provider of the connection beta/b to preview a recipe for a subject of alpha/a.
const previewByBeta = `{"pluginId":"beta","connection":"b","datasource":"ds-1",` +
	`"recipe":{"id":"cpu","evaluator":"beta","expression":"up","params":[]},"subject":` + subjectOne + `,"window":` + currentWindow + `}`

// The owner's route is what admits the subject's reference, also when another plugin's provider previews it.
func TestAReferenceTheOwnersRouteDoesNotAdmitIsRefused(t *testing.T) {
	for name, refused := range map[string]bool{"admitted": false, "refused": true} {
		t.Run(name, func(t *testing.T) {
			windows, asked := newRealm(), &person{yes: true}
			saved, err := hub.NewSaved(desktop.SavedStore(settingsDocuments{}))
			require.NoError(t, err)
			told := hubtest.NewConfigFake(signals.Form{}, signals.Datasource{ID: "ds-1", Name: "main"})
			providers := hubtest.Providers{hubtest.Alpha: hubtest.NewFake(), "beta": struct {
				*hubtest.Fake
				*hubtest.ConfigFake
			}{hubtest.NewFake(), told}}
			h, err := hub.New(hub.Config{Providers: providers, Policy: hubtest.Policy(nil), Approver: asked, Saved: saved})
			require.NoError(t, err)
			t.Cleanup(h.Close)
			var admitted []string
			service, err := desktop.New(desktop.Config{
				Hub: h, Windows: windows,
				Admit: func(ctx context.Context, _, plugin string, route resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
					admitted = append(admitted, plugin+"/"+route.Connection)
					if refused {
						return nil, errors.New("no")
					}
					return ctx, nil
				},
				Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
				Current: func(context.Context) error { return nil },
				Emit:    func(string, string) {},
				Retired: windows.onRetire,
				Names: func(_ context.Context, plugin, connection string) (string, string, error) {
					return "The " + plugin, "the " + connection, nil
				},
			})
			require.NoError(t, err)
			ctx, _ := windows.window(t)
			require.NoError(t, service.AddBinding(ctx, `{`+aboutAlpha+`,`+toldBeta+`,"datasource":"ds-1"}`))
			asked.asked = nil

			_, err = service.PreviewRecipe(ctx, previewByBeta)

			assert.Equal(t, []string{"alpha/a"}, admitted)
			previews := 0
			for _, request := range told.Requests() {
				if request.Preview != nil {
					previews++
				}
			}
			if refused {
				require.Error(t, err)
				assert.Empty(t, asked.asked)
				assert.Zero(t, previews)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 1, previews)
		})
	}
}
