package mcprelay

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// view is the row of widgets' connection id in the policy view.
func (r renaming) view(t *testing.T, id string) ConnectionPolicyView {
	t.Helper()
	views, err := r.service.ListConnectionPolicies()
	require.NoError(t, err)
	for _, view := range views {
		if view.PluginID == "widgets" && view.OwnerID == "" && view.ConnectionID == id {
			return view
		}
	}
	t.Fatalf("no row of widgets/%s", id)
	return ConnectionPolicyView{}
}

// why is what a view says of the saved rules a connection inherits.
type why struct {
	from   []string
	reason string
	block  bool
}

func whyOf(view ConnectionPolicyView) why {
	return why{from: view.InheritedFrom, reason: view.InheritedReason, block: view.InheritedBlock}
}

func TestThePolicyViewSaysWhichSavedRulesRestrictAConnectionAndWhy(t *testing.T) {
	none := why{from: []string{}}
	long := strings.Repeat("a", 300)
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	blockAlpha := func(t *testing.T, r renaming) {
		t.Helper()
		r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	}
	for name, c := range map[string]struct {
		rule    func(t *testing.T, r renaming)
		listed  []string
		after   func(t *testing.T, r renaming)
		ask     string
		want    why
		reached bool
		also    []string
		closed  string
	}{
		"no rule": {listed: []string{"one<alpha"}, ask: "one", want: none, reached: true, also: []string{"alpha"}},
		"a block of a former id": {
			rule: blockAlpha, listed: []string{"one<alpha"}, ask: "one",
			want: why{from: []string{"alpha"}, reason: "former", block: true}, also: []string{"alpha"}, closed: "alpha",
		},
		"a connection that its plugin does not state": {
			rule: blockAlpha, listed: []string{"+one<alpha"}, ask: "one",
			want: why{from: []string{"alpha"}, reason: "former", block: true}, also: []string{},
		},
		"two connections of one former id": {
			rule: blockAlpha, listed: []string{"one<alpha", "two<alpha"}, ask: "two",
			want: why{from: []string{"alpha"}, reason: "former", block: true}, also: []string{}, closed: "alpha",
		},
		"a rule that matches no connection": {
			rule: blockAlpha, listed: []string{"*mine"}, ask: "mine",
			want: why{from: []string{"alpha"}, reason: "unmatched", block: true}, also: []string{},
		},
		"a block the person lifted": {
			rule: blockAlpha, listed: []string{"one<alpha"}, ask: "one",
			after: func(t *testing.T, r renaming) {
				t.Helper()
				r.access(t, "widgets", "", "one", actions.AccessAllowed)
			},
			want: none, reached: true, also: []string{"alpha"},
		},
		"a restriction that is no block": {
			rule: func(t *testing.T, r renaming) {
				t.Helper()
				require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetReadOnly))
			},
			listed: []string{"one<alpha"}, ask: "one",
			want: why{from: []string{"alpha"}, reason: "former"}, reached: true, also: []string{"alpha"},
		},
		"a restriction the connection's own preset lifts": {
			rule: func(t *testing.T, r renaming) {
				t.Helper()
				require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetReadOnly))
			},
			listed: []string{"one<alpha"}, ask: "one",
			after: func(t *testing.T, r renaming) {
				t.Helper()
				require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{PluginID: "widgets", ConnectionID: "one"}, actions.PresetAll))
			},
			want: none, reached: true, also: []string{"alpha"},
		},
		"a long id": {
			rule: func(t *testing.T, r renaming) {
				t.Helper()
				r.list(t, long)
				r.access(t, "widgets", "", long, actions.AccessBlocked)
			},
			listed: []string{"one<" + long}, ask: "one",
			want: why{from: []string{boundedID(long)}, reason: "former", block: true}, also: []string{boundedID(long)}, closed: boundedID(long),
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := newClaiming(t, nil, "alpha")
			if c.rule != nil {
				c.rule(t, r)
			}
			r.claim(t, c.listed...)
			if c.after != nil {
				c.after(t, r)
			}
			view := r.view(t, c.ask)
			require.Equal(t, c.want, whyOf(view))
			require.Equal(t, c.reached, view.EffectiveAccess)
			require.Equal(t, c.also, view.BlockAlsoBlocks)
			require.Equal(t, c.closed, view.ClosedFrom)
			require.False(t, view.Gone)
		})
	}
}

