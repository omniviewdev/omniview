package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extplace"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const commandOwnerManifest = `{
  "schemaVersion":2,"id":"owner",
  "points":[
    {"id":"tasks","label":"Tasks","kind":"menu","placement":"context-menu","protocol":"owner/task@1","fields":{"tags":"list","rank":"number","area":"string"},"optional":["area"],"contract":{"package":"@fixture/owner","version":"1.0.0","export":"tasks"}},
    {"id":"other","label":"Other tasks","kind":"menu","placement":"context-menu","protocol":"owner/task@1","fields":{"tags":"list","rank":"number","area":"string"},"optional":["area"],"contract":{"package":"@fixture/owner","version":"1.0.0","export":"other"}}
  ],"offers":[],"bindings":[]
}`

const commandContributorManifest = `{
  "schemaVersion":2,"id":"peer","points":[],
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
	contract, ok := pm.ResolveExtensionCommand(t.Context(), request)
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
			_, current := pm.ResolveExtensionCommand(t.Context(), probe)
			require.False(t, current)
		})
	}
}

// Which placements take a command is the catalogue's, not a placement's kind or name: a point of the owner's menu kind is placed at each placement
// of the catalogue in turn, and its command resolves exactly where the catalogue lists the command action and a plugin can have a point: the placement
// of a point of the host is the host's alone. A name the catalogue does not list takes none.
func TestResolveExtensionCommandResolvesOnlyAtThePlacementsThatTakeACommand(t *testing.T) {
	type probe struct {
		placement string
		takes     bool
	}
	probes := []probe{{placement: "no-such-placement"}}
	taking := 0
	for _, entry := range extplace.All() {
		takes := entry.HostPoint == nil && entry.Takes(extplace.ActionCommand)
		probes = append(probes, probe{placement: entry.Placement, takes: takes})
		if takes {
			taking++
		}
	}
	require.NotZero(t, taking, "no placement takes a command: the loop would pass for any gate")
	for _, probe := range probes {
		t.Run(probe.placement, func(t *testing.T) {
			owner := strings.ReplaceAll(commandOwnerManifest, `"placement":"context-menu"`, `"placement":"`+probe.placement+`"`)
			pm, request := commandPluginFixtureOwnedBy(t, owner)
			_, ok := pm.ResolveExtensionCommand(t.Context(), request)
			require.Equal(t, probe.takes, ok)
		})
	}
}

// hostCommandPlugin installs a contributor whose one offer is an item at a point the host declares, with a command that asks first, and answers the request that chooses it. The manager's own
// context is the owner's life, as the host's start gives it. `change` is what a test changes of the offer.
func hostCommandPlugin(t *testing.T, entry extplace.Entry, change func(offer map[string]any), when ...map[string]any) (*pluginManager, actions.CommandRequest, context.CancelFunc) {
	t.Helper()
	t.Setenv("OMNIVIEW_DISABLE_UI_EXTENSIONS", "")
	offer := map[string]any{
		"id": "sweep", "label": "Sweep", "kind": entry.Kind, "protocol": entry.HostPoint.Protocol, "requests": []string{"connection"},
		"action": map[string]any{"kind": "command", "confirm": map[string]any{"title": "Sweep the cache", "body": "Everything the peer cached is lost.", "verb": "Sweep", "destructive": true}},
	}
	if change != nil {
		change(offer)
	}
	point := extplace.HostOwner + "/" + entry.HostPoint.ID
	binding := map[string]any{"offer": "sweep", "target": point}
	if len(when) != 0 {
		binding["when"] = when
	}
	manifest, err := json.Marshal(map[string]any{"schemaVersion": 2, "id": "peer", "points": []any{}, "offers": []any{offer}, "bindings": []any{binding}})
	require.NoError(t, err)
	pm := newTestManager(t)
	life, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	pm.ctx = life
	_, err = pm.InstallPluginFromPath(extensionPackage(t, "peer", string(manifest)))
	require.NoError(t, err)
	request := actions.CommandRequest{
		Point: point, Offer: "peer/sweep", OwnerGeneration: extplace.HostGeneration, ContributorGeneration: extensionGeneration(t, pm, "peer"),
		Target: actions.CommandTarget{Subject: extplace.HostOwner, ScopeKey: entry.Placement, Connection: "west"},
		Input:  map[string]json.RawMessage{"connection": json.RawMessage(`"west"`)},
	}
	// The menu of a resource is chosen on one, which the host reads itself.
	if entry.Kind == extplace.KindMenu && entry.Names != "" {
		uid := "uid-1"
		pm.resources = &heldResources{labels: resource.LabelYes, answers: resource.ShownAnswers{Resource: &resource.ShownResource{Reference: resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{Provider: "acme", Authority: "a1", Type: "v1/widgets", ID: "w1"}, Incarnation: &uid,
		}}}}
		request.Target.ScopeKey, request.Target.Resource = uid, &actions.CommandResource{Plugin: "owner", Key: "the key"}
	}
	return pm, request, cancel
}

