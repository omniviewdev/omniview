package window

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gatedSettingsHost holds native creation while other requests enter the service.
// Its callback models a UI-thread lifecycle hook during creation.
type gatedSettingsHost struct {
	*fakeHost
	entered chan struct{}
	release chan struct{}
}

func (h *gatedSettingsHost) createWindow(spec windowSpec, sink windowEventSink) nativeWindow {
	close(h.entered)
	<-h.release
	sink.windowVisibilityChanged(spec.Name, true)
	return h.fakeHost.createWindow(spec, sink)
}

func TestSettingsConcurrentOpenCreatesOneNativeWindow(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	host := &gatedSettingsHost{fakeHost: h.host, entered: make(chan struct{}), release: make(chan struct{})}
	h.service.host = host
	const requests = 24
	results := make(chan string, requests)
	errors := make(chan error, requests)
	var workers sync.WaitGroup
	for range requests {
		workers.Add(1)
		go func() {
			defer workers.Done()
			name, err := h.service.OpenSettings("")
			results <- name
			errors <- err
		}()
	}
	select {
	case <-host.entered:
	case <-time.After(time.Second):
		t.Fatal("settings creation never started")
	}
	assert.Equal(t, uint64(1), h.service.GetSettingsState().RequestID)
	close(host.release)
	done := make(chan struct{})
	go func() { workers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("settings creation deadlocked with lifecycle callback")
	}
	for range requests {
		require.NoError(t, <-errors)
		assert.Equal(t, SettingsWindowName, <-results)
	}
	require.Len(t, h.host.specs, 1)
	assert.Equal(t, KindSettings, h.host.specs[0].Kind)
	assert.Equal(t, uint64(1), h.service.GetSettingsState().RequestID)
	assert.Equal(t, requests, h.native(SettingsWindowName).activations)
}

func TestSettingsRequestsPreserveAcceptedLocationAndDraftWindow(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	name, err := h.service.OpenSettings("")
	require.NoError(t, err)
	assert.Equal(t, SettingsState{RequestID: 1, Target: "/settings?category=general", Visible: true}, h.service.GetSettingsState())
	native := h.native(name)
	require.NoError(t, h.service.SetSettingsLocation("/settings?category=appearance", 1))
	require.NoError(t, h.service.Close(name))
	assert.False(t, h.service.GetSettingsState().Visible)
	assert.Same(t, native, h.native(name))
	assert.Len(t, h.service.List(t.Context()), 2)
	assert.Empty(t, h.emitter.eventsNamed(EventWindowClosed))
	_, err = h.service.OpenSettings("")
	require.NoError(t, err)
	assert.Equal(t, SettingsState{RequestID: 1, Target: "/settings?category=appearance", Visible: true}, h.service.GetSettingsState())
	for _, id := range []uint64{2, 3} {
		_, err = h.service.OpenSettings("/settings?plugin=example")
		require.NoError(t, err)
		assert.Equal(t, id, h.service.GetSettingsState().RequestID)
	}
	require.NoError(t, h.service.SetSettingsLocation("/settings?category=stale", 2))
	assert.Equal(t, "/settings?plugin=example", h.service.GetSettingsState().Target)
	require.NoError(t, h.service.SetSettingsLocation("/settings?plugin=accepted", 3))
	assert.Equal(t, "/settings?plugin=accepted", h.service.GetSettingsState().Target)
	assert.Len(t, h.host.specs, 1)
	events := h.emitter.eventsNamed(EventSettingsState)
	require.NotEmpty(t, events)
	foundHidden := false
	for _, event := range events {
		if !event.data.(SettingsState).Visible {
			foundHidden = true
		}
	}
	assert.True(t, foundHidden)
}

