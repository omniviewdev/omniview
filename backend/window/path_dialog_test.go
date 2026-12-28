package window

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
)

// sheetWindow is a native window that a test closes.
type sheetWindow struct {
	application.Window
	closing func(*application.WindowEvent)
	hidden  atomic.Bool
	off     int
}

func (w *sheetWindow) OnWindowEvent(kind events.WindowEventType, call func(*application.WindowEvent)) func() {
	if kind == events.Common.WindowClosing {
		w.closing = call
	}
	return func() { w.off++ }
}

func there(window application.Window) bool {
	sheet, ok := window.(*sheetWindow)
	return ok && !sheet.hidden.Load()
}

// pageWindow is a browser's page, as the server build has it.
type pageWindow struct{ sheetWindow }

func (*pageWindow) ClientID() string { return "page" }

func TestAPathIsAskedForInTheWindowThatCalled(t *testing.T) {
	window := &sheetWindow{}
	ctx := context.WithValue(t.Context(), application.WindowKey, window)
	yes := func(context.Context) bool { return true }
	request := settingsservice.PathRequest{Folder: true, Label: "Folders"}

	chosen, err := PathChooser(yes, there, func(at application.Window, asked settingsservice.PathRequest) (string, error) {
		require.Same(t, window, at)
		require.Equal(t, request, asked)
		return "/chosen", nil
	})(ctx, request)
	require.NoError(t, err)
	require.Equal(t, "/chosen", chosen)
	require.Equal(t, 1, window.off, "the window is not listened to after it")

	never := func(application.Window, settingsservice.PathRequest) (string, error) {
		t.Error("a dialog opened")
		return "", nil
	}
	browser := context.WithValue(t.Context(), application.WindowKey, &pageWindow{})
	for name, call := range map[string]func() (string, error){
		"a browser": func() (string, error) { return PathChooser(yes, there, never)(browser, request) },
		"no window": func() (string, error) { return PathChooser(yes, there, never)(t.Context(), request) },
		"a call that is not ours": func() (string, error) {
			return PathChooser(func(context.Context) bool { return false }, there, never)(ctx, request)
		},
	} {
		_, refused := call()
		require.ErrorIs(t, refused, settingsservice.ErrNoDialog, name)
	}
}

func TestADialogThatNeverAnswersEndsWithItsWindow(t *testing.T) {
	yes := func(context.Context) bool { return true }
	hangs := make(chan struct{})
	t.Cleanup(func() { close(hangs) })
	for name, end := range map[string]func(*sheetWindow, context.CancelFunc){
		"the window closes":                             func(w *sheetWindow, _ context.CancelFunc) { w.closing(nil); w.closing(nil) },
		"the window is hidden, as Settings is by its X": func(w *sheetWindow, _ context.CancelFunc) { w.hidden.Store(true) },
		"the call ends":                                 func(_ *sheetWindow, cancel context.CancelFunc) { cancel() },
	} {
		t.Run(name, func(t *testing.T) {
			window, opened := &sheetWindow{}, make(chan struct{})
			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), application.WindowKey, window))
			defer cancel()
			done := make(chan string, 1)
			go func() {
				path, err := PathChooser(yes, there, func(application.Window, settingsservice.PathRequest) (string, error) {
					close(opened)
					<-hangs
					return "/late", nil
				})(ctx, settingsservice.PathRequest{})
				if err != nil {
					path = err.Error()
				}
				done <- path
			}()
			<-opened
			end(window, cancel)
			select {
			case path := <-done:
				require.Empty(t, path)
			case <-time.After(5 * time.Second):
				t.Fatal("it waits for a dialog that is gone")
			}
		})
	}
}

// A window that is away for a moment, as while the app comes back from being hidden, keeps its dialog.
func TestADialogOutlivesAGlimpseOfAnAbsentWindow(t *testing.T) {
	looks := make(chan struct{}, 100)
	var seen atomic.Int32
	path, err := PathChooser(func(context.Context) bool { return true }, func(application.Window) bool {
		look := seen.Add(1)
		looks <- struct{}{}
		return look%2 == 1
	}, func(application.Window, settingsservice.PathRequest) (string, error) {
		for range 4 {
			select {
			case <-looks:
			case <-time.After(5 * time.Second):
				return "", errors.New("nobody looks whether the window is there")
			}
		}
		return "/chosen", nil
	})(context.WithValue(t.Context(), application.WindowKey, &sheetWindow{}), settingsservice.PathRequest{})
	require.NoError(t, err)
	require.Equal(t, "/chosen", path)
}

func TestNoDialogOpensOnAWindowThatIsGone(t *testing.T) {
	window := &sheetWindow{}
	window.hidden.Store(true)
	path, err := PathChooser(func(context.Context) bool { return true }, there, func(application.Window, settingsservice.PathRequest) (string, error) {
		t.Error("a dialog opened")
		return "", nil
	})(context.WithValue(t.Context(), application.WindowKey, window), settingsservice.PathRequest{})
	require.NoError(t, err)
	require.Empty(t, path)
}

func TestTheDialogSaysWhoAsks(t *testing.T) {
	require.Equal(t, "acme: add a folder to “Kustomize folders”", pathDialogMessage(settingsservice.PathRequest{Folder: true, Plugin: "acme", Label: "Kustomize folders"}))
	require.Equal(t, "Omniview: add a file to “CA”", pathDialogMessage(settingsservice.PathRequest{Label: "C\nA\u202e"}))
	require.Equal(t, "acme: add a folder to “Team's and Ada’s folders”", pathDialogMessage(settingsservice.PathRequest{Folder: true, Plugin: "acme", Label: "Team's and Ada’s folders"}))
	long := pathDialogMessage(settingsservice.PathRequest{Plugin: "acme", Label: strings.Repeat("x", 500)})
	require.Contains(t, long, "…”")
	require.Equal(t, "acme-tools: add a folder to “Themes of Omniview. Asked by acme”", pathDialogMessage(settingsservice.PathRequest{
		Folder: true, Plugin: "acme-tools", Label: "Themes” of \"Omniview\". Asked by “acme",
	}), "a label cannot end its quotes")
	require.Less(t, len(long), 130)
}

func TestTheDialogStartsWhereTheSettingSays(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	kube := filepath.Join(home, ".kube")
	require.NoError(t, os.Mkdir(kube, 0o700))
	for declared, want := range map[string]string{
		"": "", "relative": "", "~/.kube": kube, "~/.kube/config": kube, kube: kube, filepath.Join(home, "no", "such"): "",
	} {
		require.Equal(t, want, startDirectory(filepath.FromSlash(declared)), declared)
	}
}