// A rule whose connection is gone is listed, can be removed with the person's consent, and only then stops restricting. The
// row of an id that a listed connection has or claims is that connection's, and is not removed.
func TestARuleOfAGoneConnectionIsListedAndRemovedOnTheQuestion(t *testing.T) {
	var asked []access.Confirmation
	var allow atomic.Bool
	approver := settingsApproverFunc(func(_ context.Context, request access.Confirmation) (bool, error) {
		asked = append(asked, request)
		return allow.Load(), nil
	})
	allow.Store(true)
	r, store := newClaiming(t, func(o *Options) { o.Broker = actions.NewBroker(approver) }, "alpha", "beta")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	r.list(t, "beta")
	gone := r.view(t, "alpha")
	require.True(t, gone.Gone)
	require.Equal(t, actions.AccessBlocked, gone.Access)
	require.False(t, r.view(t, "beta").Gone)
	require.Error(t, r.service.RemoveConnectionRule(r.settingsCtx, "widgets", "beta"), "a listed connection's")

	// Nothing is listed: the list may only have failed, and no rule is called gone by it.
	r.list(t)
	views, err := r.service.ListConnectionPolicies()
	require.NoError(t, err)
	for _, view := range views {
		require.NotEqual(t, "alpha", view.ConnectionID)
	}

	r.claim(t, "one<alpha", "beta")
	require.Error(t, r.service.RemoveConnectionRule(r.settingsCtx, "widgets", "alpha"), "a claimed id")
	r.hub.claiming = nil // Listed again by a plugin that states no former ids, so the rule restricts its connections.
	r.list(t, "beta")

	asked = nil
	allow.Store(false)
	require.Error(t, r.service.RemoveConnectionRule(r.settingsCtx, "widgets", "alpha"))
	require.Len(t, asked, 1)
	require.Equal(t, "relay.settings.connection-rule-remove", asked[0].MCPName)
	require.False(t, graphReadable(r.relay, "widgets", "beta"), "denied keeps the rule")

	allow.Store(true)
	require.NoError(t, r.service.RemoveConnectionRule(r.settingsCtx, "widgets", "alpha"))
	require.NotContains(t, store.saved(t), "alpha")
	require.False(t, graphReadable(r.relay, "widgets", "beta"), "the block written under the claimer's id is a rule of its own")
	require.True(t, r.view(t, "one").Gone)
	require.NoError(t, r.service.RemoveConnectionRule(r.settingsCtx, "widgets", "one"))
	require.True(t, graphReadable(r.relay, "widgets", "beta"))
}

// What the app writes on a row says which id's rule made it, for as long as the person has chosen nothing on the row: the
// claim that explains it may be gone by the next read.
func TestARowTheAppClosedSaysWhichRuleClosedIt(t *testing.T) {
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	one := Scope{PluginID: "widgets", ConnectionID: "one"}

	r, store := newClaiming(t, nil, "alpha")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	r.claim(t, "one<alpha")
	r.claim(t, "one")
	require.Equal(t, "alpha", r.view(t, "one").ClosedFrom)
	require.Empty(t, store.saved(t)["alpha"].ClosedFrom, "the person's own block")
	r.access(t, "widgets", "", "one", actions.AccessAllowed)
	require.Empty(t, store.saved(t)["one"].ClosedFrom)

	// Written under the former id of a connection that the person blocks.
	r, store = newClaiming(t, nil, "alpha")
	r.claim(t, "one<alpha")
	r.access(t, "widgets", "", "one", actions.AccessBlocked)
	require.Equal(t, "one", store.saved(t)["alpha"].ClosedFrom)
	require.Empty(t, store.saved(t)["one"].ClosedFrom)

	// The preset none, until a tool or a preset is chosen on the row.
	for _, choose := range []func(r renaming) error{
		func(r renaming) error { return r.service.ApplyPreset(r.settingsCtx, one, actions.PresetNone) },
		func(r renaming) error {
			return r.service.SetToolOverride(r.settingsCtx, one, "widgets_remove", ToolOverride{Confirm: new(true)})
		},
	} {
		r, store = newClaiming(t, nil, "alpha")
		require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
		r.claim(t, "one<alpha")
		require.Equal(t, "alpha", store.saved(t)["one"].ClosedFrom)
		require.NoError(t, choose(r))
		require.Empty(t, store.saved(t)["one"].ClosedFrom)
	}

	// A preset written beside the person's own block does not make the block the app's.
	r, store = newClaiming(t, nil, "alpha")
	r.claim(t, "one", "alpha")
	r.access(t, "widgets", "", "one", actions.AccessBlocked)
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
	r.claim(t, "one<alpha")
	require.Equal(t, actions.PresetNone, store.saved(t)["one"].Preset)
	require.Empty(t, store.saved(t)["one"].ClosedFrom)
}

