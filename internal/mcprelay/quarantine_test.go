package mcprelay

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// switchableRefusals is what the application says of its refused ids, changed by the test: the ids, and whether it could read them at all.
type switchableRefusals struct {
	ids        atomic.Pointer[[]string]
	unreadable atomic.Bool
}

func (s *switchableRefusals) refused() ([]string, error) {
	if s.unreadable.Load() {
		return nil, errors.New("the list of refused ids cannot be read")
	}
	if ids := s.ids.Load(); ids != nil {
		return *ids, nil
	}
	return nil, nil
}

func (s *switchableRefusals) refuse(ids ...string) { s.ids.Store(&ids) }

// setBroker puts the person that answers the relay's settings questions in place.
func setBroker(relay *Relay, broker *actions.Broker) {
	relay.mu.Lock()
	defer relay.mu.Unlock()
	relay.broker = broker
}

// Removing quarantined grants changes the person's agent policy, so it is admitted as every policy change that asks is: from the person's own native window, and only once the person says yes there. A plugin
// page is in that window too, so the question is what stops it. A caller that is no such window is refused before anyone is asked, and nothing is removed.
func TestClearQuarantineIsAdmittedFromThePersonsWindowAndAskedThere(t *testing.T) {
	store := savedGrantsOfAnIDThatOnceOwnedAName(t)
	h := newHarnessWith(t, func(o *Options) {
		o.Store = store
		o.Connections = collisionHub()
		o.RefusedPluginIDs = func() ([]string, error) { return []string{"a_b"}, nil }
	})
	h.relay.toolsChanged()
	quarantined := h.service.configView().Quarantined
	require.Len(t, quarantined, 2)
	_, scope, err := h.service.Windows.AdmitCaller(h.settingsCtx)
	require.NoError(t, err)

	callers := []struct {
		name string
		ctx  context.Context
	}{
		{"no caller", t.Context()},
		{"a scope that has no window", scope.Context(t.Context())},
		{"a window that is not the caller's", invocation.WithNativeWindowID(h.settingsCtx, 2)},
		{"a browser page", invocation.WithPage(h.settingsCtx, "browser-document")},
		{"an automation", automationRelay()},
	}
	for _, caller := range callers {
		person := &askedBroker{answer: true}
		setBroker(h.relay, person.broker())
		require.ErrorIs(t, h.service.ClearQuarantine(caller.ctx), errSettingsWindow, caller.name)
		require.Equal(t, quarantined, h.service.configView().Quarantined, "%s: nothing is removed", caller.name)
		require.Empty(t, person.questions(), "%s: the person is asked of nothing", caller.name)
	}

	declined := &askedBroker{answer: false}
	setBroker(h.relay, declined.broker())
	require.Error(t, h.service.ClearQuarantine(h.settingsCtx), "the person said no in the window")
	require.Equal(t, quarantined, h.service.configView().Quarantined)
	asked := declined.questions()
	require.Len(t, asked, 1)
	require.Equal(t, settingsConfirmationPrefix+"clear-quarantine", asked[0].MCPName)
	require.Equal(t, map[string]string{"saved tool choices": "2"}, detailsOf(t, asked[0]))

	agreed := &askedBroker{answer: true}
	setBroker(h.relay, agreed.broker())
	require.NoError(t, h.service.ClearQuarantine(h.settingsCtx))
	require.Empty(t, h.service.configView().Quarantined)
	require.Len(t, agreed.questions(), 1)
}

