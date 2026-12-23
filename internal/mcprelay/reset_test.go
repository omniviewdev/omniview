package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// "Reset agent tools to read-only": nothing anywhere lets agents change things afterwards, and nothing that was refused is opened.

const (
	readPreset  = "Reads"
	mixedPreset = "Mixed"
)

type randomPolicy struct {
	random *rand.Rand
	tools  []ToolInfo
}

func pick[T any](p randomPolicy, from ...T) T { return from[p.random.IntN(len(from))] }

func (p randomPolicy) overrides() map[string]ToolOverride {
	out := map[string]ToolOverride{}
	for _, tool := range p.tools {
		override := ToolOverride{Enabled: pick(p, nil, nil, new(true), new(false)), Confirm: pick(p, nil, nil, new(true), new(false)), Owner: tool.PluginID}
		if !override.empty() {
			out[tool.MCPName] = override
		}
	}
	return out
}

func (p randomPolicy) row() ConnectionPolicy {
	var row ConnectionPolicy
	row.Access = pick(p, actions.AccessInherit, actions.AccessAllowed, actions.AccessBlocked)
	row.Preset = pick(p, "", "", actions.PresetAll, actions.PresetReadOnly, actions.PresetNone, readPreset, mixedPreset)
	row.ToolOverrides = p.overrides()
	return row
}

func (p randomPolicy) config() Config {
	cfg := DefaultConfig("token")
	cfg.GraphReads = pick(p, true, false)
	cfg.BlockConnectionsByDefault = pick(p, true, false)
	cfg.Global.Preset = pick(p, actions.PresetAll, actions.PresetReadOnly, actions.PresetNone, readPreset, mixedPreset)
	cfg.Global.ToolOverrides = p.overrides()
	reads, mixed := UserPreset{Owners: map[string]string{}}, UserPreset{Owners: map[string]string{}}
	for _, tool := range p.tools {
		if tool.agentPolicy().TrustedReadOnly() && pick(p, true, false) {
			reads.Tools, reads.Owners[tool.MCPName] = append(reads.Tools, tool.MCPName), tool.PluginID
		}
		if pick(p, true, false) {
			mixed.Tools, mixed.Owners[tool.MCPName] = append(mixed.Tools, tool.MCPName), tool.PluginID
		}
	}
	cfg.UserPresets = map[string]UserPreset{readPreset: reads, mixedPreset: mixed}
	cfg.LegacyConnections = map[string]map[string]ConnectionPolicy{}
	for _, tool := range p.tools {
		plugin := tool.PluginID
		if _, done := cfg.Connections[plugin]; done {
			continue
		}
		cfg.Connections[plugin] = map[string]ConnectionPolicy{"one": p.row(), "two": p.row(), "owned": p.row()}
		cfg.BorrowedConnections[plugin] = map[string]map[string]ConnectionPolicy{"lender": {"one": p.row()}}
		cfg.LegacyConnections[plugin] = map[string]ConnectionPolicy{"two": p.row()}
		cfg.Connections["lender"] = map[string]ConnectionPolicy{}
	}
	return cfg
}

type answer struct{ enabled, confirm bool }

// answers is what the policy says of every tool everywhere it can be asked of it.
func answers(c *Config, tools []ToolInfo) map[string]answer {
	out := map[string]answer{}
	for _, tool := range tools {
		if tool.Scope != ScopeConnection {
			out[tool.MCPName] = answer{enabled: c.GlobalEnabled(tool), confirm: c.Confirm(tool.PluginID, "", tool)}
			continue
		}
		for _, id := range []string{"one", "two", "new"} {
			out[tool.MCPName+" on "+id] = answer{enabled: c.ConnectionEnabled(tool.PluginID, id, tool), confirm: c.Confirm(tool.PluginID, id, tool)}
		}
		for _, id := range []string{"one", "two", "new"} {
			borrowed := tool
			borrowed.ConnectionOwner = "lender"
			out[tool.MCPName+" borrowed on "+id] = answer{enabled: c.ConnectionEnabled(tool.PluginID, id, borrowed), confirm: c.Confirm(tool.PluginID, id, borrowed)}
		}
	}
	return out
}

