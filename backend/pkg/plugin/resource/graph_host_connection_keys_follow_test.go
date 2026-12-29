package resource

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// What the host environment records of a connection follows the list that the host holds of its plugin's connections, and a plugin does not list only when it says so: a person's save, import,
// reset or removal of a profile, a load that fails, and a connection that is retired change the list too. The writers are told each time, so that a node does not keep the keys of a target that the
// connection no longer points at, nor a connection that is gone, until something else lists the plugin again.

// listedNorth is a rig whose plugin lists one connection that holds the keys of a server, and whose node is recorded.
func listedNorth(t *testing.T) *hostRig {
	t.Helper()
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north")
	rig.connections("acme", acmeConnection("north", serverKeys(northOrigin, northAuthority)...))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()
	require.Len(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindHTTPOrigin, northOrigin)}), 1, "the node of the connection holds its keys")
	require.Equal(t, []string{pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()))
	return rig
}

func TestConnectionWriterFollowsAChangeOfTheListThatThePluginDidNotMakeByListing(t *testing.T) {
	generationOf := func(rig *hostRig) *pluginState {
		rig.ctrl.pluginsMu.RLock()
		defer rig.ctrl.pluginsMu.RUnlock()
		return rig.ctrl.plugins["acme"]
	}
	for name, test := range map[string]struct {
		change func(rig *hostRig)
		// events is how many frames the change makes the writers queue, and closed whether the node of the connection ends.
		events int
		closed bool
	}{
		"a profile that is published without the keys the connection had": {
			change: func(rig *hostRig) {
				require.NoError(t, rig.ctrl.publishProfileConnections(context.Background(), "acme", generationOf(rig), nil, []types.Connection{acmeConnection("north")}))
			},
			events: 1, closed: false,
		},
		"a profile that is published without the connection": {
			change: func(rig *hostRig) {
				require.NoError(t, rig.ctrl.publishProfileConnections(context.Background(), "acme", generationOf(rig), nil, []types.Connection{}))
			},
			events: 2, closed: true,
		},
		"a load that failed and emptied the list": {
			change: func(rig *hostRig) { rig.ctrl.settleFailedList("acme", generationOf(rig), false, nil, nil) },
			events: 2, closed: true,
		},
		"a connection that is retired": {
			change: func(rig *hostRig) { rig.ctrl.removeRetiredConnection("acme", "north") },
			events: 2, closed: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := listedNorth(t)

			test.change(rig)
			rig.waitEvents(t, test.events)
			rig.settle()

			assert.Empty(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindHTTPOrigin, northOrigin)}), "the node holds no key of the server it was listed with")
			assert.Empty(t, ruleNames(rig.ingest.ruleSet.rules()), "and the connection adds nothing to the rules")
			if test.closed {
				assert.Equal(t, []string{"acme/north"}, rig.closed(t), "a connection that is no longer listed is closed")
			} else {
				assert.Equal(t, []string{"acme/north"}, rig.nodes(t), "a connection that is listed is live")
			}
		})
	}
}

// overlayedProvider is a plugin whose native connection holds the keys of a server and that, as the SDK does for an override, keeps them while the override points at the target the native
// connection has, and drops them when it points at another.
func overlayedProvider(native types.Connection, applied func(resourcev2.ConnectionOverlay)) *mockProvider {
	provider := connectionOverlayTestProvider(native)
	var overlay resourcev2.ConnectionOverlay
	provider.ApplyConnectionOverlayFunc = func(_ context.Context, next resourcev2.ConnectionOverlay) error {
		overlay = next
		if applied != nil {
			applied(next)
		}
		return nil
	}
	provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		if slices.Contains(overlay.DisabledIDs, native.ID) {
			return nil, nil
		}
		connection := native
		for _, upsert := range overlay.Upserts {
			if upsert.ID == native.ID {
				keys := native.Keys
				connection = upsert
				if upsert.Data["endpoint"] == native.Data["endpoint"] {
					connection.Keys = keys
				}
			}
		}
		return []types.Connection{connection}, nil
	}
	return provider
}

// A person saves a profile that points a connection that is closed at another target: the plugin does not keep the keys of the target it had. Nothing lists the plugin, and the node must not go
// on holding the old target's keys, nor the plugin on adding to the rules what only they needed.
func TestConnectionWriterDropsTheKeysOfAClosedConnectionWhoseProfileIsSavedToAnotherTargetAndTheRulesTheyNeeded(t *testing.T) {
	rig := startKeysRig(t, "acme")
	north := types.Connection{ID: "north", Name: "North", Data: map[string]any{"endpoint": "old"}, Keys: serverKeys(northOrigin, northAuthority)}
	registerMockPlugin(rig.ctrl, "acme", overlayedProvider(north, nil))
	rig.settings.set(true, "acme/north")
	_, err := rig.ctrl.LoadConnections(testInvocationContext(), "acme")
	require.NoError(t, err)
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()
	require.Len(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindHTTPOrigin, northOrigin)}), 1)
	require.Equal(t, []string{pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()))

	same := types.Connection{ID: "north", Name: "North renamed", Data: map[string]any{"endpoint": "old"}}
	_, err = rig.ctrl.SaveConnectionProfile(testInvocationContext(), "acme", same, nil)
	require.NoError(t, err)
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Len(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindHTTPOrigin, northOrigin)}), 1, "an override that points at the same target keeps the keys of the connection")

	elsewhere := types.Connection{ID: "north", Name: "North renamed", Data: map[string]any{"endpoint": "new"}}
	_, err = rig.ctrl.SaveConnectionProfile(testInvocationContext(), "acme", elsewhere, nil)
	require.NoError(t, err)
	rig.waitEvents(t, 1)
	rig.settle()

	assert.Empty(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindHTTPOrigin, northOrigin)}), "an override that points at another target drops the keys, and the node drops them with it")
	assert.Empty(t, ruleNames(rig.ingest.ruleSet.rules()), "and the plugin adds nothing to the rules")
	assert.Equal(t, []string{"acme/north"}, rig.nodes(t), "the connection is still there")
}

