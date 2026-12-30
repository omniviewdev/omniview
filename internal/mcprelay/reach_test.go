package mcprelay

import (
	"context"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

func reachAlpha() Scope { return Scope{PluginID: "widgets", ConnectionID: "alpha"} }
func reachLent() Scope {
	return Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "alpha"}
}

// newReach is a policy with no choice for a single tool, and a person who answers yes to what they are asked.
func newReach(t *testing.T) (renaming, *documentStore, *askedBroker) {
	t.Helper()
	r, store := newClaiming(t, nil, "alpha", "beta")
	for _, name := range []string{"widgets_inspect", "gadgets_borrow"} {
		require.NoError(t, r.service.SetToolOverride(r.settingsCtx, Scope{}, name, ToolOverride{}))
	}
	rediscover(r.relay)
	person := &askedBroker{answer: true}
	setBroker(r.relay, person.broker())
	return r, store, person
}

func (r renaming) reach(t *testing.T, scope Scope, reach Reach) {
	t.Helper()
	require.NoError(t, r.service.SetAgentReach(r.settingsCtx, scope, reach))
}

func TestAReachIsOneChangeWithOneQuestionThatSaysWhatOpens(t *testing.T) {
	r, store, person := newReach(t)
	require.Equal(t, ReachRead, r.view(t, "alpha").Reach)
	require.False(t, r.enabled(t, reachAlpha(), "widgets_remove"))

	r.reach(t, reachAlpha(), ReachNever)
	require.Equal(t, ReachNever, r.view(t, "alpha").Reach)
	require.Empty(t, person.questions(), "closing asks nobody")

	saves := store.saves.Load()
	r.reach(t, reachAlpha(), ReachChange)
	asked := person.questions()
	require.Len(t, asked, 1)
	require.Equal(t, "Agents may change Widgets alpha", asked[0].Title)
	require.Contains(t, asked[0].Message, "Widgets alpha: Never → Change.")
	require.Equal(t, "alpha", asked[0].ConnectionID)
	require.Equal(t, saves+1, store.saves.Load(), "one change")
	require.Equal(t, ReachChange, r.view(t, "alpha").Reach)
	require.True(t, r.enabled(t, reachAlpha(), "widgets_remove"))
	require.Equal(t, ReachRead, r.view(t, "beta").Reach, "another connection keeps its own")

	r.reach(t, reachAlpha(), ReachRead)
	require.Len(t, person.questions(), 1, "closing asks nobody")
	require.False(t, r.enabled(t, reachAlpha(), "widgets_remove"))
	require.Equal(t, ReachRead, r.view(t, "alpha").Reach)
}

func TestARefusedOrUnsavedReachLeavesWhatWas(t *testing.T) {
	r, store, person := newReach(t)
	r.reach(t, reachAlpha(), ReachNever)
	before := relaySettingsConfig(r.relay)

	person.mu.Lock()
	person.answer = false
	person.mu.Unlock()
	require.Error(t, r.service.SetAgentReach(r.settingsCtx, reachAlpha(), ReachChange))
	require.Equal(t, before.Connections, relaySettingsConfig(r.relay).Connections)

	person.mu.Lock()
	person.answer = true
	person.mu.Unlock()
	store.failing.Store(true)
	require.Error(t, r.service.SetAgentReach(r.settingsCtx, reachAlpha(), ReachChange))
	require.Equal(t, before.Connections, relaySettingsConfig(r.relay).Connections)
	require.Equal(t, ReachNever, r.view(t, "alpha").Reach)
}

// What the person takes from agents is taken also where the disk refuses it, and they are told that a restart would undo it.
func TestAReachThatClosesIsInForceAlsoWhenItCannotBeSaved(t *testing.T) {
	r, store, _ := newReach(t)
	r.reach(t, reachAlpha(), ReachChange)
	store.failing.Store(true)
	require.ErrorIs(t, r.service.SetAgentReach(r.settingsCtx, reachAlpha(), ReachRead), errNotSaved)
	require.Equal(t, ReachRead, r.view(t, "alpha").Reach)
}

func TestAReachIsChosenInThePersonsWindowAlone(t *testing.T) {
	r, _, person := newReach(t)
	_, scope, err := r.service.Windows.AdmitCaller(r.settingsCtx)
	require.NoError(t, err)
	for _, ctx := range []context.Context{t.Context(), scope.Context(t.Context()), invocation.WithNativeWindowID(r.settingsCtx, 2), invocation.WithPage(r.settingsCtx, "browser-document")} {
		for _, reach := range []Reach{ReachNever, ReachRead, ReachChange, ReachDefault} {
			require.ErrorIs(t, r.service.SetAgentReach(ctx, reachAlpha(), reach), errSettingsWindow)
			require.ErrorIs(t, r.service.SetAgentReach(ctx, Scope{}, reach), errSettingsWindow)
		}
	}
	require.Empty(t, person.questions())
}

