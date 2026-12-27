package devworkspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/devsession"
)

// Bootstrap reuses a node only when its input fingerprint equals the one
// recorded after its last successful build AND its owned outputs still match
// that build's recorded output digest. Inputs are the node's selected source
// files, its dependencies' output digests, the installed composition, the
// toolchains and this builder executable. Watch may verify these receipts
// for external kit consumers but never writes them.
type buildReuseRecord struct {
	Inputs  string `json:"inputs"`
	Outputs string `json:"outputs"`
}

type buildReuseState struct {
	SchemaVersion int                         `json:"schemaVersion"`
	WorkspaceID   string                      `json:"workspaceID"`
	Nodes         map[string]buildReuseRecord `json:"nodes"`
}

const buildReuseSchema = 3

// loadBuildReuse reads this workspace's reuse records. A missing, foreign or
// older-schema record yields an empty state, so every node rebuilds.
func (g *BuildGraph) loadBuildReuse() *buildReuseState {
	state := &buildReuseState{SchemaVersion: buildReuseSchema, WorkspaceID: g.workspace.Manifest.WorkspaceID, Nodes: map[string]buildReuseRecord{}}
	var stored buildReuseState
	err := devsession.ReadPrivateJSON(g.reusePath, &stored)
	switch {
	case err == nil && stored.SchemaVersion == buildReuseSchema && stored.WorkspaceID == state.WorkspaceID && stored.Nodes != nil:
		state.Nodes = stored.Nodes
	case err != nil && !os.IsNotExist(err):
		g.logf("build reuse: ignoring unreadable fingerprint record: %v", err)
	}
	return state
}

// setBuildReuse records (or, with an empty record, forgets) one node and
// persists the whole state. Forgetting precedes every rebuild, so an
// interrupted build never leaves a stale record that names its old outputs.
func (g *BuildGraph) setBuildReuse(state *buildReuseState, id string, record buildReuseRecord) error {
	g.reuseMu.Lock()
	defer g.reuseMu.Unlock()
	if record == (buildReuseRecord{}) {
		if _, ok := state.Nodes[id]; !ok {
			return nil
		}
		delete(state.Nodes, id)
	} else {
		state.Nodes[id] = record
	}
	return devsession.WritePrivateJSON(g.reusePath, state)
}

// recordOutput publishes a finished node's output digest to its dependents.
func (g *BuildGraph) recordOutput(id, digest string) {
	g.reuseMu.Lock()
	defer g.reuseMu.Unlock()
	if g.outputs == nil {
		g.outputs = map[string]string{}
	}
	g.outputs[id] = digest
}

// outputOf returns a finished node's output digest within this execution.
func (g *BuildGraph) outputOf(id string) (string, bool) {
	g.reuseMu.Lock()
	defer g.reuseMu.Unlock()
	digest, ok := g.outputs[id]
	return digest, ok
}

// logf writes one reuse diagnostic line to the producer output, if any.
func (g *BuildGraph) logf(format string, args ...any) {
	if g.options.Output != nil {
		_, _ = fmt.Fprintf(g.options.Output, format+"\n", args...)
	}
}