// An approval that was asked before the quarantine cannot bring back what the quarantine took out of use. The quarantine changes the policy, so it moves the revision: the question asked of the revision before
// is withdrawn, and a yes to it changes nothing. The agents' list changes with the new revision.
func TestAnApprovalAskedBeforeTheQuarantineCannotRestoreAQuarantinedGrant(t *testing.T) {
	store := savedGrantsOfAnIDThatOnceOwnedAName(t)
	refusals := &switchableRefusals{}
	h := newHarnessWith(t, func(o *Options) {
		o.Store = store
		o.Connections = collisionHub()
		o.RefusedPluginIDs = refusals.refused
	})
	h.relay.toolsChanged()
	session := h.connect(t, nil)
	require.Contains(t, toolNames(t, session), "a_b_list_connections", "no id is refused yet")
	person := newRelayApprover()
	setBroker(h.relay, actions.NewBroker(person))
	revision := configRevisionOf(h.relay)

	result := make(chan error, 1)
	go func() { result <- h.service.ApplyPreset(h.settingsCtx, Scope{}, actions.PresetAll) }()
	<-person.asked
	refusals.refuse("a_b")
	h.relay.toolsChanged()
	person.answer <- true

	require.ErrorIs(t, <-result, errSettingsStale)
	require.Greater(t, configRevisionOf(h.relay), revision, "the quarantine is a new revision of the policy")
	require.NotContains(t, toolNames(t, session), "a_b_list_connections")
	var saved Config
	_, err := store.LoadMCPRelayConfig(&saved)
	require.NoError(t, err)
	require.Len(t, saved.Quarantine, 2, "the quarantine is what is saved")
	require.Equal(t, "Mine", saved.Global.Preset, "the preset that was asked about is not applied")
	require.Equal(t, []string{"alpha_ping"}, saved.UserPresets["Mine"].Tools)
	require.Len(t, h.service.configView().Quarantined, 2)
}

// Without a durable settings store the quarantine is made in memory only. Nobody is told that an id is settled, so the application keeps it: a restart with the store finds the id again and quarantines the
// grants the store holds.
func TestAQuarantineThatIsNotInADurableStoreIsNeverSettled(t *testing.T) {
	var settled atomic.Int32
	h := newHarnessWith(t, func(o *Options) {
		o.Store = nil
		o.Connections = collisionHub()
		o.RefusedPluginIDs = func() ([]string, error) { return []string{"a_b"}, nil }
		o.QuarantineSettled = func([]string) { settled.Add(1) }
	})
	h.relay.toolsChanged()
	h.relay.toolsChanged()

	require.Zero(t, settled.Load())
}

// When the application cannot read its list of refused ids, the relay cannot tell which saved grants a refused id could have owned. It applies no grant that has no owner, settles nothing, and the settings page
// is told why. A grant with an owner still applies. Once the list can be read, the grants without an owner apply again.
func TestAnUnreadableListOfRefusedIDsHoldsEveryGrantWithoutAnOwner(t *testing.T) {
	store := savedGrantsOfAnIDThatOnceOwnedAName(t)
	refusals := &switchableRefusals{}
	refusals.unreadable.Store(true)
	var settled atomic.Int32
	h := newHarnessWith(t, func(o *Options) {
		o.Store = store
		o.Connections = collisionHub()
		o.RefusedPluginIDs = refusals.refused
		o.QuarantineSettled = func([]string) { settled.Add(1) }
	})
	h.relay.toolsChanged()
	session := h.connect(t, nil)

	names := toolNames(t, session)
	require.NotContains(t, names, "a_b_list_connections")
	require.NotContains(t, names, "alpha_ping", "no grant without an owner applies")
	require.True(t, h.service.configView().RefusedIDsUnknown)
	require.Zero(t, settled.Load())

	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_ping", ToolOverride{Enabled: new(true)}))
	require.Contains(t, toolNames(t, session), "alpha_ping", "a grant with an owner applies")

	refusals.unreadable.Store(false)
	h.relay.toolsChanged()
	require.Contains(t, toolNames(t, session), "a_b_list_connections", "the list is read again and refuses nothing")
	require.False(t, h.service.configView().RefusedIDsUnknown)
}