// Two windows: what one closes while the other's question is open stays closed, whatever is answered there.
func TestAConnectionClosedDuringAQuestionStaysClosed(t *testing.T) {
	r, _, _ := newReach(t)
	started, revoked := blockSettingsApproval(r.relay)
	result := make(chan error, 1)
	go func() { result <- r.service.SetAgentReach(r.settingsCtx, reachAlpha(), ReachChange) }()
	awaitSettingsEvent(t, started)

	r.reach(t, reachAlpha(), ReachNever)

	require.ErrorIs(t, awaitSettingsEvent(t, result), errSettingsStale)
	awaitSettingsEvent(t, revoked)
	require.Equal(t, ReachNever, r.view(t, "alpha").Reach)
}

func TestTheSameReachAgainChangesNothing(t *testing.T) {
	r, store, person := newReach(t)
	r.reach(t, reachAlpha(), ReachChange)
	saves, asked := store.saves.Load(), len(person.questions())
	r.reach(t, reachAlpha(), ReachChange)
	require.Equal(t, saves, store.saves.Load())
	require.Len(t, person.questions(), asked)
}

func TestAToolThatIsLooserThanItsConnectionIsCounted(t *testing.T) {
	r, _, person := newReach(t)
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, reachAlpha(), "widgets_remove", ToolOverride{Enabled: new(true)}))
	view := r.view(t, "alpha")
	require.Equal(t, ReachRead, view.Reach)
	require.Equal(t, 1, view.ChangingTools)
	require.Zero(t, r.view(t, "beta").ChangingTools)

	reaches := map[string]ReachTool{}
	for _, tool := range view.Tools {
		reaches[tool.Name] = tool
	}
	require.Equal(t, ReachChange, reaches["widgets_remove"].Reach)
	require.True(t, reaches["widgets_remove"].Asks)
	require.Equal(t, ReachNever, reaches["widgets_inspect"].Reach)
	require.NotContains(t, reaches, "gadgets_borrow")

	// One that no plugin lists now counts too: it is on as soon as it is listed.
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, reachAlpha(), "widgets_later", ToolOverride{Enabled: new(true)}))
	require.Equal(t, 2, r.view(t, "alpha").ChangingTools)

	// One for every connection is seen on each of the plugin, and in the default. The rig has others on by default, which only their plugins say read.
	before := r.service.configView().DefaultChangingTools
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, Scope{}, "widgets_remove", ToolOverride{Enabled: new(true)}))
	require.Equal(t, 1, r.view(t, "beta").ChangingTools)
	config, err := r.service.GetConfig(r.settingsCtx)
	require.NoError(t, err)
	require.Equal(t, ReachRead, config.DefaultReach)
	require.Equal(t, before+1, config.DefaultChangingTools)

	// The question to open the connection again says so.
	asked := len(person.questions())
	require.NoError(t, r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "beta", actions.AccessBlocked))
	r.reach(t, Scope{PluginID: "widgets", ConnectionID: "beta"}, ReachDefault)
	last := person.questions()[asked]
	require.Equal(t, "Agents may change Widgets beta", last.Title)
	require.Contains(t, last.Message, "Never → Read, 1 tool changes.")
}

// Reading and changing take back what was turned on one by one, and turn on nothing that was turned off, for the connection or for all.
func TestAReachKeepsWhatWasTurnedOff(t *testing.T) {
	r, _, _ := newReach(t)
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, reachAlpha(), "widgets_remove", ToolOverride{Enabled: new(false), Confirm: new(true)}))
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, Scope{}, "widgets_inspect", ToolOverride{Enabled: new(false)}))
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, reachAlpha(), "widgets_later", ToolOverride{Enabled: new(true)}))

	r.reach(t, reachAlpha(), ReachChange)
	require.False(t, r.enabled(t, reachAlpha(), "widgets_remove"))
	require.False(t, r.enabled(t, reachAlpha(), "widgets_inspect"))
	require.True(t, r.enabled(t, reachAlpha(), "widgets_resource_write"))
	require.Equal(t, new(true), relaySettingsConfig(r.relay).Connections["widgets"]["alpha"].ToolOverrides["widgets_remove"].Confirm)

	r.reach(t, reachAlpha(), ReachRead)
	require.Zero(t, r.view(t, "alpha").ChangingTools)
}