// produce builds one node, or with a reuse state reuses its unchanged outputs.
// Fingerprint failures never fail the build; they only disable reuse for the
// node. Output digests after a successful build are mandatory evidence.
func (g *BuildGraph) produce(ctx context.Context, n BuildNode, state *buildReuseState) error {
	if state == nil {
		return g.buildNode(ctx, n)
	}
	g.forgetBinding(n.ID)
	inputs, err := g.nodeInputs(ctx, n)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		g.logf("build reuse: %s: cannot fingerprint inputs, rebuilding: %v", n.ID, err)
		inputs = ""
	}
	g.reuseMu.Lock()
	previous, known := state.Nodes[n.ID]
	g.reuseMu.Unlock()
	if inputs != "" && known && previous.Inputs == inputs {
		outputs, err := g.reuseOutputs(ctx, n)
		if err == nil && outputs == previous.Outputs {
			g.recordOutput(n.ID, outputs)
			g.logf("build reuse: %s: inputs and outputs unchanged, skipped", n.ID)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			err = errors.New("outputs differ from the recorded build")
		}
		g.logf("build reuse: %s: rebuilding, %v", n.ID, err)
	} else if known {
		g.logf("build reuse: %s: rebuilding, inputs changed", n.ID)
	}
	if err = g.setBuildReuse(state, n.ID, buildReuseRecord{}); err != nil {
		return err
	}
	if err = g.buildNode(ctx, n); err != nil {
		return err
	}
	outputs, err := g.outputDigest(ctx, n)
	if err != nil {
		return fmt.Errorf("built outputs of %s do not validate: %w", n.ID, err)
	}
	g.recordOutput(n.ID, outputs)
	if inputs == "" {
		return nil
	}
	// The fingerprint embeds the SDK identity observed before the build; the
	// build attested the identity it verified itself. A record that names a
	// different identity than its own build ran under would let a later run
	// reuse these outputs for an SDK they were never built against.
	if err = g.checkBinding(n); err != nil {
		g.logf("build reuse: %s: not recorded for reuse, %v", n.ID, err)
		return nil
	}
	return g.setBuildReuse(state, n.ID, buildReuseRecord{Inputs: inputs, Outputs: outputs})
}

// forgetBinding drops what an earlier pass of the node bound.
func (g *BuildGraph) forgetBinding(nodeID string) {
	g.bindMu.Lock()
	defer g.bindMu.Unlock()
	delete(g.fingerprinted, nodeID)
	delete(g.built, nodeID)
}

// checkBinding requires a Go node's build identity to equal the identity its
// input fingerprint embeds. A published node must have both; a source node is
// compared when both are known.
func (g *BuildGraph) checkBinding(n BuildNode) error {
	if n.Kind == javascriptKind {
		return nil
	}
	g.bindMu.Lock()
	fingerprinted, haveFingerprint := g.fingerprinted[n.ID]
	built, haveBuilt := g.built[n.ID]
	g.bindMu.Unlock()
	if !haveFingerprint || !haveBuilt {
		if g.plan.SDK.Mode() == devsdk.ModePublished {
			return errors.New("the build's SDK identity is not bound to its fingerprint")
		}
		return nil
	}
	if fingerprinted != built {
		return errors.New("the SDK identity changed between fingerprinting and the build's own verification")
	}
	return nil
}

// reuseOutputs validates a previous build's outputs for reuse, re-establishing
// any launch-time evidence the skipped build would have produced.
func (g *BuildGraph) reuseOutputs(ctx context.Context, n BuildNode) (string, error) {
	switch n.Kind {
	case "plugin-backend":
		digest, err := g.outputDigest(ctx, n)
		if err != nil {
			return "", err
		}
		return digest, g.downgradeOnError(n.Directory, g.reusePluginBackend(ctx, n))
	case "host-backend":
		if g.options.ReuseHost == nil {
			return "", errors.New("host reuse is not supported by this builder")
		}
		digest, err := g.outputDigest(ctx, n)
		if err != nil {
			return "", err
		}
		return digest, g.downgradeOnError(n.Directory, g.reuseHost(ctx, n))
	default:
		return g.outputDigest(ctx, n)
	}
}

// reusePluginBackend re-attests a reused plugin binary. The SDK identity is
// observed again, and under a published identity the binary's own Go build
// information must name exactly that release before any evidence is recorded:
// a binary built against another release is never attested.
func (g *BuildGraph) reusePluginBackend(ctx context.Context, n BuildNode) error {
	identity, err := g.reuseIdentity(ctx, n)
	if err != nil {
		return err
	}
	destination, err := generatedPath(g.workspace, filepath.Join("build", n.PluginID))
	if err != nil {
		return err
	}
	binary := filepath.Join(destination, "plugin")
	if identity.Mode() == devsdk.ModePublished {
		if err = devsdk.VerifyBinary(g.consumerName(n.Directory), binary, identity); err != nil {
			return err
		}
	}
	if err = g.recordArtifact(n.PluginID, binary, identity); err != nil {
		return err
	}
	g.observeSDK(n.Directory, identity)
	return nil
}

