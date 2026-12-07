package settings

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

type seen struct {
	mu   sync.Mutex
	list []seenChange
}

type seenChange struct {
	plugin string
	set    pkgsettings.ChangeSet
}

func (s *seen) handler(_ context.Context, pluginID string, set pkgsettings.ChangeSet) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = append(s.list, seenChange{pluginID, set})
}

func (s *seen) all() []seenChange {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seenChange(nil), s.list...)
}

func reactiveController(t *testing.T) (*controller, *mockSettingsProvider) {
	t.Helper()
	mock := newMockProvider(map[string]pkgsettings.Setting{
		"paths": {ID: "paths", Value: []any{"a"}, Default: []any{"a"}, Effects: []pkgsettings.Effect{pkgsettings.EffectConnectionDiscovery}},
		"theme": {ID: "theme", Value: "light", Default: "light"},
	})
	ctrl := &controller{
		logger:         logging.NewNop().Named("test"),
		store:          openTestStore(t),
		clients:        map[string]Provider{"p1": mock},
		hydrated:       make(map[string]bool),
		schemaCache:    make(map[string]map[string]pkgsettings.Setting),
		pendingChanges: make(map[string][]pendingChange),
	}
	ctrl.hydratePlugin(t.Context(), "p1", mock, ctrl.logger)
	require.True(t, ctrl.hydrated["p1"])
	t.Cleanup(func() { ctrl.react.retire("p1", true) })
	return ctrl, mock
}

func (c *controller) commitFor(t *testing.T, values map[string]any) {
	t.Helper()
	_, err := c.CommitSettings(t.Context(), "p1", values, func(normalized map[string]any) error {
		return c.store.PatchPluginSettings("p1", normalized)
	})
	require.NoError(t, err)
}

func flushReactions(t *testing.T, c *controller) {
	t.Helper()
	c.react.mu.Lock()
	n := c.react.notifiers["p1"]
	c.react.mu.Unlock()
	if n != nil {
		require.NoError(t, n.Flush(t.Context()))
	}
}

func TestEffectSubscriberIsToldOnlyAboutSettingsThatDeclareIt(t *testing.T) {
	ctrl, _ := reactiveController(t)
	var effect, everything seen
	cancelEffect := ctrl.SubscribeEffect(pkgsettings.EffectConnectionDiscovery, effect.handler)
	defer cancelEffect()
	cancelAny := ctrl.Subscribe("", pkgsettings.AnyKey(), everything.handler)
	defer cancelAny()

	ctrl.commitFor(t, map[string]any{"theme": "dark"})
	flushReactions(t, ctrl)
	require.Empty(t, effect.all(), "a setting that declares no effect drives nothing")
	require.Len(t, everything.all(), 1)

	ctrl.commitFor(t, map[string]any{"paths": []any{"a", "b"}})
	flushReactions(t, ctrl)
	got := effect.all()
	require.Len(t, got, 1)
	require.Equal(t, "p1", got[0].plugin)
	require.Equal(t, []string{"paths"}, got[0].set.Keys())
	change, _ := got[0].set.Get("paths")
	require.Equal(t, []any{"a"}, change.Old)
	require.Equal(t, []any{"a", "b"}, change.New)
}

func TestCommitThatChangesNothingAndHydrationTellNobody(t *testing.T) {
	ctrl, _ := reactiveController(t)
	var all seen
	cancel := ctrl.Subscribe("p1", pkgsettings.AnyKey(), all.handler)
	defer cancel()

	ctrl.commitFor(t, map[string]any{"paths": []any{"a"}, "theme": "light"})
	flushReactions(t, ctrl)
	require.Empty(t, all.all())
}

func TestSubscriptionOfAnotherPluginIsNotCalled(t *testing.T) {
	ctrl, _ := reactiveController(t)
	var other seen
	cancel := ctrl.Subscribe("p2", pkgsettings.AnyKey(), other.handler)
	defer cancel()

	ctrl.commitFor(t, map[string]any{"theme": "dark"})
	flushReactions(t, ctrl)
	require.Empty(t, other.all())
}

// gatedProvider is a plugin whose commit persists under a lock, as the SDK's does, and then lets a test hold the commit
// before it returns: the window in which a later commit overtakes an earlier one.
type gatedProvider struct {
	*mockSettingsProvider
	mu        sync.Mutex
	calls     int
	persisted chan struct{} // receives once per gated commit, when it has persisted
	hold      map[int]chan struct{}
}

func (g *gatedProvider) CommitSettings(ctx context.Context, vals map[string]any, persist pkgsettings.PersistFunc) (pkgsettings.CommitResult, error) {
	g.mu.Lock()
	g.calls++
	call := g.calls
	hold := g.hold[call]
	err := persist(vals)
	for k, v := range vals {
		s := g.settings[k]
		s.Value = v
		g.settings[k] = s
	}
	g.mu.Unlock()
	if err != nil {
		return pkgsettings.CommitResult{}, err
	}
	if hold != nil {
		g.persisted <- struct{}{}
		<-hold
	}
	return pkgsettings.CommitResult{Committed: true, Applied: true}, nil
}

