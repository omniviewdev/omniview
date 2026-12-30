package devworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devdiag"
	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/instance"
)

const (
	kitNode           = "kit"
	runtimeNode       = "runtime"
	vitePluginNode    = "vite-plugin"
	providersNode     = "providers"
	javascriptKind    = "javascript"
	buildReadyPhase   = "ready"
	runScriptCommand  = "run"
	hostFrontendNode  = "host-frontend"
	goModuleFile      = "go.mod"
	buildFailurePhase = "error"
)

// BuildNode is one output owner. The graph runs independent nodes in parallel;
// consumers may inspect this list but must not execute nodes concurrently with
// Bootstrap or Watch.
type BuildNode struct {
	ID           string   `json:"id"`
	Directory    string   `json:"directory"`
	PNPMVersion  string   `json:"pnpmVersion,omitempty"`
	Dependencies []string `json:"dependencies,omitempty"`
	PluginID     string   `json:"pluginID,omitempty"`
	Kind         string   `json:"kind"`
	// Set on a watch-local copy only, never on the reusable graph.
	overlap *kitHostCheck
}

type HostBuildRequest struct {
	Workspace Workspace
	// SDK is the verified identity of the SDK the host is built against.
	SDK devsdk.Identity
	// Generated bindings, JS exports and frontend assets are already built.
	// The callback builds the actual selected host binary, without another
	// bindings/frontend writer. A native/server target is an orchestrator choice.
}

type BuildEvent struct {
	Node           string `json:"node"`
	Phase          string `json:"phase"` // building, ready, error, invalidated
	Error          string `json:"error,omitempty"`
	DurationMillis int64  `json:"durationMillis,omitempty"`
	OutputDigest   string `json:"outputDigest,omitempty"`
	cause          error
}

type BuildOptions struct {
	// The current owned supervisor generation authorizes generated build outputs.
	Generation string
	// An already-owned UUID profile runtime cache, never a source-tree cache.
	GoBuildCacheDirectory string
	// Required verifier of the selected SDK; normally devsdk.NewVerifier under
	// the manager's injected devsdk.Policy. A published selection is verified
	// per consumer from its effective module graph; a source selection from the
	// selected checkout.
	VerifySDK devsdk.Verifier
	// ObserveSDK, when set, receives a consumer's published SDK identity only
	// after it has passed a build's before/after comparison (or, for a
	// verification with no build around it, such as a plugin archive's
	// re-verification or a reused artifact's re-attestation, after the one
	// observation that was made and not contradicted). It reports; it never
	// authorizes.
	ObserveSDK func(consumer string, identity devsdk.Identity)
	// DowngradeSDK, when set, is called with the consumer's repository ID
	// whenever a verification of that consumer is refused, a before/after
	// comparison fails, or its node errors after an observation: whatever was
	// reported for the consumer is no longer evidence, so the reporter must
	// stop calling it verified.
	DowngradeSDK func(consumer string)
	// HostBuild must compile the selected host (including native/module flags).
	HostBuild func(context.Context, HostBuildRequest) error
	// Optional real Task adapter. Output must remain exclusively in outputDirectory.
	// An adapter may add explicit host GO_MODFILE/BUILD_FLAGS task variables.
	Bindings func(ctx context.Context, hostDirectory, outputDirectory string) error
	// HostVariant names every host build setting outside source files (mode,
	// tags); it is part of the bindings and Go node reuse fingerprints.
	HostVariant string
	// HostOutput is the generated tree HostBuild publishes. With ReuseHost it
	// enables host reuse: ReuseHost adopts that unchanged published tree as the
	// launch binary instead of compiling. Both empty disables host reuse.
	HostOutput string
	ReuseHost  func(ctx context.Context, sdk devsdk.Identity) error
	Output     io.Writer
	OnEvent    func(BuildEvent)
}