func TestAResetOpensNothingAndLeavesAgentsNothingToChange(t *testing.T) {
	h := newHarness(t)
	h.relay.mu.Lock()
	tools := append([]ToolInfo(nil), h.relay.catalog...)
	h.relay.mu.Unlock()
	reads := map[string]bool{}
	var readNames []string
	for _, tool := range tools {
		if tool.agentPolicy().TrustedReadOnly() {
			reads[tool.MCPName] = true
			readNames = append(readNames, tool.MCPName)
		}
	}
	require.NotEmpty(t, readNames, "the control: there are read tools")
	require.Less(t, len(readNames), len(tools), "the control: there are others")

	for seed := range 300 {
		cfg := randomPolicy{random: rand.New(rand.NewPCG(uint64(seed), 1)), tools: tools}.config()
		before := answers(&cfg, tools)
		globalNone := cfg.Global.Preset == actions.PresetNone
		after := cfg.clone()

		after.resetToReadOnly(readNames)

		require.Equal(t, actions.PresetReadOnly, after.Global.Preset)
		require.False(t, after.GraphReads)
		for where, got := range answers(&after, tools) {
			name := where
			for _, tool := range tools {
				if len(where) >= len(tool.MCPName) && where[:len(tool.MCPName)] == tool.MCPName && (len(where) == len(tool.MCPName) || where[len(tool.MCPName)] == ' ') {
					name = tool.MCPName
				}
			}
			was := before[where]
			message := fmt.Sprintf("seed %d: %s", seed, where)
			if got.enabled {
				require.True(t, reads[name], "%s: agents may change things", message)
				require.True(t, was.enabled || globalNone, "%s: was refused", message)
				require.True(t, got.confirm || !was.confirm || !was.enabled, "%s: a confirmation was waived", message)
			}
		}
		// Nothing is left to reset.
		again := after.clone()
		require.Zero(t, again.resetToReadOnly(readNames), "seed %d", seed)
		first, err := json.Marshal(after)
		require.NoError(t, err)
		second, err := json.Marshal(again)
		require.NoError(t, err)
		require.JSONEq(t, string(first), string(second), "seed %d", seed)
	}
}

// The reset the person asks for: restrictions stay, and the question says how many connections change.
func TestAResetKeepsWhatRestrictsAndSaysHowManyConnectionsChange(t *testing.T) {
	h := newHarnessWith(t, func(o *Options) {
		o.WatchBorrowedRoute = func(ctx context.Context, _, _, _ string) context.Context { return ctx }
		o.BorrowedConnections = func(_ context.Context, consumer, owner string, _ bool) ([]sdktypes.Connection, error) {
			if consumer == "flux" && owner == "kubernetes" {
				return []sdktypes.Connection{{ID: "prod", Name: "Production"}}, nil
			}
			return nil, nil
		}
	})
	s, ctx := h.service, h.settingsCtx
	prod := Scope{PluginID: "kubernetes", ConnectionID: "prod"}
	borrowed := Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "prod"}
	require.NoError(t, s.ApplyPreset(ctx, prod, actions.PresetAll))
	require.NoError(t, s.SetToolOverride(ctx, prod, "alpha_ping", ToolOverride{Enabled: new(false)}))
	require.NoError(t, s.ApplyPreset(ctx, borrowed, actions.PresetAll))
	require.NoError(t, s.SetToolOverride(ctx, borrowed, "alpha_ping", ToolOverride{Confirm: new(true)}))
	view := s.configView()
	require.Equal(t, 2, view.WiderConnections)
	person := &askedBroker{answer: true}
	h.relay.broker = person.broker()

	require.NoError(t, s.ResetAgentTools(ctx))

	h.relay.mu.Lock()
	own := h.relay.cfg.scopedPolicy(prod)
	lent := h.relay.cfg.scopedPolicy(borrowed)
	h.relay.mu.Unlock()
	require.Equal(t, actions.PresetReadOnly, own.Preset)
	require.Equal(t, actions.PresetReadOnly, lent.Preset)
	require.False(t, *own.ToolOverrides["alpha_ping"].Enabled)
	require.True(t, *lent.ToolOverrides["alpha_ping"].Confirm)
	require.Equal(t, "2", person.questions()[0].Target.Scope["connections that change"])
	require.Zero(t, s.configView().WiderConnections)
}

