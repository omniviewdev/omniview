package plugin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

const checksOnlyMeta = `id: rules
name: Rules
version: 1.0.0
capabilities: [checks]
checks:
  packs: [checks/rules.yaml]
`

const widgetCheckPack = `schema: omniview.checks/v1
checks:
  - id: rules/failed
    version: 1.0.0
    title: Widget failed
    category: reliability
    severity: warning
    maturity: stable
    target: {provider: demo, type: widget}
    when: self.facts.status == "failed"
    message: Widget failed
`

func newPackEngine(t *testing.T, pm *pluginManager) *checks.Engine {
	t.Helper()
	return newPackEngineWithSettings(t, pm, memports.NewSettings())
}

func newPackEngineWithSettings(t *testing.T, pm *pluginManager, settings checks.Settings) *checks.Engine {
	t.Helper()
	inputs := memports.NewInputs()
	engine := checks.New(t.Context(), checks.Ports{
		Clock: memports.NewClock(time.Unix(0, 0)), Settings: settings,
		Inputs: inputs, Sink: new(memports.Sink), Redactor: memports.NewRedactor(),
	}, checks.Options{})
	t.Cleanup(func() { require.NoError(t, engine.Close()) })
	connection := checks.Connection{ID: "demo-route", Provider: "demo"}
	inputs.Replace(connection, "widget", memports.Object{
		Key: "first", Durable: true, Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")},
	})
	require.NoError(t, engine.Observe(connection))
	pm.SetCheckPacks(engine, nil)
	return engine
}

func requirePackFindings(t *testing.T, pm *pluginManager, engine *checks.Engine, expected ...string) {
	t.Helper()
	require.ElementsMatch(t, expected, packFindings(t, pm, engine))
}

func packFindings(t *testing.T, pm *pluginManager, engine *checks.Engine) []string {
	t.Helper()
	// Wait for the ordered pack reader before flushing the scans it scheduled.
	// In particular, an assertion of absence must not win a race with the load.
	require.Eventually(t, func() bool {
		pm.packs.mu.Lock()
		defer pm.packs.mu.Unlock()
		return !pm.packs.running
	}, 5*time.Second, 5*time.Millisecond)
	engine.Flush()
	var actual []string
	for finding := range engine.Findings(checks.Query{Connection: "demo-route"}).All() {
		actual = append(actual, finding.Check+"|"+finding.Key)
	}
	return actual
}

func TestCheckPacksFollowEnabledRuntimeAndRejectLateReads(t *testing.T) {
	pm := newTestManager(t)
	engine := newPackEngine(t, pm)
	dir := pm.pluginsRoot.ResolvePath("rules")
	writeBundleFile(t, dir, pluginMetaFile, checksOnlyMeta)
	writeBundleFile(t, dir, "checks/rules.yaml", widgetCheckPack)

	_, err := pm.LoadPlugin("rules", &LoadPluginOptions{ExistingState: &plugintypes.PluginStateRecord{ID: "rules", Enabled: false}})
	require.NoError(t, err)
	requirePackFindings(t, pm, engine)
	_, err = pm.SetPluginEnabled("rules", true)
	require.NoError(t, err)
	requirePackFindings(t, pm, engine) // Enablement alone does not start a plugin.
	info, err := pm.LoadPlugin("rules", nil)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	requirePackFindings(t, pm, engine, "rules/failed|first")

	// A read started on the old runtime may finish after the replacement is live.
	old, packs, report := pm.readCheckPacks("rules")
	require.Len(t, packs, 1)
	lateFailure := old.CollectForcedPhase(lifecycle.PhaseFailed, "old runtime failed")
	writeBundleFile(t, dir, "checks/rules.yaml", strings.Replace(widgetCheckPack, "rules/failed", "rules/replaced", 1))
	_, err = pm.ReloadPlugin("rules")
	require.NoError(t, err)
	requirePackFindings(t, pm, engine, "rules/replaced|first")
	lateFailure.Notify()
	pm.publishCheckPacks("rules", old, packs, report)
	requirePackFindings(t, pm, engine, "rules/replaced|first")

	var notified bool
	pm.emitter = extensionEventFunc(func(event string, _ ...any) {
		if event == "plugin/enablement_changed" {
			notified = true
			for finding := range engine.Findings(checks.Query{}).All() {
				t.Errorf("disabled plugin still owns finding %q at notification", finding.Check)
			}
		}
	})
	_, err = pm.SetPluginEnabled("rules", false)
	require.NoError(t, err)
	require.True(t, notified)
	pm.publishCheckPacks("rules", old, packs, report)
	requirePackFindings(t, pm, engine)
	pm.emitter = testNoopEmitter{}
	_, err = pm.SetPluginEnabled("rules", true)
	require.NoError(t, err)
	_, err = pm.LoadPlugin("rules", nil)
	require.NoError(t, err)
	requirePackFindings(t, pm, engine, "rules/replaced|first")
	require.NoError(t, pm.UnloadPlugin("rules"))
}

