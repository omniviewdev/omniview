package devtools

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// fakeHost is the plugin manager and the dev server manager of a test: the
// plugins and dev server states the test sets, and the calls the service made.
type fakeHost struct {
	mu       sync.Mutex
	plugins  map[string]plugintypes.PluginInfo
	states   map[string]devserver.DevServerState
	problems map[string][]devserver.Problem
	logs     map[string][]devserver.LogEntry
	calls    []string
	// fail makes the call of that name fail: "start", "reload", "stop", "rebuild" or "wait".
	fail map[string]error
	// waiting, when set, is told that WaitReady was entered, which then
	// returns once release is closed.
	waiting chan struct{}
	release chan struct{}
	// gap, when set, runs while ReloadPlugin holds the plugin out of the list,
	// as the manager does between unloading a plugin and loading it again.
	gap func()
}

func newFakeHost(plugins ...plugintypes.PluginInfo) *fakeHost {
	host := &fakeHost{
		plugins:  map[string]plugintypes.PluginInfo{},
		states:   map[string]devserver.DevServerState{},
		problems: map[string][]devserver.Problem{},
		logs:     map[string][]devserver.LogEntry{},
		fail:     map[string]error{},
	}
	for _, plugin := range plugins {
		host.plugins[plugin.ID] = plugin
	}
	return host
}

func (h *fakeHost) record(call string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, call)
	name, _, _ := strings.Cut(call, " ")
	return h.fail[name]
}

func (h *fakeHost) madeCalls() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.calls...)
}

func (h *fakeHost) set(update func(h *fakeHost)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	update(h)
}

func (h *fakeHost) ListPlugins() []plugintypes.PluginInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]plugintypes.PluginInfo, 0, len(h.plugins))
	for _, plugin := range h.plugins {
		out = append(out, plugin)
	}
	return out
}

func (h *fakeHost) GetPlugin(id string) (plugintypes.PluginInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	plugin, ok := h.plugins[id]
	if !ok {
		return plugintypes.PluginInfo{}, fmt.Errorf("plugin '%s' not found", id)
	}
	return plugin, nil
}

