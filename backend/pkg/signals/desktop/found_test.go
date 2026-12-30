package desktop_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

type findingFake struct{ *hubtest.Fake }

func (findingFake) FindSources(context.Context, signals.FindSourcesRequest) (signals.FoundSources, error) {
	return signals.FoundSources{Sources: []signals.FoundSource{
		{Type: "prometheus", Name: "prometheus", Where: "Ingress monitoring/prometheus", Address: "https://prometheus.acme.io"},
		{Type: "grafana", Name: "grafana", Where: "Service monitoring/grafana", Address: "http://grafana.monitoring.svc", ID: "uid-g", ObjectKind: "Service"},
	}, ReadKinds: []string{"Service", "Ingress"}}, nil
}

func TestAWindowIsToldWhatWasFoundAndCanHideIt(t *testing.T) {
	windows := newRealm()
	saved, err := hub.NewSaved(desktop.SavedStore(settingsDocuments{}))
	require.NoError(t, err)
	h, err := hub.New(hub.Config{Providers: hubtest.Providers{hubtest.Alpha: findingFake{hubtest.NewFake()}}, Policy: hubtest.Policy(nil), Saved: saved})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	service, err := desktop.New(desktop.Config{
		Hub: h, Windows: windows,
		Admit: func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, nil
		},
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
		Current: func(context.Context) error { return nil },
		Emit:    func(string, string) {},
		Retired: windows.onRetire,
	})
	require.NoError(t, err)
	ctx, _ := windows.window(t)
	about := `"pluginId":"alpha","connection":"a"`

	found, err := service.FoundSources(ctx, `{`+about+`}`)
	require.NoError(t, err)
	assert.Equal(t, []desktop.FoundSource{
		{Type: "prometheus", Name: "prometheus", Where: "Ingress monitoring/prometheus", Address: "https://prometheus.acme.io"},
		{Type: "grafana", Name: "grafana", Where: "Service monitoring/grafana", Address: "", Inside: true, ID: "uid-g", ObjectKind: "Service"},
	}, found.Sources)
	assert.Equal(t, []string{"Service", "Ingress"}, found.ReadKinds)
	assert.True(t, found.Served && found.Known)

	require.NoError(t, service.HideFound(ctx, `{`+about+`,"found":[{"type":"grafana","where":"Service monitoring/grafana","id":"uid-g"}]}`))
	found, err = service.FoundSources(ctx, `{`+about+`}`)
	require.NoError(t, err)
	require.Len(t, found.Sources, 1)
	assert.Equal(t, "prometheus", found.Sources[0].Type)
	assert.Equal(t, 1, found.Hidden)
	assert.False(t, found.More)
	require.NoError(t, service.ShowFound(ctx, `{`+about+`}`))
	found, err = service.FoundSources(ctx, `{`+about+`}`)
	require.NoError(t, err)
	assert.Len(t, found.Sources, 2)

	// A call with no window behind it is refused.
	_, err = service.FoundSources(context.Background(), `{`+about+`}`)
	require.Error(t, err)
	require.Error(t, service.HideFound(context.Background(), `{`+about+`,"found":[]}`))
}