func TestSettingsLocationRaceRejectsOldRequest(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	_, err := h.service.OpenSettings("/settings?category=general")
	require.NoError(t, err)
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		_, openErr := h.service.OpenSettings("/settings?category=appearance")
		assert.NoError(t, openErr)
	}()
	go func() {
		defer workers.Done()
		assert.NoError(t, h.service.SetSettingsLocation("/settings?category=old", 1))
	}()
	workers.Wait()
	assert.Equal(t, SettingsState{RequestID: 2, Target: "/settings?category=appearance", Visible: true}, h.service.GetSettingsState())
}

func TestSettingsRejectsNonLocalTargetsWithoutChangingWindow(t *testing.T) {
	for _, target := range []string{"/plugins", "/settings-other", "/settings/plugin", "https://example.test/settings", "//example.test/settings"} {
		t.Run(target, func(t *testing.T) {
			h := newTestHarness(t, "", time.Second)
			before := h.service.GetSettingsState()
			name, err := h.service.OpenSettings(target)
			require.Error(t, err)
			assert.Empty(t, name)
			assert.Equal(t, before, h.service.GetSettingsState())
			assert.Empty(t, h.host.specs)

			name, err = h.service.OpenSettings("/settings?category=general")
			require.NoError(t, err)
			require.NoError(t, h.service.HideSettings())
			before = h.service.GetSettingsState()
			activations := h.native(name).activations
			_, err = h.service.OpenSettings(target)
			require.Error(t, err)
			require.Error(t, h.service.SetSettingsLocation(target, before.RequestID))
			assert.Equal(t, before, h.service.GetSettingsState())
			assert.Equal(t, activations, h.native(name).activations)
			assert.Len(t, h.host.specs, 1)
		})
	}
}

func TestSettingsRetainsLocalTargetsWithQueriesAndFragments(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	for _, target := range []string{"/settings", "/settings/", "/settings?category=general", "/settings#section", "/settings/?category=general#section"} {
		name, err := h.service.OpenSettings(target)
		require.NoError(t, err)
		assert.Equal(t, SettingsWindowName, name)
		assert.Equal(t, target, h.service.GetSettingsState().Target)
		assert.True(t, h.service.GetSettingsState().Visible)
	}
	assert.Len(t, h.host.specs, 1)
}

func TestSettingsExcludedFromSessionAndTransfer(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	_, err := h.service.OpenSettings("")
	require.NoError(t, err)
	require.ErrorIs(t, h.service.SaveState(t.Context(), SettingsWindowName, "draft", `{}`), ErrInvalidState)
	assert.NotContains(t, h.service.ListStates(), SettingsWindowName)
	snapshot := h.service.snapshotSession()
	assert.NotContains(t, snapshot.States, SettingsWindowName)
	assert.Empty(t, snapshot.Windows)
	_, err = h.service.Open(OpenRequest{Kind: KindSettings})
	assert.ErrorIs(t, err, ErrInvalidKind)
	_, err = h.service.Open(OpenRequest{Kind: KindWorkspace, HasPosition: true, AnchorWindow: SettingsWindowName})
	assert.ErrorIs(t, err, ErrInvalidDrag)
	assert.ErrorIs(t, h.service.MoveToPointer(SettingsWindowName, 10, 10), ErrInvalidDrag)
	assert.ErrorIs(t, h.service.BeginDrag(DragBegin{SessionID: "settings-drag", SourceWindow: SettingsWindowName}), ErrInvalidDrag)
	h.setGeometry(MainWindowName, Bounds{X: 0, Y: 0, Width: 500, Height: 500}, 500, 500)
	h.setGeometry(SettingsWindowName, Bounds{X: 600, Y: 0, Width: 500, Height: 500}, 500, 500)
	h.service.mu.Lock()
	assert.Empty(t, h.service.registry.dropTargetAt(MainWindowName, 650, 100))
	h.service.mu.Unlock()
	// As its close does (hideOnClose): hidden, and said to be put away.
	h.native(SettingsWindowName).Hide()
	h.service.windowPutAway(SettingsWindowName, true)
	assert.False(t, h.service.GetSettingsState().Visible)
	require.NoError(t, h.service.ServiceShutdown())
	assert.True(t, h.service.shutdownStarted())
	_, err = h.service.OpenSettings("")
	assert.Error(t, err)
}