type BuildGraph struct {
	Nodes       []BuildNode `json:"nodes"`
	workspace   Workspace
	plan        linkPlan
	options     BuildOptions
	manager     *Manager
	name        string
	run         func(context.Context, string, string, ...string) ([]byte, error)
	runProducer func(context.Context, string, []string, string, ...string) ([]byte, error)
	toolInputs  func(context.Context, BuildNode) (string, error)
	mu          sync.Mutex
	eventMu     sync.Mutex
	attestMu    sync.Mutex // serializes recordArtifact
	// attested holds the verified SDK identity of every plugin binary this
	// graph recorded evidence for, keyed by plugin ID. Guarded by attestMu.
	attested map[string]devsdk.Identity
	// bindMu guards fingerprinted and built, the two sides of the check that a
	// node's reuse record names the identity its own build was verified under.
	bindMu sync.Mutex
	// fingerprinted is the SDK identity embedded in a Go node's latest input
	// fingerprint; built is the identity that node's latest build was verified
	// under (after its before/after comparison). Both are keyed by node ID.
	fingerprinted map[string]devsdk.Identity
	built         map[string]devsdk.Identity
	toolchainMu   sync.Mutex
	toolchains    map[string]pnpmToolchain

	// Bootstrap reuse fingerprints live in the UUID profile runtime; empty
	// disables reuse (build-only graphs and tests without a profile).
	reusePath   string
	reuseMu     sync.Mutex
	outputs     map[string]string
	builderOnce sync.Once
	builder     string
	builderErr  error

	// The supervisor must replace a host that serves its embedded frontend
	// after publishing frontend dist, but live Vite keeps ordinary HMR.
	rebuildEmbeddedFrontend bool
	// Only a live browser can defer the production bundle until the next
	// host build. Native Vite still needs embedded consent on package edits.
	liveBrowser           bool
	frontendBuildDeferred bool
	// The live native host still embeds consent; nil disables tracking.
	embeddedConsent *consentWatch
}

// NewBuildGraph accepts an applied, successfully installed link overlay even if
// dist exports do not exist yet. Bootstrap resolves exports only after building;
// it never mistakes a failed installer or peer check for a missing-dist issue.
func (m *Manager) NewBuildGraph(ctx context.Context, name string, opts BuildOptions) (*BuildGraph, error) {
	w, err := m.Inspect(ctx, name)
	if err != nil {
		return nil, err
	}
	profile, err := profileFor(w, m.options.Home, opts.Generation)
	if err != nil {
		return nil, err
	}
	if opts.GoBuildCacheDirectory != filepath.Join(profile.RuntimeRoot, "go-build") {
		return nil, fmt.Errorf("build cache must be the selected UUID profile runtime cache")
	}
	if err = devcontract.ValidateDefaultProfileOwnership(m.options.Home, w.Manifest.WorkspaceID); err != nil {
		return nil, err
	}
	j, err := loadLinkJournal(w)
	if err != nil {
		return nil, err
	}
	if j.Phase != "linked" || !sameManifest(j.Manifest, w.Manifest) {
		return nil, devcontract.Fail(3, "build_links_not_applied", "apply the selected dependency overlay successfully before building")
	}
	if err = j.Evidence.validateRoots(j.Plan.Roots); err != nil {
		return nil, err
	}
	if err = checkLinkFiles(w.Root, j); err != nil {
		return nil, err
	}
	if j.Plan.Composition == nil {
		return nil, fmt.Errorf("selected dependency composition is absent")
	}
	if err = devcompose.CheckInputs(*j.Plan.Composition); err != nil {
		return nil, err
	}
	g, err := compileBuildGraph(w, j.Plan, opts)
	if err != nil {
		return nil, err
	}
	g.manager = m
	g.name = name
	g.reusePath = filepath.Join(profile.RuntimeRoot, "build-reuse.json")
	return g, nil
}

// compileBuildGraph validates build options against the linked plan and plans
// the selected nodes. Producer output is wrapped once so parallel nodes never
// write it concurrently.
func compileBuildGraph(w Workspace, p linkPlan, opts BuildOptions) (*BuildGraph, error) {
	if opts.Generation == "" {
		return nil, fmt.Errorf("the current owned build generation is required")
	}
	cache, err := devcontract.CanonicalPath(opts.GoBuildCacheDirectory)
	if err != nil || !filepath.IsAbs(opts.GoBuildCacheDirectory) || cache != filepath.Clean(opts.GoBuildCacheDirectory) || cache == w.Root || inside(w.Root, cache) {
		return nil, fmt.Errorf("a canonical UUID runtime Go build cache outside source trees is required")
	}
	info, err := os.Lstat(cache)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("owned Go build cache must already exist")
	}
	if opts.HostBuild == nil {
		return nil, fmt.Errorf("a real selected-host build callback is required")
	}
	if opts.VerifySDK == nil {
		return nil, fmt.Errorf("a real SDK verifier is required")
	}
	if opts.Output != nil {
		opts.Output = &lockedWriter{writer: opts.Output}
	}
	g := &BuildGraph{workspace: w, plan: p, options: opts}
	g.run = g.command
	g.runProducer = g.commandWithEnvironment
	g.toolInputs = g.toolchainInputs
	nodes, err := planBuildNodes(w)
	if err != nil {
		return nil, err
	}
	g.Nodes = nodes
	return g, nil
}

