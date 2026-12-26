package mcprelay

import (
	"strings"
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
		if view.PluginID == "widgets" && view.OwnerID == "" && view.ConnectionID != "" {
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

// Lifting an inherited None lifts the None alone: what the global policy and the rest of the earlier rule take away stays,
// and the connection follows the default from then on.
func TestLiftingAnInheritedNoneLeavesEverythingElseInherited(t *testing.T) {
	var global Scope
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	one := Scope{PluginID: "widgets", ConnectionID: "one"}
	r, store := newClaiming(t, nil, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, global, actions.PresetAll))
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, global, "widgets_remove", ToolOverride{Enabled: new(false)}))
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
	r.claim(t, "one<alpha")
	person := &askedBroker{answer: true}
	setBroker(r.relay, person.broker())

	require.NoError(t, r.service.LiftInheritedNone(r.settingsCtx, "widgets", "one"))

	open, _, _ := strings.Cut(person.questions()[0].Message, "\n\n")
	require.Contains(t, open, "Agents may then use the tools of the default preset on this connection, also when it changes.")
	require.False(t, r.enabled(t, one, "widgets_remove"), "a tool that is off globally stays off")
	require.True(t, r.enabled(t, one, "widgets_inspect"))
	row := store.saved(t)["one"]
	require.Empty(t, row.Preset, "no preset name is written")
	require.Equal(t, []string{"alpha"}, row.NoneAnswered)
	require.False(t, r.view(t, "one").InheritedNone)

	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, global, actions.PresetNone))
	require.False(t, r.enabled(t, one, "widgets_inspect"), "a later stricter global preset holds here too")
}

// The answer is over one None: a None set on the earlier id after it stopped being None counts again.
func TestALaterNoneOfAnAnsweredIDCounts(t *testing.T) {
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	r, _ := newClaiming(t, nil, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
	r.claim(t, "one<alpha")
	require.NoError(t, r.service.LiftInheritedNone(r.settingsCtx, "widgets", "one"))
	require.ErrorContains(t, r.service.LiftInheritedNone(r.settingsCtx, "widgets", "one"), "inherits no preset None")

	r.claim(t, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetReadOnly))
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
	r.claim(t, "one<alpha")

	require.Equal(t, actions.PresetNone, r.view(t, "one").EffectivePreset)
}

// The app's mark on a connection can outlive the None it was written for. A lift then answers no None that is not there, so
// the next one of the earlier id counts. Where the plugin claims the id again before the lift, the app writes the None
// under it once more, and the person's next choice of None there is still a new one.
func TestANoneChosenOnTheEarlierIDAfterALiftCounts(t *testing.T) {
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	for name, atLift := range map[string][]string{"the earlier id no longer none": {"alpha", "one"}, "none written under it again": {"one<alpha"}} {
		t.Run(name, func(t *testing.T) {
			r, _ := newClaiming(t, nil, "alpha")
			require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
			r.claim(t, "one<alpha")
			r.claim(t, "alpha")
			require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetReadOnly))
			r.claim(t, atLift...)
			require.NoError(t, r.service.LiftInheritedNone(r.settingsCtx, "widgets", "one"))

			r.claim(t, "alpha")
			require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
			r.claim(t, "one<alpha")

			require.Equal(t, actions.PresetNone, r.view(t, "one").EffectivePreset)
		})
	}
}

// A lift ends the None of the connection's own row too: what answered that one answers no later None of it.
func TestALiftEndsTheAnswersGivenToTheLiftedRow(t *testing.T) {
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	one := Scope{PluginID: "widgets", ConnectionID: "one"}
	r, _ := newClaiming(t, nil, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
	r.claim(t, "one<alpha")
	r.claim(t, "two<one")
	require.NoError(t, r.service.LiftInheritedNone(r.settingsCtx, "widgets", "two"))
	r.claim(t, "one<alpha")
	require.NoError(t, r.service.LiftInheritedNone(r.settingsCtx, "widgets", "one"))

	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, one, actions.PresetNone))
	r.claim(t, "two<one")

	require.Equal(t, actions.PresetNone, r.view(t, "two").EffectivePreset)
}

// A lent connection has the tools of its owner, not the plugin's own: one that is on is some tool.
func TestALentConnectionWithAToolOnHasSomeTool(t *testing.T) {
	r, _ := newClaiming(t, nil, "alpha")
	cfg := r.relay.cfg.clone()
	lent := Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "alpha"}
	require.NoError(t, cfg.SetConnectionAccess(lent, actions.AccessAllowed))
	require.NoError(t, cfg.ApplyPreset(lent, actions.PresetNone))
	tool := ToolInfo{MCPName: "gadgets_borrow", PluginID: "gadgets", Scope: ScopeConnection, ConnectionOwner: "widgets", Status: StatusOK}
	require.False(t, cfg.anyTool(lent, []ToolInfo{tool}))

	require.NoError(t, cfg.SetToolOverride(lent, "gadgets_borrow", ToolOverride{Enabled: new(true)}))

	require.True(t, cfg.anyTool(lent, []ToolInfo{tool}))
}

// enabled says whether a tool of the plugin is on for the connection of scope.
func (r renaming) enabled(t *testing.T, scope Scope, name string) bool {
	t.Helper()
	views, err := r.service.toolViews(scope)
	require.NoError(t, err)
	for _, view := range views {
		if view.MCPName == name {
			return view.Enabled
		}
	}
	require.Fail(t, "no tool", name)
	return false
}

// The page is told what a preset None really leaves, whose it is, and whether agents are off.
func TestThePolicyViewSaysWhatThePageCannotWorkOut(t *testing.T) {
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	one := Scope{PluginID: "widgets", ConnectionID: "one"}
	r, _ := newClaiming(t, nil, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
	r.claim(t, "one<alpha")

	view := r.view(t, "one")
	require.True(t, view.InheritedNone)
	require.False(t, view.AnyTool)
	require.False(t, view.ServerOff)
	require.False(t, view.PluginOff)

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
