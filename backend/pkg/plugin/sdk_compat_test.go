package plugin

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// What the host does with what a plugin built on another release of the SDK brings: the manifests of the published
// plugins, the manifest keys the SDK retired, the capability of the tools lane that the SDK deleted, and the capabilities
// the host knows and serves nothing for.

// firstPartyArchive is the archive of a published plugin: its real manifest, with addition appended, a binary, a UI entry
// and a stand-in for each file the manifest names (a visual pack of one rule, an icon). Only the manifest is the published one.
func firstPartyArchive(t *testing.T, manifestFile, addition string) (string, config.PluginMeta) {
	t.Helper()
	published, err := os.ReadFile(filepath.Join("testdata", "firstparty", manifestFile))
	require.NoError(t, err)
	manifest := string(published) + addition
	var meta config.PluginMeta
	require.NoError(t, meta.Load(strings.NewReader(manifest)), "the published manifest decodes")
	entries := []tarEntry{
		{name: pluginMetaFile, mode: 0644, body: manifest},
		{name: "bin/" + plugintypes.BinaryName(), mode: 0755, body: "native binary"},
		{name: "assets/entry.js", mode: 0644, body: "export default {}"},
	}
	if meta.IconURL != "" {
		entries = append(entries, tarEntry{name: meta.IconURL, mode: 0644, body: `<svg xmlns="http://www.w3.org/2000/svg"/>`})
	}
	if meta.Visuals != nil {
		for _, pack := range meta.Visuals.Packs {
			id := meta.ID + "/" + strings.TrimSuffix(path.Base(pack), ".json")
			entries = append(entries, tarEntry{name: pack, mode: 0644, body: `{"schema":"` + visuals.PackSchema + `","id":"` + id + `",` +
				`"rules":[{"id":"pods","target":{"provider":"` + meta.ID + `","type":"pods"},"style":{"tone":"blue"}}]}`})
		}
	}
	return writeTestTarball(t, entries), meta
}

// backendCapabilities are the capabilities of a manifest that a process serves, which a process built on the SDK reports.
func backendCapabilities(meta config.PluginMeta) []capability.Capability {
	var reported []capability.Capability
	for _, name := range meta.Capabilities {
		if c := capability.Capability(name); c.IsBackend() {
			reported = append(reported, c)
		}
	}
	return reported
}

// reporting makes every process the manager starts one that reports the capabilities given. An install loads the plugin
// it installed, so a test sets it before the install.
func reporting(pm *pluginManager, reported []capability.Capability) {
	providers := make(map[string]any, len(reported))
	for _, c := range reported {
		if c == capability.Credential {
			providers[c.String()] = &credentialClientFake{}
			continue
		}
		providers[c.String()] = struct{}{}
	}
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: providers}), nil
	}
}

// The published plugins, built on SDK v0.58.0, install through the archive path and run on this host with every
// capability their manifest declares, their process reports and this host serves. A manifest that an SDK up to v0.58.0 wrote back carries
// the retired keys empty (`dependencies: []`, `components: {resource: []}`): it loads all the same.
func TestPublishedPluginsInstallAndRunOnThisHost(t *testing.T) {
	// The published manifests in testdata/firstparty, each copied unchanged with the commit it came from.
	for _, file := range []string{"kubernetes.plugin.yaml", "aws.plugin.yaml"} {
		for name, addition := range map[string]string{
			"as published":                  "",
			"as an older SDK wrote it back": "dependencies: []\ncomponents:\n    resource: []\n",
		} {
			t.Run(file+"/"+name, func(t *testing.T) {
				pm := newTestManager(t)
				archive, meta := firstPartyArchive(t, file, addition)
				reported := backendCapabilities(meta)
				reporting(pm, reported)
				installed, err := pm.InstallPluginFromPath(archive)
				require.NoError(t, err)
				require.Equal(t, meta.ID, installed.ID)

				info, err := pm.GetPlugin(meta.ID)
				require.NoError(t, err)
				require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
				served := slices.DeleteFunc(slices.Clone(reported), func(c capability.Capability) bool { return !plugintypes.HostServes(c) })
				assert.ElementsMatch(t, served, info.Capabilities, "every capability the manifest declares and the process reports is active")
				assert.Empty(t, info.UndeclaredCapabilities)
			})
		}
	}
}