// Both native bootstrap and build-only profiling use the same dependency order.
func planBuildNodes(w Workspace) ([]BuildNode, error) {
	var nodes []BuildNode
	host := ""
	repos := map[string]string{}
	for _, r := range w.Manifest.Repositories {
		repos[r.ID] = filepath.Join(w.Root, r.Directory)
		if r.ID == "omniview" {
			host = repos[r.ID]
		}
	}
	if host == "" {
		return nil, fmt.Errorf("selected host source is missing")
	}
	version, err := pinnedLinkVersion(host)
	if err != nil {
		return nil, err
	}
	add := func(id, dir, pin, kind string, deps ...string) {
		nodes = append(nodes, BuildNode{ID: id, Directory: dir, PNPMVersion: pin, Kind: kind, Dependencies: append([]string(nil), deps...)})
	}
	add(bindingsNode, host, "", bindingsNode)
	uiDeps := []string{}
	if w.Manifest.Links.UIRepositoryID != nil {
		ui := repos[*w.Manifest.Links.UIRepositoryID]
		pin, e := pinnedLinkVersion(ui)
		if e != nil {
			return nil, e
		}
		add("base-ui", filepath.Join(ui, "packages/base-ui"), pin, javascriptKind)
		add("ai-ui", filepath.Join(ui, "packages/ai-ui"), pin, javascriptKind, "base-ui")
		add("editors", filepath.Join(ui, "packages/editors"), pin, javascriptKind, "base-ui")
		uiDeps = []string{"base-ui", "ai-ui", "editors"}
	}
	packageDeps := append([]string(nil), uiDeps...)
	if w.Manifest.Links.HostPackages {
		// The kit is built in either UI flavour, before the runtime: the runtime's declarations and checks import the kit's built types (`task packages` builds it in the same order),
		// and the new UI imports it as a built package. No other node builds it; the Taskfile's frontend recipe does, for a host built by hand.
		add(kitNode, filepath.Join(host, "packages/kit"), version, javascriptKind)
		runtimeDeps := append([]string{bindingsNode, kitNode}, uiDeps...)
		add(runtimeNode, filepath.Join(host, "packages/omniviewdev-runtime"), version, javascriptKind, runtimeDeps...)
		add(vitePluginNode, filepath.Join(host, "packages/omniviewdev-vite-plugin"), version, javascriptKind, runtimeNode)
		packageDeps = append(packageDeps, kitNode, runtimeNode, vitePluginNode)
		if providersLinked(host) {
			add(providersNode, filepath.Join(host, providersPackage), version, javascriptKind)
			packageDeps = append(packageDeps, providersNode)
		}
	}
	frontendDeps := append([]string(nil), packageDeps...)
	for _, plugin := range w.Manifest.Plugins {
		source := repos[plugin.RepositoryID]
		if source == "" {
			return nil, fmt.Errorf("plugin %s has no selected source", plugin.ID)
		}
		dataOnly, includeUI, metadataErr := pluginParticipation(source)
		if metadataErr != nil {
			return nil, fmt.Errorf("plugin %s metadata: %w", plugin.ID, metadataErr)
		}
		if dataOnly {
			continue
		}
		if includeUI {
			frontend, pin, e := pluginFrontend(source)
			if e != nil {
				return nil, e
			}
			if frontend != "" {
				id := "plugin-ui:" + plugin.ID
				add(id, frontend, pin, javascriptKind, packageDeps...)
				frontendDeps = append(frontendDeps, id)
			}
		}
		if _, e := os.Stat(filepath.Join(source, goModuleFile)); e == nil {
			add("plugin-backend:"+plugin.ID, source, "", "plugin-backend")
			nodes[len(nodes)-1].PluginID = plugin.ID
		} else if !os.IsNotExist(e) {
			return nil, e
		}
	}
	add(hostFrontendNode, host, version, javascriptKind, frontendDeps...)
	add("host-backend", host, "", "host-backend", hostFrontendNode)
	return nodes, nil
}

