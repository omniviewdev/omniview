package mcprelay

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
)

func saveByThisBuild(t *testing.T, path string, cfg Config) {
	t.Helper()
	store, err := settingsstore.Open(path)
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	require.NoError(t, (&Relay{store: store}).save(cfg))
}

func TestABlockOfABorrowedConnectionMadeInVersion036Holds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	cfg := DefaultConfig("token")
	allowed := ConnectionPolicy{Access: actions.AccessAllowed}
	cfg.Connections["kubernetes"] = map[string]ConnectionPolicy{"prod": allowed, "staging": {Access: actions.AccessBlocked}}
	cfg.BorrowedConnections["helm"] = map[string]map[string]ConnectionPolicy{"kubernetes": {"prod": allowed, "staging": allowed}}
	saveByThisBuild(t, path, cfg)

	onVersion036(t, path, func(d *documentOf036) {
		d.Connections["helm"] = map[string]ConnectionPolicy{"prod": {Access: actions.AccessBlocked}, "staging": d.Connections["helm"]["staging"]}
	})
	back := loadedByThisBuild(t, path)
	require.False(t, back.BorrowAllowed("helm", "kubernetes", "prod"), "the loan that v0.36.0 showed as the borrower's row")
	require.Equal(t, actions.AccessAllowed, back.BorrowedConnections["helm"]["kubernetes"]["staging"].Access,
		"the owner's block, which this build folded into the borrower's row, stays on the owner's")
}

func TestReadOnlyChosenInVersion036OverAPresetOfYourOwnLeavesNoWriteTool(t *testing.T) {
	tools := resourceGroupTools("kubernetes", "Kubernetes")
	var every []string
	for _, tool := range tools {
		every = append(every, tool.MCPName)
	}
	cases := map[string]struct {
		saved func(*Config)
		made  func(*documentOf036)
	}{
		"globally": {
			func(c *Config) { c.Global.Preset = "Mine" },
			func(d *documentOf036) { d.Global.Preset = actions.PresetReadOnly },
		},
		"on a connection": {
			func(c *Config) {
				c.Connections["kubernetes"] = map[string]ConnectionPolicy{"prod": {Preset: "Mine"}}
			},
			func(d *documentOf036) {
				d.Connections["kubernetes"] = map[string]ConnectionPolicy{"prod": {Policy: Policy{Preset: actions.PresetReadOnly}}}
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.db")
			cfg := DefaultConfig("token")
			cfg.UserPresets["Mine"] = UserPreset{Tools: every}
			tc.saved(&cfg)
			saveByThisBuild(t, path, cfg)
			onVersion036(t, path, tc.made)
			back := loadedByThisBuild(t, path)
			for _, tool := range tools {
				require.Equal(t, tool.ReadOnly, back.ConnectionEnabled("kubernetes", "prod", tool), tool.MCPName)
			}
		})
	}
}

