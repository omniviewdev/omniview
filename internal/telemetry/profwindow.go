package telemetry

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/budgets"
	"github.com/omniviewdev/omniview/internal/telemetry/profwindow"
	"github.com/omniviewdev/omniview/perf"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// bindingBudgetID is the budget of perf/budgets.yaml that a binding trigger compares the p95 of binding calls with.
// windowStateFile is where the window starts of the last 24 hours are kept, under the hub directory.
const windowStateFile = "profwindows.json"

const bindingBudgetID = "binding-p95"

// bindingBudget returns the binding-p95 budget of this machine's tier, or 0 when the file has none for it.
// The file is read once. The window's trigger reads the host's own binding.handle spans, which are shorter than the
// page's view of a call, so a window opens a little later than the page's p95 would say.
var bindingBudget = sync.OnceValue(func() time.Duration { //nolint:gochecknoglobals // read once from an embedded file
	f, err := budgets.Parse(perf.Budgets)
	if err != nil {
		return 0
	}
	tier := Machine().PerfTier()
	for _, b := range f.Budgets {
		if b.ID == bindingBudgetID {
			return time.Duration(b.Tiers[tier] * float64(time.Millisecond))
		}
	}
	return 0
})

func newWindowWatcher() *profwindow.Watcher {
	return profwindow.NewWatcher(profwindow.WatcherOptions{BindingBudget: bindingBudget, Now: nil})
}

// NewProfilingWindows makes the manager of the triggered profiling windows (package profwindow) and connects the
// service's triggers to it: a stall, a binding p95 over the tier's budget, and three slow interactions. host profiles
// the host (the slowness capture does) and plugins gives a plugin its window; either may be nil for a host
// that has none. Windows run at level local and above, unless the machine policy forbids profiling; their profiles stay
// in <hub dir>/profiles, and no upload is connected (the gateway has no route for profiles yet). The caller
// closes the manager at shutdown. It returns nil when the service has no hub directory.
func (s *Service) NewProfilingWindows(host profwindow.HostRecorder, plugins profwindow.PluginGranter) *profwindow.Manager {
	dir := s.HubDir()
	if dir == "" || host == nil {
		return nil
	}
	m := profwindow.New(profwindow.Options{
		Dir: filepath.Join(dir, ProfilesDirName),
		// Outside profiles/, which the janitor sweeps and the plugins' pushes fill.
		StateFile: filepath.Join(dir, windowStateFile),
		Host:      host,
		Plugins:   plugins,
		Upload:    nil,
		Level:     func() privacy.Level { return privacy.Level(s.Config().Level().Level) },
		Allowed:   func() bool { return s.Policy().Profiling },
		// The plan's limits.
		Window: 0, MinGap: 0, MaxPerDay: 0, Now: nil,
		OnError: s.hubError,
	})
	s.windows.SetSink(m.Submit)
	// Lowering the level takes back a window that runs.
	s.OnLevel(func(state LevelState) {
		if !privacy.Level(state.Level).AtLeast(privacy.LevelLocal) {
			m.Revoke()
		}
	})
	return m
}