// reuseHost adopts the previously built host through the builder's callback,
// which checks the adopted binary against the identity observed here.
func (g *BuildGraph) reuseHost(ctx context.Context, n BuildNode) error {
	identity, err := g.reuseIdentity(ctx, n)
	if err != nil {
		return err
	}
	if err = g.options.ReuseHost(ctx, identity); err != nil {
		return err
	}
	g.observeSDK(n.Directory, identity)
	return nil
}

// reuseIdentity observes the SDK a reused node would be attested under and
// requires it to equal the identity its fingerprint embedded: the fingerprint
// that matched named another SDK otherwise.
func (g *BuildGraph) reuseIdentity(ctx context.Context, n BuildNode) (devsdk.Identity, error) {
	identity, err := g.verifySDK(ctx, n.Directory)
	if err != nil {
		return devsdk.Identity{}, err
	}
	g.bindMu.Lock()
	fingerprinted, known := g.fingerprinted[n.ID]
	g.bindMu.Unlock()
	if known && fingerprinted != identity {
		return devsdk.Identity{}, errors.New("the SDK identity changed since the node was fingerprinted")
	}
	return identity, nil
}

// outputDigest returns a content digest of every owned output of a node, each
// verified unchanged since its controlled publication.
func (g *BuildGraph) outputDigest(ctx context.Context, n BuildNode) (string, error) {
	w := g.workspace.ResolvedWorkspace
	switch n.Kind {
	case bindingsNode, javascriptKind:
		outputs := []devoutputs.Publication{nodePublication(n)}
		switch n.ID {
		case vitePluginNode:
			outputs = append(outputs, devoutputs.Publication{Consumer: n.Directory, Kind: devoutputs.Shims, DeclarationsOnly: false})
		case hostFrontendNode:
			outputs = append(outputs, devoutputs.Publication{Consumer: n.Directory, Kind: devoutputs.YAMLWorker, DeclarationsOnly: false})
		}
		parts, err := devoutputs.PublishedTogether(ctx, w, outputs)
		if err != nil {
			return "", err
		}
		for i, output := range outputs {
			parts[i] = string(output.Kind) + "=" + parts[i]
		}
		return strings.Join(parts, ";"), nil
	case "plugin-backend":
		return publishedGeneratedTree(g.workspace, filepath.Join("build", n.PluginID))
	case "host-backend":
		if g.options.HostOutput == "" {
			return "", errors.New("host output location is unknown")
		}
		return publishedGeneratedTree(g.workspace, g.options.HostOutput)
	default:
		return "", fmt.Errorf("unknown build node kind %q", n.Kind)
	}
}

func nodePublication(n BuildNode) devoutputs.Publication {
	kind := devoutputs.Distribution
	if n.Kind == bindingsNode {
		kind = devoutputs.Bindings
	}
	return devoutputs.Publication{Consumer: n.Directory, Kind: kind, DeclarationsOnly: false}
}

// The runtime can externalize kit values while consuming kit declarations.
// Keep the complete digest for every other consumer and for older checkouts.
// Include the export map: identical files may resolve to different entries.
func (g *BuildGraph) runtimeKitInput(ctx context.Context, runtime BuildNode, full string) (string, error) {
	pkg, readErr := readLinkPackage(runtime.Directory)
	if readErr != nil || pkg["omniviewExternalKit"] != true {
		return full, readErr
	}
	for _, kit := range g.Nodes {
		if kit.ID != kitNode {
			continue
		}
		types, err := devoutputs.PublishedTogether(ctx, g.workspace.ResolvedWorkspace, []devoutputs.Publication{
			{Consumer: kit.Directory, Kind: devoutputs.Distribution, DeclarationsOnly: true},
		})
		if err != nil || types[0] == "" {
			return full, err
		}
		manifest, err := os.ReadFile(filepath.Join(kit.Directory, packageManifestFile))
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("declarations=%s;manifest=%x", types[0], sha256.Sum256(manifest)), nil
	}
	return full, nil
}

