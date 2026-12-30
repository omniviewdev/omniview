package devtools

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

const (
	// EventChanged is emitted when the snapshot changes. Payload: Snapshot.
	EventChanged = "plugin/devtools/changed"
	// MaxLogPage is the most lines one read returns: a dev server keeps no more.
	MaxLogPage = devserver.DefaultLogBufferSize
	// readyTimeout bounds how long an action waits for the plugin to be ready.
	readyTimeout = 2 * time.Minute
	// settleWindow gathers the changes one lifecycle step makes in a burst (a
	// build moves several stages in turn) into one snapshot.
	settleWindow = 25 * time.Millisecond
)

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[Snapshot](EventChanged)
}

// Plugins is what the service needs of the plugin manager.
type Plugins interface {
	ListPlugins() []plugintypes.PluginInfo
	GetPlugin(id string) (plugintypes.PluginInfo, error)
	ReloadPlugin(id string) (plugintypes.PluginInfo, error)
	StopDevPlugin(id string) error
}

// DevServers is what the service needs of the dev server manager.
type DevServers interface {
	StartDevServer(id string) (devserver.DevServerState, error)
	GetDevServerState(id string) devserver.DevServerState
	GetDevServerProblems(id string) []devserver.Problem
	GetDevServerLogs(id string, count int) []devserver.LogEntry
	GetDevServerLogsAfter(id string, after uint64, limit int) ([]devserver.LogEntry, bool)
	RebuildPluginGeneration(ctx context.Context, id, generation string) error
	WaitReady(ctx context.Context, id, generation string) (devserver.DevServerState, error)
}

// LogPage is a page of a plugin's development output.
type LogPage struct {
	Entries []devserver.LogEntry `json:"entries"`
	// Next is the cursor for the lines after these: the number of the last
	// one, or the cursor that was asked with when none came.
	Next uint64 `json:"next"`
	// More says the host already holds lines after Next.
	More bool `json:"more"`
}

// Service is the development plugins, their lifecycle and their output.
type Service struct {
	plugins Plugins
	dev     DevServers
	emit    func(name string, data any)
	// PrepareEnd asks the person about what the end of a plugin's process would lose, running operations and unsaved changes, before an action
	// that ends it. An error means that it must not end; the returned function follows the end. Nil asks nothing. The context says whether a
	// person asked for the action (invocation.ByPerson). Set during native composition.
	PrepareEnd func(ctx context.Context, pluginID, verb, do string) (func(), error)

	// refreshMu makes one snapshot at a time, so revisions follow the order
	// the snapshots were made in.
	refreshMu sync.Mutex
	mu        sync.Mutex
	last      Snapshot
	timer     *time.Timer
	// busy is the action running for each plugin.
	busy map[string]Action
	// failures is why the last action failed, for a plugin it left without a
	// running dev server, whose state then has nothing to say of it.
	failures map[string]string
	// known is the last record of each development plugin the manager listed.
	// Loading a plugin again (a reload, and the reload that ends a rebuild)
	// takes its record out of the manager's list for a moment; the plugin is
	// described from this record meanwhile (linked).
	known     map[string]plugintypes.PluginInfo
	listeners map[int]func()
	nextID    int
}

// New returns the service. emit sends an event to the windows (nil: none).
func New(plugins Plugins, dev DevServers, emit func(name string, data any)) *Service {
	if emit == nil {
		emit = func(string, any) {}
	}
	return &Service{
		plugins:   plugins,
		dev:       dev,
		emit:      emit,
		refreshMu: sync.Mutex{},
		mu:        sync.Mutex{},
		last:      Snapshot{Revision: 0, Plugins: nil, Worst: ""},
		timer:     nil,
		busy:      map[string]Action{},
		failures:  map[string]string{},
		known:     map[string]plugintypes.PluginInfo{},
		listeners: map[int]func(){},
		nextID:    0,
	}
}

// List returns every development plugin as it is now.
func (s *Service) List() Snapshot {
	return s.refresh()
}

