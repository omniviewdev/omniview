package mcprelay

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

var updateCatalogGolden = flag.Bool("update-catalog-golden", false, "rewrite testdata/relay_catalog.golden") //nolint:gochecknoglobals // a test flag

// goldenHarness is a relay over both host families, the hub's actions with their own and borrowed connections, the grouped
// resource tools, and every kind of refusal: a name conflict between two host tools and between a plugin's action and a
// grouped tool, a schema that no tool may have, and an id that names no tool.
func goldenHarness(t *testing.T) *harness {
	t.Helper()
	declared := hubDeclared()
	taken := pluginAction("resource_read", sdkaction.ScopeConnection, "")
	reserved := pluginAction("reserved", sdkaction.ScopeConnection, "")
	reserved.ParamsSchema = closedFixtureSchema(map[string]sdkaction.SchemaProperty{actions.MCPConnectionID: {Type: sdkaction.SchemaString}})
	declared["widgets"] = append(declared["widgets"], reserved, pluginAction("Bad-ID", sdkaction.ScopePlugin, ""))
	declared["kubernetes"] = slices.Concat(fixtureActions()["kubernetes"], []sdkaction.Descriptor{taken})
	lent := map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}}}
	h, _ := newHubHarnessWith(t, declared, lent, func(o *Options) {
		o.HostTools = []toolcatalog.HostTools{
			hostFamilyOf("omniview/dev.load.v1", "omniview/dev.plugins.v1"),
			idFamily{declared: []toolcatalog.HostTool{
				hostToolOf("omniview/graph.find.v1", sdkaction.EffectRead), hostToolOf("omniview/graph.path.v1", sdkaction.EffectWrite),
				hostToolOf("omniview/fixture.echo.v1", sdkaction.EffectRead), hostToolOf("omniview/fixture.echo.v2", sdkaction.EffectRead),
				brokenHostTool("omniview/fixture.bad.v1"), hostToolOf("plain_id", sdkaction.EffectRead),
			}},
		}
	})
	h.relay.mu.Lock()
	h.relay.cfg.Global.Preset = actions.PresetAll
	h.relay.mu.Unlock()
	allowBorrowedDirectly(t, h.relay, Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"})
	rediscover(h.relay)
	return h
}

// dumpCatalog writes the whole catalog of the relay, with what binds consent and policy to each tool, and what a session lists.
func dumpCatalog(t *testing.T, h *harness) string {
	t.Helper()
	var out strings.Builder
	h.relay.mu.Lock()
	for _, tool := range h.relay.catalog {
		confirmation, err := json.Marshal(tool.confirmation)
		require.NoError(t, err)
		natives := strings.Join(tool.nativeOperations, ",")
		fmt.Fprintf(&out, "%s plugin=%s/%s name=%s scope=%s owner=%s status=%s group=%s builtin=%t host=%t readonly=%t destructive=%t "+
			"digest=%s explicit=%t confirmation=%s pinned=%t natives=%s\n",
			tool.MCPName, tool.PluginID, tool.PluginName, tool.Name, tool.Scope, tool.ConnectionOwner, tool.Status, tool.Group,
			tool.BuiltIn, tool.Host, tool.ReadOnly, tool.Destructive, tool.descriptorDigest, tool.explicitConfirmation, confirmation,
			tool.actionPin != nil, natives)
	}
	calls := make([]string, 0, len(h.relay.hostCalls))
	for name := range h.relay.hostCalls {
		calls = append(calls, name)
	}
	h.relay.mu.Unlock()
	slices.Sort(calls)
	fmt.Fprintf(&out, "host calls: %s\n", strings.Join(calls, " "))
	session := h.connect(t, nil)
	listed, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	for _, tool := range listed.Tools {
		encoded, marshalErr := json.Marshal(tool)
		require.NoError(t, marshalErr)
		out.Write(encoded)
		out.WriteByte('\n')
	}
	return out.String()
}

// The tools an agent is offered, their names, schemas, hints, consent pins and the names a policy and a stored approval
// know them by, are what they were before the relay read them from the tool catalog.
func TestTheRelayCatalogIsTheGolden(t *testing.T) {
	got := dumpCatalog(t, goldenHarness(t))
	const path = "testdata/relay_catalog.golden"
	if *updateCatalogGolden {
		require.NoError(t, os.WriteFile(path, []byte(got), 0o600))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, string(want), got)
}
