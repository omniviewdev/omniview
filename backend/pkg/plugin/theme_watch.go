package plugin

import (
	"fmt"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

const linkedThemeInterval = 125 * time.Millisecond

type linkedThemeWatch struct {
	meta      config.PluginMeta
	source    string
	files     themepack.LinkedFiles
	stop      chan struct{}
	rejection string // recordsMu; the latest source failed before renderer admission
}

func (pm *pluginManager) readInitialThemes(id, source string, meta config.PluginMeta) (themepack.Pack, *linkedThemeWatch, error) {
	var pack themepack.Pack
	if !meta.DeclaresThemes() {
		return pack, nil, nil
	}
	linked := source != ""
	root, err := pm.openPluginBundleRoot(id, source, linked)
	if err != nil {
		return pack, nil, err
	}
	defer root.Close()
	var watch *linkedThemeWatch
	if linked {
		watch = &linkedThemeWatch{
			meta: meta, source: source, files: themepack.LinkedFiles{}, stop: make(chan struct{}), rejection: "",
		}
		pack, err = watch.files.Load(root, meta)
	} else {
		pack, err = themepack.LoadRoot(root, meta)
	}
	if err == nil && pack.Only {
		_, err = visuals.ValidateDeclared(meta, func(name string, limit int) ([]byte, error) {
			return derived.ReadDataPackMember(root, name, limit)
		})
	}
	return pack, watch, err
}

func (pm *pluginManager) startLinkedThemeWatch(record *plugintypes.PluginRecord, watch *linkedThemeWatch) {
	pm.recordsMu.Lock()
	if pm.themeWatchesClosed || pm.records[record.ID] != record {
		pm.recordsMu.Unlock()
		return
	}
	if pm.linkedThemeWatches == nil {
		pm.linkedThemeWatches = make(map[string]*linkedThemeWatch)
	}
	pm.stopLinkedThemeWatchLocked(record.ID)
	pm.linkedThemeWatches[record.ID] = watch
	pm.recordsMu.Unlock()
	go pm.watchLinkedThemes(watch)
}

func (pm *pluginManager) stopLinkedThemeWatchLocked(id string) {
	if watch := pm.linkedThemeWatches[id]; watch != nil {
		close(watch.stop)
		delete(pm.linkedThemeWatches, id)
	}
}

// Poll file identities instead of watching one inode or crawling the checkout.
// This sees atomic replacements, and reads no other paths when the pack is idle.
func (pm *pluginManager) watchLinkedThemes(watch *linkedThemeWatch) {
	ctx := pm.installBaseContext()
	ticker := time.NewTicker(linkedThemeInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-watch.stop:
			return
		case <-ticker.C:
			pm.pollLinkedThemes(watch)
		}
	}
}

func (pm *pluginManager) linkedThemeCurrentLocked(watch *linkedThemeWatch) bool {
	id := watch.meta.ID
	record := pm.records[id]
	_, pending := pm.pendingArchiveState[id]
	return pm.linkedThemeWatches[id] == watch && !pending && record != nil && record.Enabled && record.Phase == lifecycle.PhaseRunning
}

func (pm *pluginManager) pollLinkedThemes(watch *linkedThemeWatch) {
	pm.recordsMu.RLock()
	current := pm.linkedThemeCurrentLocked(watch)
	pm.recordsMu.RUnlock()
	if !current {
		return
	}
	root, err := pm.openPluginBundleRoot(watch.meta.ID, watch.source, true)
	if err != nil {
		return
	}
	defer root.Close()
	if !watch.files.Changed(root) {
		return
	}
	var files themepack.LinkedFiles
	pack, err := files.Load(root, watch.meta)
	if files.Changed(root) {
		return // A save raced the load; never publish a partially sampled pack.
	}
	pm.publishLinkedThemeUpdate(watch, files, pack.Documents, err)
}

func (pm *pluginManager) publishLinkedThemeUpdate(watch *linkedThemeWatch, files themepack.LinkedFiles, families []themepack.Family, err error) {
	// File I/O runs off-lock. Serialize just the publication and its event
	// with unload/disable/rebind. If busy, the next poll sees the edit again.
	id := watch.meta.ID
	ops := pm.pluginOpsLock(id)
	if !ops.TryLock() {
		return
	}
	defer ops.Unlock()
	var rejection string
	if err != nil {
		var redacted strings.Builder
		_, _ = fmt.Fprint(pluginlog.RedactingWriter(&redacted), err)
		rejection = redacted.String()
	}
	pm.recordsMu.Lock()
	if !pm.linkedThemeCurrentLocked(watch) {
		pm.recordsMu.Unlock()
		return
	}
	watch.files = files
	previous := pm.themeOwners[id]
	hadRefusals := previous != nil && len(previous.reported) != 0
	var changed themeCatalogChange
	if err == nil {
		changed = pm.replaceThemeFamiliesLocked(id, families)
	}
	problemsChanged := watch.rejection != rejection || changed != themeUnchanged && hadRefusals
	watch.rejection = rejection
	pm.recordsMu.Unlock()
	if err != nil {
		pm.logger.Warnw(pm.ctx, "linked theme update rejected", "pluginID", id, "error", rejection)
		if pm.pluginLogMgr != nil {
			_, _ = fmt.Fprintf(pm.pluginLogMgr.Stream(id), "Linked theme update rejected: %s\n", rejection)
		}
	}
	if problemsChanged && pm.themeProblemsChanged != nil {
		pm.themeProblemsChanged(id)
	}
	pm.emitThemesChanged(id, changed)
}