func (h *fakeHost) ReloadPlugin(id string) (plugintypes.PluginInfo, error) {
	if err := h.record("reload " + id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	h.mu.Lock()
	plugin, gap := h.plugins[id], h.gap
	if gap != nil {
		delete(h.plugins, id)
	}
	h.mu.Unlock()
	if gap != nil {
		gap()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	plugin.Phase = "Running"
	h.plugins[id] = plugin
	return plugin, nil
}

func (h *fakeHost) StopDevPlugin(id string) error {
	if err := h.record("stop " + id); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	plugin := h.plugins[id]
	plugin.Phase = "Stopped"
	h.plugins[id] = plugin
	delete(h.states, id)
	return nil
}

// StartDevServer starts a dev server of a new generation whose stages are ready.
func (h *fakeHost) StartDevServer(id string) (devserver.DevServerState, error) {
	if err := h.record("start " + id); err != nil {
		return devserver.DevServerState{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.states[id] = ready(id, "g2")
	return h.states[id], nil
}

func (h *fakeHost) GetDevServerState(id string) devserver.DevServerState {
	h.mu.Lock()
	defer h.mu.Unlock()
	if state, ok := h.states[id]; ok {
		return state
	}
	return idle(id)
}

func (h *fakeHost) GetDevServerProblems(id string) []devserver.Problem {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.problems[id]
}

func (h *fakeHost) GetDevServerLogs(id string, count int) []devserver.LogEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	logs := h.logs[id]
	return logs[max(len(logs)-count, 0):]
}

func (h *fakeHost) GetDevServerLogsAfter(id string, after uint64, limit int) ([]devserver.LogEntry, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []devserver.LogEntry
	for _, entry := range h.logs[id] {
		if entry.Seq <= after {
			continue
		}
		if len(out) == limit {
			return out, true
		}
		out = append(out, entry)
	}
	return out, false
}

// RebuildPluginGeneration builds, and reloads where the context has a gate that lets it, as the dev server does.
func (h *fakeHost) RebuildPluginGeneration(ctx context.Context, id, generation string) error {
	if err := h.record("rebuild " + id + " " + generation); err != nil {
		return err
	}
	gate := devserver.ReloadGate(ctx)
	if gate == nil {
		return nil
	}
	release, err := gate()
	if err != nil {
		return err
	}
	defer release()
	return h.record("swap " + id)
}

func (h *fakeHost) WaitReady(ctx context.Context, id, generation string) (devserver.DevServerState, error) {
	err := h.record("wait " + id + " " + generation)
	if err == nil {
		err = ctx.Err()
	}
	if h.waiting != nil {
		h.waiting <- struct{}{}
		select {
		case <-h.release:
		case <-ctx.Done():
			return devserver.DevServerState{}, ctx.Err()
		}
	}
	return h.GetDevServerState(id), err
}

// events records what the service sent to the windows.
type events struct {
	mu   sync.Mutex
	sent []Snapshot
}

func (e *events) emit(name string, data any) {
	snapshot, ok := data.(Snapshot)
	if name != EventChanged || !ok {
		panic(fmt.Sprintf("unexpected event %s %T", name, data))
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sent = append(e.sent, snapshot)
}

func (e *events) snapshots() []Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Snapshot(nil), e.sent...)
}

func newService(t *testing.T, host *fakeHost) (*Service, *events) {
	t.Helper()
	sent := &events{}
	service := New(host, host, sent.emit)
	t.Cleanup(service.Close)
	return service, sent
}

func requireConflict(t *testing.T, err error, detail string) {
	t.Helper()
	var appErr *apperror.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusConflict, appErr.Status)
	assert.Equal(t, detail, appErr.Detail)
}

func ids(snapshot Snapshot) []string {
	out := make([]string, 0, len(snapshot.Plugins))
	for _, plugin := range snapshot.Plugins {
		out = append(out, plugin.ID)
	}
	return out
}

func TestListShowsTheDevelopmentPluginsAndSendsOnlyAChange(t *testing.T) {
	installed := devPlugin("installed", "Installed", "resource")
	installed.DevMode = false
	failed := devPlugin("beta", "Beta", "resource")
	failed.Phase = "Failed"
	failed.LastError = "it did not load"
	host := newFakeHost(devPlugin("zeta", "Zeta", "ui"), devPlugin("alpha", "alpha", "ui"), failed, installed)
	host.states["zeta"] = ready("zeta", "g1")
	service, sent := newService(t, host)

	snapshot := service.List()

	assert.Equal(t, []string{"alpha", "beta", "zeta"}, ids(snapshot))
	assert.Equal(t, PhaseFailed, snapshot.Worst)
	assert.Equal(t, uint64(1), snapshot.Revision)
	require.Len(t, sent.snapshots(), 1)
	assert.Equal(t, snapshot, sent.snapshots()[0])

	assert.Equal(t, uint64(1), service.List().Revision, "nothing changed: the same revision")
	assert.Len(t, sent.snapshots(), 1, "nothing changed: nothing is sent")

	host.set(func(h *fakeHost) {
		state := h.states["zeta"]
		state.ViteStatus = devserver.DevProcessStatusError
		h.states["zeta"] = state
	})
	changed := service.List()
	assert.Equal(t, uint64(2), changed.Revision)
	require.Len(t, sent.snapshots(), 2)
	assert.Equal(t, PhaseFailed, sent.snapshots()[1].Plugins[2].Phase)
}

func TestSubscribersHearOnlyThatPluginsWereLinkedOrUnlinked(t *testing.T) {
	host := newFakeHost(devPlugin("a", "A", "ui"))
	service, _ := newService(t, host)
	heard := 0
	stop := service.Subscribe(func() { heard++ })

	service.List()
	assert.Equal(t, 1, heard, "the first plugin was linked")

	host.set(func(h *fakeHost) { h.states["a"] = ready("a", "g1") })
	service.List()
	assert.Equal(t, 1, heard, "a phase is not a change of the plugins")

	host.set(func(h *fakeHost) { h.plugins["b"] = devPlugin("b", "B", "ui") })
	service.List()
	assert.Equal(t, 2, heard, "a second plugin was linked")

	stop()
	host.set(func(h *fakeHost) { delete(h.plugins, "b") })
	service.List()
	assert.Equal(t, 2, heard, "a subscriber that stopped hears nothing")
}

func TestGetAnswersOnlyForAPluginLinkedForDevelopment(t *testing.T) {
	installed := devPlugin("installed", "Installed", "resource")
	installed.DevMode = false
	service, _ := newService(t, newFakeHost(installed))

	_, err := service.Get("missing")
	var appErr *apperror.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusNotFound, appErr.Status)

	_, err = service.Get("installed")
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusUnprocessableEntity, appErr.Status)
	assert.Equal(t, "Plugin 'installed' is not linked for development.", appErr.Detail)
}

