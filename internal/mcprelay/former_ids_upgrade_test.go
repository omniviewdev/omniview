package mcprelay

import (
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
)

// earlierDocument is a document that the earlier release could hold, made from seed: one connection, "alpha", with any access,
// preset and overrides of tools, under any global preset and default.
func earlierDocument(seed uint64, tools []ToolInfo) (Config, *rand.Rand) {
	rng := rand.New(rand.NewPCG(seed, 36))
	pick := func(values ...string) string { return values[rng.IntN(len(values))] }
	flag := func() *bool { return []*bool{nil, new(true), new(false)}[rng.IntN(3)] }
	presets := []string{"", actions.PresetAll, actions.PresetReadOnly, actions.PresetNone, "mine"}

	saved := DefaultConfig("token")
	saved.BlockConnectionsByDefault = rng.IntN(2) == 0
	saved.Global.Preset = pick(presets[1:]...)
	mine := UserPreset{}
	row := ConnectionPolicy{
		Access: pick(actions.AccessInherit, actions.AccessAllowed, actions.AccessBlocked),
		Policy: Policy{Preset: pick(presets...), ToolOverrides: map[string]ToolOverride{}},
	}
	for _, tool := range tools {
		if rng.IntN(2) == 0 {
			mine.Tools = append(mine.Tools, tool.MCPName)
		}
		if override := (ToolOverride{Enabled: flag(), Confirm: flag()}); !override.empty() {
			row.ToolOverrides[tool.MCPName] = override
		}
	}
	saved.UserPresets["mine"] = mine
	saved.Connections["widgets"] = map[string]ConnectionPolicy{"alpha": row}
	return saved, rng
}

// asEarlier is document as the earlier release reads it: a connection's own row and nothing else.
func asEarlier(document Config) Config {
	out := document.clone()
	out.ids = listedAs(map[string][]string{"widgets": {"alpha"}})
	out.Connections["widgets"] = map[string]ConnectionPolicy{"alpha": document.Connections["widgets"]["alpha"]}
	return out
}

// asUpdated is document after a read that lists "alpha" as "one", with what the read writes.
func asUpdated(document Config) Config { return asListed(document, "one<alpha") }

// asListed is document after a read that lists specs (identitiesOf), with what the read writes.
func asListed(document Config, specs ...string) Config {
	out := document.clone()
	out.ids = viewOf(map[string][]resource.ConnectionIdentity{"widgets": identitiesOf(specs...)})
	out.putRows(out.closedRows())
	return out
}

// requireNoWider fails when now answers an agent more of connection id than before answers of beforeID.
func requireNoWider(t *testing.T, tools []ToolInfo, now Config, id string, before Config, beforeID string, step ...any) {
	t.Helper()
	if now.ConnectionAccess("widgets", id) {
		require.True(t, before.ConnectionAccess("widgets", beforeID), "reach: %v", step)
	}
	for _, tool := range tools {
		if now.ConnectionEnabled("widgets", id, tool) {
			require.True(t, before.ConnectionEnabled("widgets", beforeID, tool), "%s: %v", tool.MCPName, step)
			require.True(t, now.Confirm("widgets", id, tool) || !before.Confirm("widgets", beforeID, tool),
				"confirm %s: %v", tool.MCPName, step)
		}
	}
}

// Documents of the earlier release, made from fixed seeds: whatever a person saved for a connection, neither the update that
// lists it under a new id nor going back after a choice made on the new id answers an agent more than that release answered.
func TestNoAnswerWidensAcrossTheUpdateOrTheWayBack(t *testing.T) {
	tools := resourceGroupTools("widgets", "Widgets")
	own := Scope{PluginID: "widgets", ConnectionID: "one"}
	for seed := range uint64(300) {
		saved, rng := earlierDocument(seed, tools)
		before := asEarlier(saved)
		updated := asUpdated(saved)
		requireNoWider(t, tools, updated, "one", before, "alpha", "the update, seed", seed)
		requireNoWider(t, tools, asEarlier(updated), "alpha", before, "alpha", "the way back, seed", seed)

		choice := rng.IntN(3)
		chosen := updated.clone()
		switch choice {
		case 0:
			require.NoError(t, chosen.SetConnectionAccess(own, actions.AccessBlocked))
		case 1:
			require.NoError(t, chosen.ApplyPreset(own, actions.PresetNone))
		default:
			require.NoError(t, chosen.SetConnectionAccess(own, actions.AccessAllowed))
		}
		back := asEarlier(asUpdated(chosen))
		requireNoWider(t, tools, back, "alpha", before, "alpha", "back after a choice, seed", seed)
		// What was closed on the new id is closed for the earlier release too.
		if choice == 0 {
			require.False(t, back.ConnectionAccess("widgets", "alpha"), "seed %d: blocked", seed)
		}
		if choice == 1 {
			for _, tool := range tools {
				require.False(t, back.ConnectionEnabled("widgets", "alpha", tool), "seed %d: none, %s", seed, tool.MCPName)
			}
		}

		// Back on the old id the person blocks it anew, whatever was chosen since. It stays blocked under the new one, also
		// when the connection drops out and returns, and when an override keeps it with no claim.
		anew := asListed(chosen, "alpha")
		alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
		require.NoError(t, anew.SetConnectionAccess(alpha, actions.AccessAllowed))
		require.NoError(t, anew.SetConnectionAccess(alpha, actions.AccessBlocked))
		listed := asUpdated(anew)
		require.False(t, listed.ConnectionAccess("widgets", "one"), "seed %d: blocked anew", seed)
		for _, after := range []Config{asListed(listed, "two"), asListed(listed, "+one", "two")} {
			require.False(t, after.ConnectionAccess("widgets", "one"), "seed %d: blocked with no claim", seed)
		}
	}
}
