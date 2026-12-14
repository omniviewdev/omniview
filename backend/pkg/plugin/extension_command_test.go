package plugin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extplace"
)

const commandOwnerManifest = `{
  "schemaVersion":1,"id":"owner",
  "points":[
    {"id":"tasks","label":"Tasks","kind":"menu","placement":"context-menu","protocol":"owner/task@1","fields":{"tags":"list","rank":"number","area":"string"},"optional":["area"],"contract":{"package":"@fixture/owner","version":"1.0.0","export":"tasks"}},
    {"id":"other","label":"Other tasks","kind":"menu","placement":"context-menu","protocol":"owner/task@1","fields":{"tags":"list","rank":"number","area":"string"},"optional":["area"],"contract":{"package":"@fixture/owner","version":"1.0.0","export":"other"}}
  ],"offers":[],"bindings":[]
}`

const commandContributorManifest = `{
  "schemaVersion":1,"id":"peer","points":[],
  "offers":[
    {"id":"purge","label":"Purge task","kind":"menu","protocol":"owner/task@1","fields":{"area":"string","rank":"number","tags":"list"},"optional":["area"],"requests":["rank","tags"],"action":{"kind":"command","confirm":{"title":"Purge task?","body":"This removes queued work.","verb":"Purge","destructive":true}}},
    {"id":"probe","label":"Probe task","kind":"menu","protocol":"owner/task@1","fields":{"area":"string","rank":"number","tags":"list"},"optional":["area"],"requests":[],"action":{"kind":"command"}}
  ],"bindings":[
    {"offer":"purge","target":"owner/tasks","when":[{"field":"tags","includes":"active"}]},
    {"offer":"probe","target":"owner/tasks"}
  ]
}`

func commandPluginFixture(t *testing.T) (*pluginManager, actions.CommandRequest) {
	t.Helper()
	return commandPluginFixtureOwnedBy(t, commandOwnerManifest)
}

func commandPluginFixtureOwnedBy(t *testing.T, ownerManifest string) (*pluginManager, actions.CommandRequest) {
	t.Helper()
	t.Setenv("OMNIVIEW_DISABLE_UI_EXTENSIONS", "")
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(extensionPackage(t, "owner", ownerManifest, tarEntry{name: "assets/entry.js", mode: 0644, body: "page"}))
	require.NoError(t, err)
	_, err = pm.InstallPluginFromPath(extensionPackage(t, "peer", commandContributorManifest))
	require.NoError(t, err)
	return pm, actions.CommandRequest{
		Point: "owner/tasks", Offer: "peer/purge",
		OwnerGeneration: extensionGeneration(t, pm, "owner"), ContributorGeneration: extensionGeneration(t, pm, "peer"),
		Target: actions.CommandTarget{Subject: "page", ScopeKey: "object-uid", Connection: "west", Label: "Task one"},
		Input:  map[string]json.RawMessage{"rank": json.RawMessage(`7`), "tags": json.RawMessage(`["active"]`)},
	}
}

func TestResolveExtensionCommandRequiresTheExactManifestBinding(t *testing.T) {
	pm, request := commandPluginFixture(t)
	contract, ok := pm.ResolveExtensionCommand(request)
	require.True(t, ok)
	require.Equal(t, "Purge task?", contract.Title)
	require.Equal(t, "This removes queued work.", contract.Body)
	require.Equal(t, "Purge", contract.Verb)
	require.Equal(t, "Purge task", contract.Label)
	require.True(t, contract.Destructive)
	for _, test := range []struct {
		name   string
		change func(*actions.CommandRequest)
	}{
		{name: "another point of the same protocol", change: func(req *actions.CommandRequest) { req.Point = "owner/other" }},
		{name: "command with no question", change: func(req *actions.CommandRequest) { req.Offer = "peer/probe" }},
		{name: "uninstalled contributor", change: func(req *actions.CommandRequest) { req.Offer = "absent/purge" }},
		{name: "wrong owner generation", change: func(req *actions.CommandRequest) { req.OwnerGeneration = req.ContributorGeneration }},
		{name: "wrong contributor generation", change: func(req *actions.CommandRequest) { req.ContributorGeneration = req.OwnerGeneration }},
		{name: "masked field", change: func(req *actions.CommandRequest) { req.Input["area"] = json.RawMessage(`"private"`) }},
		{name: "wrong condition", change: func(req *actions.CommandRequest) { req.Input["tags"] = json.RawMessage(`["inactive"]`) }},
		{name: "null list member", change: func(req *actions.CommandRequest) { req.Input["tags"] = json.RawMessage(`["active",null]`) }},
		{name: "wrong scalar type", change: func(req *actions.CommandRequest) { req.Input["rank"] = json.RawMessage(`"7"`) }},
		{name: "nonfinite fact", change: func(req *actions.CommandRequest) { req.Input["rank"] = json.RawMessage(`1e999`) }},
		{name: "missing required fact", change: func(req *actions.CommandRequest) { delete(req.Input, "rank") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			probe := request
			probe.Input = map[string]json.RawMessage{"rank": request.Input["rank"], "tags": request.Input["tags"]}
			test.change(&probe)
			_, current := pm.ResolveExtensionCommand(probe)
			require.False(t, current)
		})
	}
}