// Hold the engine inside publication, after it has read the files but before
// it judges the observed population. No manager lock may span this callback.
type pausedPackSettings struct {
	*memports.Settings
	entered chan struct{}
	resume  chan struct{}
}

func (s *pausedPackSettings) Check(ctx context.Context, connection string, info checks.CheckInfo) (checks.CheckSettings, error) {
	select {
	case s.entered <- struct{}{}:
		<-s.resume
	default:
	}
	return s.Settings.Check(ctx, connection, info)
}

func TestCheckPacksRetireAnInFlightPublication(t *testing.T) {
	pm := newTestManager(t)
	settings := &pausedPackSettings{Settings: memports.NewSettings(), entered: make(chan struct{}, 1), resume: make(chan struct{})}
	engine := newPackEngineWithSettings(t, pm, settings)
	resume := sync.OnceFunc(func() { close(settings.resume) })
	defer resume()
	dir := pm.pluginsRoot.ResolvePath("rules")
	writeBundleFile(t, dir, pluginMetaFile, checksOnlyMeta)
	writeBundleFile(t, dir, "checks/rules.yaml", widgetCheckPack)
	_, err := pm.LoadPlugin("rules", nil)
	require.NoError(t, err)
	select {
	case <-settings.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("pack never reached engine admission")
	}

	machine := pm.records["rules"].StateMachine
	done := make(chan struct{})
	go func() {
		defer close(done)
		machine.ForcePhase(lifecycle.PhaseFailed, "provider failed during admission")
	}()
	require.Eventually(t, func() bool { return machine.Phase() == lifecycle.PhaseFailed }, 2*time.Second, time.Millisecond)
	resume()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("failure did not finish retiring the in-flight check")
	}
	requirePackFindings(t, pm, engine)
	require.NoError(t, pm.UnloadPlugin("rules"))
}

// checkPackOf is a pack of n checks, named for the pack, that all fire on a widget that failed.
func checkPackOf(name string, n int) string {
	header, item, _ := strings.Cut(widgetCheckPack, "checks:\n")
	var text strings.Builder
	text.WriteString(header + "checks:\n")
	for i := range n {
		text.WriteString(strings.Replace(item, "rules/failed", fmt.Sprintf("rules/%s-%d", name, i), 1))
	}
	return text.String()
}

// A plugin ships at most maxChecksPerPlugin checks, in as many packs as hold them, and every check of it judges every object of
// every connection it has. A pack that would take the plugin past it is refused whole, like one that is not valid, and the packs
// before and after it that fit are loaded.
func TestCheckPacksRefuseWhatTakesAPluginPastItsChecks(t *testing.T) {
	pm := newTestManager(t)
	engine := newPackEngine(t, pm)
	dir := pm.pluginsRoot.ResolvePath("rules")
	writeBundleFile(t, dir, pluginMetaFile, strings.Replace(checksOnlyMeta, "[checks/rules.yaml]", "[checks/a.yaml, checks/b.yaml, checks/c.yaml, checks/d.yaml]", 1))
	writeBundleFile(t, dir, "checks/a.yaml", checkPackOf("a", check.MaxChecksPerPack))
	writeBundleFile(t, dir, "checks/b.yaml", checkPackOf("b", check.MaxChecksPerPack-1))
	writeBundleFile(t, dir, "checks/c.yaml", checkPackOf("c", 2))
	writeBundleFile(t, dir, "checks/d.yaml", checkPackOf("d", 1))
	_, err := pm.LoadPlugin("rules", nil)
	require.NoError(t, err)

	// Every check fires on the one widget the engine observes: a finding for each check that was loaded, counted by pack.
	loaded := make(map[string]int)
	for _, line := range packFindings(t, pm, engine) {
		pack, _, _ := strings.Cut(strings.TrimPrefix(line, "rules/"), "-")
		loaded[pack]++
	}
	require.Equal(t, map[string]int{"a": check.MaxChecksPerPack, "b": check.MaxChecksPerPack - 1, "d": 1}, loaded)
	require.NoError(t, pm.UnloadPlugin("rules"))
}