func TestTheDefaultTakesTheOwnChoiceAway(t *testing.T) {
	r, _, person := newReach(t)
	r.reach(t, reachAlpha(), ReachChange)
	asked := len(person.questions())
	r.reach(t, reachAlpha(), ReachDefault)
	require.Len(t, person.questions(), asked, "from changing to a default that reads closes")
	view := r.view(t, "alpha")
	require.Equal(t, []string{"", ""}, []string{view.Access, view.Preset})

	r.reach(t, Scope{}, ReachNever)
	require.Equal(t, ReachNever, r.view(t, "alpha").Reach)
	require.Len(t, person.questions(), asked)

	r.reach(t, Scope{}, ReachRead)
	require.Equal(t, ReachRead, r.view(t, "alpha").Reach)
	require.Len(t, person.questions(), asked+1)
	require.Equal(t, "Agents may read connections by default", person.questions()[asked].Title)
	require.ErrorIs(t, r.service.SetAgentReach(r.settingsCtx, Scope{}, ReachChange), errDefaultReach)
	require.ErrorIs(t, r.service.SetAgentReach(r.settingsCtx, reachAlpha(), "all"), errNoReach)
}

func TestTheDefaultOfAnEarlierWiderPolicyIsToldAndCanBeClosed(t *testing.T) {
	r, _, person := newReach(t)
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{}, actions.PresetAll))
	asked := len(person.questions())
	require.Equal(t, ReachChange, r.service.configView().DefaultReach)
	require.Equal(t, ReachChange, r.view(t, "beta").Reach)
	r.reach(t, Scope{}, ReachRead)
	require.Len(t, person.questions(), asked)
	require.Equal(t, ReachRead, r.view(t, "beta").Reach)
}

func TestASavedRuleOfAnEarlierIDIsToldAndLiftedByAChoice(t *testing.T) {
	r, _, person := newReach(t)
	r.reach(t, reachAlpha(), ReachNever)
	r.claim(t, "one<alpha")
	one := Scope{PluginID: "widgets", ConnectionID: "one"}
	require.Equal(t, ReachNever, r.view(t, "one").Reach)
	require.ErrorIs(t, r.service.SetAgentReach(r.settingsCtx, one, ReachDefault), errDefaultKeepsBlock)
	require.Empty(t, person.questions())
	r.reach(t, one, ReachRead)
	require.Equal(t, ReachRead, r.view(t, "one").Reach)
	require.Len(t, person.questions(), 1)
}

func TestALentConnectionIsOpenedUnderItsOwner(t *testing.T) {
	r, _, person := newReach(t)
	r.reach(t, reachLent(), ReachChange)
	require.Contains(t, person.questions()[0].Title, "(lent by widgets)")
	cfg := relaySettingsConfig(r.relay)
	require.True(t, cfg.scopeAccess(reachLent()))
	require.Empty(t, cfg.Connections["gadgets"])
}

// What the page calls a connection's own choice is one: the default neither closes it nor opens it to more than its question says.
func TestAChoiceIsTheConnectionsOwnWhateverTheDefaultBecomes(t *testing.T) {
	r, _, person := newReach(t)
	r.reach(t, reachAlpha(), ReachChange)
	r.reach(t, Scope{}, ReachNever)
	require.Equal(t, ReachChange, r.view(t, "alpha").Reach)
	require.Equal(t, ReachNever, r.view(t, "beta").Reach)

	r.reach(t, reachAlpha(), ReachNever)
	asked := len(person.questions())
	r.reach(t, Scope{}, ReachRead)
	require.Equal(t, "Agents may read connections by default", person.questions()[asked].Title)
	require.Equal(t, ReachNever, r.view(t, "alpha").Reach)
	require.False(t, r.enabled(t, reachAlpha(), "widgets_remove"))
}

// A rule from before says what agents may do and not that they may: what would open to more than the question's word stays closed
// until the person opens the connection itself.
func TestTheDefaultOpensNothingToMoreThanItsQuestionSays(t *testing.T) {
	r, _, person := newReach(t)
	beta := Scope{PluginID: "widgets", ConnectionID: "beta"}
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, reachAlpha(), actions.PresetAll))
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, beta, "widgets_remove", ToolOverride{Enabled: new(true)}))
	r.reach(t, Scope{}, ReachNever)
	asked := len(person.questions())

	r.reach(t, Scope{}, ReachRead)

	last := person.questions()[asked]
	require.Equal(t, "Agents may read connections by default", last.Title)
	require.Contains(t, last.Message, "\n2 connections that may change stay at Never.")
	require.Equal(t, ReachNever, r.view(t, "alpha").Reach)
	require.Equal(t, ReachNever, r.view(t, "beta").Reach)
	require.False(t, r.enabled(t, beta, "widgets_remove"))

	r.reach(t, reachAlpha(), ReachChange)
	require.Equal(t, "Agents may change Widgets alpha", person.questions()[asked+1].Title)
	require.Equal(t, ReachChange, r.view(t, "alpha").Reach)
}