// A removed block leaves the record of every allowance over it, so that a new block under the id wins.
func TestARemovedBlockLeavesTheAllowancesOverIt(t *testing.T) {
	approver := settingsApproverFunc(func(context.Context, access.Confirmation) (bool, error) { return true, nil })
	r, store := newClaiming(t, func(o *Options) { o.Broker = actions.NewBroker(approver) }, "alpha")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	r.claim(t, "one<alpha")
	r.access(t, "widgets", "", "one", actions.AccessAllowed)
	require.Equal(t, []string{"alpha"}, store.saved(t)["one"].AllowedOver)
	r.claim(t, "one")

	require.NoError(t, r.service.RemoveConnectionRule(r.settingsCtx, "widgets", "alpha"))
	require.Empty(t, store.saved(t)["one"].AllowedOver)
}

func TestARuleWhoseConnectionReturnsDuringTheQuestionIsKept(t *testing.T) {
	var r renaming
	var during atomic.Bool
	approver := settingsApproverFunc(func(context.Context, access.Confirmation) (bool, error) {
		if during.CompareAndSwap(true, false) {
			r.list(t, "alpha", "beta")
		}
		return true, nil
	})
	var store *documentStore
	r, store = newClaiming(t, func(o *Options) { o.Broker = actions.NewBroker(approver) }, "alpha", "beta")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	r.list(t, "beta")
	during.Store(true)
	require.Error(t, r.service.RemoveConnectionRule(r.settingsCtx, "widgets", "alpha"))
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha"].Access)
}

// The person is asked about what is in force, with the rule named, not about the row's empty field.
func TestAQuestionSaysTheAnswerInForceAndTheRule(t *testing.T) {
	var asked []access.Confirmation
	approver := settingsApproverFunc(func(_ context.Context, request access.Confirmation) (bool, error) {
		asked = append(asked, request)
		return true, nil
	})
	r, _ := newClaiming(t, func(o *Options) { o.Broker = actions.NewBroker(approver) }, "alpha")
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
	r.claim(t, "one<alpha", "two")

	asked = nil
	r.access(t, "widgets", "", "one", actions.AccessAllowed)
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{PluginID: "widgets", ConnectionID: "one"}, actions.PresetAll))
	r.access(t, "widgets", "", "two", actions.AccessAllowed)
	require.Len(t, asked, 3)
	require.Equal(t, `blocked by the rules saved for "alpha"`, asked[0].Target.Scope[settingsBeforeKey])
	require.Equal(t, "allowed", asked[0].Target.Scope[settingsAfterKey])
	require.Equal(t, "none, by a saved rule", asked[1].Target.Scope[settingsBeforeKey])
	require.Equal(t, "inherit default access (allowed)", asked[2].Target.Scope[settingsBeforeKey])
}

// A tool that a saved rule of another id turns off, or has confirmed, says so.
func TestAToolSaysThatASavedRuleDecidesIt(t *testing.T) {
	r, _ := newClaiming(t, nil, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{}, actions.PresetAll))
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, alpha, "widgets_remove", ToolOverride{Enabled: new(false)}))
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, alpha, "widgets_resource_read", ToolOverride{Confirm: new(true)}))
	r.claim(t, "one<alpha")

	views, err := r.service.ListTools(Scope{PluginID: "widgets", ConnectionID: "one"})
	require.NoError(t, err)
	sources := map[string]ToolView{}
	for _, view := range views {
		sources[view.MCPName] = view
	}
	require.False(t, sources["widgets_remove"].Enabled)
	require.Equal(t, "saved-rule", sources["widgets_remove"].EnabledSource)
	require.True(t, sources["widgets_resource_read"].Confirm)
	require.Equal(t, "saved-rule", sources["widgets_resource_read"].ConfirmSource)
	require.Equal(t, "inherited", sources["widgets_resource_read"].EnabledSource)
}
