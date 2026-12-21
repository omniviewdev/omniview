package capture

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/google/pprof/profile"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
)

type fakeFlight struct {
	dir string
	mu  sync.Mutex
	n   int
	err error
}

func (f *fakeFlight) SnapshotNow(reason string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	f.n++
	path := filepath.Join(f.dir, reason+".trace")
	return path, os.WriteFile(path, []byte("trace of "+reason), 0o600)
}

func names(files []bundle.CaptureFile) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Name)
	}
	return out
}

func TestRetroTakesFlightAndGoroutineProfile(t *testing.T) {
	s := New(Options{Flight: &fakeFlight{dir: t.TempDir()}})
	require.Equal(t, StateIdle, s.Status().State)
	require.Nil(t, s.Capture())

	st, err := s.Retro(context.Background())
	require.NoError(t, err)
	require.Equal(t, StateDone, st.State)
	require.Equal(t, bundle.CaptureRetro, st.Mode)
	require.Equal(t, []string{"profiles/host-goroutine-retro", "flight/flight-retro"}, st.Files)
	c := s.Capture()
	require.Equal(t, st.CaptureID, c.ID)
	require.Equal(t, "trace of report_retro", string(c.Flight[0].Data))
	require.NotEmpty(t, c.Profiles[0].Data)
}

func TestMissingFlightLeavesANoteNotAFailure(t *testing.T) {
	s := New(Options{Flight: &fakeFlight{dir: t.TempDir(), err: errors.New("flight: not running")}})
	st, err := s.Retro(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"profiles/host-goroutine-retro"}, st.Files)
	require.Equal(t, []string{"flight snapshot (retro): flight: not running"}, st.Notes)

	st, err = New(Options{}).Retro(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"flight recorder: none in this build"}, st.Notes)
}

func TestRecordWindowProfilesHostAndRestoresSettings(t *testing.T) {
	prevMutex := runtime.SetMutexProfileFraction(-1)
	s := New(Options{Flight: &fakeFlight{dir: t.TempDir()}, Window: 300 * time.Millisecond})
	st, err := s.StartRecord(context.Background(), "")
	require.NoError(t, err)
	require.Equal(t, StateRecording, st.State)
	require.False(t, st.EndsAt.IsZero())
	require.Nil(t, s.Capture(), "a capture is not ready while the window records")

	_, err = s.StartRecord(context.Background(), "")
	require.ErrorIs(t, err, ErrRecording)
	_, err = s.Retro(context.Background())
	require.ErrorIs(t, err, ErrRecording)

	st = waitDone(t, s)
	require.Equal(t, bundle.CaptureRecord, st.Mode)
	require.Equal(t, 0, st.WindowSeconds, "a window under a second rounds down")
	c := s.Capture()
	require.ElementsMatch(t, []string{"host-goroutine-retro", "host-cpu", "host-allocs", "host-goroutine", "host-mutex", "host-block"}, names(c.Profiles))
	require.ElementsMatch(t, []string{"flight-retro", "flight-record"}, names(c.Flight))
	require.Equal(t, prevMutex, runtime.SetMutexProfileFraction(-1), "mutex profiling is back to what it was")
	_, err = s.StopRecord(context.Background())
	require.ErrorIs(t, err, ErrNotRecording)
}

func waitDone(t *testing.T, s *Service) Status {
	t.Helper()
	require.Eventually(t, func() bool { return s.Status().State == StateDone }, 10*time.Second, 10*time.Millisecond)
	return s.Status()
}

func TestStopRecordEndsTheWindowEarly(t *testing.T) {
	s := New(Options{Window: time.Minute})
	_, err := s.StartRecord(context.Background(), "")
	require.NoError(t, err)
	start := time.Now()
	st, err := s.StopRecord(context.Background())
	require.NoError(t, err)
	require.Less(t, time.Since(start), 10*time.Second)
	require.Equal(t, StateDone, st.State)
	require.Contains(t, st.Files, "profiles/host-cpu")
}