// Get returns one development plugin as it is now.
func (s *Service) Get(id string) (Plugin, error) {
	s.mu.Lock()
	busy, failure := s.busy[id], s.failures[id]
	last, wasKnown := s.known[id]
	s.mu.Unlock()
	info, err := s.plugins.GetPlugin(id)
	if err != nil {
		if !wasKnown || !s.loadingAgain(id, busy) {
			return Plugin{}, apperror.PluginNotFound(id)
		}
		info = last
	}
	if !info.DevMode {
		return Plugin{}, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity,
			"Not linked for development", fmt.Sprintf("Plugin '%s' is not linked for development.", id))
	}
	return describe(info, s.dev.GetDevServerState(id), s.dev.GetDevServerProblems(id), busy, failure), nil
}

// loadingAgain reports whether a plugin the manager no longer lists is being
// loaded again rather than gone: an action of the service runs for it, or its
// dev server still runs. Unlinking or uninstalling a plugin stops its dev
// server before its record goes; a reload keeps it running.
func (s *Service) loadingAgain(id string, busy Action) bool {
	return busy != "" || s.dev.GetDevServerState(id).Mode == devserver.DevServerModeManaged
}

// Changed tells the service that the host changed something it reads. The
// snapshot is made again once the burst of changes settles, and sent to the
// windows when it differs.
func (s *Service) Changed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		return
	}
	s.timer = time.AfterFunc(settleWindow, func() {
		s.mu.Lock()
		s.timer = nil
		s.mu.Unlock()
		s.refresh()
	})
}

// Subscribe calls changed after the set of development plugins changed (one
// was linked, unlinked or renamed), and answers the function that stops it.
func (s *Service) Subscribe(changed func()) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.nextID
	s.nextID++
	s.listeners[id] = changed
	return func() {
		s.mu.Lock()
		delete(s.listeners, id)
		s.mu.Unlock()
	}
}

// Close stops the timer of a pending snapshot.
func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

// refresh makes the snapshot again. It is sent to the windows when it changed,
// and the subscribers are told when the set of plugins did; both happen after
// the snapshot is made, so a subscriber may read it again at once. Two
// refreshes may send their snapshots in either order: a reader keeps the one
// with the higher revision.
func (s *Service) refresh() Snapshot {
	snapshot, changed, listeners := s.remake()
	if changed {
		s.emit(EventChanged, snapshot)
	}
	for _, listener := range listeners {
		listener()
	}
	return snapshot
}

func (s *Service) remake() (Snapshot, bool, []func()) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	listed := s.plugins.ListPlugins()
	s.mu.Lock()
	busy, failures, known := maps.Clone(s.busy), maps.Clone(s.failures), s.known
	s.mu.Unlock()
	records := linked(listed, known, func(id string) bool { return s.loadingAgain(id, busy[id]) })
	plugins := make([]Plugin, 0, len(records))
	for id, info := range records {
		plugins = append(plugins, describe(info, s.dev.GetDevServerState(id), s.dev.GetDevServerProblems(id), busy[id], failures[id]))
	}
	worst := order(plugins)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.known = records
	// Why an action failed is said of a plugin that is linked: one that was unlinked and is linked again later starts with no failure.
	for id := range s.failures {
		if _, ok := records[id]; !ok && s.busy[id] == "" {
			delete(s.failures, id)
		}
	}
	previous := s.last
	changed := previous.Revision == 0 || !reflect.DeepEqual(plugins, previous.Plugins)
	if changed {
		s.last = Snapshot{Revision: previous.Revision + 1, Plugins: plugins, Worst: worst}
	}
	var listeners []func()
	if changed && !slices.Equal(identities(previous.Plugins), identities(plugins)) {
		listeners = slices.Collect(maps.Values(s.listeners))
	}
	return s.last, changed, listeners
}

// linked is every development plugin's record, by ID: those the manager
// lists, and those it knew that the manager lists no more while it loads them
// again. The plugin is linked all along: dropping it for that moment would
// withdraw its agent tools, and the relay would retire the very call that
// reloads it.
func linked(listed []plugintypes.PluginInfo, known map[string]plugintypes.PluginInfo, loadingAgain func(id string) bool) map[string]plugintypes.PluginInfo {
	records := make(map[string]plugintypes.PluginInfo, len(known))
	present := make(map[string]bool, len(listed))
	for _, info := range listed {
		present[info.ID] = true
		if info.DevMode {
			records[info.ID] = info
		}
	}
	for id, info := range known {
		if !present[id] && loadingAgain(id) {
			records[id] = info
		}
	}
	return records
}