// A point the host declares has no manifest of an owner: the catalogue is its definition, the build of the catalogue is its generation and the manager's own life is the owner's. Every point the catalogue gives
// the host is tried, and a command resolves exactly where the catalogue lists the command action.
func TestResolveExtensionCommandResolvesAnItemAtEachPointOfTheHost(t *testing.T) {
	tried := 0
	for _, entry := range extplace.All() {
		if entry.HostPoint == nil {
			continue
		}
		t.Run(entry.Placement, func(t *testing.T) {
			pm, request, cancel := hostCommandPlugin(t, entry, nil)
			contract, ok := pm.ResolveExtensionCommand(t.Context(), request)
			require.Equal(t, entry.Takes(extplace.ActionCommand), ok)
			if !ok {
				return
			}
			tried++
			require.Equal(t, "Sweep the cache", contract.Title)
			require.Equal(t, "Everything the peer cached is lost.", contract.Body)
			require.Equal(t, "Sweep", contract.Verb)
			require.Equal(t, "Sweep", contract.Label)
			require.True(t, contract.Destructive)
			require.Equal(t, sha256.Sum256([]byte(extplace.HostGeneration)), contract.ManifestDigest[0], "a question confirmed for one build of the catalogue is not for another")
			require.NotEqual(t, [sha256.Size]byte{}, contract.ManifestDigest[1])
			require.NoError(t, contract.ContributorLife.Err())
			require.NoError(t, contract.OwnerLife.Err())
			cancel()
			require.ErrorIs(t, contract.OwnerLife.Err(), context.Canceled, "the owner of a point the host declares lives as long as the plugin manager")
			require.NoError(t, contract.ContributorLife.Err())
		})
	}
	require.NotZero(t, tried, "no point of the host takes a command: the loop would pass for any gate")
}

func TestResolveExtensionCommandRefusesAnItemOfTheHostThatDoesNotMatchTheCatalogue(t *testing.T) {
	entry, ok := extplace.Lookup(extplace.PlacementStatusBar)
	require.True(t, ok)
	other, ok := extplace.Lookup(extplace.PlacementTopBar)
	require.True(t, ok)
	pm, request, _ := hostCommandPlugin(t, entry, nil)
	_, ok = pm.ResolveExtensionCommand(t.Context(), request)
	require.True(t, ok)
	for _, test := range []struct {
		name   string
		change func(*actions.CommandRequest)
	}{
		{name: "another build of the catalogue", change: func(req *actions.CommandRequest) { req.OwnerGeneration = extplace.HostGeneration + "0" }},
		{name: "the generation of a plugin", change: func(req *actions.CommandRequest) { req.OwnerGeneration = req.ContributorGeneration }},
		{name: "a point the host does not declare", change: func(req *actions.CommandRequest) { req.Point = "host/side-bar" }},
		{name: "another point of the host, which the offer is not bound to", change: func(req *actions.CommandRequest) { req.Point = extplace.HostOwner + "/" + other.HostPoint.ID }},
		{name: "a plugin that is not installed", change: func(req *actions.CommandRequest) { req.Offer = "absent/sweep" }},
		{name: "wrong contributor generation", change: func(req *actions.CommandRequest) { req.ContributorGeneration = req.OwnerGeneration }},
		{name: "a fact the offer did not ask for", change: func(req *actions.CommandRequest) { req.Input["plugin"] = json.RawMessage(`"aws"`) }},
		{name: "a fact of the wrong type", change: func(req *actions.CommandRequest) { req.Input["connection"] = json.RawMessage(`7`) }},
		{name: "a fact the point does not have", change: func(req *actions.CommandRequest) { req.Input["uid"] = json.RawMessage(`"x"`) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			probe := request
			probe.Input = map[string]json.RawMessage{"connection": request.Input["connection"]}
			test.change(&probe)
			_, current := pm.ResolveExtensionCommand(t.Context(), probe)
			require.False(t, current)
		})
	}
	// The manager has no life of its own until it starts: nothing is asked before.
	pm.ctx = nil
	_, ok = pm.ResolveExtensionCommand(t.Context(), request)
	require.False(t, ok)
}