func TestPluginProfilesAreFetchedFromItsProfiler(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got[r.URL.Path] = r.URL.RawQuery
		mu.Unlock()
		if len(r.Header.Values("Origin")) != 0 || r.Method != http.MethodGet {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/debug/pprof/goroutine" {
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("profile of " + r.URL.Path))
	}))
	defer srv.Close()
	var asked string
	s := New(Options{Window: time.Second, Plugins: func(_ context.Context, id string) (string, error) {
		asked = id
		return srv.URL + "/debug/pprof/", nil
	}})
	_, err := s.StartRecord(context.Background(), "kubernetes")
	require.NoError(t, err)
	st := waitDone(t, s)
	require.Equal(t, "kubernetes", asked)
	require.Equal(t, "kubernetes", st.PluginID)
	require.Equal(t, 1, st.WindowSeconds)

	c := s.Capture()
	byName := map[string]string{}
	for _, f := range c.Profiles {
		byName[f.Name] = string(f.Data)
	}
	require.Equal(t, "profile of /debug/pprof/profile", byName["plugin-kubernetes-cpu"])
	require.Equal(t, "profile of /debug/pprof/allocs", byName["plugin-kubernetes-allocs"])
	require.NotContains(t, byName, "plugin-kubernetes-goroutine")
	require.Equal(t, "seconds=1", got["/debug/pprof/profile"], "the plugin's CPU profile covers the window")
	require.Contains(t, st.Notes, "plugin kubernetes goroutine profile: the profiler answered 500 Internal Server Error")
}

func TestPluginWithoutAProfilerLeavesANote(t *testing.T) {
	s := New(Options{Window: 50 * time.Millisecond, Plugins: func(context.Context, string) (string, error) {
		return "", errors.New("the plugin's profiler is not running")
	}})
	_, err := s.StartRecord(context.Background(), "kubernetes")
	require.NoError(t, err)
	st := waitDone(t, s)
	require.Contains(t, st.Notes, "plugin kubernetes profiles: the plugin's profiler is not running")
	require.Contains(t, st.Files, "profiles/host-cpu", "the host is still recorded")

	s = New(Options{Window: 50 * time.Millisecond})
	_, err = s.StartRecord(context.Background(), "kubernetes")
	require.NoError(t, err)
	require.Contains(t, waitDone(t, s).Notes, "plugin kubernetes: this host has no plugin profiler client")
}

func TestStoppedWindowLeavesOutThePluginCPUProfile(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/debug/pprof/profile" {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		_, _ = w.Write([]byte("profile"))
	}))
	defer srv.Close()
	defer close(release)
	s := New(Options{Window: time.Minute, Plugins: func(context.Context, string) (string, error) { return srv.URL + "/debug/pprof/", nil }})
	_, err := s.StartRecord(context.Background(), "kubernetes")
	require.NoError(t, err)
	st, err := s.StopRecord(context.Background())
	require.NoError(t, err)
	require.Contains(t, st.Notes, "plugin kubernetes CPU profile: the recording was stopped before it ended")
	require.NotContains(t, st.Files, "profiles/plugin-kubernetes-cpu")
}

func TestRecordKeepsTheRetroFilesAndRecordAgainKeepsThemToo(t *testing.T) {
	f := &fakeFlight{dir: t.TempDir()}
	s := New(Options{Flight: f, Window: 50 * time.Millisecond})
	retro, err := s.Retro(context.Background())
	require.NoError(t, err)
	_, err = s.StartRecord(context.Background(), "")
	require.NoError(t, err)
	first := waitDone(t, s)
	require.Equal(t, retro.CaptureID, first.CaptureID, "the window belongs to the retro capture")
	require.Equal(t, 2, f.n, "the retro snapshot was reused, not taken again")

	time.Sleep(10 * time.Millisecond)
	_, err = s.StartRecord(context.Background(), "")
	require.NoError(t, err)
	again := waitDone(t, s)
	require.Equal(t, first.CaptureID, again.CaptureID)
	require.Len(t, again.Files, len(first.Files), "Record again replaces the window, not adds a second one")
}

func TestClosedServiceRefusesRequests(t *testing.T) {
	s := New(Options{Window: time.Minute})
	_, err := s.StartRecord(context.Background(), "")
	require.NoError(t, err)
	s.Close()
	require.Equal(t, StateDone, s.Status().State)
	_, err = s.Retro(context.Background())
	require.ErrorIs(t, err, ErrClosed)
	_, err = s.StartRecord(context.Background(), "")
	require.ErrorIs(t, err, ErrClosed)
}

func TestProfileHostAndPlugin(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		_, _ = w.Write([]byte("plugin-pprof"))
	}))
	defer srv.Close()
	s := New(Options{Plugins: func(_ context.Context, id string) (string, error) {
		if id != "acme" {
			return "", errors.New("plugin " + id + " does not run")
		}
		return srv.URL + "/debug/pprof/", nil
	}})
	defer s.Close()

	got, err := s.Profile(context.Background(), "acme", 2)
	require.NoError(t, err)
	require.Equal(t, "plugin-pprof", string(got))
	require.Equal(t, "/debug/pprof/profile?seconds=2", gotPath)
	_, err = s.Profile(context.Background(), "other", 1)
	require.ErrorContains(t, err, "does not run")

	host, err := s.Profile(context.Background(), "", 1)
	require.NoError(t, err)
	require.NotEmpty(t, host, "a pprof profile is never empty")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = s.Profile(ctx, "", 1)
	require.ErrorIs(t, err, context.Canceled)

	s.runtimeMu.Lock()
	_, err = s.Profile(context.Background(), "", 1)
	s.runtimeMu.Unlock()
	require.ErrorIs(t, err, ErrBusy)

	noPlugins := New(Options{})
	defer noPlugins.Close()
	_, err = noPlugins.Profile(context.Background(), "acme", 1)
	require.ErrorIs(t, err, ErrNoPluginProfiler)
}