func pluginFrontend(source string) (string, string, error) {
	frontend := source
	if _, err := os.Stat(filepath.Join(source, "ui/package.json")); err == nil {
		frontend = filepath.Join(source, "ui")
	} else if !os.IsNotExist(err) {
		return "", "", err
	}
	if _, err := os.Stat(filepath.Join(frontend, packageManifestFile)); os.IsNotExist(err) {
		return "", "", nil
	} else if err != nil {
		return "", "", err
	}
	pin, err := pinnedLinkVersion(frontend)
	return frontend, pin, err
}

// emit is serialized: parallel nodes never call OnEvent concurrently.
func (g *BuildGraph) emit(id, phase string, err error) {
	if g.options.OnEvent == nil {
		return
	}
	g.sendEvent(BuildEvent{Node: id, Phase: phase, Error: "", DurationMillis: 0, OutputDigest: "", cause: nil}, err)
}

func (g *BuildGraph) sendEvent(event BuildEvent, err error) {
	if err != nil {
		event.Error = devdiag.Safe(err.Error(), g.workspace.Root)
		event.cause = err
	}
	g.eventMu.Lock()
	defer g.eventMu.Unlock()
	g.options.OnEvent(event)
}

func (g *BuildGraph) command(ctx context.Context, dir, program string, args ...string) ([]byte, error) {
	return g.commandWithEnvironment(ctx, dir, nil, program, args...)
}

func (g *BuildGraph) commandWithEnvironment(ctx context.Context, dir string, environment []string, program string, args ...string) ([]byte, error) {
	if program == "pnpm" {
		selectedProgram, selectedArgs, err := g.PNPMCommand(ctx, devcompose.Version, args...)
		if err != nil {
			return nil, err
		}
		program, args = selectedProgram, selectedArgs
	}
	cmd := exec.Command(program, args...)
	cmd.Dir = dir
	// Module selection belongs to the selected actual go.mod, not ambient flags.
	// Host-only native modfiles are supplied explicitly by the host callback.
	// Only the selected SDK checkout may set SDK_SOURCE (callers pass it
	// explicitly): an ambient value would make the Taskfile replace the SDK with
	// a checkout the verifier never observed.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(key, "pnpm_config_pm_on_fail") || strings.EqualFold(key, kitHMREnvironment) || sdkSourceEnvironment(key) || workspaceRootEnvironment(key) {
			continue
		}
		switch key {
		case goWorkEnv, goFlagsEnv, goModuleModeEnv, "GOROOT", "GOCACHE", nodePathEnv, "GO_MODFILE", "OMNIVIEW_PNPM_NODE_PATH",
			"OMNIVIEW_BUILD_OUTPUT_DIRECTORY", shimsOutputEnvironment, shimsSourceEnvironment,
			workerOutputEnvironment, "OMNIVIEW_VITE_CACHE_DIRECTORY", compositionInstallEnvironment:
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.Env = append(cmd.Env, "GOWORK=off", "GOFLAGS=", goModuleModeEnv+"=on", "OMNIVIEW_PNPM_NODE_PATH=")
	if g.options.GoBuildCacheDirectory != "" {
		cmd.Env = append(cmd.Env, "GOCACHE="+g.options.GoBuildCacheDirectory)
	}
	cmd.Env = append(cmd.Env, environment...)
	var output strings.Builder
	cmd.Stdout = &output
	stderr := &childOutput{output: g.options.Output}
	cmd.Stderr = stderr
	err := RunRepositoryCommand(ctx, cmd, devsession.ProcessOwner{WorkspaceID: g.workspace.Manifest.WorkspaceID, Generation: g.options.Generation, Role: "build-command", Source: dir})
	if g.options.Output != nil && output.Len() > 0 {
		_, _ = io.WriteString(g.options.Output, output.String())
	}
	if err != nil {
		return nil, errors.Join(err, fmt.Errorf("%s failed in selected checkout:\n%s", program, devdiag.Safe(output.String()+"\n"+stderr.text, g.workspace.Root)))
	}
	return []byte(output.String()), nil
}

// goRunner is the owned Go command runner published-SDK verification uses: the
// same owned, cancellable, ledgered process path as every other graph command.
func (g *BuildGraph) goRunner() devsdk.Runner {
	return func(ctx context.Context, directory string, environment []string, args ...string) ([]byte, error) {
		return g.runProducer(ctx, directory, environment, "go", args...)
	}
}

