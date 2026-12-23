package main

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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
	retired func(string, string)
	stopped int
}

func (c *toldConnections) SetConnectionChangeHook(begin func(string, string) func()) {
	c.begin = begin
}

func (c *toldConnections) OnCatalogRetired(retired func(string, string)) func() {
	c.retired = retired
	return func() { c.stopped++ }
}

type signalsBackend struct {
	plugintypes.PluginBackend

	provider sdksignals.Provider
}

func (b signalsBackend) Dispense(string) (any, error) { return b.provider, nil }

// A connection that a watched list drops is said by its retirement alone, with no change hook around it: what the hub
// kept of it is not served afterwards. A change that the host makes drops it too, and the metric fence still stands. A
// subscriber that fell behind is told that anything may have changed, and then the hub keeps nothing.
// signalDocuments is a settings store that holds nothing.
type signalDocuments struct{}

func (signalDocuments) LoadSignalDocument(string, int) ([]byte, error) { return nil, nil }
func (signalDocuments) SaveSignalDocument(string, []byte) error        { return nil }

func TestEveryConnectionRetirementReachesTheHub(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		windows := accesstest.NewWindows()
		signals, err := newHostSignals(logging.NewNop(), hubtest.Policy(nil), windows,
			func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
				return ctx, nil
			},
			func(context.Context) error { return nil }, func(string, string) {}, func(func(*invocation.Scope)) {}, nil, signalDocuments{}, nil)
		require.NoError(t, err)
		provider := hubtest.NewFake()
		provider.SetCatalog(sdksignals.Catalog{Descriptors: []sdksignals.Descriptor{{
			ID: "lines", Kind: sdksignals.KindLogs, Source: hubtest.Source(hubtest.Alpha),
			Applies: sdksignals.Applies{Connection: true},
		}}})
		require.NoError(t, signals.controller.OnPluginStart(hubtest.Alpha, config.PluginMeta{}, signalsBackend{provider: provider}))
		// described reads the catalog of each connection and says how often the provider has described one.
		described := func(connections ...string) int {
			for _, connection := range connections {
				subject := hubtest.Subject(hubtest.Alpha, connection, "box", "one")
				subject.Subject.Reference = nil
				_, catalogErr := signals.hub.Catalog(t.Context(), windows.Principal(), hubsignals.CatalogRequest{Subject: subject, Current: nil})
				require.NoError(t, catalogErr)
			}
			return len(provider.Describes())
		}
		var fenced int
		resources := &toldConnections{}
		signals.retireOnConnectionChanges(resources, func(string, string) func() { fenced++; return nil })
		require.Equal(t, 2, described("a", "b"))
		require.Equal(t, 2, described("a", "b"), "the catalogs are kept")

		require.NotNil(t, resources.retired, "nothing hears of retirements")
		resources.retired(hubtest.Alpha, "a")
		require.Equal(t, 3, described("a", "b"), "a retired source")

		resources.retired("", "")
		require.Equal(t, 5, described("a", "b"), "anything may have changed")

		release := resources.begin(hubtest.Alpha, "a")
		require.Equal(t, 6, described("a", "b"), "a change that began")
		release()
		require.Equal(t, 7, described("a", "b"), "a change that was released")
		require.Equal(t, 1, fenced)

		signals.close()
		require.Equal(t, 1, resources.stopped, "the subscription ends with the hub")
	})
}
