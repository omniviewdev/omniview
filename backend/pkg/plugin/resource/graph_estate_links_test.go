package resource

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The plugins' own declarations of the estate `estate-eks-small`, as the replay script captured them beside the hub's proof (backend/pkg/graphquery/testdata/estate-eks-small-links), are what the host plans and derives
// its rules from here. The names of the plugins and the form of each plugin's declarations are read from the manifest of the captures, so that no plugin is named in this file.

const (
	estateCaptures       = "../../graphquery/testdata/estate-eks-small-links"
	updateEstateRulesEnv = "RESOURCE_UPDATE_ESTATE_RULES"
	// estateRulesFile is the rules the host derives from the declarations of the estate. The hub's proof reads it, so that it joins keys by the rules the host really derives and by no copy of them.
	estateRulesFile = "rules.json"
	// keyBearingTypes is how many types the one plugin that records its lists declares keys on: the 29 of its holders, the four of the proof of the Ingress, and the record that only refers.
	keyBearingTypes = 34
)

// estateCatalogs are the catalogs of the plugins of the capture, by plugin, in the form the host is given them.
func estateCatalogs(t *testing.T) map[string]resourcev2.Catalog {
	t.Helper()
	read := func(name string, into any) {
		raw, err := os.ReadFile(filepath.Join(estateCaptures, name))
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, into), name)
	}
	var manifest struct {
		Plugins map[string]struct{ Declarations, Form string } `json:"plugins"`
	}
	read("manifest.json", &manifest)
	require.NotEmpty(t, manifest.Plugins)
	catalogs := make(map[string]resourcev2.Catalog, len(manifest.Plugins))
	for plugin, declared := range manifest.Plugins {
		switch declared.Form {
		case "catalog":
			var captured struct {
				KeyKinds       []link.KindSpec           `json:"keyKinds"`
				ConnectionKeys []link.ConnectionKey      `json:"connectionKeys"`
				Types          []resourcev2.ResourceType `json:"types"`
			}
			read(declared.Declarations, &captured)
			catalogs[plugin] = resourcev2.Catalog{
				Provider: plugin, Revision: "captured", Types: captured.Types, KeyKinds: captured.KeyKinds, ConnectionKeys: captured.ConnectionKeys,
			}
		case "table":
			var table struct {
				Types map[string][]link.KeyField `json:"types"`
			}
			read(declared.Declarations, &table)
			catalog := resourcev2.Catalog{Provider: plugin, Revision: "captured"}
			for _, typ := range slices.Sorted(maps.Keys(table.Types)) {
				catalog.Types = append(catalog.Types, resourcev2.ResourceType{Type: typ, Keys: table.Types[typ]})
			}
			catalogs[plugin] = catalog
		default:
			require.Failf(t, "unknown form", "%s declares its keys in the form %q", plugin, declared.Form)
		}
	}
	return catalogs
}

// The planner is given the plugin's own descriptors, and records every type that declares keys, from its lists, and none is left out for want of room.
func TestEstatePlannerRecordsEveryKeyBearingTypeOfThePluginThatListsItsTypes(t *testing.T) {
	var planned int
	for plugin, catalog := range estateCatalogs(t) {
		if !slices.ContainsFunc(catalog.Types, func(descriptor resourcev2.ResourceType) bool {
			return descriptor.History != nil && descriptor.History.RecordListings
		}) {
			continue
		}
		planned++
		plan := planIngest(catalog, nil, maxGraphIngestTypes)
		keys, contribution, err := ingestKeysOf(plugin, catalog, nil)
		require.NoError(t, err)
		plan.bearKeys(catalog, keys, contribution, maxGraphIngestTypes)

		assert.Len(t, plan.types, keyBearingTypes, "every type that declares keys is recorded")
		assert.LessOrEqual(t, len(plan.types)+len(plan.keyOnly), maxGraphIngestTypes)
		assert.Empty(t, plan.skipped, "none is left out for want of room, or for want of a list the host can name")
		assert.Empty(t, plan.keyOnly, "so none is followed for its keys alone")
		for _, typ := range plan.types {
			assert.True(t, typ.polled, "%s has no source of updates, and is recorded from its lists", typ.typ)
			assert.True(t, typ.keys.declared(), "%s carries the keys it declares", typ.typ)
		}
	}
	require.Equal(t, 1, planned, "one plugin of the capture records its lists")
}

// The rules that the hub joins the estate by are the ones the host derives from both plugins' declarations: a reference rule for each kind and relationship that a type refers to, a holders rule for each exclusive kind
// that two types or a connection hold, and the pair rule. The file is the golden of them: a change of any declaration that changes a rule is seen as a change of this file.
func TestEstateRulesAreWhatTheHostDerivesFromTheDeclarationsOfBothPlugins(t *testing.T) {
	var contributions []keyContribution
	for plugin, catalog := range estateCatalogs(t) {
		_, contribution, err := ingestKeysOf(plugin, catalog, nil)
		require.NoError(t, err)
		contributions = append(contributions, contribution)
	}
	rules, left := keyRulesOf(contributions)
	require.Zero(t, left, "every rule fits among the rules in force")

	made, err := json.MarshalIndent(rules, "", "  ")
	require.NoError(t, err)
	made = append(made, '\n')
	path := filepath.Join(estateCaptures, estateRulesFile)
	if os.Getenv(updateEstateRulesEnv) != "" {
		require.NoError(t, os.WriteFile(path, made, 0o644))
	}
	committed, err := os.ReadFile(path)
	require.NoError(t, err, "run the test with %s=1 to write the file", updateEstateRulesEnv)
	// A Windows checkout ends the golden's lines with CRLF.
	require.Equal(t, strings.ReplaceAll(string(committed), "\r\n", "\n"), string(made), "the rules derived from the declarations of the estate are not the golden; rewrite it with %s=1", updateEstateRulesEnv)

	var golden []graphhistory.KeyLinkRule
	require.NoError(t, json.Unmarshal(committed, &golden))
	assert.Equal(t, rules, golden, "the golden holds every member of every rule")
}