// A retired key with a value is refused by the SDK's loader with the sentence that says what became of it: at install,
// and at the load of a plugin that was installed before this host.
func TestARetiredManifestKeyWithAValueIsRefusedWithItsSentence(t *testing.T) {
	for key, tc := range map[string]struct{ value, sentence string }{
		"schema_version":       {"1", `plugin manifest key "schema_version" was removed; delete it`},
		"sdk_protocol_version": {"1", `plugin manifest key "sdk_protocol_version" was removed; the SDK sends the protocol it was built with`},
		"dependencies":         {"[gadgets]", `plugin manifest key "dependencies" was removed; declare a connection dependency under requires.connections`},
	} {
		t.Run(key, func(t *testing.T) {
			pm := newTestManager(t)
			manifest := "id: fixture-plugin\nversion: 1.0.0\ncapabilities: [ui]\n" + key + ": " + tc.value + "\n"
			archive := writeTestTarball(t, []tarEntry{
				{name: pluginMetaFile, mode: 0644, body: manifest},
				{name: "assets/entry.js", mode: 0644, body: "export default {}"},
			})
			_, err := pm.InstallPluginFromPath(archive)
			requireOlderManifest(t, err, tc.sentence)
			require.NoDirExists(t, pm.pluginsRoot.ResolvePath("fixture-plugin"))

			installPluginFixture(t, pm, "other-plugin", []string{"ui"}, false)
			file := filepath.Join(pm.pluginsRoot.ResolvePath("other-plugin"), pluginMetaFile)
			before, err := os.ReadFile(file)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(file, append(before, []byte(key+": "+tc.value+"\n")...), 0644))
			_, err = pm.LoadPlugin("other-plugin", nil)
			requireLoadRefusal(t, err, tc.sentence)
		})
	}
}

// The tools lane left the SDK, and `tools` is no capability: a package that lists it is refused at install with the
// sentence of any name that is not a capability. One that is installed already is read without it (released_manifest_test.go).
func TestAPackageThatListsToolsIsRefused(t *testing.T) {
	pm := newTestManager(t)
	reporting(pm, []capability.Capability{capability.Resource})
	archive := writeTestTarball(t, []tarEntry{
		{name: pluginMetaFile, mode: 0644, body: "id: fixture-plugin\nversion: 1.0.0\ncapabilities: [resource, tools]\n"},
		{name: "bin/" + plugintypes.BinaryName(), mode: 0755, body: "native binary"},
	})
	_, err := pm.InstallPluginFromPath(archive)
	requireIncompatibleManifest(t, err, `plugin.yaml has "capabilities[tools]", which this Omniview does not know.`)
}

// requireIncompatibleManifest asserts the host's refusal of a package whose manifest its SDK does not accept, with the
// loader's sentence as the detail.
func requireIncompatibleManifest(t *testing.T, err error, sentence string) {
	t.Helper()
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, "INVALID_PLUGIN_MANIFEST", problem.Code)
	require.Equal(t, "Incompatible plugin manifest", problem.Title)
	require.Contains(t, problem.Detail, sentence)
}

// requireOlderManifest asserts the host's refusal of a package with a key that the format no longer has: it was built for an older Omniview, and the sentence of
// the key is the detail.
func requireOlderManifest(t *testing.T, err error, sentence string) {
	t.Helper()
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, "PLUGIN_BUILT_FOR_OLDER_OMNIVIEW", problem.Code)
	require.Equal(t, registry.NoVersionYet, problem.Title)
	require.Contains(t, problem.Detail, sentence)
}

// requireLoadRefusal asserts the failed load of an installed plugin, with the loader's sentence in what the host says.
func requireLoadRefusal(t *testing.T, err error, sentence string) {
	t.Helper()
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, apperror.TypePluginLoadFailed, problem.Type)
	require.Contains(t, problem.Detail, sentence)
}

