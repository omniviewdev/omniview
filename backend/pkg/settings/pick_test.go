package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// pathsPlugin is a plugin with a list of folders, a list of files and settings that are neither.
type pathsPlugin struct {
	Plugins
	values map[string]any
	gone   bool
	refuse error
	// saved is a commit that is stored and that the plugin has not taken, or may not have.
	saved *pkgsettings.CommitResult
}

func (p *pathsPlugin) Snapshot(id string) ([]pkgsettings.Category, error) {
	if id != "acme" || p.gone {
		return nil, errors.New("no such plugin")
	}
	list := func(id string, selection pkgsettings.SettingFileSelection) pkgsettings.Setting {
		return pkgsettings.Setting{ID: id, Label: "Label of " + id, Type: pkgsettings.Text, Value: p.values[id], FileSelection: &selection}
	}
	secret := list("secret", pkgsettings.SettingFileSelection{Enabled: true, Multiple: true, AllowFolders: true})
	secret.Sensitive = true
	return []pkgsettings.Category{{ID: "plugin", Settings: map[string]pkgsettings.Setting{
		"files":    list("files", pkgsettings.SettingFileSelection{Enabled: true, Multiple: true, Extensions: []string{"yaml"}}),
		"one":      list("one", pkgsettings.SettingFileSelection{Enabled: true, AllowFolders: true}),
		"off":      list("off", pkgsettings.SettingFileSelection{Multiple: true, AllowFolders: true}),
		"relative": list("relative", pkgsettings.SettingFileSelection{Enabled: true, Multiple: true, AllowFolders: true, Relative: true}),
		"secret":   secret,
		"text":     {ID: "text", Type: pkgsettings.Text},
	}}, {ID: "more", Settings: map[string]pkgsettings.Setting{
		"folders": list("folders", pkgsettings.SettingFileSelection{Enabled: true, Multiple: true, AllowFolders: true}),
	}}}, nil
}

func (p *pathsPlugin) CommitSettings(_ context.Context, _ string, values map[string]any, persist pkgsettings.PersistFunc) (pkgsettings.CommitResult, error) {
	if p.refuse != nil {
		return pkgsettings.CommitResult{}, p.refuse
	}
	if err := persist(values); err != nil {
		return pkgsettings.CommitResult{}, err
	}
	for id, value := range values {
		p.values[id] = value
	}
	if p.saved != nil {
		return *p.saved, nil
	}
	return pkgsettings.CommitResult{Committed: true, Applied: true}, nil
}

func picker(t *testing.T, chosen func(context.Context, PathRequest) (string, error)) (*Binding, *pathsPlugin) {
	t.Helper()
	service, err := Initialize(Options{Store: openStore(t), Categories: definitions()})
	require.NoError(t, err)
	plugin := &pathsPlugin{values: map[string]any{}}
	service.AttachPlugins(plugin)
	return &Binding{Service: service, ChoosePath: chosen}, plugin
}

func always(path string) func(context.Context, PathRequest) (string, error) {
	return func(context.Context, PathRequest) (string, error) { return path, nil }
}

// folder is a real one, so that what is stored can be compared with it.
func folder(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return path
}

func TestAPickedFolderIsAddedOnce(t *testing.T) {
	first, second := folder(t), folder(t)
	link := filepath.Join(folder(t), "link")
	require.NoError(t, os.Symlink(second, link))
	path := first
	b, plugin := picker(t, func(_ context.Context, asked PathRequest) (string, error) {
		require.Equal(t, PathRequest{Folder: true, Plugin: "acme", Label: "Label of folders"}, asked)
		return path, nil
	})
	require.Equal(t, PickAdded, b.PickFolder(t.Context(), "acme", "folders"))
	require.Equal(t, PickThere, b.PickFolder(t.Context(), "acme", "folders"))
	path = link
	require.Equal(t, PickAdded, b.PickFolder(t.Context(), "acme", "folders"))
	require.Equal(t, []string{first, second}, plugin.values["folders"], "a link is stored as the folder it led to when the person chose it")
	path = second + "/"
	require.Equal(t, PickThere, b.PickFolder(t.Context(), "acme", "folders"))
}

