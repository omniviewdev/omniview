package profwindow

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/capture"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Limits of the windows (plan 06 section 2.5).
const (
	// DefaultWindow is the length of a window.
	DefaultWindow = 30 * time.Second
	// DefaultMinGap is the least time between the starts of two windows.
	DefaultMinGap = 15 * time.Minute
	// DefaultMaxPerDay is the most windows that start within 24 hours.
	DefaultMaxPerDay = 4
	day              = 24 * time.Hour
)

// File names in the profiles directory. A window writes window-<id>.json first, then its
// profiles as window-<id>-<name>.pb.gz.
const (
	filePrefix = "window-"
	metaSuffix = ".json"
	profSuffix = ".pb.gz"
)

// Why a window was not started.
var (
	// ErrLevel: the consent level is below local.
	ErrLevel = errors.New("profwindow: the consent level is below local")
	// ErrPolicy: the machine policy forbids profiling.
	ErrPolicy = errors.New("profwindow: the machine policy forbids profiling")
	// ErrRate: a window started less than 15 minutes ago, or four started in the last 24 hours.
	ErrRate = errors.New("profwindow: window limit reached")
	// ErrBusy: a window is running.
	ErrBusy = errors.New("profwindow: a window is running")
	// ErrClosed: the manager is closed.
	ErrClosed = errors.New("profwindow: closed")
)

// HostRecorder profiles the host for a window. *capture.Service does, through [capture.Service.AutoHostWindow]: it
// fails when a user's recording holds the profiler or takes it over, and the window is then dropped, so an
// automatic window never delays or shortens a recording.
type HostRecorder interface {
	AutoHostWindow(ctx context.Context, window time.Duration) ([]bundle.CaptureFile, []string, error)
}

// PluginGranter asks a plugin to run its profiler, with mutex and block sampling, until deadline.
// The plugin's profiles reach the host's profile receiver, which keeps them in the profiles
// directory. The grant ends by itself at the deadline.
type PluginGranter interface {
	GrantWindow(ctx context.Context, pluginID string, deadline time.Time) error
}

// Result is a finished window, as the uploader and the window's record see it.
type Result struct {
	ID     string    `json:"id"`
	Reason Reason    `json:"reason"`
	Plugin string    `json:"plugin,omitempty"`
	Start  time.Time `json:"start"`
	// Seconds is the length of the window.
	Seconds int `json:"seconds"`
	// MutexFraction and BlockRate are the sampling the host ran at during the window only.
	MutexFraction int `json:"mutexFraction"`
	BlockRate     int `json:"blockRateNs"`
	// PluginGrant is true when the plugin accepted a WINDOW grant with mutex and block sampling.
	PluginGrant bool `json:"pluginGrant"`
	// Files are the host profiles kept, as file names in the profiles directory.
	Files []string `json:"files"`
	// DeltaProfiles distinguishes completed interval recordings from older lifetime snapshots.
	DeltaProfiles bool     `json:"deltaProfiles,omitempty"`
	Notes         []string `json:"notes,omitempty"`
}

// Uploader sends a finished window. The manager calls it only when the effective level is all.
type Uploader interface {
	Upload(ctx context.Context, dir string, r Result) error
}

// Options configures a [Manager].
type Options struct {
	// Dir is the profiles directory (<hub dir>/profiles). Required.
	Dir string
	// StateFile keeps the starts of the last 24 hours, so the limits hold across restarts. It must be
	// outside every directory the janitor sweeps. Empty keeps them in memory only.
	StateFile string
	// Host profiles the host. Required.
	Host HostRecorder
	// Plugins grants a plugin its window. Nil profiles the host only.
	Plugins PluginGranter
	// Upload sends a finished window at level all. Nil keeps every window local.
	Upload Uploader
	// Level is the effective consent level. Required.
	Level func() privacy.Level
	// Allowed is false when the machine policy forbids profiling. Nil allows it.
	Allowed func() bool
	// Window, MinGap and MaxPerDay default to the plan's limits.
	Window    time.Duration
	MinGap    time.Duration
	MaxPerDay int
	// Now is the clock of the limits. Default time.Now.
	Now func() time.Time
	// OnError receives the errors of writing and uploading. Nil drops them.
	OnError func(error)
}

