package mcprelay

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	policyUpdatePlugins        = 20
	policyUpdateToolsPerPlugin = 4
)

// newCatalogBenchmarkRelay is a loaded relay with its discovery done, over 20
// plugins with one connection and four opted-in connection actions each, plus the
// five grouped resource tools and list_connections of every plugin: 200 catalog
// entries. It has no listener and no transport. Plugin and connection state are
// fixed, so nothing changes unless the benchmark changes it.
func newCatalogBenchmarkRelay(b *testing.B) (*Relay, *ServiceWrapper, context.Context, int) {
	b.Helper()
	plugins := make(map[string][]sdkaction.Descriptor, policyUpdatePlugins)
	connections := make(map[string][]sdktypes.Connection, policyUpdatePlugins)
	for i := range policyUpdatePlugins {
		pluginID := fmt.Sprintf("plugin%02d", i)
		descriptors := make([]sdkaction.Descriptor, policyUpdateToolsPerPlugin)
		for j := range descriptors {
			descriptors[j] = optedIn(sdkaction.Descriptor{
				ID: fmt.Sprintf("tool%d", j), Description: "A fixture tool.",
				Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil),
			})
		}
		plugins[pluginID] = descriptors
		connections[pluginID] = []sdktypes.Connection{{ID: "main", Name: "Main"}}
	}
	relay := New(Options{
		Log: logging.NewNop(), Store: &memoryStore{}, Tools: noTools{},
		Connections: &hubFake{declared: plugins, fakeConnections: &fakeConnections{connections: connections}, reply: fixtureReply}, Version: "bench",
		Broker:   actions.NewBroker(withSettingsApproval(newControlledConsent())),
		Recorder: actions.NewAgentRecorder(newRelayActivity(b), nil),
	})
	service, settingsCtx := testSettingsService(b, relay)
	require.NoError(b, relay.loadConfig())
	relay.resync()
	b.Cleanup(func() { require.NoError(b, relay.ServiceShutdown()) })

	relay.mu.Lock()
	entries := len(relay.catalog)
	relay.mu.Unlock()
	require.Equal(b, policyUpdatePlugins*(policyUpdateToolsPerPlugin+6), entries)
	return relay, service, settingsCtx, entries
}

// BenchmarkPolicyUpdate measures one settings policy update, as the settings
// page sends it: the service method validates the document, asks for approval
// when the change widens access, saves it, retires the old policy and
// projects the new one over the cached catalog. Resource discovery, the
// listener and the transport are not part of it. The fixture is
// newCatalogBenchmarkRelay's. Each update flips one tool between enabled (a
// widening, approved at once by the fixture's presenter) and disabled, so every
// iteration changes the published set. p50-ns/op is the median of the
// iterations; ns/op is their mean. It is read by hand until the nightly
// action-performance run's baseline pin moves to a commit that has it.
func BenchmarkPolicyUpdate(b *testing.B) {
	relay, service, settingsCtx, entries := newCatalogBenchmarkRelay(b)

	const toolName = "plugin00_tool0"
	samples := make([]time.Duration, 0, 1024)
	enabled := false
	b.ReportAllocs()
	for b.Loop() {
		enabled = !enabled
		started := time.Now()
		err := service.SetToolOverride(settingsCtx, Scope{}, toolName, ToolOverride{Enabled: new(enabled)})
		samples = append(samples, time.Since(started))
		if err != nil {
			b.Fatal(err)
		}
	}
	relay.mu.Lock()
	published := relay.registered[toolName]
	relay.mu.Unlock()
	require.Equal(b, enabled, published, "the last update must be the published state")

	slices.Sort(samples)
	b.ReportMetric(float64(samples[len(samples)/2].Nanoseconds()), "p50-ns/op")
	b.ReportMetric(float64(entries), "catalog-entries")
}