// nodeInputs fingerprints everything a node's producer reads. It runs only
// after every dependency has finished, so dependency outputs are final.
func (g *BuildGraph) nodeInputs(ctx context.Context, n BuildNode) (string, error) {
	hash := sha256.New()
	builder, err := g.builderDigest()
	if err != nil {
		return "", err
	}
	fmt.Fprintf(hash, "omniview-build-inputs-v1\x00builder\x00%s\x00node\x00%s\x00%s\x00%s\x00%s\x00%s\x00", builder, n.ID, n.Kind, n.Directory, n.PNPMVersion, n.PluginID)
	if n.ID == hostFrontendNode || n.Kind == bindingsNode || n.Kind == "host-backend" {
		// Never embed a cached current frontend in a next host, or vice versa.
		fmt.Fprintf(hash, "ui\x00%t\x00", nextUI())
	}
	dependencies := append([]string(nil), n.Dependencies...)
	sort.Strings(dependencies)
	for _, dependency := range dependencies {
		digest, ok := g.outputOf(dependency)
		if !ok {
			return "", fmt.Errorf("dependency %s has no verified output", dependency)
		}
		if n.ID == runtimeNode && dependency == kitNode {
			digest, err = g.runtimeKitInput(ctx, n, digest)
			if err != nil {
				return "", err
			}
		}
		fmt.Fprintf(hash, "dependency\x00%s\x00%s\x00", dependency, digest)
	}
	tools, err := g.toolInputs(ctx, n)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(hash, "tools\x00%s\x00", tools)
	if err = g.sourceInputs(ctx, n, hash); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// toolchainInputs identifies the toolchains and non-file settings a node's
// producer uses: Node, pinned pnpm and the installed composition for
// JavaScript; the Go toolchain, selected SDK identity and host variant for Go.
func (g *BuildGraph) toolchainInputs(ctx context.Context, n BuildNode) (string, error) {
	var b strings.Builder
	if n.Kind != javascriptKind {
		identity, err := g.verifySDK(ctx, n.Directory)
		if err != nil {
			return "", err
		}
		g.recordFingerprinted(n.ID, identity)
		version, err := goVersion(ctx, n.Directory)
		if err != nil {
			return "", err
		}
		// The SDK mode and the complete validated identity are fingerprint
		// inputs: a published release, a different checksum or a source
		// checkout can never reuse another's outputs.
		switch identity.Mode() {
		case devsdk.ModeSource:
			source, _ := identity.Source()
			fmt.Fprintf(&b, "sdk\x00source\x00%s\x00%s", source.Revision, source.SourceDigest)
		case devsdk.ModePublished:
			published, _ := identity.Published()
			fmt.Fprintf(&b, "sdk\x00published\x00%s\x00%s\x00%s\x00%s", published.Module, published.Version, published.ModuleSum, published.GoModSum)
		default:
			return "", errors.New("build reuse has no fingerprint for an unverified SDK identity")
		}
		fmt.Fprintf(&b, "\x00go\x00%s\x00variant\x00%s", version, g.options.HostVariant)
		return b.String(), nil
	}
	if g.plan.Composition == nil {
		return "", errors.New("selected dependency composition is absent")
	}
	composition, err := json.Marshal(g.plan.Composition)
	if err != nil {
		return "", err
	}
	tool, err := g.preparePNPMToolchain(ctx, devcompose.Version)
	if err != nil {
		return "", err
	}
	node, err := os.Stat(tool.node)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "composition\x00%x\x00node\x00%s\x00%d\x00%d", sha256.Sum256(composition), tool.node, node.Size(), node.ModTime().UnixNano())
	for _, file := range tool.files {
		fmt.Fprintf(&b, "\x00launcher\x00%s\x00%o\x00%x", file.Name, file.Mode, sha256.Sum256(file.Data))
	}
	return b.String(), nil
}