func TestResolveExtensionCommandRefusesAnItemOfTheHostThatIsNotTheOfferTheHostPublishes(t *testing.T) {
	entry, ok := extplace.Lookup(extplace.PlacementStatusBar)
	require.True(t, ok)
	other, ok := extplace.Lookup(extplace.PlacementTopBar)
	require.True(t, ok)
	for name, change := range map[string]func(map[string]any){
		"no question to ask":               func(offer map[string]any) { offer["action"] = map[string]any{"kind": "command"} },
		"a protocol of another point":      func(offer map[string]any) { offer["protocol"] = other.HostPoint.Protocol },
		"facts of its own":                 func(offer map[string]any) { offer["fields"] = map[string]string{"connection": "string"} },
		"optional facts of its own":        func(offer map[string]any) { offer["optional"] = []string{"connection"} },
		"a list of optional facts of none": func(offer map[string]any) { offer["optional"] = []string{} },
		"a label that is blank":            func(offer map[string]any) { offer["label"] = " " },
		"a schema of its own":              func(offer map[string]any) { offer["schema"] = map[string]string{"label": "string", "value": "string"} },
		"a kind that is not the point":     func(offer map[string]any) { offer["kind"] = extplace.KindMenu },
	} {
		t.Run(name, func(t *testing.T) {
			pm, request, _ := hostCommandPlugin(t, entry, change)
			_, resolved := pm.ResolveExtensionCommand(t.Context(), request)
			require.False(t, resolved)
		})
	}
}