// consumerName labels a Go consumer directory in typed diagnostics: the ID of
// the selected repository that owns it, or its directory name.
func (g *BuildGraph) consumerName(directory string) string {
	return workspaceConsumerName(g.workspace, directory)
}

// observeSDK reports an identity that earned the "verified" label to the
// graph's observer.
func (g *BuildGraph) observeSDK(consumer string, identity devsdk.Identity) {
	if g.options.ObserveSDK != nil {
		g.options.ObserveSDK(g.consumerName(consumer), identity)
	}
}

// downgradeSDK withdraws the "verified" label of a consumer.
func (g *BuildGraph) downgradeSDK(consumer string) {
	if g.options.DowngradeSDK != nil {
		g.options.DowngradeSDK(g.consumerName(consumer))
	}
}

// downgradeOnError withdraws the consumer's "verified" label when its node
// failed, whatever was observed earlier in the node, and passes err through.
func (g *BuildGraph) downgradeOnError(consumer string, err error) error {
	if err != nil {
		g.downgradeSDK(consumer)
	}
	return err
}

// verifySDK resolves the actual consumer module graph and identifies its live
// SDK: the selected checkout's source in source mode, the effective published
// module in published mode. A verification is an observation, not yet
// evidence: it never reports "verified" itself. A refusal withdraws the label
// the consumer may have earned before.
func (g *BuildGraph) verifySDK(ctx context.Context, consumer string) (devsdk.Identity, error) {
	identity, err := g.identifySDK(ctx, consumer)
	if err != nil {
		g.downgradeSDK(consumer)
		return devsdk.Identity{}, err
	}
	return identity, nil
}

// identifySDK is the verification itself, with no observation side effect.
func (g *BuildGraph) identifySDK(ctx context.Context, consumer string) (devsdk.Identity, error) {
	if g.plan.SDK.Mode() == devsdk.ModePublished {
		return g.verifyPublishedSDK(ctx, consumer, "")
	}
	var identity devsdk.Identity
	selection, ok := g.plan.SDK.Directory()
	if !ok {
		return identity, fmt.Errorf("SDK verification requires a selected local SDK source")
	}
	raw, err := g.run(ctx, consumer, "go", "list", "-m", "-json", devsdk.Module)
	if err != nil {
		return identity, err
	}
	var module struct {
		Path, Dir string
		Replace   *struct{ Dir, Version string }
	}
	if err = json.Unmarshal(raw, &module); err != nil {
		return identity, err
	}
	dir := module.Dir
	if module.Replace != nil {
		dir = module.Replace.Dir
		if module.Replace.Version != "" {
			return identity, fmt.Errorf("SDK replacement must be selected local source")
		}
	}
	actual, err := devcontract.CanonicalPath(dir)
	if err != nil {
		return identity, err
	}
	selected, err := devcontract.CanonicalPath(selection)
	if err != nil {
		return identity, err
	}
	if module.Path != devsdk.Module || dir == "" || actual != selected {
		return identity, fmt.Errorf("effective SDK source differs from selected feature source")
	}
	checkout, err := devsdk.SourceSelection(selected)
	if err != nil {
		return identity, err
	}
	identity, err = g.options.VerifySDK(ctx, devsdk.Request{Selection: checkout})
	if err != nil {
		return identity, err
	}
	if source, isSource := identity.Source(); !isSource || source.Directory != selected {
		return devsdk.Identity{}, fmt.Errorf("SDK verifier returned a different or incomplete selected source identity")
	}
	return identity, nil
}

// verifyPublishedSDK identifies the published SDK the consumer's effective
// module graph selects. modfile optionally names the consumer's explicit
// effective module file (the host's generated host.mod), verified in addition
// to the consumer's own go.mod.
func (g *BuildGraph) verifyPublishedSDK(ctx context.Context, consumer, modfile string) (devsdk.Identity, error) {
	identity, err := g.options.VerifySDK(ctx, devsdk.Request{
		Selection: g.plan.SDK,
		Consumer:  devsdk.Consumer{Name: g.consumerName(consumer), Directory: consumer, Modfile: modfile},
		Run:       g.goRunner(),
	})
	if err != nil {
		return devsdk.Identity{}, err
	}
	if _, isPublished := identity.Published(); !isPublished {
		return devsdk.Identity{}, fmt.Errorf("SDK verifier returned a source identity for a published selection")
	}
	return identity, nil
}

