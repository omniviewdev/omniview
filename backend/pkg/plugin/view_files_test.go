package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/views"
)

const viewsOnlyMeta = `id: pages
name: Pages
version: 1.0.0
capabilities: [views]
views:
  files: [views/pump.yaml]
`

const pumpView = `format: omniview.view/v1
kind: detail
type: pages:pumps
sections:
  - id: machines
    kind: facts
    title: Machines
    rows:
      - {id: weight, label: Weight, value: /spec/weight, cell: number}
`

type viewHost struct {
	pm      *pluginManager
	store   *views.Store
	changes atomic.Int64
}

func newViewHost(t *testing.T) *viewHost {
	t.Helper()
	host := &viewHost{pm: newTestManager(t), store: new(views.Store), changes: atomic.Int64{}}
	host.pm.SetViewFiles(host.store, func(uint64) { host.changes.Add(1) })
	return host
}

// listed waits for the ordered reader, then answers each view as "plugin type title" and each refused file.
func (h *viewHost) listed(t *testing.T) ([]string, []string) {
	t.Helper()
	var admitted, refused []string
	require.Eventually(t, func() bool {
		h.pm.packs.mu.Lock()
		defer h.pm.packs.mu.Unlock()
		return !h.pm.packs.running
	}, 5*time.Second, 5*time.Millisecond)
	listing := h.store.List()
	for _, one := range listing.Views {
		admitted = append(admitted, one.Plugin+" "+one.Type+" "+one.Sections[0].Title)
	}
	for _, one := range listing.Refused {
		refused = append(refused, one.File)
	}
	return admitted, refused
}

func (h *viewHost) requireViews(t *testing.T, expected ...string) {
	t.Helper()
	admitted, refused := h.listed(t)
	require.Equal(t, expected, admitted)
	require.Empty(t, refused)
}

func (h *viewHost) install(t *testing.T) string {
	t.Helper()
	dir := h.pm.pluginsRoot.ResolvePath("pages")
	writeBundleFile(t, dir, pluginMetaFile, viewsOnlyMeta)
	writeBundleFile(t, dir, "views/pump.yaml", pumpView)
	return dir
}

func retitled(title string) string {
	return strings.Replace(pumpView, "title: Machines", "title: "+title, 1)
}

func TestViewsFollowTheRunningPluginAndRejectLateReads(t *testing.T) {
	host := newViewHost(t)
	dir := host.install(t)
	info, err := host.pm.LoadPlugin("pages", nil)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	host.requireViews(t, "pages pages:pumps Machines")

	// An update gives the new file; a read of the old runtime that ends late changes nothing.
	old := host.pm.readViewFiles("pages")
	require.NotNil(t, old)
	writeBundleFile(t, dir, "views/pump.yaml", retitled("Motors"))
	_, err = host.pm.ReloadPlugin("pages")
	require.NoError(t, err)
	host.requireViews(t, "pages pages:pumps Motors")
	host.pm.publishViewFiles("pages", old)
	host.requireViews(t, "pages pages:pumps Motors")

	// Turned off, the plugin has no view, also from a read that began before.
	late := host.pm.readViewFiles("pages")
	before := host.changes.Load()
	_, err = host.pm.SetPluginEnabled("pages", false)
	require.NoError(t, err)
	host.requireViews(t)
	require.Equal(t, before+1, host.changes.Load())
	host.pm.publishViewFiles("pages", late)
	host.requireViews(t)

	_, err = host.pm.SetPluginEnabled("pages", true)
	require.NoError(t, err)
	_, err = host.pm.LoadPlugin("pages", nil)
	require.NoError(t, err)
	host.requireViews(t, "pages pages:pumps Motors")
	require.NoError(t, host.pm.UnloadPlugin("pages"))
	host.requireViews(t)
}

func TestAPluginStoppedWhileItsViewsAreReadPublishesNothing(t *testing.T) {
	host := newViewHost(t)
	host.install(t)
	_, err := host.pm.LoadPlugin("pages", nil)
	require.NoError(t, err)
	host.requireViews(t, "pages pages:pumps Machines")
	read := host.pm.readViewFiles("pages")
	require.NoError(t, host.pm.UnloadPlugin("pages"))
	host.pm.publishViewFiles("pages", read)
	host.requireViews(t)
}

func TestViewsAreWithdrawnWhenARuntimeFails(t *testing.T) {
	host := newViewHost(t)
	host.install(t)
	_, err := host.pm.LoadPlugin("pages", nil)
	require.NoError(t, err)
	host.requireViews(t, "pages pages:pumps Machines")
	host.pm.records["pages"].StateMachine.ForcePhase(lifecycle.PhaseFailed, "failed")
	host.requireViews(t)
	require.NoError(t, host.pm.UnloadPlugin("pages"))
}

func TestTwoReloadsAtOnceLeaveOneView(t *testing.T) {
	host := newViewHost(t)
	dir := host.install(t)
	_, err := host.pm.LoadPlugin("pages", nil)
	require.NoError(t, err)
	host.requireViews(t, "pages pages:pumps Machines")
	writeBundleFile(t, dir, "views/pump.yaml", retitled("Motors"))
	var group sync.WaitGroup
	failures := make([]error, 2)
	for i := range failures {
		group.Add(1)
		go func() {
			defer group.Done()
			_, failures[i] = host.pm.ReloadPlugin("pages")
		}()
	}
	group.Wait()
	require.Equal(t, []error{nil, nil}, failures)
	host.requireViews(t, "pages pages:pumps Motors")
	require.NoError(t, host.pm.UnloadPlugin("pages"))
	host.requireViews(t)
}