func TestStartRunsTheDevServerLoadsThePluginAndWaitsForItsGeneration(t *testing.T) {
	stopped := devPlugin("p", "Plugin", "ui", "resource")
	stopped.Phase = "Stopped"
	host := newFakeHost(stopped)
	service, _ := newService(t, host)

	plugin, err := service.Start(context.Background(), "p")

	require.NoError(t, err)
	assert.Equal(t, []string{"start p", "reload p", "wait p g2"}, host.madeCalls())
	assert.Equal(t, PhaseReady, plugin.Phase)
	assert.Empty(t, plugin.Busy)
	assert.Equal(t, "g2", plugin.Generation)
}

func TestAnActionThePluginDoesNotOfferRunsNothing(t *testing.T) {
	stopped := devPlugin("stopped", "Stopped", "resource")
	stopped.Phase = "Stopped"
	host := newFakeHost(stopped, devPlugin("running", "Running", "resource"))
	host.states["running"] = ready("running", "g1")
	service, _ := newService(t, host)

	_, err := service.Rebuild(context.Background(), "stopped")
	requireConflict(t, err, "The plugin is stopped: start it first.")

	_, err = service.Start(context.Background(), "running")
	requireConflict(t, err, "The plugin is running: stop it first.")

	_, err = service.Do(context.Background(), Action("launch"), "running")
	require.EqualError(t, err, `unknown action "launch"`)
	assert.Empty(t, host.madeCalls())
}

// A start whose first build fails leaves no dev server. The plugin says why it
// failed and offers start, which works once the source is fixed; a rebuild,
// which has no dev server to build with, is refused.
func TestAFailedStartIsSaidAndTheNextStartClearsIt(t *testing.T) {
	stopped := devPlugin("p", "Plugin", "ui", "resource")
	stopped.Phase = "Stopped"
	host := newFakeHost(stopped)
	host.fail["start"] = errors.New("# example.com/p/pkg\npkg/main.go:3:1: syntax error: unexpected }")
	service, _ := newService(t, host)

	plugin, err := service.Start(context.Background(), "p")

	require.Error(t, err)
	assert.Equal(t, PhaseFailed, plugin.Phase)
	assert.Equal(t, "pkg/main.go:3:1: syntax error: unexpected }", plugin.Error)
	assert.Equal(t, []Action{ActionStart, ActionStop}, actionOrder(plugin))
	assert.Equal(t, PhaseFailed, service.List().Plugins[0].Phase)

	_, err = service.Rebuild(context.Background(), "p")
	requireConflict(t, err, "No dev server runs for the plugin: start it first.")

	host.set(func(h *fakeHost) { delete(h.fail, "start") })
	plugin, err = service.Start(context.Background(), "p")
	require.NoError(t, err)
	assert.Equal(t, PhaseReady, plugin.Phase)
	assert.Empty(t, plugin.Error)
}

