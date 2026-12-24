package devserver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// ============================================================================
// Mock: PluginReloader
// ============================================================================

type mockPluginReloader struct {
	mu           sync.Mutex
	callCount    int
	lastPluginID string
	err          error // configurable error to return
}

func (m *mockPluginReloader) ReloadPlugin(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.callCount++
	m.lastPluginID = id
	return m.err
}

func (m *mockPluginReloader) getCallCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.callCount
}

// ============================================================================
// Mock: PluginRef
// ============================================================================

type mockPluginRef struct {
	devMode bool
	devPath string
	err     error
}

func (m *mockPluginRef) GetDevPluginInfo(_ string) (bool, string, error) {
	return m.devMode, m.devPath, m.err
}

// ============================================================================
// Callback recorders (thread-safe)
// ============================================================================

type statusRecorder struct {
	mu    sync.Mutex
	calls []statusCall
}

type statusCall struct {
	pluginID string
	state    DevServerState
}

func (r *statusRecorder) record(pluginID string, state DevServerState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, statusCall{pluginID: pluginID, state: state})
}

func (r *statusRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *statusRecorder) last() statusCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls[len(r.calls)-1]
}

type logRecorder struct {
	mu    sync.Mutex
	calls []logCall
}

type logCall struct {
	pluginID string
	entries  []LogEntry
}

func (r *logRecorder) record(pluginID string, entries []LogEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, logCall{pluginID: pluginID, entries: entries})
}

func (r *logRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *logRecorder) last() logCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls[len(r.calls)-1]
}

type errorRecorder struct {
	mu    sync.Mutex
	calls []errorCall
}

type errorCall struct {
	pluginID string
	errors   []Problem
}

func (r *errorRecorder) record(pluginID string, errors []Problem) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, errorCall{pluginID: pluginID, errors: errors})
}

// ============================================================================
// Test instance factory
// ============================================================================

// newTestInstance creates a DevServerInstance wired to callback recorders.
// Returns (instance, statusRecorder, logRecorder).
func newTestInstance(t *testing.T, pluginID string) (*DevServerInstance, *statusRecorder, *logRecorder) {
	t.Helper()

	sr := &statusRecorder{}
	lr := &logRecorder{}
	er := &errorRecorder{}

	inst := NewDevServerInstance(
		context.Background(),
		logging.NewNop(),
		pluginID,
		t.TempDir(),
		15173,
		BuildOpts{},
		nil,
		appstate.NewTestService(t).Plugins(),
		sr.record,
		lr.record,
		er.record,
	)

	return inst, sr, lr
}

func managedSourceFixture(t *testing.T, id string) string {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	requireMetadata := fmt.Sprintf("id: %s\nname: Fixture\nversion: 1.0.0\ncapabilities:\n  - ui\n", id)
	if err := os.WriteFile(filepath.Join(directory, "plugin.yaml"), []byte(requireMetadata), 0600); err != nil {
		t.Fatal(err)
	}
	return directory
}

// installFixtureOf gives a linked plugin the installation that a saved development link
// refers to: a link whose installation is gone is refused, not treated as a new source.
func installFixtureOf(t *testing.T, mgr *DevServerManager, id, source string) {
	t.Helper()
	metadata, err := os.ReadFile(filepath.Join(source, "plugin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	directory := mgr.pluginsRoot.ResolvePath(id)
	if err = os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "plugin.yaml"), metadata, 0600); err != nil {
		t.Fatal(err)
	}
}

func startFixtureWatcher(t *testing.T, gw *goWatcherProcess) error {
	t.Helper()
	metadata := fmt.Sprintf("id: %s\nname: Watch fixture\nversion: 1.0.0\ncapabilities:\n  - resource\n", gw.pluginID)
	if err := os.WriteFile(filepath.Join(gw.devPath, "plugin.yaml"), []byte(metadata), 0600); err != nil {
		t.Fatal(err)
	}
	return gw.Start()
}