// A connection that is opened to reading does not open to changing through a plugin that borrows it.
func TestALoanStaysClosedWhereItsConnectionOpensToReading(t *testing.T) {
	r, _, _ := newReach(t)
	r.reach(t, reachLent(), ReachChange)
	r.reach(t, reachAlpha(), ReachNever)
	r.reach(t, reachAlpha(), ReachRead)
	cfg := relaySettingsConfig(r.relay)
	require.True(t, cfg.connectionAllowed(reachAlpha()))
	require.False(t, cfg.connectionAllowed(reachLent()))
}

func TestTheDefaultKeepsAToolThatWasTurnedOff(t *testing.T) {
	r, _, _ := newReach(t)
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, reachAlpha(), "widgets_resource_read", ToolOverride{Enabled: new(false)}))
	r.reach(t, reachAlpha(), ReachChange)
	r.reach(t, reachAlpha(), ReachDefault)
	require.False(t, r.enabled(t, reachAlpha(), "widgets_resource_read"))
	require.True(t, r.enabled(t, reachAlpha(), "widgets_resource_discover"))
}

func TestAReachIsOfAConnectionThatIsListed(t *testing.T) {
	r, _, person := newReach(t)
	r.reach(t, reachAlpha(), ReachNever)
	r.list(t, "beta")
	require.ErrorIs(t, r.service.SetAgentReach(r.settingsCtx, reachAlpha(), ReachRead), errNotListed)
	require.Empty(t, person.questions())
}

// reachRun is a policy that changes at random, as any earlier version could leave it.
type reachRun struct {
	random  *rand.Rand
	cfg     Config
	catalog []ToolInfo
	// scopes are the connections and loans that are listed.
	scopes []Scope
}

// tools are those that are on, by connection, each with whether it can change something.
func (r *reachRun) tools(cfg *Config) map[string]bool {
	out := map[string]bool{}
	for _, scope := range r.scopes {
		for i := range r.catalog {
			tool := r.catalog[i]
			on := cfg.offered(tool)
			if !scope.pluginWide() {
				on = cfg.ConnectionEnabled(scope.PluginID, scope.ConnectionID, tool)
			}
			if tool.onScope(scope) && on {
				out[scope.String()+"|"+tool.MCPName] = tool.canChange()
			}
		}
	}
	return out
}

func (r *reachRun) anyScope() Scope {
	all := append([]Scope{{}, {PluginID: "widgets", ConnectionID: "gone"}}, r.scopes...)
	return all[r.random.IntN(len(all))]
}

// disturb makes a change that the page does not offer.
func (r *reachRun) disturb(t *testing.T) {
	t.Helper()
	scope := r.anyScope()
	if scope.pluginWide() {
		scope = Scope{}
	}
	switch r.random.IntN(3) {
	case 0:
		presets := []string{actions.PresetNone, actions.PresetReadOnly, actions.PresetAll, "mine", ""}
		if scope.global() {
			presets = presets[:4]
		}
		require.NoError(t, r.cfg.ApplyPreset(scope, presets[r.random.IntN(len(presets))]))
	case 1:
		names := []string{"widgets_remove", "widgets_inspect", "widgets_resource_read", "widgets_resource_write", "gadgets_borrow", "widgets_later", "widgets_tidy"}
		enabled := r.random.IntN(2) == 0
		require.NoError(t, r.cfg.SetToolOverride(scope, names[r.random.IntN(len(names))], ToolOverride{Enabled: &enabled}))
	default:
		if !scope.global() {
			require.NoError(t, r.cfg.SetConnectionAccess(scope, []string{actions.AccessInherit, actions.AccessAllowed, actions.AccessBlocked}[r.random.IntN(3)]))
		}
	}
}

// choose makes a choice of the page, holds it to the rule, and answers how many tools it opened and whether it left something closed.
func (r *reachRun) choose(t *testing.T) (int, bool) {
	t.Helper()
	scope, reach := r.anyScope(), []Reach{ReachNever, ReachRead, ReachChange, ReachDefault}[r.random.IntN(4)]
	next := r.cfg.clone()
	asked, err := chooseReach(&r.cfg, &next, scope, reach, "NAME", "LABEL", r.catalog)
	if err != nil {
		return 0, false
	}
	at := scope.String() + " " + string(reach) + ", asked " + asked.Title
	opened, before := 0, r.tools(&r.cfg)
	for key, changes := range r.tools(&next) {
		if _, was := before[key]; was {
			continue
		}
		opened++
		require.True(t, strings.HasPrefix(asked.Title, "Agents may "), "%s opens %s", at, key)
		require.False(t, changes && !strings.HasPrefix(asked.Title, "Agents may change "), "%s opens %s", at, key)
		require.True(t, scope.global() || strings.Contains(key, "/"+scope.ConnectionID), "%s opens %s", at, key)
		require.True(t, !scope.pluginWide() || strings.HasPrefix(key, scope.String()+"|"), "%s opens %s", at, key)
	}
	for _, other := range r.scopes {
		if other == scope || other.pluginWide() || r.cfg.connectionAllowed(other) || !next.connectionAllowed(other) {
			continue
		}
		got, changing := next.reachOf(other, r.catalog)
		saysChange := strings.HasPrefix(asked.Title, "Agents may change ") && other.ConnectionID == scope.ConnectionID
		require.True(t, saysChange || got != ReachChange && changing == 0, "%s opens %s to change", at, other)
	}
	r.cfg = next
	return opened, strings.Contains(asked.Message, " at Never.")
}