func gatedController(t *testing.T) (*controller, *gatedProvider) {
	t.Helper()
	g := &gatedProvider{
		mockSettingsProvider: newMockProvider(map[string]pkgsettings.Setting{"theme": {ID: "theme", Value: "light", Default: "light"}}),
		persisted:            make(chan struct{}, 4),
		hold:                 map[int]chan struct{}{},
	}
	ctrl := &controller{
		logger:         logging.NewNop().Named("test"),
		store:          openTestStore(t),
		clients:        map[string]Provider{"p1": g},
		hydrated:       make(map[string]bool),
		schemaCache:    make(map[string]map[string]pkgsettings.Setting),
		pendingChanges: make(map[string][]pendingChange),
	}
	ctrl.hydratePlugin(t.Context(), "p1", g, ctrl.logger)
	require.True(t, ctrl.hydrated["p1"])
	t.Cleanup(func() { ctrl.react.retire("p1", true) })
	return ctrl, g
}

// Two commits of one plugin race: the first persists, the second persists and returns, and only then does the first return.
// Whatever order they come back in, the subscriber ends on the value the plugin holds.
func TestCommitsThatReturnOutOfOrderStillDeliverTheFinalValue(t *testing.T) {
	ctrl, g := gatedController(t)
	var all seen
	defer ctrl.Subscribe("p1", pkgsettings.Keys("theme"), all.handler)()
	g.hold[2] = make(chan struct{}) // call 1 was the hydration

	first := make(chan error, 1)
	go func() {
		_, err := ctrl.CommitSettings(t.Context(), "p1", map[string]any{"theme": "a"}, func(v map[string]any) error { return ctrl.store.PatchPluginSettings("p1", v) })
		first <- err
	}()
	<-g.persisted // the first commit persisted and is held
	_, err := ctrl.CommitSettings(t.Context(), "p1", map[string]any{"theme": "b"}, func(v map[string]any) error { return ctrl.store.PatchPluginSettings("p1", v) })
	require.NoError(t, err)
	close(g.hold[2])
	require.NoError(t, <-first)
	flushReactions(t, ctrl)

	got := all.all()
	require.NotEmpty(t, got, "the change was delivered")
	last, _ := got[len(got)-1].set.Get("theme")
	require.Equal(t, "b", last.New, "the last delivery carries the value the plugin holds")
	first0, _ := got[0].set.Get("theme")
	require.Equal(t, "light", first0.Old)
}

// A commit that is still returning when its plugin stops and starts again belongs to the generation that ended: it tells nobody
// of the new one.
func TestACommitOfAnEndedGenerationTellsNoSubscriberOfTheNewOne(t *testing.T) {
	ctrl, g := gatedController(t)
	var all seen
	defer ctrl.Subscribe("p1", pkgsettings.AnyKey(), all.handler)()
	g.hold[2] = make(chan struct{})

	done := make(chan error, 1)
	go func() {
		_, err := ctrl.CommitSettings(t.Context(), "p1", map[string]any{"theme": "stale"}, func(v map[string]any) error { return ctrl.store.PatchPluginSettings("p1", v) })
		done <- err
	}()
	<-g.persisted
	require.NoError(t, ctrl.OnPluginStop("p1", pluginMeta("p1")))
	ctrl.mu.Lock()
	ctrl.clients["p1"] = g
	ctrl.mu.Unlock()
	ctrl.hydratePlugin(t.Context(), "p1", g, ctrl.logger)
	close(g.hold[2])
	require.NoError(t, <-done)
	flushReactions(t, ctrl)

	require.Empty(t, all.all(), "the new generation starts from its own baseline")
}

func TestStoppingAPluginEndsItsRunningHandlerBeforeTheStopReturnsAndStartsNoneAfter(t *testing.T) {
	ctrl, _ := reactiveController(t)
	entered := make(chan struct{})
	var ended atomic.Bool
	var calls atomic.Int32
	cancel := ctrl.Subscribe("p1", pkgsettings.AnyKey(), func(ctx context.Context, _ string, _ pkgsettings.ChangeSet) {
		if calls.Add(1) > 1 {
			return
		}
		close(entered)
		<-ctx.Done() // only the stop releases a handler that waits on the plugin
		ended.Store(true)
	})
	defer cancel()

	ctrl.commitFor(t, map[string]any{"theme": "dark"})
	<-entered
	ctrl.commitFor(t, map[string]any{"theme": "blue"}) // pending behind the running handler
	require.NoError(t, ctrl.OnPluginStop("p1", pluginMeta("p1")))
	require.True(t, ended.Load(), "OnPluginStop returned before the handler did")

	ctrl.react.mu.Lock()
	_, notifier := ctrl.react.notifiers["p1"]
	ctrl.react.mu.Unlock()
	require.False(t, notifier, "a stopped plugin keeps no notifier")
	require.Equal(t, int32(1), calls.Load(), "the pending change was dropped with the plugin")
}

func TestSubscriptionSurvivesPluginRestart(t *testing.T) {
	ctrl, mock := reactiveController(t)
	var all seen
	cancel := ctrl.Subscribe("", pkgsettings.AnyKey(), all.handler)
	defer cancel()
	ctrl.commitFor(t, map[string]any{"theme": "dark"})
	flushReactions(t, ctrl)
	require.Len(t, all.all(), 1)

	require.NoError(t, ctrl.OnPluginStop("p1", pluginMeta("p1")))
	ctrl.mu.Lock()
	ctrl.clients["p1"] = mock
	ctrl.mu.Unlock()
	ctrl.hydratePlugin(t.Context(), "p1", mock, ctrl.logger)
	ctrl.commitFor(t, map[string]any{"theme": "green"})
	flushReactions(t, ctrl)
	require.Len(t, all.all(), 2, "the restarted plugin reaches the existing subscription")
	last, _ := all.all()[1].set.Get("theme")
	require.Equal(t, "dark", last.Old, "the baseline after the restart is the stored value, not a change")
}