// Why an action failed is said of a plugin that is linked: a plugin unlinked
// after a failed start, and linked again, is stopped and not failed.
func TestAFailureIsForgottenWithItsPluginWhenItIsUnlinked(t *testing.T) {
	stopped := devPlugin("p", "Plugin", "ui", "resource")
	stopped.Phase = "Stopped"
	host := newFakeHost(stopped)
	host.fail["start"] = errors.New("pkg/main.go:3:1: syntax error: unexpected }")
	service, _ := newService(t, host)
	_, err := service.Start(context.Background(), "p")
	require.Error(t, err)
	require.Equal(t, PhaseFailed, service.List().Plugins[0].Phase)

	host.set(func(h *fakeHost) { delete(h.plugins, "p") })
	require.Empty(t, service.List().Plugins, "unlinked")
	host.set(func(h *fakeHost) { h.plugins["p"] = stopped })

	linkedAgain, err := service.Get("p")
	require.NoError(t, err)
	assert.Equal(t, PhaseStopped, linkedAgain.Phase)
	assert.Empty(t, linkedAgain.Error)
}

func TestAPluginRunsOneActionAtATime(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "ui", "resource"))
	host.states["p"] = ready("p", "g1")
	host.waiting, host.release = make(chan struct{}), make(chan struct{})
	service, sent := newService(t, host)

	done := make(chan error, 1)
	go func() {
		_, err := service.Rebuild(context.Background(), "p")
		done <- err
	}()
	<-host.waiting

	busy, err := service.Get("p")
	require.NoError(t, err)
	assert.Equal(t, ActionRebuild, busy.Busy)
	assert.Equal(t, []ActionState{
		{Action: ActionRestart, Disabled: "A build is running."}, {Action: ActionRebuild, Disabled: "A build is running."},
		{Action: ActionReload, Disabled: "A build is running."}, {Action: ActionStop, Disabled: "A build is running."},
	}, busy.Actions)
	_, err = service.Reload(context.Background(), "p")
	requireConflict(t, err, "A build is running.")
	_, err = service.Stop(context.Background(), "p")
	requireConflict(t, err, "A build is running.")

	close(host.release)
	require.NoError(t, <-done)
	assert.Equal(t, []string{"rebuild p g1", "wait p g1"}, host.madeCalls(), "the build of the plugin's own generation, and nothing of the refused reload")
	after, err := service.Get("p")
	require.NoError(t, err)
	assert.Empty(t, after.Busy)
	last := sent.snapshots()[len(sent.snapshots())-1]
	assert.Empty(t, last.Plugins[0].Busy, "the windows were told the build ended")
}

func TestARebuildThatFailsAnswersThePluginWithTheError(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	host.states["p"] = ready("p", "g1")
	host.fail["rebuild"] = errors.New("exit status 1")
	service, _ := newService(t, host)

	plugin, err := service.Rebuild(context.Background(), "p")

	require.EqualError(t, err, "exit status 1")
	assert.Equal(t, "p", plugin.ID)
	assert.Equal(t, []string{"rebuild p g1"}, host.madeCalls())
}

func TestReloadAndRestart(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "ui", "resource"))
	host.states["p"] = ready("p", "g1")
	service, _ := newService(t, host)

	_, err := service.Reload(context.Background(), "p")
	require.NoError(t, err)
	assert.Equal(t, []string{"reload p", "wait p g1"}, host.madeCalls())

	plugin, err := service.Restart(context.Background(), "p")
	require.NoError(t, err)
	assert.Equal(t, []string{"reload p", "wait p g1", "stop p", "start p", "reload p", "wait p g2"}, host.madeCalls())
	assert.Equal(t, "g2", plugin.Generation, "a restart is a new development session")

	stopped, err := service.Stop(context.Background(), "p")
	require.NoError(t, err)
	assert.Equal(t, PhaseStopped, stopped.Phase)
}

