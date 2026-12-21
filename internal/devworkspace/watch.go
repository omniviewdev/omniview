package devworkspace

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/omniviewdev/omniview/internal/devsession"
)

// ManagedBuildHooks deliberately excludes Start/Stop; A08 owns plugin processes
// and source watchers. Adapters must resolve the currently active generation.
type ManagedBuildHooks interface {
	SetDependencyWatching(string, string, bool) error
	RebuildPluginGeneration(context.Context, string, string) error
}

type WatchChange struct {
	Paths          []string
	Nodes          []string
	SDKChanged     bool
	RuntimeChanged bool
}

type WatchHooks struct {
	Managed ManagedBuildHooks
	// Generations returns the currently owned managed backend generations. It
	// must not return an installation's stale generation after a host restart.
	Generations func(context.Context) (map[string]string, error)
	// WaitPluginReady must call A08 WaitReady for the supplied exact generation;
	// compilation, PID presence and log text alone do not satisfy readiness.
	WaitPluginReady func(context.Context, string, string) error
	// HostRebuildAndWait builds/restarts the intended host through its owned
	// supervisor and waits for actual host readiness. It returns IDs of plugins
	// already rebuilt AND ready by that restart, preventing duplicate rebuilds.
	HostRebuildAndWait func(context.Context, HostBuildRequest) (map[string]bool, error)
	// RefreshConsumers restarts affected Vite/shim consumers when necessary and
	// waits for their actual ready endpoints. CommitFeedback publishes the
	// deliberate browser reload only after this completes successfully.
	RefreshConsumers func(context.Context, WatchChange) error
	// BeginFeedback fences browser feedback before any affected producer runs.
	// CommitFeedback releases only the successfully completed transaction.
	BeginFeedback  func(context.Context, WatchChange) error
	CommitFeedback func(context.Context, WatchChange) error
	Debounce       time.Duration
}

func ignoredBuildDirectory(name string) bool {
	switch name {
	case "node_modules", "dist", "shims", "build", "bin", "vendor", "coverage", "storybook-static":
		return true
	}
	return strings.HasPrefix(name, ".")
}

func (g *BuildGraph) generatedSourceOutput(path string) bool {
	for _, n := range g.Nodes {
		if n.Kind == "javascript" && filepath.Dir(path) == n.Directory && devoutputs.IsViteConfigTemporaryFile(filepath.Base(path)) {
			return true
		}
		if n.ID == "bindings" {
			root := filepath.Join(n.Directory, "packages", "omniviewdev-runtime", "src", "bindings")
			if path == root || inside(root, path) {
				return true
			}
		}
		if n.ID == "host-frontend" && path == filepath.Join(n.Directory, "ui", "providers", "monaco", "yaml.worker.bundle.js") {
			return true
		}
	}
	return false
}

func sourceManifest(path string) bool {
	switch filepath.Base(path) {
	case "workspace.json", "plugin.yaml", "package.json", "pnpm-workspace.yaml", "pnpm-lock.yaml", ".npmrc", ".pnpmfile.cjs", ".pnpmfile.mjs", "pnpmfile.cjs", "go.mod", "go.sum":
		return true
	}
	return false
}

// affected preserves topological order. CSS/JS changes exclude Go compilation
// unless the owned supervisor serves embedded frontend assets. Package/module
// manifests invalidate selection rather than changing running dependencies.
func (g *BuildGraph) affected(paths []string) ([]BuildNode, error) {
	return g.affectedNodes(paths, true)
}

func (g *BuildGraph) affectedNodes(paths []string, propagateBindings bool) ([]BuildNode, error) {
	selected := map[string]bool{}
	host := ""
	for _, n := range g.Nodes {
		if n.ID == "host-backend" {
			host = n.Directory
		}
	}
	for _, path := range paths {
		path = filepath.Clean(path)
		if sourceManifest(path) {
			return nil, fmt.Errorf("dependency graph invalidated by %s; stop and explicitly reconcile/link/bootstrap the selected graph", path)
		}
		g.selectSourceOwners(selected, host, path)
	}
	for _, n := range g.Nodes {
		if n.Kind != "javascript" {
			continue
		}
		if slices.ContainsFunc(n.Dependencies, func(dep string) bool {
			return selected[dep] && (propagateBindings || dep != bindingsNode)
		}) {
			selected[n.ID] = true
		}
	}
	if g.rebuildEmbeddedFrontend && selected["host-frontend"] {
		selected["host-backend"] = true
	}
	nodes := []BuildNode{}
	for _, n := range g.Nodes {
		if selected[n.ID] {
			nodes = append(nodes, n)
		}
	}
	return nodes, nil
}