// The rule of every choice, over policies as any earlier version could leave them: with a yes no connection and no tool is more open
// than the words of its question, and without a question nothing is.
func TestNoChoiceOpensMoreThanItsQuestionSays(t *testing.T) {
	r, _, _ := newReach(t)
	start := relaySettingsConfig(r.relay)
	require.NoError(t, start.SaveUserPreset("mine", []string{"widgets_remove", "widgets_resource_read", "widgets_later"}))
	require.NoError(t, start.ApplyPreset(Scope{}, actions.PresetReadOnly))
	r.relay.mu.Lock()
	catalog := r.relay.catalog
	r.relay.mu.Unlock()
	beta, betaLent := reachAlpha(), reachLent()
	beta.ConnectionID, betaLent.ConnectionID = "beta", "beta"

	opened, held := 0, 0
	for seed := range uint64(1000) {
		run := reachRun{random: rand.New(rand.NewPCG(seed, 7)), cfg: start.clone(), catalog: catalog, scopes: []Scope{reachAlpha(), beta, reachLent(), betaLent, {PluginID: "widgets"}}}
		for range 15 {
			run.disturb(t)
			tools, closed := run.choose(t)
			opened += tools
			if closed {
				held++
			}
		}
	}
	require.Greater(t, opened, 1000, "the runs open something")
	require.Greater(t, held, 30, "and leave something closed")
}

// Never is never: a tool that runs on no connection is off too, for a session that is there and for a call of it, until the person opens
// the tools of the plugin that do.
func TestUnderNeverAToolWithoutAConnectionIsOff(t *testing.T) {
	r, _, person := newReach(t)
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, Scope{}, "widgets_tidy", ToolOverride{Enabled: new(true)}))
	session := r.connect(t, nil)
	require.Contains(t, toolNames(t, session), "widgets_tidy")
	wide := Scope{PluginID: "widgets"}
	row := func() ConnectionPolicyView {
		views, err := r.service.ListConnectionPolicies(r.settingsCtx)
		require.NoError(t, err)
		at := slices.IndexFunc(views, func(view ConnectionPolicyView) bool { return view.PluginID == "widgets" && view.ConnectionID == "" })
		require.GreaterOrEqual(t, at, 0)
		return views[at]
	}
	require.Equal(t, []any{ReachRead, 1, ""}, []any{row().Reach, row().ChangingTools, row().Access})

	r.reach(t, Scope{}, ReachNever)
	require.NotContains(t, toolNames(t, session), "widgets_tidy")
	_, failed := callText(t, session, "widgets_tidy", nil)
	require.True(t, failed)
	require.Empty(t, r.hub.received())
	require.Equal(t, ReachNever, row().Reach)
	require.Equal(t, []ReachTool{{Name: "widgets_tidy", Title: row().Tools[0].Title, Reach: ReachNever, Asks: row().Tools[0].Asks}}, row().Tools)

	asked := len(person.questions())
	r.reach(t, wide, ReachChange)
	require.Len(t, person.questions(), asked+1)
	require.Equal(t, "Agents may change widgets", person.questions()[asked].Title)
	require.Contains(t, person.questions()[asked].Message, "widgets · No connection: Never → Change.")
	require.Contains(t, toolNames(t, session), "widgets_tidy")
	require.Equal(t, ReachNever, r.view(t, "alpha").Reach, "the connections stay as they are")
	require.Equal(t, actions.AccessAllowed, row().Access)

	r.reach(t, wide, ReachRead)
	require.NotContains(t, toolNames(t, session), "widgets_tidy", "that it only reads is the plugin's word")
	require.Len(t, person.questions(), asked+1)
	require.ErrorIs(t, r.service.SetAgentReach(r.settingsCtx, Scope{PluginID: "gadgets"}, ReachRead), errNoPluginTools)
}

