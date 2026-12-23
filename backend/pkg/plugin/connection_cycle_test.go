package plugin

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

type cycleController struct{ trackingController }

func (*cycleController) OnPluginStartWithoutAutoConnect(string, config.PluginMeta, plugintypes.PluginBackend) error {
	return nil
}

// ringOf is a host with plugins that each borrow from the next, the last from the first; optional says which of those
// requirements are optional.
func ringOf(t *testing.T, optional map[string]bool, ids ...string) *pluginManager {
	t.Helper()
	pm := newTestManager(t)
	pm.ctx = context.Background()
	pm.sharing = &sharingState{}
	states := make([]plugintypes.PluginStateRecord, 0, len(ids))
	for i, id := range ids {
		installPluginFixture(t, pm, id, []string{"resource"}, true)
		optionally := ""
		if optional[id] {
			optionally = "\n      optional: true"
		}
		installManifest(t, pm, id, "id: "+id+"\ncapabilities: [resource]\n"+
			"exports:\n  connections:\n    operations: [catalog]\n    resource_types: [widgets]\n"+
			"requires:\n  connections:\n    - plugin: "+ids[(i+1)%len(ids)]+
			"\n      operations: [catalog]\n      resource_types: [widgets]"+optionally+"\n")
		states = append(states, plugintypes.PluginStateRecord{ID: id, Enabled: true})
	}
	require.NoError(t, pm.writePluginStateRecords(states))
	pm.connfullControllers[capability.Resource] = &cycleController{}
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		return &capDetectingBackend{version: plugintypes.CurrentProtocolVersion, caps: []string{"resource"}}, nil
	}
	return pm
}

// The loads of these tests end in an error where they reach the binding of the broker, which the fixture's backend does
// not speak: what they are about is that they end.

// An optional requirement on a ring is left out, whichever plugin of the ring starts first.
func TestAnOptionalRequirementOnACycleIsLeftOut(t *testing.T) {
	for name, c := range map[string]struct {
		ids      []string
		optional map[string]bool
	}{
		"both optional":   {[]string{"one", "two"}, map[string]bool{"one": true, "two": true}},
		"one optional":    {[]string{"one", "two"}, map[string]bool{"two": true}},
		"three in a ring": {[]string{"one", "two", "three"}, map[string]bool{"one": true, "two": true, "three": true}},
	} {
		t.Run(name, func(t *testing.T) {
			pm := ringOf(t, c.optional, c.ids...)

			for _, id := range c.ids {
				_, _ = pm.LoadPlugin(id, nil)
			}

			for i, id := range c.ids {
				if !c.optional[id] {
					continue
				}
				meta, err := pm.ownerManifest(id)
				require.NoError(t, err)
				refused, err := pm.startRequiredOwners(meta)
				require.NoError(t, err, id)
				require.Equal(t, []plugintypes.RefusedRequirement{{Plugin: c.ids[(i+1)%len(c.ids)], Code: codeDependencyCycle}}, refused)
			}
		})
	}
}

func TestTwoPluginsThatBorrowFromEachOtherLoadAtOnce(t *testing.T) {
	pm := ringOf(t, map[string]bool{"one": true, "two": true}, "one", "two")
	var loads sync.WaitGroup

	for _, id := range []string{"one", "two"} {
		loads.Go(func() { _, _ = pm.LoadPlugin(id, nil) })
	}
	loads.Wait()
}