// A grant without an owner that is not applied (here: the refused ids are unknown) is no grant at all. Saving the same allow again stamps it with the tool's owner, which makes it apply: that is a new grant, and
// the person is asked for it as for any other. A no leaves it as it was: without an owner and not applied.
func TestResavingAnAllowThatIsNotAppliedIsANewGrantThatIsAsked(t *testing.T) {
	store := savedGrantsOfAnIDThatOnceOwnedAName(t)
	refusals := &switchableRefusals{}
	refusals.unreadable.Store(true)
	h := newHarnessWith(t, func(o *Options) {
		o.Store = store
		o.Connections = collisionHub()
		o.RefusedPluginIDs = refusals.refused
	})
	h.relay.toolsChanged()
	session := h.connect(t, nil)
	require.NotContains(t, toolNames(t, session), "alpha_ping")
	ownerOf := func() string {
		h.relay.mu.Lock()
		defer h.relay.mu.Unlock()
		return h.relay.cfg.Global.ToolOverrides["alpha_ping"].Owner
	}
	require.Empty(t, ownerOf())

	person := &askedBroker{answer: false}
	setBroker(h.relay, person.broker())
	require.Error(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_ping", ToolOverride{Enabled: new(true)}))

	asked := person.questions()
	require.Len(t, asked, 1, "the person is asked")
	require.Equal(t, settingsConfirmationPrefix+"tool-override", asked[0].MCPName)
	require.Empty(t, ownerOf(), "a no stamps nothing")
	require.NotContains(t, toolNames(t, session), "alpha_ping")
}

// savedGrantsOfAnIDThatOnceOwnedAName is a saved document written by a release that allowed underscores in a plugin id: a global override and a saved preset that name the tool
// a_b_list_connections, which that release gave to the plugin a_b (the conflict pass refused a plugin a's own tool b_list_connections in its favour).
func savedGrantsOfAnIDThatOnceOwnedAName(t *testing.T) *memoryStore {
	t.Helper()
	cfg := DefaultConfig("test-token")
	cfg.Global.Preset = "Mine"
	cfg.Global.ToolOverrides["a_b_list_connections"] = ToolOverride{Enabled: new(true), Confirm: new(false)}
	cfg.Global.ToolOverrides["alpha_ping"] = ToolOverride{Enabled: new(true)}
	cfg.UserPresets["Mine"] = UserPreset{Tools: []string{"a_b_list_connections", "alpha_ping"}}
	store := &memoryStore{}
	require.NoError(t, store.SaveMCPRelayConfig(cfg, cfg))
	return store
}

// collisionHub is a host whose plugin a has the action b_list_connections, which plugin a_b's list_connections would take the name of, and whose plugin alpha has ping.
func collisionHub() *hubFake {
	return &hubFake{
		declared: map[string][]sdkaction.Descriptor{
			"a":     {pluginDescriptor("b_list_connections", sdkaction.ScopePlugin)},
			"alpha": {pluginDescriptor("ping", sdkaction.ScopePlugin)},
		},
		fakeConnections: &fakeConnections{connections: map[string][]sdktypes.Connection{"kubernetes": {{ID: "prod", Name: "Production"}, {ID: "test", Name: "Test cluster"}}}},
		reply:           fixtureReply,
	}
}

// Once plugin a_b is refused for its id, plugin a's tool b_list_connections is the one tool of that name. What a person saved for a_b's tool is not applied to it: it is kept, inactive, and listed as
// saved for a plugin that can no longer be loaded, until the person reviews it. A grant of a tool that no refused plugin could have owned is untouched.
func TestSavedGrantsOfARefusedPluginDoNotTransferToAnotherPluginsTool(t *testing.T) {
	store := savedGrantsOfAnIDThatOnceOwnedAName(t)
	h := newHarnessWith(t, func(o *Options) {
		o.Store = store
		o.Connections = collisionHub()
		o.RefusedPluginIDs = func() ([]string, error) { return []string{"a_b"}, nil }
	})
	h.relay.toolsChanged()
	session := h.connect(t, nil)

	names := toolNames(t, session)
	require.Contains(t, names, "alpha_ping", "a grant that no refused plugin could have owned still applies")
	require.NotContains(t, names, "a_b_list_connections", "what was saved for a_b's tool is not applied to plugin a's")

	view := h.service.configView()
	require.ElementsMatch(t, []QuarantinedGrantView{
		{Kind: GrantOverride, Tool: "a_b_list_connections", Preset: "", Sentence: quarantineSentence},
		{Kind: GrantPresetTool, Tool: "a_b_list_connections", Preset: "Mine", Sentence: quarantineSentence},
	}, view.Quarantined)

	var saved Config
	found, err := store.LoadMCPRelayConfig(&saved)
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, saved.Quarantine, 2, "the grants are kept in the file")
	require.NotContains(t, saved.Global.ToolOverrides, "a_b_list_connections")
	require.Equal(t, []string{"alpha_ping"}, saved.UserPresets["Mine"].Tools)
	require.Contains(t, saved.Global.ToolOverrides, "alpha_ping")
}