func (g *BuildGraph) selectSourceOwners(selected map[string]bool, host, path string) {
	if g.sdkContains(path) {
		selected[bindingsNode], selected["host-backend"] = true, true
		return
	}
	// Prefer package roots to the enclosing host checkout.
	matched := false
	for _, n := range g.Nodes {
		if n.Kind == "javascript" && n.ID != "host-frontend" && (path == n.Directory || inside(n.Directory, path)) {
			selected[n.ID] = true
			matched = true
		}
	}
	if matched || !inside(host, path) {
		return
	}
	switch filepath.Ext(path) {
	case ".go":
		selected[bindingsNode], selected["host-backend"] = true, true
	case ".c", ".h", ".m", ".mm", ".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx",
		".f", ".F", ".for", ".f90", ".s", ".S", ".sx", ".swig", ".swigcxx", ".syso":
		selected["host-backend"] = true
	default:
		selected["host-frontend"] = true
	}
}

// sdkContains reports whether path is the selected SDK checkout or inside it. A
// published SDK has no checkout, so no path is ever inside it.
func (g *BuildGraph) sdkContains(path string) bool {
	directory, ok := g.plan.SDK.Directory()
	return ok && (path == directory || inside(directory, path))
}

func (g *BuildGraph) watchRoots() []string {
	// Include every selected JavaScript input so plugin peer/config changes
	// invalidate the composition even though A08 retains backend build ownership.
	// A published SDK has no checkout to watch, never an empty or cache root.
	var roots []string
	sdk, selected := g.plan.SDK.Directory()
	if selected {
		roots = append(roots, sdk)
	}
	for _, r := range g.workspace.Manifest.Repositories {
		path := filepath.Join(g.workspace.Root, r.Directory)
		if !selected || path != sdk {
			roots = append(roots, path)
		}
	}
	return roots
}

func (g *BuildGraph) addWatchTree(w *fsnotify.Watcher, root string) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if !entry.IsDir() {
			return nil
		}
		// Filtering events is too late: publication renames and removes generated
		// trees, which can invalidate their watches before queued events drain.
		if g.generatedSourceOutput(path) || path != root && ignoredBuildDirectory(entry.Name()) {
			return filepath.SkipDir
		}
		return w.Add(path)
	})
}

func (g *BuildGraph) disableManagedDependencies(ctx context.Context, h WatchHooks) (map[string]string, error) {
	generations, err := h.Generations(ctx)
	if err != nil {
		return nil, err
	}
	for id, generation := range generations {
		if err = h.Managed.SetDependencyWatching(id, generation, false); err != nil {
			return nil, err
		}
	}
	return generations, nil
}

// rebuildChange rebuilds the closure affected by changed paths under the
// build lock and feedback hold, replaces the host and SDK-affected plugins when
// needed, and refreshes consumers before releasing feedback.
func (g *BuildGraph) rebuildChange(ctx context.Context, paths []string, h WatchHooks) error {
	return g.rebuildSourceChange(ctx, paths, h, false)
}

// rebuildSourceChange also serves a captured source transaction that already
// owns the graph lock before its first checkout write.
func (g *BuildGraph) rebuildSourceChange(ctx context.Context, paths []string, h WatchHooks, locked bool) error {
	for _, path := range paths {
		if sourceManifest(path) {
			if err := g.auditComposition(ctx); err != nil {
				g.emit("graph", "invalidated", err)
				return err
			}
		}
	}
	nodes, err := g.affected(paths)
	if err != nil {
		g.emit("graph", "invalidated", err)
		return err
	}
	change, javascript := g.sourceWatchChange(paths, nodes)
	build := func() error {
		if len(nodes) == 0 && !g.consentHostPending() {
			if locked {
				return h.CommitFeedback(ctx, change)
			}
			return nil
		}
		return g.buildSourceChange(ctx, h, change, javascript)
	}
	if locked {
		return build()
	}
	return g.withBuildLock(ctx, build)
}

func (g *BuildGraph) sourceWatchChange(paths []string, nodes []BuildNode) (WatchChange, []BuildNode) {
	change := WatchChange{
		Paths: append([]string(nil), paths...), Nodes: nil, SDKChanged: false, RuntimeChanged: false,
	}
	for _, path := range paths {
		if g.sdkContains(path) {
			change.SDKChanged = true
		}
	}
	javascript := []BuildNode{}
	for _, n := range nodes {
		change.Nodes = append(change.Nodes, n.ID)
		if n.ID == "runtime" || n.ID == "vite-plugin" {
			change.RuntimeChanged = true
		}
		if n.Kind != "host-backend" {
			javascript = append(javascript, n)
		}
	}
	return change, javascript
}