func TestAFolderThatWasTypedIsThere(t *testing.T) {
	home := folder(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	require.NoError(t, os.Mkdir(filepath.Join(home, "apps"), 0o700))
	b, plugin := picker(t, always(filepath.Join(home, "apps")))
	plugin.values["folders"] = []any{"/gone", "~/apps"}
	require.Equal(t, PickThere, b.PickFolder(t.Context(), "acme", "folders"))
	plugin.values["folders"] = []any{"/gone"}
	require.Equal(t, PickAdded, b.PickFolder(t.Context(), "acme", "folders"))
	require.Equal(t, []string{"/gone", filepath.Join(home, "apps")}, plugin.values["folders"], "what is there stays, also a folder that is gone")
}

func TestAHeldPathThatNeverAnswersHoldsNothingUp(t *testing.T) {
	path := folder(t)
	link := filepath.Join(folder(t), "link")
	require.NoError(t, os.Symlink(path, link))
	hangs := make(chan struct{})
	t.Cleanup(func() { close(hangs) })
	stat := func(name string) (os.FileInfo, error) {
		if name == "/net/gone" {
			<-hangs
		}
		return os.Stat(name)
	}
	require.True(t, holds([]string{"/net/gone", link}, path, stat, time.Minute), "one beside it is still found")
	require.False(t, holds([]string{"/net/gone"}, path, stat, time.Millisecond))
	require.True(t, holds([]string{"/net/gone", path}, path, func(string) (os.FileInfo, error) {
		t.Error("a name that is the same is not looked up")
		return nil, os.ErrNotExist
	}, time.Minute))
}

func TestNoDialogOpensForASettingThatIsNoListOfFoldersOfThePlugin(t *testing.T) {
	b, _ := picker(t, func(context.Context, PathRequest) (string, error) {
		t.Error("a dialog opened")
		return "", nil
	})
	for _, id := range []string{"files", "one", "off", "relative", "secret", "text", "none", "", "core.name"} {
		require.Equal(t, PickFailed, b.PickFolder(t.Context(), "acme", id), id)
	}
	require.Equal(t, PickFailed, b.PickFolder(t.Context(), "other", "folders"))
	require.Equal(t, PickFailed, b.PickFolder(t.Context(), "", "core.name"))
	require.Equal(t, PickFailed, b.BrowsePath(t.Context(), Scope{Kind: "plugin", PluginID: "acme"}, "secret"))
	require.Equal(t, PickFailed, b.BrowsePath(t.Context(), Scope{Kind: "nothing"}, "folders"))
}

func TestAPickThatCameToNothingChangesNothing(t *testing.T) {
	file := filepath.Join(folder(t), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	closed, cancel := context.WithCancel(t.Context())
	defer cancel()
	for name, c := range map[string]struct {
		path string
		err  error
		ctx  context.Context
		want PickOutcome
	}{
		"cancelled":               {want: PickCancelled},
		"a dialog that failed":    {err: errors.New("no"), want: PickFailed},
		"a window with no dialog": {err: ErrNoDialog, want: PickUnavailable},
		"a file":                  {path: file, want: PickFailed},
		"a folder that is gone":   {path: filepath.Join(file, "gone"), want: PickFailed},
		"a window that closed":    {path: filepath.Dir(file), ctx: closed, want: PickCancelled},
	} {
		t.Run(name, func(t *testing.T) {
			b, plugin := picker(t, func(context.Context, PathRequest) (string, error) {
				cancel()
				return c.path, c.err
			})
			ctx := t.Context()
			if c.ctx != nil {
				ctx = c.ctx
			}
			require.Equal(t, c.want, b.PickFolder(ctx, "acme", "folders"))
			require.Empty(t, plugin.values)
		})
	}
	b, _ := picker(t, nil)
	require.Equal(t, PickUnavailable, b.PickFolder(t.Context(), "acme", "folders"))
}

func TestAPickIsHeldToTheSettingsAsTheyAreWhenItEnds(t *testing.T) {
	path := folder(t)
	var during func()
	b, plugin := picker(t, func(context.Context, PathRequest) (string, error) { during(); return path, nil })
	during = func() { plugin.values["folders"] = []any{"/typed/meanwhile"} }
	require.Equal(t, PickAdded, b.PickFolder(t.Context(), "acme", "folders"))
	require.Equal(t, []string{"/typed/meanwhile", path}, plugin.values["folders"])
	plugin.values = map[string]any{}
	during = func() { plugin.gone = true }
	require.Equal(t, PickFailed, b.PickFolder(t.Context(), "acme", "folders"))
	during, plugin.gone, plugin.refuse = func() {}, false, errors.New("full")
	require.Equal(t, PickFailed, b.PickFolder(t.Context(), "acme", "folders"))
	require.Empty(t, plugin.values)
}

func TestAFolderThatThePluginDidNotTakeIsOnlySaved(t *testing.T) {
	for name, result := range map[string]pkgsettings.CommitResult{
		"not applied":       {Committed: true},
		"perhaps not taken": {Committed: true, Applied: true, Uncertain: true},
	} {
		t.Run(name, func(t *testing.T) {
			path := folder(t)
			b, plugin := picker(t, always(path))
			plugin.saved = &result
			require.Equal(t, PickOutcome("saved"), b.PickFolder(t.Context(), "acme", "folders"))
			require.Equal(t, []string{path}, plugin.values["folders"])
		})
	}
}

func TestOneDialogAtATime(t *testing.T) {
	path := folder(t)
	opened, answer := make(chan struct{}, 2), make(chan struct{})
	b, plugin := picker(t, func(context.Context, PathRequest) (string, error) {
		opened <- struct{}{}
		<-answer
		return path, nil
	})
	first := make(chan PickOutcome, 1)
	go func() { first <- b.PickFolder(t.Context(), "acme", "folders") }()
	<-opened
	require.Equal(t, PickOutcome("busy"), b.PickFolder(t.Context(), "acme", "folders"))
	require.Equal(t, PickOutcome("busy"), b.BrowsePath(t.Context(), Scope{Kind: "plugin", PluginID: "acme"}, "files"))
	close(answer)
	require.Equal(t, PickAdded, <-first)
	require.Empty(t, opened)
	require.Equal(t, PickThere, b.PickFolder(t.Context(), "acme", "folders"), "and the next one after it")
	require.Equal(t, []string{path}, plugin.values["folders"])
}

func TestSettingsBrowsesForFilesAndFolders(t *testing.T) {
	dir := folder(t)
	target, link := filepath.Join(dir, "config-1"), filepath.Join(dir, "config")
	require.NoError(t, os.WriteFile(target, nil, 0o600))
	require.NoError(t, os.Symlink(target, link))
	var asked PathRequest
	path := link
	b, plugin := picker(t, func(_ context.Context, request PathRequest) (string, error) { asked = request; return path, nil })
	scope := Scope{Kind: "plugin", PluginID: "acme"}
	require.Equal(t, PickAdded, b.BrowsePath(t.Context(), scope, "files"))
	require.Equal(t, PathRequest{Plugin: "acme", Label: "Label of files", Extensions: []string{"yaml"}}, asked)
	require.Equal(t, []string{link}, plugin.values["files"], "a link to a file is followed each time, as the person made it")
	path = dir
	require.Equal(t, PickFailed, b.BrowsePath(t.Context(), scope, "files"), "a folder is no file")
	require.Equal(t, PickAdded, b.BrowsePath(t.Context(), scope, "folders"))
}