// identities are what a list of plugins says of which plugins there are.
func identities(plugins []Plugin) []string {
	out := make([]string, 0, len(plugins))
	for _, plugin := range plugins {
		out = append(out, plugin.ID+"\x00"+plugin.Name)
	}
	return out
}

// ============================================================================
// Actions
// ============================================================================

// Start starts the dev server and the build of a plugin that has none (it is
// stopped, or its start failed), loads it and waits until every stage it
// needs is ready.
func (s *Service) Start(ctx context.Context, id string) (Plugin, error) {
	return s.run(ctx, id, ActionStart, s.start)
}

// Stop stops a plugin and keeps it linked.
func (s *Service) Stop(ctx context.Context, id string) (Plugin, error) {
	return s.run(ctx, id, ActionStop, func(context.Context, string) error {
		return s.plugins.StopDevPlugin(id)
	})
}

// Restart stops a plugin and starts it again: a new dev server, a new build.
func (s *Service) Restart(ctx context.Context, id string) (Plugin, error) {
	return s.run(ctx, id, ActionRestart, func(ctx context.Context, id string) error {
		if err := s.plugins.StopDevPlugin(id); err != nil {
			return err
		}
		return s.start(ctx, id)
	})
}

// Rebuild builds a plugin's backend again, reloads it and waits until it is
// ready. A build that fails is the error; its problems are the plugin's.
func (s *Service) Rebuild(ctx context.Context, id string) (Plugin, error) {
	return s.run(ctx, id, ActionRebuild, func(ctx context.Context, id string) error {
		generation := s.dev.GetDevServerState(id).Generation
		if err := s.dev.RebuildPluginGeneration(ctx, id, generation); err != nil {
			return err
		}
		return s.waitReady(ctx, id, generation)
	})
}

// Reload loads a plugin again from what is built, with no build.
func (s *Service) Reload(ctx context.Context, id string) (Plugin, error) {
	return s.run(ctx, id, ActionReload, func(ctx context.Context, id string) error {
		state := s.dev.GetDevServerState(id)
		if _, err := s.plugins.ReloadPlugin(id); err != nil {
			return err
		}
		if state.Mode != devserver.DevServerModeManaged {
			return nil
		}
		return s.waitReady(ctx, id, state.Generation)
	})
}

// Do runs one action of a plugin.
func (s *Service) Do(ctx context.Context, action Action, id string) (Plugin, error) {
	switch action {
	case ActionStart:
		return s.Start(ctx, id)
	case ActionStop:
		return s.Stop(ctx, id)
	case ActionRestart:
		return s.Restart(ctx, id)
	case ActionRebuild:
		return s.Rebuild(ctx, id)
	case ActionReload:
		return s.Reload(ctx, id)
	}
	return Plugin{}, fmt.Errorf("unknown action %q", action)
}

// start is the canonical start of the development control service: the dev
// server first, the plugin loaded when the dev server alone does not make it
// ready, then the plugin's own generation awaited.
func (s *Service) start(ctx context.Context, id string) error {
	state, err := s.dev.StartDevServer(id)
	if err != nil {
		return err
	}
	info, err := s.plugins.GetPlugin(id)
	if err != nil {
		return err
	}
	if !state.Ready || info.Phase != "Running" {
		if _, err = s.plugins.ReloadPlugin(id); err != nil {
			return err
		}
	}
	return s.waitReady(ctx, id, state.Generation)
}

// waitReady waits for a generation to be ready, for as long as an action waits: the time starts here, after whatever a person was asked.
func (s *Service) waitReady(ctx context.Context, id, generation string) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	_, err := s.dev.WaitReady(ctx, id, generation)
	return err
}