type consentDigest [sha256.Size]byte

// The committed digest describes the last successful transaction. Pending
// survives failures even if the source reverts to that same digest while the
// supervisor is stopped or still holds feedback.
type consentWatch struct {
	host      string
	committed consentDigest
	pending   bool
}

func (g *BuildGraph) consentHostPending() bool {
	return g.embeddedConsent != nil && g.embeddedConsent.pending
}

func (g *BuildGraph) trackEmbeddedConsent(host string) error {
	digest, err := fingerprintEmbeddedConsent(host)
	if err != nil {
		return err
	}
	g.embeddedConsent = &consentWatch{host: host, committed: digest, pending: false}
	return nil
}

// The consent build emits only consent.html and its flat, isolated assets.
// Fingerprint those outputs rather than assuming which source or dependency
// owns them. A selected checkout predating consent has neither output.
func fingerprintEmbeddedConsent(host string) (consentDigest, error) {
	dist := filepath.Join(host, "dist")
	hash := sha256.New()
	var reader sourceInputReader
	if err := reader.hashFile(hash, dist, "consent.html"); err != nil {
		return consentDigest{}, fmt.Errorf("fingerprint embedded consent document: %w", err)
	}
	entries, err := os.ReadDir(filepath.Join(dist, "assets", "consent"))
	if err != nil && !os.IsNotExist(err) {
		return consentDigest{}, fmt.Errorf("list embedded consent assets: %w", err)
	}
	for _, entry := range entries {
		if err = reader.hashFile(hash, dist, "assets/consent/"+entry.Name()); err != nil {
			return consentDigest{}, fmt.Errorf("fingerprint embedded consent asset: %w", err)
		}
	}
	var digest consentDigest
	hash.Sum(digest[:0])
	return digest, nil
}

func (g *BuildGraph) publishedWatchConsent(change WatchChange) (consentDigest, error) {
	watch := g.embeddedConsent
	if watch == nil {
		return consentDigest{}, nil
	}
	if watch.pending || slices.Contains(change.Nodes, "host-frontend") || feedbackReplacesHost(change) {
		return fingerprintEmbeddedConsent(watch.host)
	}
	return watch.committed, nil
}

func (g *BuildGraph) buildSourceChange(ctx context.Context, h WatchHooks, change WatchChange, javascript []BuildNode) error {
	if err := g.auditComposition(ctx); err != nil {
		return err
	}
	if err := h.BeginFeedback(ctx, change); err != nil {
		return err
	}
	// Dirty SDK APIs are local development input, bound to exact source identity
	// on both build sides.
	if change.SDKChanged {
		for _, consumer := range g.plan.GoRoots {
			if _, err := g.verifySDK(ctx, consumer); err != nil {
				return err
			}
		}
	}
	if err := g.executeWatchProducers(ctx, change.Paths, javascript); err != nil {
		return err
	}
	consent, err := g.publishedWatchConsent(change)
	if err != nil {
		return err
	}
	watch := g.embeddedConsent
	if watch != nil && consent != watch.committed {
		watch.pending = true
	}
	if g.consentHostPending() && !feedbackReplacesHost(change) {
		change.Nodes = append(change.Nodes, "host-backend")
		if err = h.BeginFeedback(ctx, change); err != nil {
			return err
		}
	}
	if err = g.finishSourceChange(ctx, h, change); err != nil {
		return err
	}
	if watch != nil {
		watch.committed = consent
		watch.pending = false
	}
	return nil
}

// executeWatchProducers always regenerates bindings under the normal SDK
// checks. Only propagation across the bindings edge is conditional; the
// original feedback fence, host restart and managed readiness still apply.
func (g *BuildGraph) executeWatchProducers(ctx context.Context, paths []string, nodes []BuildNode) (resultErr error) {
	if len(nodes) == 0 {
		return nil
	}
	defer func() {
		// A partial batch must not establish a new bindings/JS pairing.
		if resultErr != nil {
			g.reuseMu.Lock()
			delete(g.outputs, bindingsNode)
			g.reuseMu.Unlock()
		}
	}()

	nodes, resultErr = g.afterBindingRefresh(ctx, paths, nodes)
	if resultErr != nil || len(nodes) == 0 {
		return resultErr
	}
	if err := g.execute(ctx, nodes, nil); err != nil {
		return err
	}
	for _, n := range nodes {
		digest, err := g.outputDigest(ctx, n)
		if err != nil {
			return err
		}
		g.recordOutput(n.ID, digest)
	}
	return nil
}