// builderDigest hashes this builder executable once, so any builder change
// (commands, environment, ownership rules) invalidates every reuse record.
func (g *BuildGraph) builderDigest() (string, error) {
	g.builderOnce.Do(func() {
		executable, err := os.Executable()
		if err == nil {
			executable, err = filepath.EvalSymlinks(executable)
		}
		if err != nil {
			g.builderErr = err
			return
		}
		file, err := os.Open(executable)
		if err != nil {
			g.builderErr = err
			return
		}
		defer file.Close()
		hash := sha256.New()
		if _, err = io.Copy(hash, file); err != nil {
			g.builderErr = err
			return
		}
		g.builder = hex.EncodeToString(hash.Sum(nil))
	})
	return g.builder, g.builderErr
}

// goVersion reports the Go toolchain selected for directory, including any
// go.mod toolchain switch.
func goVersion(ctx context.Context, directory string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", "env", "GOVERSION")
	cmd.Dir = directory
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	raw, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go toolchain version: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}

var parentReference = regexp.MustCompile(`(?:^|[\s"'=])((?:\.\./)+[^\s"'&|;<>()]+)`)

var sourcePathspecEscaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`)

// sourceInputs hashes the selected repository files a node reads: everything
// below its directory, files directly inside each ancestor up to the
// repository root (shared configs, manifests and lockfiles), and paths outside
// the package referenced by its package.json scripts. Sibling packages are
// covered by dependency output digests instead, and so are the files the
// graph itself writes into source trees (distributions such as the host's
// tracked dist/.gitkeep, bindings, shims, YAML worker, Vite config stamps):
// hashing those as source would make every producer that runs before them in
// a bootstrap look changed in the next one.
func (g *BuildGraph) sourceInputs(ctx context.Context, n BuildNode, hash io.Writer) error {
	repository := ""
	for _, r := range g.workspace.Manifest.Repositories {
		root := filepath.Join(g.workspace.Root, r.Directory)
		if (root == n.Directory || inside(root, n.Directory)) && len(root) > len(repository) {
			repository = root
		}
	}
	if repository == "" {
		return fmt.Errorf("node %s is outside every selected repository", n.ID)
	}
	directory, err := filepath.Rel(repository, n.Directory)
	if err != nil {
		return err
	}
	directory = filepath.ToSlash(directory)
	trees := []string{directory}
	if n.ID == vitePluginNode {
		// check-shim-exports reads the host's singleton registry directly.
		trees = append(trees, hostSharedRegistry)
	}
	if n.ID == runtimeNode {
		// copy-contract puts the host's contract index into the package, and what internal/version says of the app, which it
		// asks by scripts/appinfo.
		trees = append(trees, "backend/internal/contractindex", "internal/version", "scripts/appinfo")
	}
	raw, err := os.ReadFile(filepath.Join(n.Directory, packageManifestFile))
	if err == nil {
		var manifest struct {
			Scripts map[string]string `json:"scripts"`
		}
		if err = json.Unmarshal(raw, &manifest); err != nil {
			return err
		}
		for _, script := range manifest.Scripts {
			for _, match := range parentReference.FindAllStringSubmatch(script, -1) {
				target := filepath.Join(n.Directory, filepath.FromSlash(match[1]))
				if relative, relErr := filepath.Rel(repository, target); relErr == nil && inside(repository, target) {
					trees = append(trees, filepath.ToSlash(relative))
				}
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	var outputs []string
	for _, node := range g.Nodes {
		if node.Kind == javascriptKind {
			outputs = append(outputs, filepath.Join(node.Directory, "dist"))
		}
		if node.ID == vitePluginNode {
			outputs = append(outputs, filepath.Join(node.Directory, "shims"))
		}
	}
	listingArgs := []string{"ls-files", "--cached", "--others", "--exclude-standard", "-z"}
	if !slices.Contains(trees, ".") {
		// Ask Git only for selected trees and direct ancestor files. Listing
		// every sibling package makes each node scale with the whole repository.
		paths := []string{":(top,glob)*"}
		for ancestor := filepath.ToSlash(filepath.Dir(directory)); ancestor != "."; ancestor = filepath.ToSlash(filepath.Dir(ancestor)) {
			paths = append(paths, ":(top,glob)"+sourcePathspecEscaper.Replace(ancestor)+"/*")
		}
		for _, tree := range trees {
			paths = append(paths, ":(top,literal)"+tree)
		}
		size := 0
		for _, path := range paths {
			size += len(path) + 1
		}
		// Preserve full-listing behavior rather than exceed native argument
		// limits when a manifest references unusually many external trees.
		if size <= 4096 {
			listingArgs = append(listingArgs, "--")
			listingArgs = append(listingArgs, paths...)
		}
	}
	listing, err := git(ctx, repository, "", listingArgs...)
	if err != nil {
		return err
	}
	names := strings.Split(listing, "\x00")
	sort.Strings(names)
	previous := ""
	var reader sourceInputReader
	for _, name := range names {
		if name == "" || name == previous {
			continue
		}
		previous = name
		if !selectedSource(name, directory, trees) {
			continue
		}
		path := filepath.Join(repository, filepath.FromSlash(name))
		if g.generatedSourceOutput(path) || slices.ContainsFunc(outputs, func(output string) bool { return inside(output, path) }) {
			continue
		}
		if err = reader.hashFile(hash, repository, name); err != nil {
			return err
		}
	}
	return nil
}

// underPath reports whether the slash path name is root or below it; "."
// contains everything.
func underPath(name, root string) bool {
	return root == "." || name == root || strings.HasPrefix(name, root+"/")
}

// selectedSource reports whether a repository file is a node input: under one
// of trees, or directly inside an ancestor of directory. Git, metadata and
// dependency directories never are.
func selectedSource(name, directory string, trees []string) bool {
	for _, part := range strings.Split(name, "/") {
		if part == ".git" || part == ".local" || part == "node_modules" {
			return false
		}
	}
	for _, tree := range trees {
		if underPath(name, tree) {
			return true
		}
	}
	// Files directly inside an ancestor of the node directory.
	parent := path.Dir(name)
	return parent == "." || underPath(directory, parent)
}

// Scratch belongs to one node fingerprint, never to a path or a prior build.
// Each call still reads the complete current file and checks for mutation.
type sourceInputReader struct {
	buffer []byte
	source struct{ io.Reader }
}

// hashFile writes one source entry: content for regular files, target for
// symlinks, type only for submodules and special files, and a deletion marker
// for tracked files that no longer exist.
func (reader *sourceInputReader) hashFile(hash io.Writer, repository, name string) error {
	path := filepath.Join(repository, filepath.FromSlash(name))
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		fmt.Fprintf(hash, "deleted\x00%s\x00", name)
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "link\x00%s\x00%s\x00", name, target)
		return nil
	case !info.Mode().IsRegular():
		// Submodule gitlinks and special entries contribute only their type.
		fmt.Fprintf(hash, "other\x00%s\x00%s\x00", name, info.Mode().Type())
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	fmt.Fprintf(hash, "file\x00%s\x00%o\x00%d\x00", name, info.Mode().Perm(), info.Size())
	if reader.buffer == nil {
		reader.buffer = make([]byte, 32*1024)
	}
	// Hide os.File.WriteTo so CopyBuffer uses this fingerprint's scratch.
	reader.source.Reader = file
	_, err = io.CopyBuffer(hash, &reader.source, reader.buffer)
	reader.source.Reader = nil
	if err != nil {
		return err
	}
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return fmt.Errorf("source changed while fingerprinting: %s", name)
	}
	return nil
}