// Which placements take a command is the catalogue's, not a placement's kind or name: a point of the owner's menu kind is placed at each placement
// of the catalogue in turn, and its command resolves exactly where the catalogue lists the command action. A name the catalogue does not list takes none.
func TestResolveExtensionCommandResolvesOnlyAtThePlacementsThatTakeACommand(t *testing.T) {
	type probe struct {
		placement string
		takes     bool
	}
	probes := []probe{{placement: "no-such-placement"}}
	taking := 0
	for _, entry := range extplace.All() {
		probes = append(probes, probe{placement: entry.Placement, takes: entry.Takes(extplace.ActionCommand)})
		if entry.Takes(extplace.ActionCommand) {
			taking++
		}
	}
	require.NotZero(t, taking, "no placement takes a command: the loop would pass for any gate")
	for _, probe := range probes {
		t.Run(probe.placement, func(t *testing.T) {
			owner := strings.ReplaceAll(commandOwnerManifest, `"placement":"context-menu"`, `"placement":"`+probe.placement+`"`)
			pm, request := commandPluginFixtureOwnedBy(t, owner)
			_, ok := pm.ResolveExtensionCommand(request)
			require.Equal(t, probe.takes, ok)
		})
	}
}

func TestResolveExtensionCommandRetiresEitherInstallation(t *testing.T) {
	pm, request := commandPluginFixture(t)
	for _, pluginID := range []string{"peer", "owner"} {
		before, ok := pm.ResolveExtensionCommand(request)
		require.True(t, ok)
		_, err := pm.ReloadPlugin(pluginID)
		require.NoError(t, err)
		_, ok = pm.ResolveExtensionCommand(request)
		require.False(t, ok, "old manifest generation cannot be prompted")
		if pluginID == "peer" {
			require.ErrorIs(t, before.ContributorLife.Err(), context.Canceled)
			require.NoError(t, before.OwnerLife.Err())
			request.ContributorGeneration = extensionGeneration(t, pm, pluginID)
		} else {
			require.ErrorIs(t, before.OwnerLife.Err(), context.Canceled)
			require.NoError(t, before.ContributorLife.Err())
			request.OwnerGeneration = extensionGeneration(t, pm, pluginID)
		}
	}
	_, ok := pm.ResolveExtensionCommand(request)
	require.True(t, ok)
}

func TestResolveExtensionCommandRefusesMalformedQuestionAndIncompatiblePoint(t *testing.T) {
	pm, request := commandPluginFixture(t)
	peerPath := "peer/assets/" + extensionManifestFile
	reloadPeer := func(t *testing.T) {
		t.Helper()
		_, err := pm.ReloadPlugin("peer")
		require.NoError(t, err)
		request.ContributorGeneration = extensionGeneration(t, pm, "peer")
	}
	for name, bad := range map[string]string{
		"duplicate body":    strings.Replace(commandContributorManifest, `"body":"This removes queued work."`, `"body":"This removes queued work.","body":"Another question."`, 1),
		"explicit false":    strings.Replace(commandContributorManifest, `"destructive":true`, `"destructive":false`, 1),
		"mixed action":      strings.Replace(commandContributorManifest, `"kind":"command","confirm"`, `"kind":"command","point":"owner/tasks","confirm"`, 1),
		"wrong manifest ID": strings.Replace(commandContributorManifest, `"id":"peer"`, `"id":"impostor"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, pm.pluginsRoot.WriteFile(peerPath, []byte(bad), 0644))
			reloadPeer(t)
			_, ok := pm.ResolveExtensionCommand(request)
			require.False(t, ok)
		})
	}
	require.NoError(t, pm.pluginsRoot.WriteFile(peerPath, []byte(commandContributorManifest), 0644))
	reloadPeer(t)
	owner := strings.Replace(commandOwnerManifest, `"rank":"number"`, `"rank":"string"`, 1)
	require.NoError(t, pm.pluginsRoot.WriteFile("owner/assets/"+extensionManifestFile, []byte(owner), 0644))
	_, err := pm.ReloadPlugin("owner")
	require.NoError(t, err)
	request.OwnerGeneration = extensionGeneration(t, pm, "owner")
	_, ok := pm.ResolveExtensionCommand(request)
	require.False(t, ok, "the contributor's protocol must match the owner's actual point")
}

func TestResolveExtensionCommandRejectsMutationAfterInventoryPublication(t *testing.T) {
	for pluginID, updated := range map[string]string{
		"owner": strings.Replace(commandOwnerManifest, `"label":"Tasks"`, `"label":"Queued tasks"`, 1),
		"peer":  strings.Replace(commandContributorManifest, "This removes queued work.", "This removes completed work too.", 1),
	} {
		t.Run(pluginID, func(t *testing.T) {
			pm, request := commandPluginFixture(t)
			generation := request.ContributorGeneration
			if pluginID == "owner" {
				generation = request.OwnerGeneration
			}
			// The UI has the original manifest and generation from inventory.
			// A first native request must not admit a new question under it.
			require.NoError(t, pm.pluginsRoot.WriteFile(pluginID+"/assets/"+extensionManifestFile, []byte(updated), 0644))
			_, ok := pm.ResolveExtensionCommand(request)
			require.False(t, ok, "inventory pins the bytes even before the first native confirmation")

			published := listedPlugin(t, pm, pluginID).Extension
			require.NotNil(t, published)
			require.Equal(t, generation, published.Generation)
			require.Empty(t, published.Manifest, "relisting must not publish different bytes under an already published generation")
			require.NotEmpty(t, published.Error)
			_, ok = pm.ResolveExtensionCommand(request)
			require.False(t, ok, "relisting must not repin the old generation")

			_, err := pm.ReloadPlugin(pluginID)
			require.NoError(t, err)
			published = listedPlugin(t, pm, pluginID).Extension
			require.NotNil(t, published)
			require.NotEqual(t, generation, published.Generation)
			require.Equal(t, updated, published.Manifest)
			if pluginID == "owner" {
				request.OwnerGeneration = published.Generation
			} else {
				request.ContributorGeneration = published.Generation
			}
			_, ok = pm.ResolveExtensionCommand(request)
			require.True(t, ok, "a new generation can publish the new manifest")
		})
	}
}
