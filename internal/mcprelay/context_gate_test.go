package mcprelay

import (
	"context"
	"errors"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// gateOf is the gate of a read admitted under the fixture's document as change leaves it.
func gateOf(t *testing.T, change func(cfg *Config)) agentcontext.Gate {
	t.Helper()
	a, cfg, _, ctx := authorityFixture(t)
	cfg.ids = listedAs(map[string][]string{"plugin": {"c1", "c2"}})
	change(&cfg)
	a.UpdatePolicy(cfg)
	_, call, err := a.BindRead(ctx, ResourcesRead, string(AreaContext), "", nil)
	require.NoError(t, err)
	return call
}

func TestAGateSaysWhatMayBeReadOnAConnection(t *testing.T) {
	scope := Scope{PluginID: "plugin", ConnectionID: "c1"}
	off := new(bool)
	group := func(name string) string { return ident.MCPName("plugin", "resource_"+name) }
	type answer struct{ pluginOn, sees, resources, telemetry bool }
	tests := map[string]struct {
		change func(cfg *Config)
		want   answer
	}{
		"as the document starts, with the graph switch off": {
			change: func(*Config) {},
			want:   answer{pluginOn: true, sees: true, resources: true, telemetry: true},
		},
		"a connection with the preset none": {
			change: func(cfg *Config) {
				cfg.Connections["plugin"] = map[string]ConnectionPolicy{"c1": {Policy: Policy{Preset: actions.PresetNone}}}
			},
			want: answer{pluginOn: true, sees: true},
		},
		"the global preset none": {
			change: func(cfg *Config) { cfg.Global.Preset = actions.PresetNone },
			want:   answer{pluginOn: true, sees: true},
		},
		"the preset none with a group switched on": {
			change: func(cfg *Config) {
				cfg.Connections["plugin"] = map[string]ConnectionPolicy{"c1": {Policy: Policy{
					Preset: actions.PresetNone, ToolOverrides: map[string]ToolOverride{group("read"): {Enabled: new(true)}},
				}}}
			},
			want: answer{pluginOn: true, sees: true},
		},
		"resource reads switched off": {
			change: func(cfg *Config) { cfg.Global.ToolOverrides = map[string]ToolOverride{group("read"): {Enabled: off}} },
			want:   answer{pluginOn: true, sees: true, telemetry: true},
		},
		"telemetry switched off on the connection": {
			change: func(cfg *Config) {
				cfg.Connections["plugin"] = map[string]ConnectionPolicy{"c1": {Policy: Policy{
					ToolOverrides: map[string]ToolOverride{group("telemetry"): {Enabled: off}},
				}}}
			},
			want: answer{pluginOn: true, sees: true, resources: true},
		},
		"a blocked connection": {
			change: func(cfg *Config) { require.NoError(t, cfg.SetConnectionAccess(scope, actions.AccessBlocked)) },
			want:   answer{pluginOn: true},
		},
		"connections blocked by default": {
			change: func(cfg *Config) { cfg.BlockConnectionsByDefault = true },
			want:   answer{pluginOn: true},
		},
		"a plugin that is off": {
			change: func(cfg *Config) { cfg.PluginEnabled["plugin"] = false },
			want:   answer{},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			gate := gateOf(t, test.change)

			require.Equal(t, test.want, answer{
				pluginOn: gate.PluginOn("plugin"), sees: gate.Sees("plugin", "c1"),
				resources: gate.ReadsResources("plugin", "c1"), telemetry: gate.ReadsTelemetry("plugin", "c1"),
			})
		})
	}

	var zero BoundRead
	require.False(t, zero.PluginOn("plugin"))
	require.False(t, zero.ReadsResources("plugin", "c1"))
	require.False(t, zero.ReadsTelemetry("plugin", "c1"))
}

func TestAGateWithholdsWhatTheToolsWithhold(t *testing.T) {
	gate := gateOf(t, func(*Config) {})
	var plain, hidden, sensitive resourcev2.ResourceType
	hidden.AgentValues = resourcev2.AgentValuesHidden
	sensitive.History = &resourcev2.HistoryPolicy{Sensitive: true}
	readable := sensitive
	readable.AgentValues = resourcev2.AgentValuesReadable

	require.False(t, gate.Withholds(plain))
	require.True(t, gate.Withholds(hidden))
	require.True(t, gate.Withholds(sensitive))
	require.False(t, gate.Withholds(readable))
}