func TestTheChoiceForToolsWithoutAConnectionIsSavedAndReset(t *testing.T) {
	r, store, _ := newReach(t)
	r.reach(t, Scope{PluginID: "widgets"}, ReachChange)
	store.mu.Lock()
	saved := string(store.data)
	store.mu.Unlock()
	require.Contains(t, saved, `"pluginReach":{"widgets":"change"}`)
	require.Equal(t, 1, r.service.configView().WiderConnections)
	require.NoError(t, r.service.ResetAgentTools(r.settingsCtx))
	require.Equal(t, map[string]Reach{"widgets": ReachRead}, relaySettingsConfig(r.relay).PluginReach)
}

func TestTheRuleOfARemovedConnectionSaysWhatItsToolsMay(t *testing.T) {
	r, _, _ := newReach(t)
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, reachAlpha(), actions.PresetReadOnly))
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, reachAlpha(), "widgets_remove", ToolOverride{Enabled: new(true)}))
	r.list(t, "beta")
	view := r.view(t, "alpha")
	require.True(t, view.Gone)
	require.Equal(t, 1, view.ChangingTools)
}

// Under a choice for all of them, one tool that runs on no connection cannot be turned on by itself: nobody is asked for what does nothing.
func TestASingleToolIsNotTurnedOnUnderAChoiceThatKeepsItOff(t *testing.T) {
	r, _, person := newReach(t)
	wide := Scope{PluginID: "widgets"}
	for _, reach := range []Reach{ReachRead, ReachNever} {
		r.reach(t, wide, reach)
		asked := len(person.questions())
		require.ErrorIs(t, r.service.SetToolOverride(r.settingsCtx, Scope{}, "widgets_tidy", ToolOverride{Enabled: new(true)}), errKeptOff)
		require.Len(t, person.questions(), asked)
	}
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, Scope{}, "widgets_tidy", ToolOverride{Enabled: new(false)}))
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, Scope{}, "widgets_remove", ToolOverride{Enabled: new(true)}), "it runs on connections")
	r.reach(t, wide, ReachDefault)
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, Scope{}, "widgets_tidy", ToolOverride{Enabled: new(true)}))
}

// A loan is reached only while agents may use the connection on the plugin that lends it. Opening it there is the yes that
// would say so: on the loan the choice is refused, and no question is put that says nothing changes.
func TestALoanOfAClosedConnectionCannotBeOpened(t *testing.T) {
	for name, tc := range map[string]struct {
		close func(*testing.T, renaming)
		want  error
	}{
		"the connection at never": {want: errOwnerClosed, close: func(t *testing.T, r renaming) { r.reach(t, reachAlpha(), ReachNever) }},
		"never by default":        {want: errOwnerClosed, close: func(t *testing.T, r renaming) { r.reach(t, Scope{}, ReachNever) }},
		"the plugin off for agents": {want: errOwnerOff, close: func(t *testing.T, r renaming) {
			require.NoError(t, r.service.SetPluginEnabled(r.settingsCtx, "widgets", false))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r, _, person := newReach(t)
			tc.close(t, r)
			before := relaySettingsConfig(r.relay).BorrowedConnections

			for _, reach := range []Reach{ReachRead, ReachChange} {
				require.ErrorIs(t, r.service.SetAgentReach(r.settingsCtx, reachLent(), reach), tc.want)
			}
			require.ErrorIs(t, r.service.SetConnectionAccess(r.settingsCtx, "gadgets", "widgets", "alpha", actions.AccessAllowed), tc.want)
			// Nor does the old page's preset or tool switch, which would ask about something that does not open.
			require.ErrorIs(t, r.service.ApplyPreset(r.settingsCtx, reachLent(), actions.PresetAll), tc.want)
			require.ErrorIs(t, r.service.SetToolOverride(r.settingsCtx, reachLent(), "gadgets_borrow", ToolOverride{Enabled: new(true)}), tc.want)

			require.Empty(t, person.questions())
			require.Equal(t, before, relaySettingsConfig(r.relay).BorrowedConnections)
			r.reach(t, reachLent(), ReachNever)
		})
	}
}

// Off for agents ends what the plugin lends, and turning it on again says so and does it.
func TestAPluginThatIsOffForAgentsLendsNothing(t *testing.T) {
	r, _, person := newReach(t)
	r.reach(t, reachLent(), ReachChange)
	rediscover(r.relay) // the tools of a loan are read once it is allowed
	require.True(t, r.enabled(t, reachLent(), "gadgets_borrow"))

	require.NoError(t, r.service.SetPluginEnabled(r.settingsCtx, "widgets", false))
	rediscover(r.relay) // any build while it is off drops the borrower's tools

	cfg := relaySettingsConfig(r.relay)
	require.False(t, cfg.BorrowAllowed("gadgets", "widgets", "alpha"))

	asked := len(person.questions())
	require.NoError(t, r.service.SetPluginEnabled(r.settingsCtx, "widgets", true))
	questions := person.questions()
	require.Len(t, questions, asked+1)
	require.Contains(t, questions[asked].Message, "1 lent connection opens again")
	settle(r.relay)
	require.True(t, r.enabled(t, reachLent(), "gadgets_borrow"))
}