// A process that announces `tools` reports a name that is not on the host's list: its start fails with the sentence of
// any unknown capability, which names none, and nothing it reported is active.
func TestAProcessThatAnnouncesToolsFailsItsStart(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = t.Context()
	resources := &trackingController{}
	pm.connfullControllers[capability.Resource] = resources
	record := &plugintypes.PluginRecord{
		ID: "fixture-plugin", Phase: lifecycle.PhaseStarting,
		Metadata: config.PluginMeta{ID: "fixture-plugin", Capabilities: []string{"resource"}},
	}

	err := pm.startPlugin(record, &capDetectingBackend{version: plugintypes.CurrentProtocolVersion, caps: []string{"resource", "tools"}})

	facts, refused := plugintypes.IncompatibilityOf(err)
	require.True(t, refused, "a process that reports `tools` is of an earlier host: the plugin needs an update")
	assert.True(t, facts.Wire)
	assert.Empty(t, record.Capabilities)
	assert.Empty(t, resources.startCalls, "no controller starts for a plugin that is refused")
}

// A capability the host knows and serves nothing for (`agent`, whose content AC7 reads, and the two log contracts that
// signals replaced) fails no start, starts no controller, and is not listed as active: the plugin runs with the rest, and
// the window names it.
func TestAKnownCapabilityThatTheHostDoesNotServeIsNeitherAFailureNorActive(t *testing.T) {
	for _, unserved := range []capability.Capability{capability.Agent, capability.Log, capability.LogV2} {
		t.Run(unserved.String(), func(t *testing.T) {
			record, spies := startedWith(t, []string{"resource", unserved.String()}, []string{"resource", unserved.String()})

			assert.Equal(t, []capability.Capability{capability.Resource}, record.Capabilities, "only what the host serves is active")
			assert.Empty(t, record.UndeclaredCapabilities, "it is declared: the window has no mismatch to name")
			assert.Equal(t, []capability.Capability{unserved}, record.ToInfo().UnservedCapabilities)
			assert.Equal(t, 1, capabilityStartsOf(spies, capability.Resource))
			assert.Zero(t, capabilityStartsOf(spies, unserved), "nothing is served for it")
		})
	}
}

// The host ignores agent content until it reads it (AC7): a plugin that ships only agent guidance installs through the
// archive path as data, loads without a process, and nothing of it is active.
func TestAnAgentOnlyPluginInstallsAndLoadsAsData(t *testing.T) {
	pm := newTestManager(t)
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		t.Fatal("a data plugin starts no process")
		return nil, nil
	}
	archive := writeTestTarball(t, []tarEntry{
		{name: pluginMetaFile, mode: 0644, body: "id: fixture-plugin\nname: Fixture\nversion: 0.1.0\ncapabilities: [agent]\n" +
			"agent:\n  instructions: agent/instructions.md\n  prompts: [agent/prompts/explain_resource.prompt.md]\n  skills: [agent/skills/inspect_resource]\n"},
		{name: "agent/instructions.md", mode: 0644, body: "Say what the resources of this plugin are.\n"},
		{name: "agent/prompts/explain_resource.prompt.md", mode: 0644, body: "---\nname: explain_resource\ntitle: Explain a resource\n" +
			"description: Use when the person asks what a resource is for.\n---\nExplain the resource.\n"},
		{name: "agent/skills/inspect_resource/SKILL.md", mode: 0644, body: "---\nname: inspect_resource\ntitle: Inspect a resource\n" +
			"description: Use when the person asks why a resource is in an unexpected state.\n---\nFind the cause first.\n"},
	})

	meta, err := pm.InstallPluginFromPath(archive)
	require.NoError(t, err)
	require.True(t, meta.IsDataOnly())
	info, err := pm.LoadPlugin("fixture-plugin", nil)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	assert.Empty(t, info.Capabilities, "nothing of an agent-only plugin is active")
	assert.Equal(t, []string{"agent"}, info.Metadata.Capabilities)
}