func TestLogsFollowACursor(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	for seq := range uint64(5) {
		host.logs["p"] = append(host.logs["p"], devserver.LogEntry{Seq: seq + 1, Message: fmt.Sprint("line ", seq+1)})
	}
	service, _ := newService(t, host)

	first, err := service.Logs("p", 0, 2)
	require.NoError(t, err)
	assert.Equal(t, []uint64{1, 2}, seqs(first))
	assert.Equal(t, LogPage{Entries: first.Entries, Next: 2, More: true}, first)

	rest, err := service.Logs("p", first.Next, 10)
	require.NoError(t, err)
	assert.Equal(t, []uint64{3, 4, 5}, seqs(rest))
	assert.False(t, rest.More)

	none, err := service.Logs("p", rest.Next, 10)
	require.NoError(t, err)
	assert.Equal(t, LogPage{Entries: []devserver.LogEntry{}, Next: 5, More: false}, none, "the cursor is kept when no line came")

	one, err := service.Logs("p", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, []uint64{1}, seqs(one), "a page holds one line at least")

	tail, err := service.Tail("p", 2)
	require.NoError(t, err)
	assert.Equal(t, []uint64{4, 5}, seqs(tail))
	assert.Equal(t, uint64(5), tail.Next, "a reader follows the tail from its last line")

	_, err = service.Logs("missing", 0, 10)
	require.Error(t, err)
}

func seqs(page LogPage) []uint64 {
	out := make([]uint64, 0, len(page.Entries))
	for _, entry := range page.Entries {
		out = append(out, entry.Seq)
	}
	return out
}

// Loading a plugin again (a reload, the reload that ends a rebuild) takes its
// record out of the manager's list for a moment. The plugin stays listed, by
// its last record, while its dev server runs; a plugin whose record goes after
// its dev server stopped (unlinked, uninstalled) goes.
func TestAPluginTheManagerLoadsAgainStaysListed(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	host.states["p"] = ready("p", "g1")
	service, _ := newService(t, host)
	heard := 0
	stop := service.Subscribe(func() { heard++ })
	defer stop()
	require.Equal(t, []string{"p"}, ids(service.List()))
	require.Equal(t, 1, heard)

	host.set(func(h *fakeHost) { delete(h.plugins, "p") })
	assert.Equal(t, []string{"p"}, ids(service.List()), "its dev server runs: the manager is loading it again")
	plugin, err := service.Get("p")
	require.NoError(t, err)
	assert.Equal(t, PhaseReady, plugin.Phase)
	assert.Equal(t, 1, heard, "the set of plugins did not change")

	host.set(func(h *fakeHost) {
		installed := devPlugin("p", "Plugin", "resource")
		installed.DevMode = false
		h.plugins["p"] = installed
	})
	assert.Empty(t, service.List().Plugins, "a record no longer linked is the manager's word, whatever its dev server does")
	assert.Equal(t, 2, heard)

	host.set(func(h *fakeHost) { h.plugins["p"] = devPlugin("p", "Plugin", "resource") })
	require.Equal(t, []string{"p"}, ids(service.List()))
	host.set(func(h *fakeHost) {
		delete(h.plugins, "p")
		delete(h.states, "p")
	})
	assert.Empty(t, service.List().Plugins, "unlinked: its dev server stopped before its record went")
	_, err = service.Get("p")
	require.Error(t, err)
	assert.Equal(t, 4, heard)
}