func TestSettingsNeverRestoredIncludingOrphanSlots(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	h.service.restoreWindows(persistedSession{
		Windows: []persistedWindow{{Name: SettingsWindowName, Kind: KindSettings}, {Name: "old-settings", Kind: KindSettings}},
		States:  map[string]map[string]string{SettingsWindowName: {"draft": `{}`}, "old-settings": {"draft": `{}`}},
	})
	assert.Len(t, h.service.List(t.Context()), 1)
	assert.Empty(t, h.service.pendingRestores)
	assert.NotContains(t, h.service.snapshotSession().States, SettingsWindowName)
	assert.NotContains(t, h.service.snapshotSession().States, "old-settings")
}

func TestSettingsGeometryClampsToWorkArea(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	h.host.workArea = &Bounds{X: 100, Y: 50, Width: 900, Height: 550}
	_, err := h.service.OpenSettings("")
	require.NoError(t, err)
	require.Len(t, h.host.specs, 1)
	assert.Equal(t, 900, h.host.specs[0].Width)
	assert.Equal(t, 550, h.host.specs[0].Height)
	assert.Equal(t, &screenPosition{X: 100, Y: 50}, h.host.specs[0].Position)
}

func assertSettingsPreferredSize(t *testing.T, width, height int) {
	t.Helper()
	h := newTestHarness(t, "", time.Second)
	area := Bounds{X: 100, Y: 50, Width: 1600, Height: 1000}
	h.host.workArea = &area
	_, err := h.service.OpenSettings("")
	require.NoError(t, err)
	require.Len(t, h.host.specs, 1)
	spec := h.host.specs[0]
	assert.Equal(t, width, spec.Width)
	assert.Equal(t, height, spec.Height)
	assert.Equal(t, &screenPosition{X: area.X + (area.Width-width)/2, Y: area.Y + (area.Height-height)/2}, spec.Position)
}

func TestSettingsPrewarmIsHiddenEverywhere(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	h.service.prewarmSettings()

	require.Len(t, h.host.specs, 1)
	assert.Equal(t, KindSettings, h.host.specs[0].Kind)
	native := h.native(SettingsWindowName)
	assert.Zero(t, native.activated(), "created, never shown")
	assert.False(t, native.IsVisible())
	assert.Equal(t, SettingsState{RequestID: 0, Target: "", Visible: false}, h.service.GetSettingsState(), "no request has been made")
	assert.Empty(t, h.emitter.eventsNamed(EventSettingsState), "the page is told nothing")
	assert.Equal(t, []Info{
		{Name: MainWindowName, Kind: KindWorkspace, Focused: true},
		{Name: SettingsWindowName, Kind: KindSettings, Focused: false},
	}, h.service.List(t.Context()), "the person is still in main")
	changed := h.emitter.eventsNamed(EventWindowsChanged)
	require.Len(t, changed, 1)
	event, ok := changed[0].data.(WindowsChangedEvent)
	require.True(t, ok)
	assert.Equal(t, h.service.List(t.Context()), event.Windows)

	snapshot := h.service.snapshotSession()
	assert.NotContains(t, snapshot.States, SettingsWindowName)
	assert.Empty(t, snapshot.Windows)
	assert.NotContains(t, h.service.ListStates(), SettingsWindowName)

	h.setGeometry(MainWindowName, Bounds{X: 0, Y: 0, Width: 500, Height: 500}, 500, 500)
	h.setGeometry(SettingsWindowName, Bounds{X: 600, Y: 0, Width: 500, Height: 500}, 500, 500)
	h.service.mu.Lock()
	assert.Empty(t, h.service.registry.topmostAt(650, 100), "a hidden window takes no drop")
	h.service.mu.Unlock()

	h.service.prewarmSettings()
	assert.Len(t, h.host.specs, 1, "a second prewarm creates nothing")

	_, err := h.service.OpenSettings("")
	require.NoError(t, err)
	assert.Len(t, h.host.specs, 1, "the open takes the window that is there")
	assert.Equal(t, 1, native.activated())
	assert.Equal(t, SettingsState{RequestID: 1, Target: "/settings?category=general", Visible: true}, h.service.GetSettingsState())
	for _, info := range h.service.List(t.Context()) {
		assert.Equal(t, info.Name == SettingsWindowName, info.Focused, "the opened window is the focused one")
	}
	h.service.mu.Lock()
	assert.Equal(t, SettingsWindowName, h.service.registry.topmostAt(650, 100), "and a window to drop on")
	h.service.mu.Unlock()
}