// Manager runs windows. Its methods are safe for concurrent use.
type Manager struct {
	o Options

	mu      sync.Mutex
	starts  []time.Time // window starts within the last 24 hours, oldest first
	running bool
	closed  bool
	cancel  context.CancelFunc
	ctx     context.Context
	wg      sync.WaitGroup // the dispatcher
	runs    sync.WaitGroup // the windows
	// revoked counts the revocations of consent or policy; a window that saw one is not kept.
	revoked   uint64
	runCancel context.CancelFunc // ends the running window
	triggers  chan Trigger
}

// New returns a Manager. The starts of the windows of the last 24 hours are read back from
// the records in Dir, so a restart does not reset the limits.
func New(o Options) *Manager {
	if o.Window <= 0 {
		o.Window = DefaultWindow
	}
	if o.MinGap <= 0 {
		o.MinGap = DefaultMinGap
	}
	if o.MaxPerDay <= 0 {
		o.MaxPerDay = DefaultMaxPerDay
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	m := &Manager{o: o} //nolint:exhaustruct // the other fields start at their zero values
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.starts = readStarts(o.StateFile, o.Now())
	m.triggers = make(chan Trigger, 1)
	m.wg.Add(1)
	go m.dispatch()
	return m
}

// Submit hands a trigger to the manager and returns at once, for callers that must not block (a span processor).
// The trigger is judged, and its quota recorded, on the manager's own goroutine. A trigger that comes while
// another waits is dropped: the one waiting stands for it.
func (m *Manager) Submit(t Trigger) {
	select {
	case m.triggers <- t:
	default:
	}
}

func (m *Manager) dispatch() {
	defer m.wg.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case t := <-m.triggers:
			_ = m.Request(t)
		}
	}
}

// Revoke tells the manager that consent or the policy was lowered. A window that runs is ended and none of its
// profiles is kept, even if the permission comes back before it would have finished.
func (m *Manager) Revoke() {
	m.mu.Lock()
	m.revoked++
	cancel := m.runCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Request starts a window for t, unless the level, the policy or a limit forbids it. It returns
// at once; the window runs in the background. Its error says why no window started.
func (m *Manager) Request(t Trigger) error {
	if !m.o.Level().AtLeast(privacy.LevelLocal) {
		return ErrLevel
	}
	if m.o.Allowed != nil && !m.o.Allowed() {
		return ErrPolicy
	}
	now := m.o.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.closed:
		return ErrClosed
	case m.running:
		return ErrBusy
	}
	m.starts = slices.DeleteFunc(m.starts, func(s time.Time) bool { return now.Sub(s) >= day })
	if n := len(m.starts); n >= m.o.MaxPerDay || (n > 0 && now.Sub(m.starts[n-1]) < m.o.MinGap) {
		return ErrRate
	}
	m.starts = append(m.starts, now)
	if err := m.saveStartsLocked(); err != nil {
		// A window whose place in the limits is not on disk would not count after a restart.
		m.starts = m.starts[:len(m.starts)-1]
		return err
	}
	m.running = true
	ctx, cancel := context.WithCancel(m.ctx)
	m.runCancel = cancel
	m.runs.Add(1)
	go m.run(ctx, t, now, m.revoked)
	return nil
}

func (m *Manager) saveStartsLocked() error {
	if m.o.StateFile == "" {
		return nil
	}
	return writeStarts(m.o.StateFile, m.starts)
}

// giveBack takes a window that did not run out of the limits.
func (m *Manager) giveBack(start time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.starts = slices.DeleteFunc(m.starts, func(s time.Time) bool { return s.Equal(start) })
	m.fail(m.saveStartsLocked())
}

// Wait returns when no window runs.
func (m *Manager) Wait() { m.runs.Wait() }