func readTool(plugin, name string) ToolInfo {
	// A grouped resource tool is the host's own read: the read-only preset enables it.
	return ToolInfo{MCPName: plugin + "_" + name, PluginID: plugin, Name: name, Scope: ScopePlugin, ReadOnly: true, Status: StatusOK, Group: "read"}
}

// The quarantine only ever narrows. Refusing plugin a_resource must not drop the person's denial of a_resource_read, which the read-only preset would then enable for plugin a's tool resource_read.
// A required confirmation stays too. What goes into quarantine is what allowed: an allow, a skipped confirmation, a preset's membership.
func TestQuarantineKeepsDenialsAndRequiredConfirmationsInForce(t *testing.T) {
	cfg := DefaultConfig("tok")
	denied := readTool("a", "resource_read")
	asked := readTool("a", "resource_list")
	cfg.Global.ToolOverrides[denied.MCPName] = ToolOverride{Enabled: new(false), Confirm: new(false)}
	cfg.Global.ToolOverrides[asked.MCPName] = ToolOverride{Confirm: new(true)}
	require.True(t, cfg.GlobalEnabled(readTool("a", "other")), "the read-only preset enables a read tool")
	require.True(t, cfg.quarantine([]string{"a_resource"}))
	cfg.refused = []string{"a_resource"}

	require.False(t, cfg.GlobalEnabled(denied), "the denial of a_resource_read is still in force")
	require.True(t, cfg.GlobalEnabled(asked))
	require.True(t, cfg.Confirm("a", "", asked), "a required confirmation is still in force")
	require.Equal(t, new(false), cfg.Global.ToolOverrides[denied.MCPName].Enabled)
	require.Nil(t, cfg.Global.ToolOverrides[denied.MCPName].Confirm, "the skipped confirmation is what went into quarantine")
	require.ElementsMatch(t, []QuarantinedGrant{{Kind: GrantOverride, Tool: denied.MCPName, Override: ToolOverride{Confirm: new(false)}}}, cfg.Quarantine)
}

// Evaluation honours the owners that were recorded: a grant saved for plugin x applies to a tool of x and to no other tool of the name. A denial applies whoever owns the tool. A grant with no owner that a refused id
// could have owned applies to nothing, even before the quarantine has moved it.
func TestAGrantAppliesOnlyToTheToolOfItsOwner(t *testing.T) {
	tool := readTool("a", "b_list")
	cfg := DefaultConfig("tok")
	require.NoError(t, cfg.ApplyPreset(Scope{}, actions.PresetNone))

	cfg.Global.ToolOverrides[tool.MCPName] = ToolOverride{Enabled: new(true), Confirm: new(false), Owner: "a_b"}
	require.False(t, cfg.GlobalEnabled(tool), "an allow recorded for another owner grants nothing by name")
	risky := tool
	risky.Destructive = true
	require.True(t, cfg.Confirm("a", "", risky), "nor does its skipped confirmation")
	cfg.Global.ToolOverrides[tool.MCPName] = ToolOverride{Enabled: new(true), Confirm: new(false), Owner: "a"}
	require.True(t, cfg.GlobalEnabled(tool))
	require.False(t, cfg.Confirm("a", "", risky))

	cfg.Global.ToolOverrides[tool.MCPName] = ToolOverride{Enabled: new(false), Owner: "a_b"}
	require.NoError(t, cfg.ApplyPreset(Scope{}, actions.PresetAll))
	cfg.Global.ToolOverrides[tool.MCPName] = ToolOverride{Enabled: new(false), Owner: "a_b"}
	require.False(t, cfg.GlobalEnabled(tool), "a denial applies whoever owns the tool")

	delete(cfg.Global.ToolOverrides, tool.MCPName)
	cfg.UserPresets["Mine"] = UserPreset{Tools: []string{tool.MCPName}, Owners: map[string]string{tool.MCPName: "a_b"}}
	cfg.Global.Preset = "Mine"
	require.False(t, cfg.GlobalEnabled(tool), "preset membership recorded for another owner enables nothing")
	cfg.UserPresets["Mine"] = UserPreset{Tools: []string{tool.MCPName}, Owners: map[string]string{tool.MCPName: "a"}}
	require.True(t, cfg.GlobalEnabled(tool))

	cfg.UserPresets["Mine"] = UserPreset{Tools: []string{tool.MCPName}}
	require.True(t, cfg.GlobalEnabled(tool), "a legacy grant keeps applying by name while no refused id could have owned the name")
	cfg.refused = []string{"a_b"}
	require.False(t, cfg.GlobalEnabled(tool), "and stops applying when one could have")
}