// Stopping, restarting, rebuilding or reloading a plugin drops its pages, so the person is asked first, as from the Plugins page: a no leaves it as it is.
func TestNoDevelopmentActionEndsAPluginBeforeThePersonAllowsIt(t *testing.T) {
	kept := errors.New("kept")
	for action, verb := range map[Action]string{ //nolint:exhaustive // A start ends nothing.
		ActionStop: "Stop plugin", ActionRestart: "Restart plugin", ActionReload: "Reload plugin",
	} {
		host := newFakeHost(devPlugin("p", "Plugin", "ui", "resource"))
		host.states["p"] = ready("p", "g1")
		service, _ := newService(t, host)
		var asked []string
		service.PrepareEnd = func(_ context.Context, id, verb, _ string) (func(), error) {
			asked = append(asked, verb+" "+id)
			return nil, kept
		}

		_, err := service.Do(t.Context(), action, "p")

		require.ErrorIs(t, err, kept, verb)
		require.Equal(t, []string{verb + " p"}, asked)
		require.Empty(t, host.calls, verb)
	}
}

// What the window asks for, a person pressed; what a tool of the relay asks for, none did. The question about what ends is told which.
func TestTheDeveloperToolsSayWhoAsks(t *testing.T) {
	for _, tt := range []struct {
		action Action
		press  func(*ServiceWrapper, context.Context, string) (Plugin, error)
	}{
		{ActionStop, (*ServiceWrapper).Stop}, {ActionRestart, (*ServiceWrapper).Restart},
		{ActionRebuild, (*ServiceWrapper).Rebuild}, {ActionReload, (*ServiceWrapper).Reload},
	} {
		host := newFakeHost(devPlugin("p", "Plugin", "ui", "resource"))
		host.states["p"] = ready("p", "g1")
		service, _ := newService(t, host)
		var person []bool
		service.PrepareEnd = func(ctx context.Context, _, _, _ string) (func(), error) {
			person = append(person, invocation.IsByPerson(ctx))
			return nil, apperror.ForResource(apperror.ConfirmationUnavailableOver("1 terminal"), "request")
		}

		_, err := tt.press(&ServiceWrapper{Service: service}, t.Context(), "p")
		require.Error(t, err)
		answer, err := service.MCPTools().action(tt.action)(t.Context(), []byte(`{"plugin_id":"p"}`))
		require.NoError(t, err, "a tool answers a refusal")
		require.Contains(t, answer.Reply.Content[0].Text, "it would have ended 1 terminal", "the agent is told why")

		require.Equal(t, []bool{true, false}, person, tt.action)
	}
}

// A rebuild asks once it has built: a build that fails ends nothing, and a no is no failure of the plugin's.
func TestARebuildAsksOnlyBeforeItPutsTheBuildInPlace(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "ui", "resource"))
	host.states["p"] = ready("p", "g1")
	service, _ := newService(t, host)
	kept := errors.New("kept")
	var asked []string
	service.PrepareEnd = func(_ context.Context, id, verb, _ string) (func(), error) {
		asked = append(asked, verb+" "+id)
		return nil, kept
	}

	broken := errors.New("broken")
	host.fail["rebuild"] = broken
	_, err := service.Rebuild(t.Context(), "p")
	require.ErrorIs(t, err, broken)
	require.Empty(t, asked)

	delete(host.fail, "rebuild")
	after, err := service.Rebuild(t.Context(), "p")
	require.ErrorIs(t, err, kept)
	require.Equal(t, []string{"Rebuild plugin p"}, asked)
	require.Equal(t, []string{"rebuild p g1", "rebuild p g1"}, host.calls)
	require.Empty(t, after.Error)
}

// A yes may come late, when whoever asked for the action has stopped waiting for it: the action the person allowed runs to its own end.
func TestAnActionAllowedLateIsNotCancelled(t *testing.T) {
	for _, action := range []Action{ActionRestart, ActionReload, ActionRebuild} {
		host := newFakeHost(devPlugin("p", "Plugin", "ui", "resource"))
		host.states["p"] = ready("p", "g1")
		service, _ := newService(t, host)
		ctx, cancel := context.WithCancel(t.Context())
		service.PrepareEnd = func(context.Context, string, string, string) (func(), error) {
			cancel()
			return func() {}, nil
		}

		_, err := service.Do(ctx, action, "p")

		require.NoError(t, err, action)
	}
}