func TestARefusedViewFileIsNamedAndThePluginRuns(t *testing.T) {
	host := newViewHost(t)
	dir := host.install(t)
	writeBundleFile(t, dir, pluginMetaFile, strings.Replace(viewsOnlyMeta, "[views/pump.yaml]",
		"[views/pump.yaml, views/large.yaml, views/gone.yaml]", 1))
	writeBundleFile(t, dir, "views/large.yaml", pumpView+strings.Repeat("#", 64<<10))
	info, err := host.pm.LoadPlugin("pages", nil)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	admitted, refused := host.listed(t)
	require.Equal(t, []string{"pages pages:pumps Machines"}, admitted)
	require.Equal(t, []string{"views/large.yaml", "views/gone.yaml"}, refused)
	require.NoError(t, host.pm.UnloadPlugin("pages"))
}

// link installs the plugin as a development link to a source folder, which it returns.
func (h *viewHost) link(t *testing.T) string {
	t.Helper()
	source, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	writeBundleFile(t, h.pm.pluginsRoot.ResolvePath("pages"), pluginMetaFile, viewsOnlyMeta)
	writeBundleFile(t, source, pluginMetaFile, viewsOnlyMeta)
	writeBundleFile(t, source, "views/pump.yaml", pumpView)
	_, err = h.pm.LoadPlugin("pages", &LoadPluginOptions{DevMode: true, DevModePath: source,
		ExistingState: &plugintypes.PluginStateRecord{ID: "pages", Enabled: true, DevMode: true, DevPath: source}})
	require.NoError(t, err)
	h.requireViews(t, "pages pages:pumps Machines")
	return source
}

// shows waits for the one view to have the title, as an edit of a linked folder gives it.
func (h *viewHost) shows(t *testing.T, title string) {
	t.Helper()
	require.Eventually(t, func() bool {
		listing := h.store.List()
		return len(listing.Views) == 1 && listing.Views[0].Sections[0].Title == title
	}, 5*time.Second, 10*time.Millisecond, title)
}

func TestLinkedViewFilesAreReadAgainAfterAnEditAndThroughNoLink(t *testing.T) {
	host := newViewHost(t)
	source := host.link(t)

	file := filepath.Join(source, "views", "pump.yaml")
	require.NoError(t, os.WriteFile(file, []byte(retitled("Motors")), 0o600))
	host.shows(t, "Motors")
	// An editor that saves beside the file and renames it into place.
	beside := file + ".tmp"
	require.NoError(t, os.WriteFile(beside, []byte(retitled("Pumps")), 0o600))
	require.NoError(t, os.Rename(beside, file))
	host.shows(t, "Pumps")

	outside := t.TempDir()
	writeBundleFile(t, outside, "escaped.yaml", pumpView)
	require.NoError(t, os.Remove(file))
	require.NoError(t, os.Symlink(filepath.Join(outside, "escaped.yaml"), file))
	require.Eventually(t, func() bool { return len(host.store.List().Views) == 0 }, 5*time.Second, 10*time.Millisecond)
	_, refused := host.listed(t)
	require.Equal(t, []string{"views/pump.yaml"}, refused)

	require.NoError(t, host.pm.UnloadPlugin("pages"))
	host.requireViews(t)
	require.Empty(t, host.pm.viewFiles.owners)
}

// A change of branch removes the folder of the views and makes it again.
func TestALinkedViewFolderThatIsMadeAgainIsSeen(t *testing.T) {
	host := newViewHost(t)
	source := host.link(t)
	require.NoError(t, os.RemoveAll(filepath.Join(source, "views")))
	require.Eventually(t, func() bool { return len(host.store.List().Refused) == 1 }, 5*time.Second, 10*time.Millisecond)
	writeBundleFile(t, source, "views/pump.yaml", retitled("Motors"))
	host.shows(t, "Motors")
	require.NoError(t, os.WriteFile(filepath.Join(source, "views", "pump.yaml"), []byte(retitled("Pumps")), 0o600))
	host.shows(t, "Pumps")
	require.NoError(t, host.pm.UnloadPlugin("pages"))
}

func TestAViewFolderThatCannotBeOpenedIsSaidOfEachFile(t *testing.T) {
	host := newViewHost(t)
	source := host.link(t)
	require.NoError(t, os.RemoveAll(source))
	host.pm.publishViewFiles("pages", host.pm.readViewFiles("pages"))
	admitted, refused := host.listed(t)
	require.Empty(t, admitted)
	require.Equal(t, []string{"views/pump.yaml"}, refused)
	require.NoError(t, host.pm.UnloadPlugin("pages"))
}

// A window that is told that a plugin runs has to know that its views are still to come: the reader waits its turn, and
// for an install that is under way.
func TestARunningPluginWhoseViewsAreNotReadYetIsNamed(t *testing.T) {
	host := newViewHost(t)
	host.install(t)
	lock := host.pm.installOpsLock("pages")
	lock.Lock()
	held := true
	defer func() {
		if held {
			lock.Unlock()
		}
	}()
	_, err := host.pm.LoadPlugin("pages", nil)
	require.NoError(t, err)
	listing := host.store.List()
	require.Equal(t, []string{"pages"}, listing.Pending)
	require.Empty(t, listing.Views)
	require.Equal(t, int64(1), host.changes.Load())

	lock.Unlock()
	held = false
	host.requireViews(t, "pages pages:pumps Machines")
	require.Empty(t, host.store.List().Pending)

	// A plugin that stops before its files are read is awaited no more.
	lock.Lock()
	held = true
	_, err = host.pm.ReloadPlugin("pages")
	require.NoError(t, err)
	require.Equal(t, []string{"pages"}, host.store.List().Pending)
	require.NoError(t, host.pm.UnloadPlugin("pages"))
	require.Empty(t, host.store.List().Pending)
	lock.Unlock()
	held = false
	host.requireViews(t)
	require.Empty(t, host.store.List().Pending)
}