// verifyUnchangedSDK observes the consumer's SDK again and requires it to
// equal before, the identity the build started under. Only an identity that
// passes this comparison is reported as verified; a refusal or a change
// withdraws the label.
func (g *BuildGraph) verifyUnchangedSDK(ctx context.Context, consumer string, before devsdk.Identity) error {
	after, err := g.verifySDK(ctx, consumer)
	if err != nil {
		return err
	}
	if after != before {
		g.downgradeSDK(consumer)
		if before.Mode() == devsdk.ModePublished {
			return devsdk.IdentityChanged(g.consumerName(consumer), "the effective published plugin SDK changed during the build; the artifact was not attested")
		}
		return fmt.Errorf("selected SDK source changed during build; artifact was not attested")
	}
	g.observeSDK(consumer, after)
	return nil
}

// buildNode runs one node's producer and publishes its owned outputs. Go
// nodes bind their outputs to an SDK identity verified before and after, and
// a failure anywhere in the node withdraws the consumer's "verified" label.
func (g *BuildGraph) buildNode(ctx context.Context, n BuildNode) error {
	switch n.Kind {
	case bindingsNode:
		return g.downgradeOnError(n.Directory, g.buildBindings(ctx, n))
	case javascriptKind:
		return g.buildJavaScript(ctx, n)
	case liveFrontendCheck:
		return g.checkLiveFrontend(ctx, n)
	case "plugin-backend":
		return g.downgradeOnError(n.Directory, g.buildPluginBackend(ctx, n))
	case "host-backend":
		return g.downgradeOnError(n.Directory, g.buildHostBackend(ctx, n))
	default:
		return fmt.Errorf("unknown build node kind %q", n.Kind)
	}
}

func (g *BuildGraph) buildPluginBackend(ctx context.Context, n BuildNode) error {
	binary, identity, err := g.buildPluginBackendOutput(ctx, n)
	if err != nil {
		return err
	}
	// Trusted local rebuild binds binary bytes to the exact dirty source snapshot.
	if err = g.recordArtifact(n.PluginID, binary, identity); err != nil {
		return err
	}
	g.recordBuilt(n.ID, identity)
	return nil
}

// buildPluginBackendOutput is the canonical native output producer. Its caller
// must record the verified bytes before using them as a trusted artifact. A
// stopped finite build may release its profile guard between output production
// and recording; archive publication independently rechecks the SDK and ledgers.
func (g *BuildGraph) buildPluginBackendOutput(ctx context.Context, n BuildNode) (string, devsdk.Identity, error) {
	before, err := g.verifySDK(ctx, n.Directory)
	if err != nil {
		return "", before, err
	}
	prepared, err := PrepareGeneratedTree(g.workspace, "build/"+n.PluginID, g.options.Generation)
	if err != nil {
		return "", before, err
	}
	stagedBinary := filepath.Join(prepared.Directory, "plugin")
	args := []string{"build"}
	if before.Mode() == devsdk.ModePublished {
		// Never the repository's vendor tree, never an implicit go.mod edit.
		args = append(args, "-mod=readonly")
	}
	_, buildErr := g.run(ctx, n.Directory, "go", append(args, "-o", stagedBinary, "./pkg")...)
	if errors.Is(buildErr, errOwnedCommandUncertain) {
		return "", before, errors.Join(buildErr, prepared.stageFile.Close())
	}
	// Proven terminal failures may leave real controlled partial output.
	// Unknown descendant lifetimes above retain the durable writing intent.
	if err = errors.Join(buildErr, RecordGeneratedTree(prepared)); err != nil {
		return "", before, err
	}
	binary := filepath.Join(prepared.Destination, "plugin")
	if err = g.verifyUnchangedSDK(ctx, n.Directory, before); err != nil {
		return "", before, err
	}
	if err = devsdk.VerifyBinary(g.consumerName(n.Directory), binary, before); err != nil {
		return "", before, err
	}
	return binary, before, nil
}

func (g *BuildGraph) buildHostBackend(ctx context.Context, n BuildNode) error {
	before, err := g.verifySDK(ctx, n.Directory)
	if err != nil {
		return err
	}
	if err = g.options.HostBuild(ctx, HostBuildRequest{
		Workspace: g.workspace, SDK: before,
	}); err != nil {
		return err
	}
	if err = g.verifyUnchangedSDK(ctx, n.Directory, before); err != nil {
		return err
	}
	g.recordBuilt(n.ID, before)
	return nil
}

