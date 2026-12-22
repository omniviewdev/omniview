package main

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdksignals "github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// toldConnections keeps what the host registers with the resource controller, to say what the controller says.
type toldConnections struct {
	begin   func(string, string) func()
	observe func(string, string)
}

func (c *toldConnections) SetConnectionChangeHook(begin func(string, string) func()) { c.begin = begin }
func (c *toldConnections) AddConnectionChangeHook(observe func(string, string))     { c.observe = observe }

type signalsBackend struct {
	plugintypes.PluginBackend

	provider sdksignals.Provider
}

func (b signalsBackend) Dispense(string) (any, error) { return b.provider, nil }

// A connection that a watched list drops is said by its retirement alone, with no change hook around it: what the hub
// kept of it is not served afterwards. A change that the host makes drops it too, and the metric fence still stands.
func TestEveryConnectionRetirementReachesTheHub(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		windows := accesstest.NewWindows()
		signals, err := newHostSignals(logging.NewNop(), hubtest.Policy(nil), windows,
			func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
				return ctx, nil
			},
			func(context.Context) error { return nil })
		require.NoError(t, err)
		defer signals.close()
		provider := hubtest.NewFake()
		provider.SetCatalog(sdksignals.Catalog{Descriptors: []sdksignals.Descriptor{{
			ID: "lines", Kind: sdksignals.KindLogs, Source: hubtest.Source(hubtest.Alpha),
			Applies: sdksignals.Applies{Connection: true},
		}}})
		require.NoError(t, signals.controller.OnPluginStart(hubtest.Alpha, config.PluginMeta{}, signalsBackend{provider: provider}))
		subject := hubtest.Subject(hubtest.Alpha, "a", "box", "one")
		subject.Subject.Reference = nil
		described := func() int {
			_, catalogErr := signals.hub.Catalog(t.Context(), windows.Principal(), hubsignals.CatalogRequest{Subject: subject, Current: nil})
			require.NoError(t, catalogErr)
			return len(provider.Describes())
		}
		var fenced int
		resources := &toldConnections{}
		retireOnConnectionChanges(resources, func(string, string) func() { fenced++; return nil }, signals.hub.Retire)
		require.Equal(t, 1, described())
		require.Equal(t, 1, described(), "the catalog is kept")

		require.NotNil(t, resources.observe, "nothing observes retirements")
		resources.observe(hubtest.Alpha, "a")
		require.Equal(t, 2, described(), "a retired source")

		release := resources.begin(hubtest.Alpha, "a")
		require.Equal(t, 3, described(), "a change that began")
		release()
		require.Equal(t, 4, described(), "a change that was released")
		require.Equal(t, 1, fenced)
	})
}