// Only split the batch when a previous publication can avoid downstream work.
func (g *BuildGraph) afterBindingRefresh(ctx context.Context, paths []string, nodes []BuildNode) ([]BuildNode, error) {
	previous, known := g.outputOf(bindingsNode)
	if !known || len(nodes) < 2 || nodes[0].ID != bindingsNode {
		return nodes, nil
	}
	if err := g.execute(ctx, nodes[:1], nil); err != nil {
		return nil, err
	}
	current, err := g.outputDigest(ctx, nodes[0])
	if err != nil {
		return nil, err
	}
	if current == previous {
		return g.watchIndependentJS(ctx, paths, nodes[1:])
	}
	g.recordOutput(bindingsNode, current)
	return nodes[1:], nil
}

func (g *BuildGraph) matchesPublication(ctx context.Context, node BuildNode) bool {
	want, known := g.outputOf(node.ID)
	if !known {
		return false
	}
	actual, err := g.outputDigest(ctx, node)
	return err == nil && actual == want
}

// A coalesced edit can independently select any descendant. Recompute the
// closure without the bindings edge. Fall back to the original batch unless
// every omitted output still matches this graph's controlled publication.
func (g *BuildGraph) watchIndependentJS(ctx context.Context, paths []string, nodes []BuildNode) ([]BuildNode, error) {
	independent, err := g.affectedNodes(paths, false)
	if err != nil {
		return nil, err
	}
	dirty := make(map[string]bool, len(independent))
	for _, n := range independent {
		dirty[n.ID] = true
	}
	for _, n := range nodes {
		if !dirty[n.ID] && !g.matchesPublication(ctx, n) {
			return nodes, nil
		}
	}
	return slices.DeleteFunc(nodes, func(n BuildNode) bool { return !dirty[n.ID] }), nil
}

func (g *BuildGraph) finishSourceChange(ctx context.Context, h WatchHooks, change WatchChange) error {
	var alreadyReady map[string]bool
	if feedbackReplacesHost(change) {
		ready, err := g.rebuildSourceHost(ctx, h)
		if err != nil {
			return err
		}
		alreadyReady = ready
	}
	generations, err := g.disableManagedDependencies(ctx, h)
	if err != nil {
		return err
	}
	if change.SDKChanged {
		if err = g.rebuildSourcePlugins(ctx, h, generations, alreadyReady); err != nil {
			return err
		}
	}
	if err = g.auditComposition(ctx); err != nil {
		return err
	}
	if err = h.RefreshConsumers(ctx, change); err != nil {
		return err
	}
	return h.CommitFeedback(ctx, change)
}

func (g *BuildGraph) rebuildSourceHost(ctx context.Context, h WatchHooks) (map[string]bool, error) {
	host := ""
	for _, n := range g.Nodes {
		if n.ID == "host-backend" {
			host = n.Directory
		}
	}
	before, err := g.verifySDK(ctx, host)
	if err != nil {
		return nil, err
	}
	g.emit("host-restart", "building", nil)
	ready, err := h.HostRebuildAndWait(ctx, HostBuildRequest{
		Workspace: g.workspace, SDK: before,
	})
	if err != nil {
		g.emit("host-restart", "error", err)
		return nil, err
	}
	// The native callback must also verify any explicit alternate module graph.
	if err = g.verifyUnchangedSDK(ctx, host, before); err != nil {
		return nil, err
	}
	g.emit("host-restart", "ready", nil)
	return ready, nil
}

func (g *BuildGraph) rebuildSourcePlugins(
	ctx context.Context, h WatchHooks, generations map[string]string, alreadyReady map[string]bool,
) error {
	ids := make([]string, 0, len(generations))
	for id := range generations {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		generation := generations[id]
		if alreadyReady[id] {
			if err := h.WaitPluginReady(ctx, id, generation); err != nil {
				return err
			}
			continue
		}
		g.emit("plugin-rebuild:"+id, "building", nil)
		err := h.Managed.RebuildPluginGeneration(ctx, id, generation)
		if err == nil {
			err = h.WaitPluginReady(ctx, id, generation)
		}
		if err != nil {
			g.emit("plugin-rebuild:"+id, "error", err)
			return err
		}
		g.emit("plugin-rebuild:"+id, "ready", nil)
	}
	return nil
}

