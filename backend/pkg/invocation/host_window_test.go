package invocation

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// A window the host created itself is the one marked, and only by the realm that saw it created: a window that the realm did not see created is not admitted, a
// realm of the server build, which creates no window, marks none, and a browser page never carries the marker, in any realm.
func TestOnlyAWindowTheRealmSawTheHostCreateCarriesTheHostWindowMarker(t *testing.T) {
	var create func(application.Window)
	desktop := NewWindowRealm(nil, WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
	created := &realmWindow{id: 1}
	create(created)
	require.True(t, desktop.ScopeForWindow(created).Principal().HostWindow(), "a window the host created and the realm saw")
	require.Nil(t, desktop.ScopeForWindow(&realmWindow{id: 2}), "a window that the realm did not see created is not admitted")

	require.False(t, NewWindowRealm(nil).ScopeForWindow(&realmWindow{id: 3}).Principal().HostWindow(), "a realm that creates no window marks none")

	sockets := newPageSockets()
	pages := NewWindowRealm(nil, WithPageSweep(sockets.window, time.Hour), WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
	page := &pageWindow{realmWindow: realmWindow{id: 4}, client: "page-1"}
	sockets.connect(page)
	require.False(t, pages.ScopeForWindow(page).Principal().HostWindow(), "a browser page, whichever realm serves it")

	for _, kind := range []Kind{KindHost, KindWindow, KindAgent} {
		require.False(t, NewScope(kind).Principal().HostWindow(), "a scope that no window made: %v", kind)
	}
	require.False(t, ForWindow(nil, "", nil).Principal().HostWindow(), "ForWindow marks nothing")
	require.False(t, ForWindow(sockets.window, "page-1", page).Principal().HostWindow(), "nor does it for a page")
	require.True(t, ForHostWindow(nil).Principal().HostWindow())
}

// Nothing but the realm and the constructor itself makes the principal of a host's own window: a caller that could would decide for itself what is the person's own.
func TestOnlyTheRealmMarksAHostWindow(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	own := []string{filepath.Join("backend", "pkg", "invocation", "recheck.go"), filepath.Join("backend", "pkg", "invocation", "window_realm.go")}
	var callers []string
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, path)
		if entry.IsDir() {
			if top := strings.Split(relative, string(filepath.Separator))[0]; relative != "." && top != "backend" && top != "internal" && top != "cmd" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		body, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(body), "ForHostWindow(") && relative != own[0] && relative != own[1] {
			callers = append(callers, relative)
		}
		return nil
	}))
	require.Empty(t, callers, "these make the principal of a window of the host without the realm having seen the host create it")
}