func blockBeforeWindow() {
	<-time.After(3 * time.Millisecond)
}

func TestAutoHostWindowSubtractsEarlierSamples(t *testing.T) {
	prev := runtime.SetMutexProfileFraction(-1)
	runtime.SetBlockProfileRate(BlockRate)
	blockBeforeWindow()
	runtime.SetBlockProfileRate(0)

	hasEarlierBlock := func(data []byte) bool {
		p, err := profile.ParseData(data)
		require.NoError(t, err)
		for _, f := range p.Function {
			if f.Name == "github.com/omniviewdev/omniview/internal/telemetry/capture.blockBeforeWindow" {
				return true
			}
		}
		return false
	}
	baseline, err := takeSnapshot("block")
	require.NoError(t, err)
	require.True(t, hasEarlierBlock(baseline.data))

	s := New(Options{})
	t.Cleanup(s.Close)
	const window = 150 * time.Millisecond
	files, notes, err := s.AutoHostWindow(context.Background(), window)
	require.NoError(t, err)
	require.Empty(t, notes)
	require.Equal(t, prev, runtime.SetMutexProfileFraction(-1))
	require.ElementsMatch(t, []string{"host-cpu", "host-allocs", "host-goroutine", "host-mutex", "host-block"}, names(files))
	for _, f := range files {
		p, parseErr := profile.ParseData(f.Data)
		require.NoError(t, parseErr, f.Name)
		if f.Name == "host-goroutine" {
			require.NotEmpty(t, p.Sample)
			continue
		}
		require.Positive(t, p.DurationNanos, f.Name)
		if f.Name == "host-block" {
			require.False(t, hasEarlierBlock(f.Data))
			require.NotEmpty(t, p.Sample, "the window timer itself blocked")
		}
	}
}

// HostWindow turns mutex and block sampling on for the window only, and ends early with its context.
func TestHostWindowSamplesMutexAndBlockOnlyInsideTheWindow(t *testing.T) {
	prev := runtime.SetMutexProfileFraction(-1)
	s := New(Options{})
	ctx, cancel := context.WithCancel(context.Background())
	inside := make(chan int, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		inside <- runtime.SetMutexProfileFraction(-1)
		cancel() // the window is 1 hour long; the context ends it
	}()
	files, notes := s.HostWindow(ctx, time.Hour)

	require.Empty(t, notes)
	require.Equal(t, MutexFraction, <-inside)
	require.Equal(t, prev, runtime.SetMutexProfileFraction(-1))
	var names []string
	for _, f := range files {
		names = append(names, f.Name)
		require.NotEmpty(t, f.Data, f.Name)
	}
	require.ElementsMatch(t, []string{"host-cpu", "host-allocs", "host-goroutine", "host-mutex", "host-block"}, names)
}

// A recording wins over an automatic window: that window ends at once and keeps nothing, and a window never waits
// for a recording that holds the profiler.
func TestRecordingPreemptsAnAutomaticWindow(t *testing.T) {
	// The recording stays active until StopRecord below, so the ErrBusy check cannot meet its end.
	s := New(Options{Window: time.Hour})
	t.Cleanup(s.Close)
	type out struct {
		files []bundle.CaptureFile
		err   error
	}
	got := make(chan out, 1)
	go func() {
		f, _, err := s.AutoHostWindow(context.Background(), time.Hour)
		got <- out{f, err}
	}()
	require.Eventually(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.autoCancel != nil }, 5*time.Second, time.Millisecond)

	start := time.Now()
	_, err := s.StartRecord(context.Background(), "")
	require.NoError(t, err)
	select {
	case o := <-got:
		require.ErrorIs(t, o.err, ErrPreempted)
		require.Empty(t, o.files)
	case <-time.After(5 * time.Second):
		t.Fatal("the automatic window kept running")
	}
	require.Less(t, time.Since(start), 2*time.Second)

	_, _, err = s.AutoHostWindow(context.Background(), time.Second)
	require.ErrorIs(t, err, ErrBusy, "no window while a recording runs")
	_, err = s.StopRecord(context.Background())
	require.NoError(t, err)
	files, _, err := s.AutoHostWindow(context.Background(), 20*time.Millisecond)
	require.NoError(t, err)
	require.NotEmpty(t, files)
}