// The refusal and the loan's row name the plugin whose switch keeps it closed.
func TestALoanOfAPluginThatIsOffSaysSo(t *testing.T) {
	r, _, _ := newReach(t)
	require.NoError(t, r.service.SetPluginEnabled(r.settingsCtx, "widgets", false))

	err := r.service.SetAgentReach(r.settingsCtx, reachLent(), ReachRead)
	require.ErrorIs(t, err, errOwnerOff)
	require.EqualError(t, err, "widgets is off for agents")
	require.EqualError(t, r.service.SetConnectionAccess(r.settingsCtx, "gadgets", "widgets", "alpha", actions.AccessAllowed), "widgets is off for agents")

	views, err := r.service.ListConnectionPolicies(r.settingsCtx)
	require.NoError(t, err)
	for _, view := range views {
		require.Equal(t, view.OwnerID == "widgets", view.OwnerOff, "%+v", view)
	}
}

// The default of a loan is not to lend: choosing it only takes away, and asks nobody.
func TestTheDefaultOfALoanAsksNobody(t *testing.T) {
	for name, from := range map[string]Reach{"from never": ReachNever, "from read": ReachRead, "from change": ReachChange} {
		t.Run(name, func(t *testing.T) {
			r, _, person := newReach(t)
			r.reach(t, reachLent(), from)
			asked := len(person.questions())

			r.reach(t, reachLent(), ReachDefault)

			require.Len(t, person.questions(), asked)
			cfg := relaySettingsConfig(r.relay)
			require.False(t, cfg.BorrowAllowed("gadgets", "widgets", "alpha"))

			r.reach(t, reachLent(), ReachNever)
			asked = len(person.questions())
			require.NoError(t, r.service.SetConnectionAccess(r.settingsCtx, "gadgets", "widgets", "alpha", actions.AccessInherit))
			require.Len(t, person.questions(), asked)
		})
	}
}

// Opening the connection on its owner opens the loans that were allowed before, and the question says how many.
func TestOpeningAnOwnersConnectionSaysWhatItLendsAgain(t *testing.T) {
	r, _, person := newReach(t)
	r.reach(t, reachLent(), ReachRead)
	r.reach(t, reachAlpha(), ReachNever)
	asked := len(person.questions())

	r.reach(t, reachAlpha(), ReachRead)

	questions := person.questions()
	require.Len(t, questions, asked+1)
	require.Contains(t, questions[asked].Message, "\n1 lent connection opens again.")
}

// Only what would be lent is counted: not a row of a connection that is gone, nor a loan that gives no tool.
func TestOnlyWhatOpensIsSaidToOpen(t *testing.T) {
	r, _, person := newReach(t)
	publishPolicy(r.relay, func(c *Config) {
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "gone"}, actions.AccessAllowed))
		require.NoError(t, c.SetConnectionAccess(reachLent(), actions.AccessAllowed))
		require.NoError(t, c.ApplyPreset(reachLent(), actions.PresetNone))
	})
	require.NoError(t, r.service.SetPluginEnabled(r.settingsCtx, "widgets", false))
	asked := len(person.questions())

	require.NoError(t, r.service.SetPluginEnabled(r.settingsCtx, "widgets", true))

	require.NotContains(t, person.questions()[asked].Message, "lent")
}

// A connection that a new list closes while the question about its loan waits stays closed: the yes is not saved.
func TestAnOwnerClosedDuringALoansQuestionRefusesTheYes(t *testing.T) {
	r, _, _ := newReach(t)
	setBroker(r.relay, actions.NewBroker(settingsApproverFunc(func(context.Context, access.Confirmation) (bool, error) {
		r.relay.mu.Lock()
		defer r.relay.mu.Unlock()
		// As a view that closes it without writing a row: no new revision withdraws the question.
		r.relay.cfg.BlockConnectionsByDefault = true
		return true, nil
	})))

	require.ErrorIs(t, r.service.SetAgentReach(r.settingsCtx, reachLent(), ReachRead), errOwnerClosed)

	require.Empty(t, relaySettingsConfig(r.relay).BorrowedConnections)
}