// recordBuilt remembers the identity a Go node's build was verified under.
func (g *BuildGraph) recordBuilt(nodeID string, identity devsdk.Identity) {
	g.bindMu.Lock()
	defer g.bindMu.Unlock()
	if g.built == nil {
		g.built = map[string]devsdk.Identity{}
	}
	g.built[nodeID] = identity
}

// recordFingerprinted remembers the identity embedded in a Go node's input
// fingerprint.
func (g *BuildGraph) recordFingerprinted(nodeID string, identity devsdk.Identity) {
	g.bindMu.Lock()
	defer g.bindMu.Unlock()
	if g.fingerprinted == nil {
		g.fingerprinted = map[string]devsdk.Identity{}
	}
	g.fingerprinted[nodeID] = identity
}

// recordArtifact attests a plugin binary to its verified SDK source. The
// profile lock it takes fails fast on contention, so parallel plugin nodes in
// this graph take turns instead of failing each other with profile_busy.
func (g *BuildGraph) recordArtifact(pluginID, binary string, sdk devsdk.Identity) error {
	g.attestMu.Lock()
	defer g.attestMu.Unlock()
	if err := instance.RecordBuiltArtifactAtHome(g.artifactHome(), g.workspace.ResolvedWorkspace, pluginID, binary, sdk); err != nil {
		return err
	}
	if g.attested == nil {
		g.attested = map[string]devsdk.Identity{}
	}
	g.attested[pluginID] = sdk
	return nil
}

func (g *BuildGraph) artifactHome() string {
	if g.manager != nil {
		return g.manager.options.Home
	}
	return ""
}

// attestedIdentity returns the SDK identity under which this graph recorded
// destination-owned build evidence for pluginID.
func (g *BuildGraph) attestedIdentity(pluginID string) (devsdk.Identity, bool) {
	g.attestMu.Lock()
	defer g.attestMu.Unlock()
	identity, ok := g.attested[pluginID]
	return identity, ok
}

func (g *BuildGraph) withBuildLock(ctx context.Context, fn func() error) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	lockPath, err := GeneratedLockPath(g.workspace, "buildgraph")
	if err != nil {
		return err
	}
	lockCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	lock, err := devsession.AcquirePrivateLock(lockCtx, filepath.Dir(lockPath), filepath.Base(lockPath))
	cancel()
	if err != nil {
		return fmt.Errorf("cannot acquire owned workspace build lock: %w", err)
	}
	defer lock.Close()
	if err = ctx.Err(); err != nil {
		return err
	}
	return fn()
}

// maxParallelBuilds bounds concurrent producers. The widest real graph level
// (UI libraries, bindings, plugin frontends/backends) is about
// four nodes; more would only add compiler memory pressure.
const maxParallelBuilds = 4

// buildParallelism is the producer concurrency for this machine.
func buildParallelism() int {
	return max(1, min(maxParallelBuilds, runtime.NumCPU()/2))
}