func TestCheckPacksWithdrawOnFailedDeclarationAndUnload(t *testing.T) {
	pm := newTestManager(t)
	engine := newPackEngine(t, pm)
	dir := pm.pluginsRoot.ResolvePath("rules")
	writeBundleFile(t, dir, pluginMetaFile, checksOnlyMeta)
	writeBundleFile(t, dir, "checks/rules.yaml", widgetCheckPack)
	_, err := pm.LoadPlugin("rules", nil)
	require.NoError(t, err)
	requirePackFindings(t, pm, engine, "rules/failed|first")

	writeBundleFile(t, dir, pluginMetaFile, strings.Replace(checksOnlyMeta, "[checks]", "[visuals]", 1))
	_, err = pm.ReloadPlugin("rules")
	require.Error(t, err)
	requirePackFindings(t, pm, engine)
	writeBundleFile(t, dir, pluginMetaFile, checksOnlyMeta)
	_, err = pm.RetryFailedPlugin("rules")
	require.NoError(t, err)
	requirePackFindings(t, pm, engine, "rules/failed|first")
	require.NoError(t, pm.UnloadPlugin("rules"))
	requirePackFindings(t, pm, engine)
}

func TestResourceChecksShareVisualReconciliationAndRetireOnFailure(t *testing.T) {
	pm := newTestManager(t)
	rules := derived.NewEngine(derived.Options{})
	pm.SetVisualPacks(rules)
	engine := newPackEngine(t, pm)
	installPluginFixture(t, pm, "demo", []string{"resource"}, true)
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{}), nil
	}
	dir := pm.pluginsRoot.ResolvePath("demo")
	writeBundleFile(t, dir, pluginMetaFile, `id: demo
name: Demo
version: 1.0.0
capabilities: [resource, checks, visuals]
checks:
  packs: [checks/first.yaml, checks/second.yaml]
visuals:
  packs: [visuals/brand.json]
`)
	writeBundleFile(t, dir, "visuals/brand.json", `{"schema":"`+visuals.PackSchema+`","id":"demo/brand",`+
		`"rules":[{"id":"widget","target":{"provider":"demo","type":"widget"},"style":{"tone":"blue"}}]}`)
	pack := strings.Replace(widgetCheckPack, "rules/failed", "demo/failed", 1)
	writeBundleFile(t, dir, "checks/first.yaml", pack)
	writeBundleFile(t, dir, "checks/second.yaml", strings.Replace(pack, "demo/failed", "demo/second", 1))
	_, err := pm.LoadPlugin("demo", nil)
	require.NoError(t, err)
	requirePackFindings(t, pm, engine, "demo/failed|first", "demo/second|first")
	require.Len(t, rules.Catalog().Packs, 1)
	require.True(t, rules.Catalog().Packs[0].Enabled)

	writeBundleFile(t, dir, "checks/first.yaml", strings.Replace(pack, "self.facts.status", "self.body.status", 1))
	_, err = pm.ReloadPlugin("demo")
	require.NoError(t, err)
	requirePackFindings(t, pm, engine, "demo/second|first")
	pm.records["demo"].StateMachine.ForcePhase(lifecycle.PhaseFailed, "provider failed")
	requirePackFindings(t, pm, engine)
	require.Empty(t, rules.Catalog().Packs)
	require.NoError(t, pm.UnloadPlugin("demo"))
}

func TestLinkedCheckPacksStayInDeclaredBundle(t *testing.T) {
	pm := newTestManager(t)
	engine := newPackEngine(t, pm)
	source, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	writeBundleFile(t, pm.pluginsRoot.ResolvePath("rules"), pluginMetaFile, checksOnlyMeta)
	writeBundleFile(t, source, pluginMetaFile, checksOnlyMeta)
	writeBundleFile(t, source, "checks/rules.yaml", widgetCheckPack)
	_, err = pm.LoadPlugin("rules", &LoadPluginOptions{DevMode: true, DevModePath: source})
	require.NoError(t, err)
	requirePackFindings(t, pm, engine, "rules/failed|first")

	outside := t.TempDir()
	writeBundleFile(t, outside, "escaped.yaml", widgetCheckPack)
	file := filepath.Join(source, "checks", "rules.yaml")
	require.NoError(t, os.Remove(file))
	require.NoError(t, os.Symlink(filepath.Join(outside, "escaped.yaml"), file))
	_, err = pm.ReloadPlugin("rules")
	require.NoError(t, err)
	requirePackFindings(t, pm, engine)
	require.NoError(t, pm.UnloadPlugin("rules"))
}