func TestResolveExtensionCommandRetiresEitherInstallation(t *testing.T) {
	pm, request := commandPluginFixture(t)
	for _, pluginID := range []string{"peer", "owner"} {
		before, ok := pm.ResolveExtensionCommand(t.Context(), request)
		require.True(t, ok)
		_, err := pm.ReloadPlugin(pluginID)
		require.NoError(t, err)
		_, ok = pm.ResolveExtensionCommand(t.Context(), request)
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
	_, ok := pm.ResolveExtensionCommand(t.Context(), request)
	require.True(t, ok)
}

// A `type` and a `serves` test are the window's to decide, as a test on a link is: they grant nothing, so a command that
// asks first and has one resolves at a point of the host; so does a `label` test.
func TestResolveExtensionCommandLeavesTypeAndServesToTheWindow(t *testing.T) {
	selectors := []any{map[string]any{"provider": "kubernetes", "type": "core::v1::Pod"}}
	entry, ok := extplace.Lookup(extplace.PlacementStatusBar)
	require.True(t, ok)
	for name, probe := range map[string]struct {
		condition map[string]any
		resolves  bool
	}{
		"serves":       {condition: map[string]any{"serves": selectors}, resolves: true},
		"type":         {condition: map[string]any{"type": selectors}, resolves: true},
		"label":        {condition: map[string]any{"label": "app"}, resolves: true},
		"label equals": {condition: map[string]any{"label": "app", "equals": "web"}, resolves: true},
	} {
		t.Run("host point, "+name, func(t *testing.T) {
			pm, request, _ := hostCommandPlugin(t, entry, nil, probe.condition)
			_, resolved := pm.ResolveExtensionCommand(t.Context(), request)
			require.Equal(t, probe.resolves, resolved)
		})
		t.Run("menu, "+name, func(t *testing.T) {
			pm, request := commandPluginFixture(t)
			condition, err := json.Marshal(probe.condition)
			require.NoError(t, err)
			peer := strings.Replace(commandContributorManifest, `{"field":"tags","includes":"active"}`, `{"field":"tags","includes":"active"},`+string(condition), 1)
			require.NoError(t, pm.pluginsRoot.WriteFile("peer/assets/"+extensionManifestFile, []byte(peer), 0644))
			_, err = pm.ReloadPlugin("peer")
			require.NoError(t, err)
			request.ContributorGeneration = extensionGeneration(t, pm, "peer")
			_, resolved := pm.ResolveExtensionCommand(t.Context(), request)
			// A type or label test can never hold at a point a plugin declares: the offer is left out of the manifest.
			require.Equal(t, name == "serves", resolved)
		})
	}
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
		"no condition":      strings.Replace(commandContributorManifest, `"when":[{"field":"tags","includes":"active"}]`, `"when":[]`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, pm.pluginsRoot.WriteFile(peerPath, []byte(bad), 0644))
			reloadPeer(t)
			_, ok := pm.ResolveExtensionCommand(t.Context(), request)
			require.False(t, ok)
		})
	}
	require.NoError(t, pm.pluginsRoot.WriteFile(peerPath, []byte(commandContributorManifest), 0644))
	reloadPeer(t)
	// A list of optional facts that names none is refused, on both sides of it so that they agree.
	reloadBoth := func(t *testing.T, owner, peer string) bool {
		t.Helper()
		require.NoError(t, pm.pluginsRoot.WriteFile("owner/assets/"+extensionManifestFile, []byte(owner), 0644))
		require.NoError(t, pm.pluginsRoot.WriteFile(peerPath, []byte(peer), 0644))
		_, err := pm.ReloadPlugin("owner")
		require.NoError(t, err)
		request.OwnerGeneration = extensionGeneration(t, pm, "owner")
		reloadPeer(t)
		_, ok := pm.ResolveExtensionCommand(t.Context(), request)
		return ok
	}
	none := func(manifest string) string {
		return strings.ReplaceAll(manifest, `"optional":["area"]`, `"optional":[]`)
	}
	require.False(t, reloadBoth(t, none(commandOwnerManifest), none(commandContributorManifest)), "optional facts of none")
	require.True(t, reloadBoth(t, commandOwnerManifest, commandContributorManifest))

	owner := strings.Replace(commandOwnerManifest, `"rank":"number"`, `"rank":"string"`, 1)
	require.NoError(t, pm.pluginsRoot.WriteFile("owner/assets/"+extensionManifestFile, []byte(owner), 0644))
	_, err := pm.ReloadPlugin("owner")
	require.NoError(t, err)
	request.OwnerGeneration = extensionGeneration(t, pm, "owner")
	_, ok := pm.ResolveExtensionCommand(t.Context(), request)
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
			_, ok := pm.ResolveExtensionCommand(t.Context(), request)
			require.False(t, ok, "inventory pins the bytes even before the first native confirmation")

			published := listedPlugin(t, pm, pluginID).Extension
			require.NotNil(t, published)
			require.Equal(t, generation, published.Generation)
			require.Empty(t, published.Manifest, "relisting must not publish different bytes under an already published generation")
			require.NotEmpty(t, published.Error)
			_, ok = pm.ResolveExtensionCommand(t.Context(), request)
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
			_, ok = pm.ResolveExtensionCommand(t.Context(), request)
			require.True(t, ok, "a new generation can publish the new manifest")
		})
	}
}

// A plugin made in part for a later Omniview keeps the questions of the commands this one understands, and has none for what it does not.
func TestACommandIsStillAskedFromAManifestThatHasNewerParts(t *testing.T) {
	const sweep = `{"id":"sweep","label":"Sweep","kind":"item","protocol":"host/status-item@1","requests":[],"action":{"kind":"command","confirm":{"title":"Sweep?","body":"It sweeps.","verb":"Sweep"}}}`
	const typed = `{"id":"typed","label":"Typed","kind":"item","protocol":"host/status-item@1","requests":[],"action":{"kind":"command","confirm":{"title":"Drop?","body":"It drops.","verb":"Drop","typing":"name"}}}`
	manifest, ok := commandManifest([]byte(`{"schemaVersion":2,"id":"acme","themes":[],"points":[],"offers":[`+sweep+`,`+typed+
		`],"bindings":[{"offer":"sweep","target":"host/status-bar"},{"offer":"typed","target":"host/status-bar"}]}`), "acme")
	require.True(t, ok)
	require.Len(t, manifest.Offers, 1)
	require.Equal(t, "sweep", manifest.Offers[0].ID)
	require.Len(t, manifest.Bindings, 1)
}