func TestADocumentOfVersion036ThatCannotBeReadTurnsTheServerOff(t *testing.T) {
	for name, damaged := range map[string]string{
		"not JSON":               `{"enabled":`,
		"an empty connection id": `{"enabled":true,"port":9590,"token":"t","global":{"preset":"all"},"connections":{"kubernetes":{"":{"access":"blocked"}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.db")
			cfg := DefaultConfig("token")
			cfg.Enabled = true
			cfg.Connections["kubernetes"] = map[string]ConnectionPolicy{"prod": {Access: actions.AccessBlocked}}
			saveByThisBuild(t, path, cfg)
			db, err := bolt.Open(path, 0o600, nil)
			require.NoError(t, err)
			require.NoError(t, db.Update(func(tx *bolt.Tx) error { return tx.Bucket([]byte("mcp")).Put([]byte("relay"), []byte(damaged)) }))
			require.NoError(t, db.Close())

			back := loadedByThisBuild(t, path)
			require.False(t, back.Enabled)
			require.Equal(t, "token", back.Token)
			require.Equal(t, actions.AccessBlocked, back.Connections["kubernetes"]["prod"].Access, "this build's policy is kept")
			require.True(t, toldOfTheEarlierBuild(back))
			require.False(t, toldOfTheEarlierBuild(loadedByThisBuild(t, path)), "it was replaced")
		})
	}
}

// unknownRead is a tool that "read-only" gives and that this build does not know by its name, as one that v0.36.0 names
// otherwise.
func unknownRead(plugin string) ToolInfo {
	var tool ToolInfo
	tool.MCPName, tool.PluginID = plugin+"_resource_0f9a2c", plugin
	tool.Name, tool.Scope, tool.ReadOnly, tool.Host = tool.MCPName, ScopePlugin, true, true
	return tool
}

func TestAToolTurnedOffInVersion036UnderTheDefaultsStaysOff(t *testing.T) {
	for name, tool := range map[string]ToolInfo{
		"the list of connections":         listConnectionsInfo("kubernetes", "Kubernetes"),
		"a name this build does not know": unknownRead("kubernetes"),
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.db")
			cfg := DefaultConfig("token")
			saveByThisBuild(t, path, cfg)
			require.True(t, cfg.GlobalEnabled(tool), "read-only gives it")
			onVersion036(t, path, func(d *documentOf036) {
				d.Global.ToolOverrides = map[string]ToolOverride{tool.MCPName: {Enabled: new(false)}}
			})
			back := loadedByThisBuild(t, path)
			require.False(t, back.GlobalEnabled(tool))
		})
	}
}

// earlierPairs makes documents as v0.36.0 can hold them.
type earlierPairs struct{ random *rand.Rand }

func (p earlierPairs) of(from ...string) string { return from[p.random.IntN(len(from))] }
func (p earlierPairs) flag() *bool              { return []*bool{nil, nil, new(true), new(false)}[p.random.IntN(4)] }

func (p earlierPairs) preset(inherit bool) string {
	if inherit && p.random.IntN(2) == 0 {
		return ""
	}
	return p.of(actions.PresetAll, actions.PresetReadOnly, actions.PresetNone, "Reads", "Mixed")
}

func (p earlierPairs) overrides(tools []ToolInfo) map[string]ToolOverride {
	out := map[string]ToolOverride{}
	for _, tool := range tools {
		if override := (ToolOverride{Enabled: p.flag(), Confirm: p.flag()}); p.random.IntN(3) == 0 && !override.empty() {
			out[tool.MCPName] = override
		}
	}
	return out
}

func (p earlierPairs) row(tools []ToolInfo) ConnectionPolicy {
	var row ConnectionPolicy
	row.Access = p.of(actions.AccessInherit, actions.AccessAllowed, actions.AccessAllowed, actions.AccessBlocked)
	row.Preset, row.ToolOverrides = p.preset(true), p.overrides(tools)
	return row
}

func (p earlierPairs) userPreset(tools []ToolInfo) UserPreset {
	var preset UserPreset
	for _, tool := range tools {
		if p.random.IntN(2) == 0 {
			preset.Tools = append(preset.Tools, tool.MCPName)
		}
	}
	return preset
}

func (p earlierPairs) document(tools []ToolInfo) documentOf036 {
	out := documentOf036{Enabled: true, Port: DefaultPort, Token: "token", BlockConnectionsByDefault: p.random.IntN(3) == 0}
	out.Global = Policy{Preset: p.preset(false), ToolOverrides: p.overrides(tools)}
	out.PluginEnabled = map[string]bool{}
	if p.random.IntN(8) == 0 {
		out.PluginEnabled["widgets"] = false
	}
	out.UserPresets = map[string]UserPreset{"Reads": p.userPreset(tools), "Mixed": p.userPreset(tools)}
	rows := map[string]ConnectionPolicy{}
	for _, id := range []string{"one", "two", "old", "new"} {
		if p.random.IntN(3) != 0 {
			rows[id] = p.row(tools)
		}
	}
	out.Connections = map[string]map[string]ConnectionPolicy{"widgets": rows}
	return out
}

// turnedOff is document after a person turned one tool off, globally or on a connection, and changed nothing else.
func (p earlierPairs) turnedOff(document documentOf036, tools []ToolInfo) documentOf036 {
	name := tools[p.random.IntN(len(tools))].MCPName
	if p.random.IntN(2) == 0 {
		if document.Global.ToolOverrides == nil {
			document.Global.ToolOverrides = map[string]ToolOverride{}
		}
		document.Global.ToolOverrides[name] = ToolOverride{Enabled: new(false)}
		return document
	}
	id := p.of("one", "two", "old", "new")
	row := document.Connections["widgets"][id]
	if row.ToolOverrides == nil {
		row.ToolOverrides = map[string]ToolOverride{}
	}
	row.ToolOverrides[name] = ToolOverride{Enabled: new(false)}
	if document.Connections["widgets"] == nil {
		document.Connections["widgets"] = map[string]ConnectionPolicy{}
	}
	document.Connections["widgets"][id] = row
	return document
}

// changed is document after a person changed a few things in it.
func (p earlierPairs) changed(document documentOf036, tools []ToolInfo) documentOf036 {
	other := p.document(tools)
	for range 1 + p.random.IntN(3) {
		id := p.of("one", "two", "old", "new")
		switch p.random.IntN(8) {
		case 6:
			if document.Connections["lender"] == nil {
				document.Connections["lender"] = map[string]ConnectionPolicy{}
			}
			document.Connections["lender"][id] = p.row(tools)
		case 0:
			document.Global.Preset = other.Global.Preset
		case 1:
			document.Global.ToolOverrides = other.Global.ToolOverrides
		case 2:
			document.BlockConnectionsByDefault = other.BlockConnectionsByDefault
		case 3:
			document.UserPresets[p.of("Reads", "Mixed")] = p.userPreset(tools)
		case 4:
			row := document.Connections["widgets"][id]
			row.Access = p.of(actions.AccessInherit, actions.AccessAllowed, actions.AccessBlocked)
			document.Connections["widgets"][id] = row
		case 5:
			row := document.Connections["widgets"][id]
			row.Preset = p.preset(true)
			document.Connections["widgets"][id] = row
		default:
			row := document.Connections["widgets"][id]
			row.ToolOverrides = p.overrides(tools)
			document.Connections["widgets"][id] = row
		}
	}
	return document
}

// configOf is document as v0.36.0 reads it, with the relay's own rules: every id is listed under its own name, so that a
// connection has its own row and nothing of another's.
func configOf(document documentOf036) Config {
	cfg := DefaultConfig(document.Token)
	cfg.BlockConnectionsByDefault = document.BlockConnectionsByDefault
	cfg.Global, cfg.PluginEnabled = document.Global, document.PluginEnabled
	cfg.UserPresets, cfg.Connections = document.UserPresets, document.Connections
	cfg.normalize()
	cfg.ids = listedAs(map[string][]string{"widgets": {"one", "two", "old", "new"}, "lender": {"one", "two", "old", "new"}})
	return cfg
}

// decisions is what a policy lets an agent do: whether it reaches each connection, and whether each tool runs there, at all and
// without a confirmation. A connection that "widgets" borrows from "lender" is asked about as a loan, or, for v0.36.0, as
// the borrower's row of the id.
func decisions(c *Config, tools []ToolInfo, loans bool) map[string]bool {
	out := map[string]bool{}
	tell := func(what string, enabled, confirm bool) {
		out[what], out[what+" unasked"] = enabled, enabled && !confirm
	}
	for _, tool := range tools {
		if tool.Scope != ScopeConnection {
			tell(tool.MCPName, c.GlobalEnabled(tool), c.Confirm(tool.PluginID, "", tool))
			continue
		}
		for _, id := range []string{"one", "two", "old", "new"} {
			tell(tool.MCPName+" on "+id, c.ConnectionEnabled("widgets", id, tool), c.Confirm("widgets", id, tool))
			lent := tool
			if loans {
				lent.ConnectionOwner = "lender"
			}
			tell(tool.MCPName+" borrowed on "+id, c.ConnectionEnabled("widgets", id, lent), c.Confirm("widgets", id, lent))
		}
	}
	for _, id := range []string{"one", "two", "old", "new"} {
		out["reach "+id] = c.ConnectionAccess("widgets", id)
		out["reach lender "+id] = c.ConnectionAccess("lender", id)
		if loans {
			out["reach borrowed "+id] = c.BorrowAllowed("widgets", "lender", id)
		} else {
			out["reach borrowed "+id] = c.ConnectionAccess("widgets", id)
		}
	}
	return out
}

// policyHere is a policy of this build: a document with loans, and at times a row of the lender.
func (p earlierPairs) policyHere(tools []ToolInfo) Config {
	here := configOf(p.document(tools))
	here.ids = nil
	for _, id := range []string{"one", "two", "new"} {
		if p.random.IntN(3) != 0 {
			if here.BorrowedConnections["widgets"] == nil {
				here.BorrowedConnections["widgets"] = map[string]map[string]ConnectionPolicy{"lender": {}}
			}
			here.BorrowedConnections["widgets"]["lender"][id] = p.row(tools)
		}
	}
	if p.random.IntN(2) == 0 {
		here.Connections["lender"] = map[string]ConnectionPolicy{p.of("one", "two"): p.row(tools)}
	}
	return here
}

// readByThisBuild is document as this build decodes the one v0.36.0 saved.
func readByThisBuild(t *testing.T, document any) Config {
	t.Helper()
	data, err := json.Marshal(document)
	require.NoError(t, err)
	cfg := configBase()
	require.NoError(t, json.Unmarshal(data, &cfg))
	cfg.normalize()
	return cfg
}

// Whatever a person changed in v0.36.0, what this build allows after the return it allowed before, and v0.36.0 did not take
// it away: it is allowed there, or was not in what that build had been given.
func TestNothingTakenAwayInVersion036IsAllowedAfterTheReturn(t *testing.T) {
	custom := func(name, scope string) ToolInfo {
		var tool ToolInfo
		tool.MCPName, tool.Name, tool.PluginID, tool.Scope = name, name, "widgets", scope
		return tool
	}
	named := append(resourceGroupTools("widgets", "Widgets"), custom("widgets_wipe", ScopeConnection), custom("widgets_sync", ScopePlugin),
		listConnectionsInfo("widgets", "Widgets"), unknownRead("widgets"))
	// widgets_later is in no preset and has no choice of its own, as a tool that is listed only later.
	tools := append(slices.Clone(named), custom("widgets_later", ScopeConnection))
	listed := viewOf(map[string][]resource.ConnectionIdentity{"widgets": identitiesOf("one<old", "two")})

	for seed := range uint64(5000) {
		p := earlierPairs{random: rand.New(rand.NewPCG(seed, 36))}
		here := p.policyHere(named)
		view := here.earlierView()
		written := readByThisBuild(t, view)
		var given, there documentOf036
		for _, document := range []*documentOf036{&given, &there} {
			data, err := json.Marshal(view)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(data, document))
		}
		switch p.random.IntN(3) {
		case 0:
			there = p.document(named)
		case 1:
			there = p.changed(there, named)
		default:
			there = p.turnedOff(there, named)
		}
		earlier := readByThisBuild(t, there)

		back := here.clone()
		back.takeRestrictions(&earlier, &written)
		require.NoError(t, back.Validate(), "seed %d", seed)

		here.ids, back.ids = listed, listed
		given036, there036 := configOf(given), configOf(there)
		before, after := decisions(&here, tools, true), decisions(&back, tools, true)
		was, is := decisions(&given036, tools, false), decisions(&there036, tools, false)
		for _, what := range slices.Sorted(maps.Keys(after)) {
			if !after[what] {
				continue
			}
			require.True(t, before[what], "seed %d: %s was not allowed before the switch\n%s", seed, what, describe(here, given, there, back))
			require.True(t, is[what] || !was[what], "seed %d: %s was taken away in v0.36.0\n%s", seed, what, describe(here, given, there, back))
		}
	}
}

func describe(here Config, given, there documentOf036, back Config) string {
	var out []string
	for name, document := range map[string]any{"here": here, "given": given, "there": there, "back": back} {
		data, err := json.Marshal(document)
		out = append(out, fmt.Sprintf("%s %s %v", name, strings.ReplaceAll(string(data), "widgets_", ""), err))
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}
