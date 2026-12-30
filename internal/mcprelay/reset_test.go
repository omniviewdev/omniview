package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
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

// owner is the plugin that a saved name was recorded for: mostly the one that has the tool now, sometimes one that had the name before.
func (p randomPolicy) owner(tool ToolInfo) string {
	return pick(p, tool.PluginID, tool.PluginID, tool.PluginID, "former-plugin")
}

func (p randomPolicy) overrides() map[string]ToolOverride {
	out := map[string]ToolOverride{}
	for _, tool := range p.tools {
		override := ToolOverride{Enabled: pick(p, nil, nil, new(true), new(false)), Confirm: pick(p, nil, nil, new(true), new(false)), Owner: p.owner(tool)}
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
			reads.Tools, reads.Owners[tool.MCPName] = append(reads.Tools, tool.MCPName), p.owner(tool)
		}
		if pick(p, true, false) {
			mixed.Tools, mixed.Owners[tool.MCPName] = append(mixed.Tools, tool.MCPName), p.owner(tool)
		}
	}
	cfg.UserPresets = map[string]UserPreset{readPreset: reads, mixedPreset: mixed}
	cfg.LegacyConnections = map[string]map[string]ConnectionPolicy{}
	listed := map[string][]resource.ConnectionIdentity{}
	for _, tool := range p.tools {
		plugin := tool.PluginID
		if _, done := cfg.Connections[plugin]; done {
			continue
		}
		// "old" is a former id of "one", whose row may restrict it, and whose preset none the person may have lifted there.
		one := p.row()
		one.NoneAnswered = pick(p, nil, nil, []string{"old"})
		cfg.Connections[plugin] = map[string]ConnectionPolicy{"one": one, "two": p.row(), "owned": p.row(), "old": p.row()}
		listed[plugin] = []resource.ConnectionIdentity{{ID: "one", Stated: pick(p, true, false), FormerIDs: pick(p, nil, []string{"old"}), Added: false, Manual: false}, {ID: "two", Stated: false, FormerIDs: nil, Added: false, Manual: false}}
		cfg.BorrowedConnections[plugin] = map[string]map[string]ConnectionPolicy{"lender": {"one": p.row()}}
		cfg.LegacyConnections[plugin] = map[string]ConnectionPolicy{"two": p.row()}
		cfg.Connections["lender"] = map[string]ConnectionPolicy{}
	}
	cfg.ids = viewOf(listed)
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
		for _, id := range []string{"one", "two", "old", "new"} {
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

// unlistedTools are tools of a plugin that is not listed when the reset runs, as copies of a read tool and of another one: the
// reset is told nothing of them, and they are asked about afterwards.
func unlistedTools(read, write ToolInfo) []ToolInfo {
	var out []ToolInfo
	for name, tool := range map[string]ToolInfo{"gone_read": read, "gone_write": write, "gone_list": read, "gone_run": write} {
		tool.PluginID, tool.MCPName, tool.Scope = "gone", name, ScopeConnection
		if name == "gone_list" || name == "gone_run" {
			tool.Scope = ScopePlugin
		}
		out = append(out, tool)
	}
	slices.SortFunc(out, func(a, b ToolInfo) int { return strings.Compare(a.MCPName, b.MCPName) })
	return out
}

// listedTools are the tools of the harness, those of them that read-only gives, and one that it does not.
func listedTools(t *testing.T, h *harness) ([]ToolInfo, []ToolInfo, ToolInfo) {
	t.Helper()
	h.relay.mu.Lock()
	defer h.relay.mu.Unlock()
	tools := slices.Clone(h.relay.catalog)
	var reads []ToolInfo
	var write ToolInfo
	for _, tool := range tools {
		if tool.agentPolicy().TrustedReadOnly() {
			reads = append(reads, tool)
		} else {
			write = tool
		}
	}
	require.NotEmpty(t, reads, "the control: there are read tools")
	require.Less(t, len(reads), len(tools), "the control: there are others")
	return tools, reads, write
}

// Against the old policy, whose global preset alone is set to read-only where it was none: the reset may not leave an agent with
// anything that this one does not give, on any connection, listed or not, for any tool, of a listed plugin or not.
func TestAResetOpensNothingAndLeavesAgentsNothingToChange(t *testing.T) {
	h := newHarness(t)
	tools, listedReads, write := listedTools(t, h)
	tools = append(tools, unlistedTools(listedReads[0], write)...)
	reads := map[string]bool{}
	for _, tool := range tools {
		if tool.agentPolicy().TrustedReadOnly() {
			reads[tool.MCPName] = true
		}
	}

	for seed := range 2000 {
		cfg := randomPolicy{random: rand.New(rand.NewPCG(uint64(seed), 1)), tools: tools}.config()
		old := cfg.clone()
		if old.Global.Preset == actions.PresetNone {
			old.Global.Preset = actions.PresetReadOnly
		}
		was := answers(&old, tools)
		after := cfg.clone()

		h.relay.mu.Lock()
		after.resetToReadOnly(h.relay.readTools())
		h.relay.mu.Unlock()

		require.Contains(t, []string{actions.PresetReadOnly, actions.PresetNone}, after.Global.Preset)
		require.False(t, after.GraphReads)
		for where, got := range answers(&after, tools) {
			name, _, _ := strings.Cut(where, " ")
			if got.enabled {
				message := fmt.Sprintf("seed %d: %s", seed, where)
				require.True(t, reads[name], "%s: agents may change things", message)
				require.True(t, was[where].enabled, "%s: was refused", message)
				require.True(t, got.confirm || !was[where].confirm, "%s: a confirmation was waived", message)
			}
		}
		// Nothing is left to reset, but for a preset none under which nothing is turned on: that one opens the read tools.
		expected := after.clone()
		if after.Global.Preset == actions.PresetNone && !slices.ContainsFunc(slices.Collect(maps.Values(after.Global.ToolOverrides)), func(o ToolOverride) bool {
			return o.Enabled != nil && *o.Enabled
		}) {
			expected.Global.Preset = actions.PresetReadOnly
		}
		again := after.clone()
		h.relay.mu.Lock()
		require.Zero(t, again.resetToReadOnly(h.relay.readTools()), "seed %d", seed)
		h.relay.mu.Unlock()
		first, err := json.Marshal(expected)
		require.NoError(t, err)
		second, err := json.Marshal(again)
		require.NoError(t, err)
		require.JSONEq(t, string(first), string(second), "seed %d", seed)
	}
}

// A preset of the person's leaves the preset none with the read tools that it gave turned on: a plugin that is listed only later
// opens nothing.
func TestAResetOfAPresetOfYoursKeepsTheReadsItGaveAndOpensNoneLater(t *testing.T) {
	h := newHarness(t)
	tools, reads, write := listedTools(t, h)
	require.GreaterOrEqual(t, len(reads), 2, "the control: one that the preset gives, and one that it leaves out")
	given := reads[0]
	gone := unlistedTools(given, write)
	cfg := DefaultConfig("token")
	mine := UserPreset{Tools: []string{given.MCPName, write.MCPName}, Owners: map[string]string{given.MCPName: given.PluginID, write.MCPName: write.PluginID}}
	cfg.UserPresets = map[string]UserPreset{"Mine": mine}
	cfg.Global.Preset = "Mine"
	cfg.Connections = map[string]map[string]ConnectionPolicy{given.PluginID: {"one": {Policy: Policy{Preset: "Mine", ToolOverrides: map[string]ToolOverride{}}}}}
	open := func(c *Config, tool ToolInfo, connection string) bool {
		if tool.Scope != ScopeConnection {
			return c.GlobalEnabled(tool)
		}
		return c.ConnectionEnabled(tool.PluginID, connection, tool)
	}

	h.relay.mu.Lock()
	cfg.resetToReadOnly(h.relay.readTools())
	h.relay.mu.Unlock()

	require.Equal(t, actions.PresetNone, cfg.Global.Preset)
	require.Equal(t, actions.PresetNone, cfg.Connections[given.PluginID]["one"].Preset)
	for _, connection := range []string{"one", "two"} {
		require.True(t, open(&cfg, given, connection), "%s on %s: the preset gave it", given.MCPName, connection)
		for _, tool := range append(slices.Clone(tools), gone...) {
			if tool.MCPName != given.MCPName {
				require.False(t, open(&cfg, tool, connection), "%s on %s", tool.MCPName, connection)
			}
		}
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

func TestTheResetQuestionSaysWhatBecomesOfThePreset(t *testing.T) {
	for name, test := range map[string]struct {
		choose func(t *testing.T, h *harness)
		says   string
		after  string
	}{
		"none": {
			choose: func(t *testing.T, h *harness) {
				require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, actions.PresetNone))
			},
			says: "Your preset was None, so the read tools open.", after: actions.PresetReadOnly,
		},
		"graph reads on": {
			choose: func(t *testing.T, h *harness) {
				require.NoError(t, h.service.SetGraphReads(h.settingsCtx, true))
			},
			says: "Graph reads are turned off.", after: actions.PresetReadOnly,
		},
		"one of yours": {
			choose: func(t *testing.T, h *harness) {
				require.NoError(t, h.service.SaveUserPreset(h.settingsCtx, "Mine"))
			},
			says: "A preset of your own becomes None with its read tools on.", after: actions.PresetNone,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			person := &askedBroker{answer: true}
			h.relay.broker = person.broker()
			test.choose(t, h)
			asked := len(person.questions())

			require.NoError(t, h.service.ResetAgentTools(h.settingsCtx))

			question := person.questions()[asked]
			open, _, _ := strings.Cut(question.Message, "\n\n")
			require.Contains(t, open, test.says)
			require.Contains(t, open, "Wider presets and tool choices are removed.")
			require.Equal(t, test.after, question.Target.Scope["after"])
			require.Equal(t, test.after, h.service.configView().GlobalPreset)
		})
	}
}

// A logout or a restart comes while a quit drains the relay: the pass that Wails then makes is on the main thread, which the
// drain waits for to take a copied credential off the clipboard. That pass does it itself and does not wait for the drain.
func TestALogoutDuringADrainDoesNotWaitForIt(t *testing.T) {
	h := newHarness(t)
	_, _, cleared := copyTwice(t, h)
	entered, mainThread := make(chan struct{}), make(chan struct{})
	var removals atomic.Int32
	notifierOf(h.relay).onClear = func() {
		if removals.Add(1) == 1 {
			close(entered)
			<-mainThread
		}
	}
	drained := make(chan error)
	go func() { drained <- h.service.ServiceShutdown() }()
	<-entered

	require.NoError(t, h.service.ServiceShutdown())

	require.Len(t, cleared(), 1, "the credential is off the clipboard before the application goes")
	close(mainThread)
	require.NoError(t, <-drained)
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