func TestSettingsPrewarmDoesNotOutliveShutdownOrOpen(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	_, err := h.service.OpenSettings("")
	require.NoError(t, err)
	h.service.prewarmSettings()
	assert.Len(t, h.host.specs, 1, "an open window is not created again")

	late := newTestHarness(t, "", time.Second)
	require.NoError(t, late.service.ServiceShutdown())
	late.service.prewarmSettings()
	assert.Empty(t, late.host.specs, "nothing is created once the application is shutting down")
	assert.Len(t, late.service.List(t.Context()), 1)
}

func openSettingsAsync(h *testHarness, target string) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := h.service.OpenSettings(target)
		done <- err
	}()
	return done
}

// A host whose Settings page says it has drawn a request, with Settings created ahead of its first open.
func newRenderingSettingsHarness(t *testing.T) *testHarness {
	t.Helper()
	h := newTestHarness(t, "", time.Second)
	h.service.settingsGrace = settingsRenderGrace
	h.service.prewarmSettings()
	return h
}

func TestSettingsOpenWaitsForThePageToDrawTheRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newRenderingSettingsHarness(t)
		native := h.native(SettingsWindowName)
		page := callFrom(SettingsWindowName)

		first := openSettingsAsync(h, "/settings?category=terminal")
		synctest.Wait()
		assert.Equal(t, SettingsState{RequestID: 1, Target: "/settings?category=terminal", Visible: true}, h.service.GetSettingsState(), "the page is told")
		assert.Zero(t, native.activated(), "the window is held back while the page draws")
		h.service.SettingsRendered(callFrom(MainWindowName), 1)
		synctest.Wait()
		assert.Zero(t, native.activated(), "another window's page cannot release it")
		h.service.SettingsRendered(page, 1)
		synctest.Wait()
		require.NoError(t, <-first)
		assert.Equal(t, 1, native.activated(), "the page drew request 1")

		second := openSettingsAsync(h, "/settings?category=developer")
		synctest.Wait()
		assert.Equal(t, 1, native.activated(), "request 2 is held back too")
		h.service.SettingsRendered(page, 1)
		synctest.Wait()
		assert.Equal(t, 1, native.activated(), "an answer for the old request releases nothing")
		h.service.SettingsRendered(page, 3)
		synctest.Wait()
		assert.Equal(t, 1, native.activated(), "nor does one for a request that was never made")
		h.service.SettingsRendered(page, 2)
		synctest.Wait()
		require.NoError(t, <-second)
		assert.Equal(t, 2, native.activated())

		h.service.SettingsRendered(page, 2)
		synctest.Wait()
		assert.Equal(t, 2, native.activated(), "a request is answered once")
	})
}

func TestSettingsOpenFallsBackAfterTheGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newRenderingSettingsHarness(t)
		native := h.native(SettingsWindowName)

		done := openSettingsAsync(h, "/settings?category=terminal")
		synctest.Wait()
		time.Sleep(settingsRenderGrace - time.Nanosecond)
		synctest.Wait()
		assert.Zero(t, native.activated(), "held back until the grace has passed")
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		require.NoError(t, <-done)
		assert.Equal(t, 1, native.activated(), "shown when the page has said nothing")

		h.service.SettingsRendered(callFrom(SettingsWindowName), 1)
		synctest.Wait()
		assert.Equal(t, 1, native.activated(), "a late answer changes nothing")
	})
}

func TestSettingsOpenOfAWindowThatIsNotPrewarmedWaitsToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t, "", time.Second)
		h.service.settingsGrace = settingsRenderGrace

		done := openSettingsAsync(h, "")
		synctest.Wait()
		require.Len(t, h.host.specs, 1, "created by the open")
		native := h.native(SettingsWindowName)
		assert.Zero(t, native.activated(), "and held back like any other")
		h.service.SettingsRendered(callFrom(SettingsWindowName), 1)
		synctest.Wait()
		require.NoError(t, <-done)
		assert.Equal(t, 1, native.activated())
	})
}

func TestSettingsOpenIsNotHeldBackWhenThePageHasNothingNewToDraw(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newRenderingSettingsHarness(t)
		native := h.native(SettingsWindowName)
		first := openSettingsAsync(h, "/settings?category=terminal")
		synctest.Wait()
		h.service.SettingsRendered(callFrom(SettingsWindowName), 1)
		synctest.Wait()
		require.NoError(t, <-first)
		require.NoError(t, h.service.HideSettings())

		before := time.Now()
		_, err := h.service.OpenSettings("")
		require.NoError(t, err)
		assert.Equal(t, before, time.Now(), "no request, no wait: the page keeps what it drew")
		assert.Equal(t, 2, native.activated())
		assert.Equal(t, uint64(1), h.service.GetSettingsState().RequestID)
	})
}

func TestSettingsAnswerThatComesBeforeTheWaitIsKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newRenderingSettingsHarness(t)
		native := h.native(SettingsWindowName)
		// The page answers as soon as the request reaches it, which can be before
		// the open has started to wait. Emitting holds the service lock, so the
		// answer is made from another goroutine and takes the lock after it.
		h.emitter.onEmit = func(name string, data any) {
			if state, ok := data.(SettingsState); ok && name == EventSettingsState {
				go h.service.SettingsRendered(callFrom(SettingsWindowName), state.RequestID)
			}
		}
		before := time.Now()
		_, err := h.service.OpenSettings("/settings?category=terminal")
		require.NoError(t, err)
		assert.Equal(t, before, time.Now(), "the answer is not lost to the grace")
		assert.Equal(t, 1, native.activated())
	})
}

func TestSettingsIgnoresDelayedVisibilityEventsAfterReopen(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	_, err := h.service.OpenSettings("")
	require.NoError(t, err)
	require.NoError(t, h.service.HideSettings())
	_, err = h.service.OpenSettings("")
	require.NoError(t, err)
	h.service.windowVisibilityChanged(SettingsWindowName, false)
	assert.True(t, h.service.GetSettingsState().Visible)
	require.NoError(t, h.service.HideSettings())
	h.service.windowFocused(SettingsWindowName)
	h.service.windowVisibilityChanged(SettingsWindowName, true)
	assert.False(t, h.service.GetSettingsState().Visible)
}

// macOS says "hidden" of a window that another one only covers, and IsVisible reads the same: the page of a covered Settings window keeps drawing. A window
// that was put away, by its close or by a minimise, is told so.
func TestACoveredSettingsWindowKeepsItsPage(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	_, err := h.service.OpenSettings("")
	require.NoError(t, err)
	native := h.native(SettingsWindowName)
	native.cover()
	assert.True(t, h.service.GetSettingsState().Visible)

	h.service.windowPutAway(SettingsWindowName, true)
	assert.False(t, h.service.GetSettingsState().Visible)
}