// Close ends a running window early, keeping what it has, and refuses new ones.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.cancel()
	m.runs.Wait()
	m.wg.Wait()
}

func (m *Manager) fail(err error) {
	if err != nil && m.o.OnError != nil {
		m.o.OnError(err)
	}
}

func (m *Manager) run(ctx context.Context, t Trigger, start time.Time, revokedAtStart uint64) {
	defer m.runs.Done()
	defer func() {
		m.mu.Lock()
		m.running = false
		m.runCancel = nil
		m.mu.Unlock()
	}()
	begun := time.Now()
	res := Result{
		ID: strconv.FormatInt(start.UnixNano(), 10), Reason: t.Reason, Plugin: t.Plugin, Start: start.UTC(),
		Seconds: int(m.o.Window / time.Second), MutexFraction: capture.MutexFraction, BlockRate: capture.BlockRate, PluginGrant: false, Files: []string{}, Notes: nil,
		DeltaProfiles: false,
	}
	// The record goes first: it holds the window's place in the limits if the app ends meanwhile.
	m.fail(writeMeta(m.o.Dir, res))
	drop := func() { m.fail(os.Remove(metaPath(m.o.Dir, res.ID))) }
	if t.Plugin != "" && m.o.Plugins != nil {
		if err := m.o.Plugins.GrantWindow(ctx, t.Plugin, begun.Add(m.o.Window)); err != nil {
			res.Notes = append(res.Notes, "plugin "+t.Plugin+": "+err.Error())
		} else {
			res.PluginGrant = true
		}
	}
	// The host window ends with the plugin's grant: one deadline, whatever the grant cost.
	files, notes, err := m.o.Host.AutoHostWindow(ctx, max(0, m.o.Window-time.Since(begun)))
	if err != nil {
		// The profiler was taken by a recording, or the app ends: the host never ran this window.
		drop()
		// A plugin that got its grant did profile: its window counts against the limits.
		if !res.PluginGrant {
			m.giveBack(start)
		}
		return
	}
	res.Notes = append(res.Notes, notes...)
	// A level or policy lowered during the window takes the window back, even if it is raised again before the end.
	m.mu.Lock()
	revoked := m.revoked != revokedAtStart
	m.mu.Unlock()
	if revoked || ctx.Err() != nil || !m.o.Level().AtLeast(privacy.LevelLocal) || (m.o.Allowed != nil && !m.o.Allowed()) {
		drop()
		return
	}
	for _, f := range files {
		name := filePrefix + res.ID + "-" + f.Name + profSuffix
		if werr := writeFile(filepath.Join(m.o.Dir, name), f.Data); werr != nil {
			res.Notes = append(res.Notes, "write "+f.Name+": "+werr.Error())
			m.fail(werr)
			continue
		}
		res.Files = append(res.Files, name)
	}
	res.DeltaProfiles = true
	m.fail(writeMeta(m.o.Dir, res))
	if m.o.Upload != nil && m.o.Level() == privacy.LevelAll {
		m.fail(m.o.Upload.Upload(m.ctx, m.o.Dir, res))
	}
}

func metaPath(dir, id string) string { return filepath.Join(dir, filePrefix+id+metaSuffix) }

func writeMeta(dir string, r Result) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(metaPath(dir, r.ID), b)
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// readStarts returns the window starts kept in file within the last 24 hours, oldest first.
// A file that is missing or cannot be read counts for none.
func readStarts(file string, now time.Time) []time.Time {
	if file == "" {
		return nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var all []time.Time
	if json.Unmarshal(raw, &all) != nil {
		return nil
	}
	starts := slices.DeleteFunc(all, func(t time.Time) bool { return t.IsZero() || now.Sub(t) >= day })
	slices.SortFunc(starts, func(a, b time.Time) int { return a.Compare(b) })
	return starts
}

func writeStarts(file string, starts []time.Time) error {
	b, err := json.Marshal(starts)
	if err != nil {
		return err
	}
	return writeFile(file, b)
}
