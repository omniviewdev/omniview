package settings

import (
	"context"
	"sync"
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

func TestNoHandlerRunsAfterThePluginStops(t *testing.T) {
	ctrl, _ := reactiveController(t)
	entered := make(chan struct{})
	var after, ended sync.WaitGroup
	after.Add(1)
	ended.Add(1)
	var calls int
	var mu sync.Mutex
	cancel := ctrl.Subscribe("p1", pkgsettings.AnyKey(), func(ctx context.Context, _ string, _ pkgsettings.ChangeSet) {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			close(entered)
			<-ctx.Done() // the stop releases a handler that waits on the plugin
			ended.Done()
		}
	})
	defer cancel()

	ctrl.commitFor(t, map[string]any{"theme": "dark"})
	<-entered
	ctrl.commitFor(t, map[string]any{"theme": "blue"}) // pending behind the running handler
	require.NoError(t, ctrl.OnPluginStop("p1", pluginMeta("p1")))
	ended.Wait() // OnPluginStop returned, so the handler has returned

	// the plugin is gone: a late commit result must not revive a handler
	ctrl.publishIfRunning("p1", pkgsettings.NewChangeSet(map[string]pkgsettings.Change{"theme": {Old: "blue", New: "red"}}))
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 1, calls)
	after.Done()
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
