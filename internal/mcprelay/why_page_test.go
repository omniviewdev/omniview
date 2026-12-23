package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// configChanges counts the changes of the policy that the relay has told the windows of.
func configChanges(t *testing.T, relay *Relay) int {
	t.Helper()
	notifier, ok := relay.notifier.(*recordingNotifier)
	require.True(t, ok)
	notifier.mu.Lock()
	defer notifier.mu.Unlock()
	count := 0
	for _, event := range notifier.events {
		if event.Name == EventConfigChanged {
			count++
		}
	}
	return count
}

// The host lists a connection before the policy has read it. Under the view of before it inherits every saved row, so the
// list does not speak of it until the view holds it.
func TestTheListLeavesOutAConnectionThatThePolicyHasNotRead(t *testing.T) {
	r, _ := newClaiming(t, nil, "alpha")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	settle(r.relay)
	r.hub.connections["widgets"] = []sdktypes.Connection{{ID: "alpha", Name: "a"}, {ID: "beta", Name: "b"}}

	views, err := r.service.ListConnectionPolicies(r.settingsCtx)
	require.NoError(t, err)
	var listed []string
	for _, view := range views {
		if view.PluginID == "widgets" && view.OwnerID == "" {
			listed = append(listed, view.ConnectionID)
		}
	}
	require.Equal(t, []string{"alpha"}, listed)

	rediscover(r.relay)
	require.True(t, r.view(t, "beta").EffectiveAccess)
}

// A window reads the list again when the policy has read other connections, also when no answer changed.
func TestANewViewOfTheConnectionsIsToldEvenWhenNoAnswerChanged(t *testing.T) {
	r, _ := newClaiming(t, nil, "alpha")
	before := configChanges(t, r.relay)
	r.list(t, "alpha", "beta")
	require.Greater(t, configChanges(t, r.relay), before)

	before = configChanges(t, r.relay)
	rediscover(r.relay)
	require.Equal(t, before, configChanges(t, r.relay), "the same connections are no news")
}

// The page is told what a preset None really leaves, whose it is, what would replace it, and whether agents are off.
func TestThePolicyViewSaysWhatThePageCannotWorkOut(t *testing.T) {
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	one := Scope{PluginID: "widgets", ConnectionID: "one"}
	r, _ := newClaiming(t, nil, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
	r.claim(t, "one<alpha")

	view := r.view(t, "one")
	require.True(t, view.InheritedNone)
	require.False(t, view.AnyTool)
	require.Equal(t, actions.PresetReadOnly, view.DefaultPreset)
	require.False(t, view.ServerOff)
	require.False(t, view.PluginOff)

	// The default is named where the empty preset would leave the inherited None in place.
	require.Error(t, r.service.ApplyPreset(r.settingsCtx, one, ""))
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, one, view.DefaultPreset))
	view = r.view(t, "one")
	require.True(t, view.AnyTool)
	require.Empty(t, view.NoneFrom)

	// A None that the person chose on a connection with no earlier rule is theirs alone.
	r, _ = newClaiming(t, nil, "alpha")
	r.claim(t, "one<alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, one, actions.PresetNone))
	require.False(t, r.view(t, "one").InheritedNone, "the person's own None is not a rule's")
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, one, "widgets_remove", ToolOverride{Enabled: new(true)}))
	require.True(t, r.view(t, "one").AnyTool)

	require.NoError(t, r.service.SetPluginEnabled(r.settingsCtx, "widgets", false))
	require.True(t, r.view(t, "one").PluginOff)
	require.NoError(t, r.service.SetEnabled(r.settingsCtx, false))
	require.True(t, r.view(t, "one").ServerOff)
}