// The earlier version knows nothing of the switch closing loans: the row it decides a loan by is blocked.
func TestTheEarlierVersionIsToldThatAnOffPluginLendsNothing(t *testing.T) {
	cfg := DefaultConfig("token")
	cfg.BorrowedConnections = map[string]map[string]map[string]ConnectionPolicy{"gadgets": {"widgets": {"alpha": {Access: actions.AccessAllowed}}}}
	require.NotEqual(t, actions.AccessBlocked, cfg.earlierView().Connections["gadgets"]["alpha"].Access)

	cfg.PluginEnabled["widgets"] = false

	require.Equal(t, actions.AccessBlocked, cfg.earlierView().Connections["gadgets"]["alpha"].Access)
}

// "No connection" says Never where agents get nothing: the default gives no reads and no tool is turned on.
func TestNoConnectionSaysNeverWhereAgentsGetNothing(t *testing.T) {
	r, _, _ := newReach(t)
	wide := Scope{PluginID: "widgets"}
	row := func() Reach {
		r.relay.mu.Lock()
		defer r.relay.mu.Unlock()
		reach, _ := r.relay.cfg.reachOf(wide, r.relay.catalog)
		return reach
	}
	require.Equal(t, ReachRead, row())

	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{}, actions.PresetNone))

	require.Equal(t, ReachNever, row())
}

// Before the plugins' tools are listed, every saved choice names a tool that no plugin lists: no number is told of them.
func TestNoCountIsToldBeforeTheToolsAreListed(t *testing.T) {
	store := &memoryStore{}
	saved := DefaultConfig("token")
	saved.Global.ToolOverrides = map[string]ToolOverride{"widgets_remove": {Enabled: new(true), Owner: "widgets"}}
	require.NoError(t, store.SaveMCPRelayConfig(saved, saved))
	relay := New(Options{Log: logging.NewNop(), Store: store, Connections: &fakeConnections{
		connections: map[string][]sdktypes.Connection{"widgets": {{ID: "alpha", Name: "Widgets alpha"}}},
	}})
	require.NoError(t, relay.loadConfig())
	service, settingsCtx := testSettingsService(t, relay)

	config, err := service.GetConfig(settingsCtx)
	require.NoError(t, err)
	require.Zero(t, config.DefaultChangingTools)
	views, err := service.ListConnectionPolicies(settingsCtx)
	require.NoError(t, err)
	for _, view := range views {
		require.Zero(t, view.ChangingTools, "%+v", view)
	}
}

// What only takes away from a closed loan is no grant: it is not refused.
func TestAClosedLoanCanStillBeNarrowed(t *testing.T) {
	r, _, person := newReach(t)
	r.reach(t, reachLent(), ReachChange)
	r.reach(t, reachAlpha(), ReachNever)
	asked := len(person.questions())

	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, reachLent(), actions.PresetReadOnly))
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, reachLent(), "gadgets_borrow", ToolOverride{Confirm: new(true)}))

	require.Len(t, person.questions(), asked)
}

// Allowing an owner's connection opens its older loans, however it is allowed, and the question says so.
func TestAllowingAnOwnerSaysWhatItLendsAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		close, open func(renaming) error
	}{
		"its access": {
			close: func(r renaming) error {
				return r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "alpha", actions.AccessBlocked)
			},
			open: func(r renaming) error {
				return r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "alpha", actions.AccessAllowed)
			},
		},
		"the default": {
			close: func(r renaming) error { return r.service.SetBlockConnectionsByDefault(r.settingsCtx, true) },
			open:  func(r renaming) error { return r.service.SetBlockConnectionsByDefault(r.settingsCtx, false) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, _, person := newReach(t)
			r.reach(t, reachLent(), ReachRead)
			require.NoError(t, tc.close(r))
			asked := len(person.questions())

			require.NoError(t, tc.open(r))

			questions := person.questions()
			require.Len(t, questions, asked+1)
			require.Contains(t, questions[asked].Message, "1 lent connection opens again.")
		})
	}
}

// A question about one of two connections that are called the same says its id beside the name, also where a plugin lends it.
func TestAReachQuestionSaysWhichOfTwoConnectionsOfOneName(t *testing.T) {
	r, _, person := newReach(t)
	r.hub.shown = map[string]string{"widgets/alpha": "prod", "widgets/beta": "Prod"}
	r.reach(t, reachAlpha(), ReachNever)
	r.reach(t, reachAlpha(), ReachChange)
	asked := person.questions()
	require.Len(t, asked, 1)
	require.Equal(t, "Agents may change prod (alpha)", asked[0].Title)
	require.Contains(t, asked[0].Message, "prod (alpha): Never → Change.")

	r.hub.shown["widgets/beta"] = "stage"
	require.Equal(t, "prod", r.relay.questionName(t.Context(), "widgets", "alpha"))
	require.Equal(t, "gone", r.relay.questionName(t.Context(), "widgets", "gone"))
}