// execute starts nodes in plan order as soon as every dependency within the
// batch has finished, with at most buildParallelism producers at once. After
// the first failure or cancellation no further node starts; running siblings
// finish normally, so their owned processes and outputs settle before the
// first error (prefixed with its node) is returned. A non-nil reuse state
// enables fingerprinted reuse of unchanged nodes.
func (g *BuildGraph) execute(ctx context.Context, nodes []BuildNode, reuse *buildReuseState) error {
	type result struct {
		id  string
		err error
	}
	pending := append([]BuildNode(nil), nodes...)
	batch := map[string]bool{}
	for _, n := range nodes {
		batch[n.ID] = true
	}
	finished := map[string]bool{}
	ready := func(n BuildNode) bool {
		for _, dependency := range n.Dependencies {
			if batch[dependency] && !finished[dependency] {
				return false
			}
		}
		return true
	}
	results := make(chan result)
	running, limit := 0, buildParallelism()
	var failed atomic.Bool
	var failure error
	for {
		if failure == nil && !failed.Load() && ctx.Err() == nil {
			for i := 0; i < len(pending) && running < limit && !failed.Load(); {
				n := pending[i]
				if !ready(n) {
					i++
					continue
				}
				pending = append(pending[:i], pending[i+1:]...)
				running++
				g.emit(n.ID, buildingPhase, nil)
				go func() {
					started := time.Now()
					err := g.produce(ctx, n, reuse)
					if err != nil {
						failed.Store(true)
					}
					if g.options.OnEvent != nil {
						event := BuildEvent{Node: n.ID, Phase: buildReadyPhase, DurationMillis: time.Since(started).Milliseconds(), Error: "", OutputDigest: "", cause: nil}
						if err != nil {
							event.Phase = buildFailurePhase
						} else if reuse != nil || n.Kind == javascriptKind || n.Kind == bindingsNode {
							event.OutputDigest, _ = g.outputOf(n.ID)
						}
						g.sendEvent(event, err)
					}
					if err != nil {
						err = fmt.Errorf("%s: %w", n.ID, err)
					}
					results <- result{id: n.ID, err: err}
				}()
			}
		}
		if running == 0 {
			break
		}
		r := <-results
		running--
		if r.err != nil {
			if failure == nil {
				failure = r.err
			}
			continue
		}
		finished[r.id] = true
	}
	if failure != nil {
		return failure
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(pending) > 0 {
		return fmt.Errorf("build node %s has an unsatisfiable dependency", pending[0].ID)
	}
	return nil
}

// Bootstrap audits the complete installed composition before any producer.
// It never reinstalls dependencies under live consumers.
func (g *BuildGraph) Bootstrap(ctx context.Context) error {
	return g.withBuildLock(ctx, func() error {
		if err := g.auditComposition(ctx); err != nil {
			return err
		}
		var reuse *buildReuseState
		if g.reusePath != "" {
			reuse = g.loadBuildReuse()
		}
		if err := g.execute(ctx, g.Nodes, reuse); err != nil {
			return err
		}
		if g.manager == nil {
			return fmt.Errorf("build graph has no selected workspace manager")
		}
		report, err := g.manager.InspectLinks(ctx, g.name)
		if err != nil {
			return err
		}
		if report.Phase != "linked" {
			return fmt.Errorf("dependency overlay is not linked")
		}
		for _, r := range report.Resolutions {
			if r.Problem != "" {
				return fmt.Errorf("effective dependency unresolved for %s in %s: %s", r.Package, r.Consumer, r.Problem)
			}
		}
		return g.auditComposition(ctx)
	})
}

func (g *BuildGraph) auditComposition(ctx context.Context) error {
	if g.plan.Composition == nil {
		return fmt.Errorf("selected dependency composition is absent; stop and reconfigure")
	}
	p := *g.plan.Composition
	if err := devcompose.Validate(g.workspace.ResolvedWorkspace, p); err != nil {
		return err
	}
	j, err := loadLinkJournal(g.workspace)
	if err != nil {
		return err
	}
	if j.Phase != "linked" || !sameManifest(j.Manifest, g.workspace.Manifest) {
		return fmt.Errorf("dependency composition is not linked; stop and reconfigure")
	}
	if err := checkLinkFiles(g.workspace.Root, j); err != nil {
		return err
	}
	// Check peers even when a source edit would be hidden by pnpm install's
	// warm/up-to-date fast path. Never mutate modules to repair a running graph.
	_, peerErr := g.run(ctx, p.Root, "pnpm", "-r", "peers", "check", "--json", "--lockfile-only")
	inputErr := devcompose.CheckInputs(p)
	fileErr := checkLinkFiles(g.workspace.Root, j)
	if peerErr != nil || inputErr != nil || fileErr != nil {
		return errors.Join(peerErr, inputErr, fileErr, fmt.Errorf("dependency composition changed or peer audit failed; stop and explicitly reconfigure/link/bootstrap"))
	}
	return nil
}

// ViteEnvironment provides only selected absolute repository roots. Consumers
// must pass this to both host and plugin Vite children before their first launch.
func (g *BuildGraph) ViteEnvironment() ([]string, error) {
	roots := make([]string, 0, len(g.workspace.Manifest.Repositories))
	for _, r := range g.workspace.Manifest.Repositories {
		p, err := devcontract.CanonicalPath(filepath.Join(g.workspace.Root, r.Directory))
		if err != nil {
			return nil, err
		}
		roots = append(roots, p)
	}
	raw, err := json.Marshal(roots)
	if err != nil {
		return nil, err
	}
	return []string{"OMNIVIEW_VITE_ALLOWED_ROOTS=" + string(raw)}, nil
}

// lockedWriter serializes producer output shared by parallel nodes.
type lockedWriter struct {
	mu     sync.Mutex
	writer io.Writer
}

// Write forwards p to the wrapped writer under the lock.
func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writer.Write(p)
}