// run runs one action of a plugin when the plugin offers it, holding the
// plugin busy meanwhile, and answers the plugin as the action left it.
func (s *Service) run(ctx context.Context, id string, action Action, do func(context.Context, string) error) (Plugin, error) {
	current, err := s.Get(id)
	if err != nil {
		return Plugin{}, err
	}
	if reason := unavailable(current, action); reason != "" {
		return current, apperror.New(apperror.TypeValidation, http.StatusConflict,
			fmt.Sprintf("Cannot %s %s", action, current.Name), reason)
	}
	// Every action but a start ends the plugin's process, and with it its pages. A no is no failure of the plugin's.
	if s.PrepareEnd != nil && action != ActionStart {
		asking := ctx
		ask := func() (func(), error) {
			return s.PrepareEnd(asking, id, strings.ToUpper(string(action[:1]))+string(action[1:])+" plugin", string(action))
		}
		if action == ActionRebuild {
			// Asked between the build and the reload: a build that fails ends nothing.
			ctx = devserver.WithReloadGate(ctx, ask)
		} else {
			release, endErr := ask()
			if endErr != nil {
				return current, endErr
			}
			defer release()
		}
		// What a person allowed runs to its own end, whether or not whoever asked for it still waits.
		ctx = context.WithoutCancel(ctx)
	}
	s.mu.Lock()
	if running := s.busy[id]; running != "" {
		s.mu.Unlock()
		return current, apperror.New(apperror.TypeValidation, http.StatusConflict,
			fmt.Sprintf("Cannot %s %s", action, current.Name), busyWord(running))
	}
	s.busy[id] = action
	delete(s.failures, id)
	s.mu.Unlock()
	s.Changed()

	err = do(ctx, id)

	// A failure is said of a plugin that no dev server runs: while one runs its state is the authority on the plugin, and a failure kept for later would say a
	// plugin failed that the developer fixed, once something other than this service stops the dev server.
	leftRunning := err != nil && s.dev.GetDevServerState(id).Mode == devserver.DevServerModeManaged
	s.mu.Lock()
	delete(s.busy, id)
	if err != nil && action != ActionStop && !leftRunning {
		s.failures[id] = summary(err.Error())
	}
	s.mu.Unlock()
	s.refresh()
	after, getErr := s.Get(id)
	if getErr != nil {
		return Plugin{}, errors.Join(err, getErr)
	}
	return after, err
}

// anyLinked says whether a plugin is linked for development, from the snapshot the service holds: it asks the host's lists once, and the host's events keep the
// snapshot current (the subscribers are told when the set of plugins changes), so a reader that asks often, as the agent tools do each time the relay's tools
// change, costs the host nothing.
func (s *Service) anyLinked() bool {
	s.mu.Lock()
	revision, count := s.last.Revision, len(s.last.Plugins)
	s.mu.Unlock()
	if revision == 0 {
		return len(s.List().Plugins) > 0
	}
	return count > 0
}

// unavailable says why a plugin does not offer an action now; empty when it does.
func unavailable(plugin Plugin, action Action) string {
	startable := false
	for _, offered := range plugin.Actions {
		if offered.Action == action {
			return offered.Disabled
		}
		startable = startable || offered.Action == ActionStart
	}
	switch {
	case plugin.Phase == PhaseStopped:
		return "The plugin is stopped: start it first."
	case startable:
		return "No dev server runs for the plugin: start it first."
	}
	return "The plugin is running: stop it first."
}

// ============================================================================
// Output
// ============================================================================

// Logs returns at most limit lines a plugin's development wrote after the
// line numbered after; after 0 reads from the oldest line kept.
func (s *Service) Logs(id string, after uint64, limit int) (LogPage, error) {
	if _, err := s.Get(id); err != nil {
		return LogPage{}, err
	}
	entries, more := s.dev.GetDevServerLogsAfter(id, after, clampLimit(limit))
	return page(entries, after, more), nil
}

// Tail returns the last limit lines a plugin's development wrote.
func (s *Service) Tail(id string, limit int) (LogPage, error) {
	if _, err := s.Get(id); err != nil {
		return LogPage{}, err
	}
	return page(s.dev.GetDevServerLogs(id, clampLimit(limit)), 0, false), nil
}

// Problems returns a plugin's problems, in the order they are shown.
func (s *Service) Problems(id string) ([]devserver.Problem, error) {
	plugin, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	return plugin.Problems, nil
}

func clampLimit(limit int) int {
	return min(max(limit, 1), MaxLogPage)
}

func page(entries []devserver.LogEntry, after uint64, more bool) LogPage {
	if entries == nil {
		entries = []devserver.LogEntry{}
	}
	next := after
	if len(entries) > 0 {
		next = entries[len(entries)-1].Seq
	}
	return LogPage{Entries: entries, Next: next, More: more}
}