// A person removes a connection, and the profile is gone and the list says so, but the credentials that the override held could not be removed: the call fails, and the connection is not in
// the list. The node of a connection that the host does not list is closed, and holds no key.
func TestConnectionWriterEndsTheNodeOfAConnectionWhoseRemovalWasPublishedAndWhoseCredentialCleanupFailed(t *testing.T) {
	rig := startKeysRig(t, "acme")
	north := types.Connection{ID: "north", Name: "North", Data: map[string]any{"endpoint": "old"}, Keys: serverKeys(northOrigin, northAuthority)}
	var blocked string
	provider := overlayedProvider(north, func(next resourcev2.ConnectionOverlay) {
		// The removal is applied to the plugin, and then the host would remove the private file of the override: it is made a directory that is not empty, which cannot be removed.
		if len(next.DisabledIDs) > 0 && blocked != "" {
			assert.NoError(t, os.Remove(blocked))
			assert.NoError(t, os.Mkdir(blocked, 0o700))
			assert.NoError(t, os.WriteFile(filepath.Join(blocked, "kept"), []byte("kept"), 0o600))
		}
	})
	registerMockPlugin(rig.ctrl, "acme", provider)
	rig.settings.set(true, "acme/north")
	secret := "a-token-that-is-not-one"
	override := types.Connection{ID: "north", Name: "North", Data: map[string]any{"endpoint": "old"}}
	_, err := rig.ctrl.SaveConnectionProfile(testInvocationContext(), "acme", override, &ConnectionProfileCredentials{Token: &secret})
	require.NoError(t, err)
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()
	require.Len(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindHTTPOrigin, northOrigin)}), 1, "the override keeps the keys of the connection, and the node holds them")
	root, err := rig.ctrl.pluginStoreFn("acme")
	require.NoError(t, err)
	stored, err := readDesiredConnections(root)
	require.NoError(t, err)
	require.NotEmpty(t, stored.Profiles[0].CredentialsRef)
	blocked = root.ResolvePath(profileCredentialPrefix + stored.Profiles[0].CredentialsRef)

	err = rig.ctrl.RemoveConnection(testInvocationContext(), "acme", "north")
	require.Error(t, err, "the credentials of the override could not be removed")
	rig.waitEvents(t, 2)
	rig.settle()

	assert.Empty(t, rig.ctrl.getConnections("acme"), "the removal was published")
	assert.Empty(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindHTTPOrigin, northOrigin)}), "so the node holds no key of a connection that is gone")
	assert.Equal(t, []string{"acme/north"}, rig.closed(t), "and is closed")
	assert.Empty(t, ruleNames(rig.ingest.ruleSet.rules()))
}

// The configured keys of the connections add to the rules while the person records them, and what the switches say is read when the connections decide again, before any of them does: a
// connection that decides sends every contribution there is, so a contribution that the switches no longer ask for must not be among them. While the history is off nothing is recorded, nothing
// is told to the history, and when it comes back what is recorded is what the switches and the plugin's list say now.
func TestKeyRulesFollowTheSwitchesWhileTheHistoryIsOffAndAreMadeAgainBeforeAnyConnectionDecidesWhenItComesBack(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north", "acme/south")
	rig.connections("acme", acmeConnection("north", serverKeys(northOrigin, northAuthority)...), acmeConnection("south", configuredKey(link.KindAWSAccount, acmeAccount)))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 2)
	rig.settle()
	require.Equal(t, []string{"same aws.account", pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()))
	require.Len(t, rig.sink.ruleCalls(), 1)

	rig.settings.set(false)
	rig.ingest.SettingsChanged()
	for _, stopped := range rig.waitEvents(t, 2) {
		assert.Equal(t, "reset", stopped.kind, "turning the history off ends what the host records of itself")
	}
	assert.Empty(t, ruleNames(rig.ingest.ruleSet.rules()), "nothing is recorded, so no connection asks for a rule: this is read when the switch is turned, though the writers list nothing")
	assert.Len(t, rig.sink.ruleCalls(), 1, "and the history that is off is not told")

	// While it is off the plugin stops listing the connection that held an account, and the person records the one that is left.
	rig.connections("acme", acmeConnection("north", serverKeys(northOrigin, northAuthority)...))
	rig.ctrl.emitConnectionSync("acme")
	assert.Empty(t, ruleNames(rig.ingest.ruleSet.rules()))

	rig.settings.set(true, "acme/north")
	rig.ingest.SettingsChanged()
	assert.Equal(t, []string{pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()),
		"when the history comes back the rules are made again before any connection decides: what the plugin lists now, and no more")
	rig.waitEvents(t, 3)
	rig.settle()
	calls := rig.sink.ruleCalls()
	require.Len(t, calls, 2, "the history is given one set after it was off, and it is the one the switches and the list ask for")
	assert.Equal(t, []string{pairRuleName}, ruleNames(calls[1]))
}