func TestAHostToolIsGivenTheGateOfItsAdmission(t *testing.T) {
	family := &fakeFamily{offered: true}
	h := hostHarness(t, family, nil)
	h.relay.resync()
	session := h.connect(t, nil)
	require.NoError(t, h.service.SetContextSharing(h.settingsCtx, SharingSelection))

	type seen struct {
		given         bool
		kind          invocation.Kind
		before, after agentcontext.Sharing
		cancelled     error
		narrowed      error
	}
	got := make(chan seen, 1)
	family.during(func(ctx context.Context) {
		var out seen
		gate, ok := agentcontext.GateFrom(ctx)
		out.given = ok
		if ok {
			out.kind, out.before = gate.Principal().Kind(), gate.Sharing()
			out.narrowed = h.service.SetContextSharing(h.settingsCtx, SharingOff)
			out.after, out.cancelled = gate.Sharing(), ctx.Err()
		}
		got <- out
	})

	// The reply is not used: the change of the policy inside the call retires it.
	_, _ = session.CallTool(t.Context(), &mcp.CallToolParams{Name: fakeEchoName, Arguments: map[string]any{"word": "hello"}})
	require.Len(t, got, 1, "the handler did not run")
	out := <-got

	require.True(t, out.given, "a host handler reads the gate from its context")
	require.Equal(t, invocation.KindAgent, out.kind)
	require.NoError(t, out.narrowed)
	require.Equal(t, SharingSelection, out.before)
	require.Equal(t, SharingSelection, out.after, "the gate holds the policy of the admission")
	require.ErrorIs(t, out.cancelled, context.Canceled, "a change of the policy cancels the call")
}

func TestContextWantsIsToldTheLevelInForce(t *testing.T) {
	var told []agentcontext.Sharing
	last := func() agentcontext.Sharing {
		require.NotEmpty(t, told)
		return told[len(told)-1]
	}
	h := newHarnessWith(t, func(o *Options) {
		o.ContextWants = func(level agentcontext.Sharing) { told = append(told, level) }
	})

	require.Equal(t, SharingOff, told[0], "the document is read with the relay off")
	require.Equal(t, SharingPage, last(), "the relay is on")

	require.NoError(t, h.service.SetContextSharing(h.settingsCtx, SharingSelection))
	require.Equal(t, SharingSelection, last())
	require.NoError(t, h.service.SetContextSharing(h.settingsCtx, SharingPage))
	require.Equal(t, SharingPage, last())
	require.NoError(t, h.service.SetContextSharing(h.settingsCtx, SharingOff))
	require.Equal(t, SharingOff, last())
	require.NoError(t, h.service.SetContextSharing(h.settingsCtx, SharingPage))

	require.NoError(t, h.service.SetEnabled(h.settingsCtx, false))
	require.Equal(t, SharingOff, last(), "nothing is shared while the relay is off")
}

// A view of the connections that is read while a host tool runs can put a block on a connection that was listed: the
// call holds a gate of the policy before it, which answers as it did, so the reply is dropped.
func TestAHostToolCallEndsWhenAViewOfTheConnectionsTakesOneAway(t *testing.T) {
	family := &fakeFamily{offered: true}
	r := newRenaming(t, func(o *Options) { o.HostTools = []toolcatalog.HostTools{family} }, "alpha", "beta")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	rediscover(r.relay)
	session := r.connect(t, nil)

	got := make(chan error, 1)
	family.during(func(ctx context.Context) {
		gate, ok := agentcontext.GateFrom(ctx)
		if !ok || !gate.Sees("widgets", "beta") {
			got <- errors.New("the call was not admitted to beta")
			return
		}
		// alpha is no longer listed, so its block now holds for beta, which may be the same connection renamed.
		r.relay.takeView(listedAs(map[string][]string{"widgets": {"beta"}}))
		got <- ctx.Err()
	})

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: fakeEchoName, Arguments: map[string]any{"word": "hello"}})

	require.Len(t, got, 1, "the handler did not run")
	require.ErrorIs(t, <-got, context.Canceled)
	require.True(t, err != nil || result.IsError, "the reply of the call is dropped")
}

func TestContextWantsIsToldTheSavedLevelWhenTheDocumentIsRead(t *testing.T) {
	store := &memoryStore{}
	saved := DefaultConfig("shared-secret")
	saved.Enabled = true
	saved.Context.Sharing, saved.Context.Seen = SharingSelection, true
	require.NoError(t, store.SaveMCPRelayConfig(saved, saved))
	var told []agentcontext.Sharing
	relay := New(Options{
		Log: logging.NewNop(), Store: store, Connections: &fakeConnections{}, Version: "test",
		ContextWants: func(level agentcontext.Sharing) { told = append(told, level) },
	})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })

	require.NoError(t, relay.loadConfig())

	require.Equal(t, []agentcontext.Sharing{SharingSelection}, told)
}

func TestAContextThatHoldsNoCallHasAGateThatShowsNothing(t *testing.T) {
	a, _, _, _ := authorityFixture(t)

	gate := a.callGate(context.Background(), nil)

	require.Equal(t, SharingOff, gate.Sharing())
	require.False(t, gate.PluginOn("plugin"))
	require.False(t, gate.PluginContent("plugin"))
	require.False(t, gate.Sees("plugin", "c1"))
	require.False(t, gate.ReadsResources("plugin", "c1"))
	require.False(t, gate.ReadsTelemetry("plugin", "c1"))
}