// A document from before borrowed connections were decided for their owner holds rows that a loan is still to carry.
func TestSavedChoicesOfRowsStillToBeCarriedAreCounted(t *testing.T) {
	cfg := DefaultConfig("token")
	cfg.LegacyConnections = map[string]map[string]ConnectionPolicy{"kubernetes": {"gone": {Policy: Policy{ToolOverrides: map[string]ToolOverride{"a": {Enabled: new(true)}}}}}}
	require.Equal(t, 1, cfg.toolChoices())
}

// The clipboard: who takes the credential off it.
func copyTwice(t *testing.T, h *harness) (*[]bool, *[]func(), func() []string) {
	t.Helper()
	notifier := notifierOf(h.relay)
	notifier.setClipboard(func(string) bool { return true })
	stops, due := &[]bool{}, &[]func(){}
	h.relay.after = func(_ time.Duration, run func()) func() {
		i := len(*stops)
		*stops, *due = append(*stops, false), append(*due, run)
		return func() { (*stops)[i] = true }
	}
	require.NoError(t, h.service.CopyClientSetup(h.settingsCtx, ClientSetupClaude))
	require.NoError(t, h.service.CopyClientSetup(h.settingsCtx, ClientSetupToken))
	return stops, due, notifier.clearedTexts
}

func TestASecondCopyReplacesTheFirstWaitAndQuittingTakesItOff(t *testing.T) {
	h := newHarness(t)
	stops, due, cleared := copyTwice(t, h)
	require.Equal(t, []bool{true, false}, *stops)
	require.Empty(t, cleared())

	require.NoError(t, h.relay.ServiceShutdown())

	require.Len(t, cleared(), 1)
	(*due)[1]() // the wait that ran out as the application quit
	require.Len(t, cleared(), 1)
}

// The wait that ran out holds the removal until the main thread takes it, and quitting is on the main thread.
func TestQuittingDoesNotWaitForARemovalThatIsUnderWay(t *testing.T) {
	h := newHarness(t)
	_, due, _ := copyTwice(t, h)
	entered, release := make(chan struct{}), make(chan struct{})
	notifierOf(h.relay).onClear = func() {
		close(entered)
		<-release
	}
	removed := make(chan struct{})
	go func() {
		defer close(removed)
		(*due)[1]()
	}()
	<-entered

	require.NoError(t, h.relay.ServiceShutdown())

	close(release)
	<-removed
}

func TestACopyThatEndsAfterTheRelayStoppedIsTakenOffAtOnce(t *testing.T) {
	h := newHarness(t)
	h.relay.after = func(time.Duration, func()) func() { return func() {} }
	require.NoError(t, h.relay.ServiceShutdown())

	h.relay.holdCopied("secret")

	require.Equal(t, []string{"secret"}, notifierOf(h.relay).clearedTexts())
}

// A save that failed left the document behind what is in force: the same choice again must save it, or say that it could not.
func TestAChoiceMadeAgainSavesWhatCouldNotBeSaved(t *testing.T) {
	h := newHarness(t)
	store := &documentStore{}
	store.failing.Store(true)
	h.relay.store = store
	block := func() error { return h.service.SetBlockConnectionsByDefault(h.settingsCtx, true) }
	require.ErrorContains(t, block(), "could not be saved")

	require.ErrorContains(t, block(), "could not be saved")

	store.failing.Store(false)
	require.NoError(t, block())
	var document Config
	found, err := store.LoadMCPRelayConfig(&document)
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, document.BlockConnectionsByDefault)
	saves := store.saves.Load()
	require.NoError(t, block())
	require.Equal(t, saves, store.saves.Load(), "and once it is saved, nothing is saved again")
}

func TestOneConnectionsBlockAndGraphReadsOffHoldWhenTheyCannotBeSaved(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.service.SetGraphReads(h.settingsCtx, true))
	store := &documentStore{}
	store.failing.Store(true)
	h.relay.store = store
	prod := Scope{PluginID: "kubernetes", ConnectionID: "prod"}

	require.ErrorContains(t, h.service.SetConnectionAccess(h.settingsCtx, prod.PluginID, "", prod.ConnectionID, actions.AccessBlocked), "could not be saved")
	cfg := relaySettingsConfig(h.relay)
	require.False(t, cfg.ConnectionAccess("kubernetes", "prod"))
	require.ErrorContains(t, h.service.SetGraphReads(h.settingsCtx, false), "could not be saved")
	require.False(t, h.service.configView().GraphReads)
}