// The person can remove what is quarantined. Remove deletes the quarantined grants and nothing that is in force: the denial of a tool of the same refused id stays.
func TestClearQuarantineRemovesOnlyTheQuarantinedGrants(t *testing.T) {
	store := savedGrantsOfAnIDThatOnceOwnedAName(t)
	var cfg Config
	_, err := store.LoadMCPRelayConfig(&cfg)
	require.NoError(t, err)
	cfg.Global.ToolOverrides["a_b_wipe"] = ToolOverride{Enabled: new(false), Confirm: new(false)}
	require.NoError(t, store.SaveMCPRelayConfig(cfg, cfg))
	h := newHarnessWith(t, func(o *Options) {
		o.Store = store
		o.Connections = collisionHub()
		o.RefusedPluginIDs = func() ([]string, error) { return []string{"a_b"}, nil }
	})
	h.relay.toolsChanged()
	require.Len(t, h.service.configView().Quarantined, 3, "two grants of a_b_list_connections and the skipped confirmation of a_b_wipe")

	require.NoError(t, h.service.ClearQuarantine(h.settingsCtx))

	require.Empty(t, h.service.configView().Quarantined)
	var saved Config
	_, err = store.LoadMCPRelayConfig(&saved)
	require.NoError(t, err)
	require.Empty(t, saved.Quarantine)
	require.Equal(t, new(false), saved.Global.ToolOverrides["a_b_wipe"].Enabled, "a denial is not a quarantined grant: it stays")
	require.NotContains(t, saved.Global.ToolOverrides, "a_b_list_connections")
}

// failingStore is a store whose saves can be made to fail.
type failingStore struct {
	*memoryStore
	fail atomic.Bool
}

func (s *failingStore) SaveMCPRelayConfig(cfg, earlier any) error {
	if s.fail.Load() {
		return errors.New("disk full")
	}
	return s.memoryStore.SaveMCPRelayConfig(cfg, earlier)
}

// The application may forget a refused id only once the quarantine is in the saved document. While a save fails the grants stay out of use in memory and on every later pass, the saved document still holds
// them, and nobody is told the id is settled; when a save works the document holds the quarantine and the id is settled.
func TestAFailedSaveOfTheQuarantineIsNotSettledUntilItIsSaved(t *testing.T) {
	store := &failingStore{memoryStore: savedGrantsOfAnIDThatOnceOwnedAName(t)}
	var refused atomic.Pointer[[]string]
	var settled atomic.Int32
	h := newHarnessWith(t, func(o *Options) {
		o.Store = store
		o.Connections = collisionHub()
		o.RefusedPluginIDs = func() ([]string, error) {
			if ids := refused.Load(); ids != nil {
				return *ids, nil
			}
			return nil, nil
		}
		o.QuarantineSettled = func([]string) { settled.Add(1) }
	})
	h.relay.toolsChanged()
	session := h.connect(t, nil)
	require.Contains(t, toolNames(t, session), "a_b_list_connections", "no id is refused yet")
	saved := func() Config {
		var cfg Config
		_, err := store.LoadMCPRelayConfig(&cfg)
		require.NoError(t, err)
		return cfg
	}

	store.fail.Store(true)
	ids := []string{"a_b"}
	refused.Store(&ids)
	h.relay.toolsChanged()
	require.NotContains(t, toolNames(t, session), "a_b_list_connections", "in effect in memory")
	require.Contains(t, saved().Global.ToolOverrides, "a_b_list_connections", "the saved document still holds the grant")
	require.Zero(t, settled.Load(), "and nobody is told it is settled")
	h.relay.toolsChanged()
	require.Zero(t, settled.Load(), "not by a second pass either")

	store.fail.Store(false)
	h.relay.toolsChanged()
	require.Len(t, saved().Quarantine, 2)
	require.NotContains(t, saved().Global.ToolOverrides, "a_b_list_connections")
	require.Positive(t, settled.Load())
}

