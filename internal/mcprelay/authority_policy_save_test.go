package mcprelay

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// savedRuleFixture is an authority with one change of one connection, approved and ready to be dispatched.
func savedRuleFixture(t *testing.T, readOnly bool) (*Authority, Config, ToolInfo, context.Context) {
	t.Helper()
	a, cfg, _, ctx := authorityFixture(t)
	tool := ToolInfo{MCPName: "plugin_write", PluginID: "plugin", Name: "write", Scope: ScopeConnection, Status: StatusOK, ReadOnly: readOnly}
	a.UpdateCatalog([]ToolInfo{tool})
	return a, cfg, tool, ctx
}

func connectionRule(connection, access, preset string) map[string]map[string]ConnectionPolicy {
	return map[string]map[string]ConnectionPolicy{"plugin": {connection: {Access: access, Policy: Policy{Preset: preset}}}}
}

func TestASavedRuleEndsOnlyTheRunsItNoLongerAllows(t *testing.T) {
	no, yes := false, true
	for _, c := range []struct {
		name     string
		readOnly bool
		save     func(*Config)
		ends     bool
	}{
		{name: "a rule of another tool", save: func(cfg *Config) { cfg.Global.ToolOverrides["plugin_other"] = ToolOverride{Enabled: &no} }},
		{name: "a connection of another plugin is blocked", save: func(cfg *Config) {
			cfg.Connections = map[string]map[string]ConnectionPolicy{"other": {"c1": {Access: actions.AccessBlocked}}}
		}},
		{name: "another plugin is switched off", save: func(cfg *Config) { cfg.PluginEnabled["other"] = false }},
		{name: "the size of a reply", save: func(cfg *Config) { cfg.Response.Bytes = 64 << 10 }},
		{name: "the tool now asks", save: func(cfg *Config) { cfg.Global.ToolOverrides["plugin_write"] = ToolOverride{Confirm: &yes} }},
		{name: "the tool is off", save: func(cfg *Config) { cfg.Global.ToolOverrides["plugin_write"] = ToolOverride{Enabled: &no} }, ends: true},
		{name: "changes are off", save: func(cfg *Config) { cfg.Global.Preset = actions.PresetReadOnly }, ends: true},
		{name: "the connection is blocked", save: func(cfg *Config) { cfg.Connections = connectionRule("c1", actions.AccessBlocked, "") }, ends: true},
		{name: "the connection has no tools", save: func(cfg *Config) { cfg.Connections = connectionRule("c1", "", actions.PresetNone) }, ends: true},
		{name: "connections are blocked by default", save: func(cfg *Config) { cfg.BlockConnectionsByDefault = true }, ends: true},
		{name: "the plugin is switched off", save: func(cfg *Config) { cfg.PluginEnabled["plugin"] = false }, ends: true},
		// A read changes nothing and is asked again at no cost: its reply is of the rules that admitted it, so any save drops it.
		{name: "a read", readOnly: true, save: func(cfg *Config) { cfg.PluginEnabled["other"] = false }, ends: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, cfg, tool, ctx := savedRuleFixture(t, c.readOnly)
			bound, err := a.Bind(ctx, tool, "c1", []byte(`{}`))
			require.NoError(t, err)
			require.NoError(t, a.Approve(bound))
			next := cfg.clone()
			c.save(&next)
			err = a.Dispatch(bound, func(callCtx context.Context) error {
				a.UpdatePolicy(next)
				_, admitErr := invocation.NewBoundary(a).Admit(callCtx, toolCallOperation,
					invocation.Target{Provider: tool.PluginID, Connection: "c1", Action: tool.Name})
				require.Equal(t, c.ends, admitErr != nil, "the run's next step")
				require.Equal(t, c.ends, callCtx.Err() != nil, "the run's context")
				return nil
			})
			if c.ends {
				require.ErrorIs(t, err, errResultRetired)
				require.Equal(t, sdkaction.OutcomeUnknown, agentOperationOutcome(err, true))
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestASavedRuleLeavesAQuestionAndAnAdmittedRunThatItStillAllows(t *testing.T) {
	yes := true
	for name, save := range map[string]func(*Config){
		"an unrelated rule": func(cfg *Config) { cfg.PluginEnabled["other"] = false },
		"the tool now asks": func(cfg *Config) { cfg.Global.ToolOverrides["plugin_write"] = ToolOverride{Confirm: &yes} },
	} {
		t.Run(name, func(t *testing.T) {
			a, cfg, tool, ctx := savedRuleFixture(t, false)
			bound, err := a.Bind(ctx, tool, "c1", []byte(`{}`))
			require.NoError(t, err)
			presenter := newControlledConsent()
			relay := &Relay{authority: a, broker: actions.NewBroker(presenter)}
			resolved := make(chan error, 1)
			go func() {
				resolved <- relay.askConsent(bound, relay.requests.enter(request{}, ""), a.confirmation(bound, true), a.Approve)
			}()
			shown := presenter.next(t)
			next := cfg.clone()
			save(&next)
			a.UpdatePolicy(next)
			require.NoError(t, shown.ctx.Err(), "the question stays")
			shown.decide <- true
			require.NoError(t, receiveRelay(t, resolved))
			require.NoError(t, a.Dispatch(bound, func(context.Context) error { return nil }))
		})
	}
}

// Writes are admitted while rules are saved. Run with -race.
func TestRulesSavedWhileWritesAreAdmitted(t *testing.T) {
	a, cfg, tool, ctx := savedRuleFixture(t, false)
	run := func() error {
		bound, err := a.Bind(ctx, tool, "c1", []byte(`{}`))
		if err != nil {
			return err
		}
		if err = a.Approve(bound); err != nil {
			return err
		}
		return a.Dispatch(bound, func(callCtx context.Context) error {
			_, admitErr := invocation.NewBoundary(a).Admit(callCtx, toolCallOperation,
				invocation.Target{Provider: tool.PluginID, Connection: "c1", Action: tool.Name})
			return admitErr
		})
	}
	unrelated, blocked := cfg.clone(), cfg.clone()
	unrelated.PluginEnabled["other"] = false
	blocked.Connections = connectionRule("c1", actions.AccessBlocked, "")

	// during runs writes while the documents are saved one after another, and answers how each write ended.
	during := func(documents ...Config) []error {
		var writes, saves sync.WaitGroup
		done := make(chan struct{})
		saves.Go(func() {
			for i := 0; ; i++ {
				select {
				case <-done:
					return
				default:
					a.UpdatePolicy(documents[i%len(documents)])
				}
			}
		})
		ends := make([]error, 200)
		for i := range ends {
			writes.Go(func() { ends[i] = run() })
		}
		writes.Wait()
		close(done)
		saves.Wait()
		return ends
	}

	for _, err := range during(unrelated, cfg) {
		require.NoError(t, err)
	}
	for _, err := range during(unrelated, blocked, cfg) {
		if err != nil {
			require.True(t, errors.Is(err, errAuthority) || errors.Is(err, errResultRetired), "%v", err)
		}
	}
	a.UpdatePolicy(blocked)
	require.ErrorIs(t, run(), errAuthority)
}

// A write that began, or has a yes, goes on under a rule that now asks, whether the person saved it or a new list of the
// connections brought it. The call was admitted asking nobody, as a tool that need not ask is: a custom tool always asks.
func TestAWriteThatBeganGoesOnUnderARuleThatNowAsks(t *testing.T) {
	asks := ConnectionPolicy{Policy: Policy{ToolOverrides: map[string]ToolOverride{"plugin_write": {Confirm: new(true)}}}}
	listed := func(former ...string) idView {
		return idView{"plugin": {"c1": {stated: true, former: former}}}
	}
	for name, change := range map[string]func(*Authority, Config){
		"a saved rule": func(a *Authority, next Config) {
			next.Connections = map[string]map[string]ConnectionPolicy{"plugin": {"c1": asks}}
			a.UpdatePolicy(next)
		},
		"a new list": func(a *Authority, next Config) {
			next.ids = listed("old")
			a.narrow(next)
		},
	} {
		for state, tc := range map[string]struct {
			run  func(*testing.T, *Authority, context.Context)
			ends bool
		}{
			"began":     {run: func(t *testing.T, a *Authority, bound context.Context) { require.True(t, a.begins(bound)) }},
			"has a yes": {run: func(t *testing.T, a *Authority, bound context.Context) { require.NoError(t, a.Approve(bound)) }},
			"neither":   {run: func(*testing.T, *Authority, context.Context) {}, ends: true},
		} {
			t.Run(name+", "+state, func(t *testing.T) {
				a, cfg, tool, ctx := savedRuleFixture(t, false)
				cfg.Connections, cfg.ids = map[string]map[string]ConnectionPolicy{"plugin": {"old": asks}}, listed()
				a.UpdatePolicy(cfg)
				bound, err := a.Bind(ctx, tool, "c1", []byte(`{}`))
				require.NoError(t, err)
				call, ok := bound.Value(authorityContextKey{}).(*authorityCall)
				require.True(t, ok)
				a.mu.Lock()
				call.confirm = false
				a.mu.Unlock()
				tc.run(t, a, bound)

				change(a, cfg.clone())

				require.Equal(t, tc.ends, bound.Err() != nil)
			})
		}
	}
}

// The answer of a grouped read is of one connection, and depends on the rules only by whether the tool may read there, and asks first.
func TestASavedRuleEndsOnlyTheGroupedReadsThatItConcerns(t *testing.T) {
	no, yes := false, true
	for name, tc := range map[string]struct {
		save func(*Config)
		ends bool
	}{
		"another tool is off": {save: func(cfg *Config) { cfg.Global.ToolOverrides["plugin_other"] = ToolOverride{Enabled: &no} }},
		"another tool is off on the same connection": {save: func(cfg *Config) {
			row := connectionRule("c1", "", "")
			rule := row["plugin"]["c1"]
			rule.ToolOverrides = map[string]ToolOverride{"plugin_other": {Enabled: &no}}
			row["plugin"]["c1"] = rule
			cfg.Connections = row
		}},
		"another connection is blocked":  {save: func(cfg *Config) { cfg.Connections = connectionRule("c2", actions.AccessBlocked, "") }},
		"another plugin is switched off": {save: func(cfg *Config) { cfg.PluginEnabled["other"] = false }},
		"changes are off":                {save: func(cfg *Config) { cfg.Global.Preset = actions.PresetReadOnly }},
		"the size of a reply":            {save: func(cfg *Config) { cfg.Response.Bytes = 64 << 10 }},
		"the tool is off":                {save: func(cfg *Config) { cfg.Global.ToolOverrides["plugin_write"] = ToolOverride{Enabled: &no} }, ends: true},
		"the tool now asks":              {save: func(cfg *Config) { cfg.Global.ToolOverrides["plugin_write"] = ToolOverride{Confirm: &yes} }, ends: true},
		"nothing may be read":            {save: func(cfg *Config) { cfg.Global.Preset = actions.PresetNone }, ends: true},
		"the connection is blocked":      {save: func(cfg *Config) { cfg.Connections = connectionRule("c1", actions.AccessBlocked, "") }, ends: true},
		"the plugin is switched off":     {save: func(cfg *Config) { cfg.PluginEnabled["plugin"] = false }, ends: true},
		"the server is off":              {save: func(cfg *Config) { cfg.Enabled = false }, ends: true},
	} {
		t.Run(name, func(t *testing.T) {
			a, cfg, tool, ctx := savedRuleFixture(t, true)
			tool.Group = resourceReadGroup
			a.UpdateCatalog([]ToolInfo{tool})
			cfg.ids = listedAs(map[string][]string{"plugin": {"c1", "c2"}, "other": {"c1"}})
			a.UpdatePolicy(cfg)
			bound, err := a.Bind(ctx, tool, "c1", []byte(`{}`))
			require.NoError(t, err)
			next := cfg.clone()
			tc.save(&next)
			err = a.Dispatch(bound, func(callCtx context.Context) error {
				a.UpdatePolicy(next)
				require.Equal(t, tc.ends, callCtx.Err() != nil)
				return nil
			})
			if tc.ends {
				require.ErrorIs(t, err, errResultRetired)
				return
			}
			require.NoError(t, err, "its answer is given")
		})
	}
}

// A read whose question waits until its object is found asked before the change, so the same question is no new one.
func TestAReadThatStillOwesItsQuestionIsNotEndedByARuleOfAnotherTool(t *testing.T) {
	for name, change := range map[string]func(*Authority, Config){"saved": (*Authority).UpdatePolicy, "narrowed": (*Authority).narrow} {
		t.Run(name, func(t *testing.T) {
			a, cfg, tool, ctx := savedRuleFixture(t, true)
			tool.Group = resourceReadGroup
			a.UpdateCatalog([]ToolInfo{tool})
			cfg.ids = listedAs(map[string][]string{"plugin": {"c1", "c2"}})
			cfg.Global.ToolOverrides["plugin_write"] = ToolOverride{Confirm: new(true)}
			a.UpdatePolicy(cfg)
			bound, err := a.Bind(ctx, tool, "c1", []byte(`{}`))
			require.NoError(t, err)
			require.True(t, a.goOn(bound))
			next := cfg.clone()
			next.Global.ToolOverrides["plugin_other"] = ToolOverride{Enabled: new(false)}
			change(a, next)
			require.NoError(t, bound.Err())
			next = next.clone()
			next.Global.ToolOverrides["plugin_write"] = ToolOverride{Enabled: new(false)}
			change(a, next)
			require.Error(t, bound.Err(), "a rule that forbids it ends it")
		})
	}
}