// Watch is blocking and cancellation-owned. One workspace watcher owns output
// writes, while A08 retains plugin source watchers. Build failures are emitted
// and recover on the next edit; invalidated manifests and watcher I/O failures
// return to the supervisor for explicit reconfiguration, never auto-install.
func (g *BuildGraph) Watch(ctx context.Context, h WatchHooks) error {
	if h.Managed == nil || h.Generations == nil || h.WaitPluginReady == nil || h.HostRebuildAndWait == nil || h.RefreshConsumers == nil || h.BeginFeedback == nil || h.CommitFeedback == nil {
		return fmt.Errorf("managed generation, host supervisor, actual consumer readiness and paired feedback hooks are required")
	}
	lockPath, err := GeneratedLockPath(g.workspace, "watchgraph")
	if err != nil {
		return err
	}
	lockCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	lock, err := devsession.AcquirePrivateLock(lockCtx, filepath.Dir(lockPath), filepath.Base(lockPath))
	cancel()
	if err != nil {
		return fmt.Errorf("cannot acquire owned workspace dependency watch lock: %w", err)
	}
	defer lock.Close()
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()
	for _, root := range g.watchRoots() {
		if err = g.addWatchTree(w, root); err != nil {
			return err
		}
	}
	// Plugin module/metadata edits invalidate the graph; plugin Go source is not
	// recursively watched here and remains solely A08-owned.
	for _, plugin := range g.workspace.Manifest.Plugins {
		for _, r := range g.workspace.Manifest.Repositories {
			if r.ID != plugin.RepositoryID {
				continue
			}
			root := filepath.Join(g.workspace.Root, r.Directory)
			if err = w.Add(root); err != nil {
				return err
			}
			if _, statErr := os.Stat(filepath.Join(root, "ui")); statErr == nil {
				if err = w.Add(filepath.Join(root, "ui")); err != nil {
					return err
				}
			}
		}
	}
	if err = w.Add(g.workspace.Root); err != nil {
		return err
	}
	if _, err = g.disableManagedDependencies(ctx, h); err != nil {
		return err
	}
	// Restore the canonical watcher only if this generation still exists. Stop
	// and stale-generation errors cannot justify touching another process.
	defer func() {
		generations, e := h.Generations(context.WithoutCancel(ctx))
		if e == nil {
			for id, generation := range generations {
				_ = h.Managed.SetDependencyWatching(id, generation, true)
			}
		}
	}()
	delay := h.Debounce
	if delay <= 0 {
		delay = 350 * time.Millisecond
	}
	timer := time.NewTimer(delay)
	if !timer.Stop() {
		<-timer.C
	}
	defer timer.Stop()
	pending := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err, open := <-w.Errors:
			if !open {
				return fmt.Errorf("dependency watcher closed unexpectedly")
			}
			return err
		case event, open := <-w.Events:
			if !open {
				return fmt.Errorf("dependency watcher closed unexpectedly")
			}
			if event.Op&fsnotify.Chmod != 0 && event.Op&^fsnotify.Chmod == 0 {
				continue
			}
			name := event.Name
			if g.generatedSourceOutput(name) {
				continue
			}
			if event.Op&fsnotify.Create != 0 {
				if info, e := os.Lstat(name); e == nil && info.IsDir() {
					if ignoredBuildDirectory(filepath.Base(name)) {
						continue
					}
					if err = g.addWatchTree(w, name); err != nil {
						return err
					}
				}
			}
			// All selected source-policy inputs participate in composition freshness.
			relevant := sourceManifest(name)
			for _, root := range g.watchRoots() {
				if inside(root, name) || name == root {
					relevant = true
					break
				}
			}
			if !relevant {
				continue
			}
			relIgnored := false
			for _, root := range g.watchRoots() {
				if inside(root, name) {
					rel, _ := filepath.Rel(root, name)
					parts := strings.Split(filepath.ToSlash(rel), "/")
					for index, part := range parts {
						if ignoredBuildDirectory(part) && !(index == len(parts)-1 && sourceManifest(name)) {
							relIgnored = true
							break
						}
					}
				}
			}
			if relIgnored {
				continue
			}
			pending[name] = true
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(delay)
		case <-timer.C:
			paths := make([]string, 0, len(pending))
			for path := range pending {
				paths = append(paths, path)
			}
			sort.Strings(paths)
			if err = g.rebuildChange(ctx, paths, h); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				g.emit("graph", "error", err)
				for _, path := range paths {
					if sourceManifest(path) {
						return err
					}
				}
			} else {
				pending = map[string]bool{}
				g.emit("graph", "ready", nil)
			}
		}
	}
}