// With no refused plugin the same saved document applies as it always did: the quarantine acts on the refusal and on nothing else.
func TestSavedGrantsApplyWhenNoPluginIsRefused(t *testing.T) {
	store := savedGrantsOfAnIDThatOnceOwnedAName(t)
	h := newHarnessWith(t, func(o *Options) {
		o.Store = store
		o.Connections = collisionHub()
	})
	h.relay.toolsChanged()
	session := h.connect(t, nil)

	require.Contains(t, toolNames(t, session), "a_b_list_connections")
	require.Empty(t, h.service.configView().Quarantined)
}

// A grant that the person saves now for a tool is stamped with the plugin that owns it, and is never quarantined: a name has one owner now, so a refused id cannot reclaim it.
func TestAGrantSavedNowIsStampedWithItsOwnerAndStaysActive(t *testing.T) {
	h := newHarnessWith(t, func(o *Options) {
		o.Connections = collisionHub()
		o.RefusedPluginIDs = func() ([]string, error) { return []string{"a_b"}, nil }
	})
	h.relay.toolsChanged()
	config := func() Config {
		h.relay.mu.Lock()
		defer h.relay.mu.Unlock()
		return h.relay.cfg.clone()
	}
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "a_b_list_connections", ToolOverride{Enabled: new(true), Confirm: new(true)}))
	h.relay.toolsChanged()
	require.Equal(t, "a", config().Global.ToolOverrides["a_b_list_connections"].Owner)
	require.NoError(t, h.service.SaveUserPreset(h.settingsCtx, "Mine now"))
	h.relay.toolsChanged()
	cfg := config()
	owners := cfg.UserPresets["Mine now"].Owners
	require.Equal(t, "a", owners["a_b_list_connections"])
	require.Equal(t, "alpha", owners["alpha_ping"])
	require.Equal(t, "kubernetes", owners["kubernetes_resource_read"])
	require.Len(t, owners, len(cfg.UserPresets["Mine now"].Tools), "every tool of the preset has an owner")
	require.Empty(t, cfg.Quarantine)
	require.Contains(t, toolNames(t, h.connect(t, nil)), "a_b_list_connections")
}

// The question of an override says in the open which tool, and what of it the override takes away from the person's say.
func TestTheOverrideQuestionSaysTheToolAndWhatChanges(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_ping", ToolOverride{Enabled: new(false), Confirm: new(true)}))
	person := &askedBroker{answer: false}
	setBroker(h.relay, person.broker())

	require.Error(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_ping", ToolOverride{Enabled: new(true), Confirm: new(false)}))

	open, _, _ := strings.Cut(person.questions()[0].Message, "\n\n")
	// And which connections it reaches, which is not the same for each half: a connection keeps its confirmation only by its own confirmation choice for the tool.
	require.Equal(t, "alpha_ping everywhere: asks → does not ask.\nalpha_ping everywhere: disabled → enabled.", open)
}

// A connection with only a preset of its own stops asking when the confirmation is waived for every connection, so the question must not say that it is left out.
func TestTheOverrideQuestionCountsAConnectionThatHasOnlyAPreset(t *testing.T) {
	h := newHarness(t)
	const tool = "kubernetes_delete_resource"
	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{PluginID: "kubernetes", ConnectionID: "prod"}, actions.PresetAll))
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, tool, ToolOverride{Enabled: new(false), Confirm: new(true)}))
	person := &askedBroker{answer: false}
	setBroker(h.relay, person.broker())

	require.Error(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, tool, ToolOverride{Enabled: new(true), Confirm: new(false)}))

	open, _, _ := strings.Cut(person.questions()[0].Message, "\n\n")
	require.Equal(t, tool+" on every connection without its own confirmation choice for this tool: asks → does not ask.\n"+
		tool+" on every connection without its own preset or choice for this tool: disabled → enabled.", open)
}
