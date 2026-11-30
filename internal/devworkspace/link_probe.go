package devworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/omniviewdev/omniview/internal/devsession"
)

const (
	probeProtocol       = "workspace"
	probeSDK            = "plugin-sdk"
	probeTypesKey       = "types"
	probeDevDeps        = "devDependencies"
	probeBranch         = "main"
	probeMainField      = probeBranch // the same word: package.json's field that names the entry
	probePeerDeps       = "peerDependencies"
	probeHost           = "omniview"
	probeUI             = "ui"
	probeBaseUI         = "@omniviewdev/base-ui"
	probeAIUI           = "@omniviewdev/ai-ui"
	probeEditors        = "@omniviewdev/editors"
	probeRuntime        = "@omniviewdev/runtime"
	probeProviders      = "@omniviewdev/providers"
	probeVitePlugin     = "@omniviewdev/vite-plugin"
	probeVersion        = "0.0.1"
	probeRange          = "^0.0.1"
	probeWorkspaceRange = "workspace:*"
	probeReact          = "react"
	probeReactDOM       = "react-dom"
	probeReactRange     = "^19.0.0"
	probeReactPin       = "19.0.0"
	probeEntry          = "./dist/index.cjs"
	probeTypes          = "./dist/index.d.ts"
	probeDependencies   = "dependencies"
	probeLockfile       = "pnpm-lock.yaml"
	probeJSONFlag       = "--json"
	probePNPMNodePath   = "OMNIVIEW_PNPM_NODE_PATH"
	probeGeneration     = "44444444-4444-4444-8444-444444444444"
	probeRole           = "protocol-command"

	// probeSafeKeys are the only JSON key names a native12 stream may show of itself.
	probeSafeKeys = "code errorCode err error message name level pkgsStack hint details stack"

	// probeScript runs in every consumer: one React, one runtime, the effective path of each linked package, its current JS, CSS and types.
	// New Node processes also prevent module cache from disguising stale hardlinks.
	probeScript = `import fs from 'node:fs';import path from 'node:path';import {createRequire} from 'node:module';import {fileURLToPath,pathToFileURL} from 'node:url';
const [host,plugin,consumer,marker,encoded]=process.argv.slice(1),targets=JSON.parse(encoded);
const h=createRequire(path.join(host,'package.json')),r=createRequire(path.join(consumer,'package.json'));
const resolve=(from,specifier)=>fileURLToPath(import.meta.resolve(specifier,pathToFileURL(path.join(from,'package.json')).href));
const load=async(from,specifier)=>(await import(pathToFileURL(resolve(from,specifier)).href)).default;
if(r('react')!==h('react')||r('react-dom')!==h('react-dom'))throw Error('duplicate React peer instance');
if(await load(consumer,'@omniviewdev/runtime')!==await load(host,'@omniviewdev/runtime'))throw Error('duplicate runtime instance');
for(const [name,target]of Object.entries(targets)){
if(JSON.parse(fs.readFileSync(path.join(consumer,'package.json'))).name===name)continue;
const entry=resolve(consumer,name),actual=fs.realpathSync(path.dirname(path.dirname(entry)));
if(actual!==fs.realpathSync(target))throw Error('wrong effective path '+name+' '+actual);
const module=await load(consumer,name);
if(module.marker!==marker||module.react!==h('react'))throw Error('stale JS or peer mismatch '+name);
for(const suffix of ['/style.css','/types']){const text=fs.readFileSync(resolve(consumer,name+suffix),'utf8');if(!text.includes(marker))throw Error('stale CSS/types '+name);}
}
for(const subpath of ['api','models','runtime'])if(await load(consumer,'@omniviewdev/runtime/'+subpath)!==await load(host,'@omniviewdev/runtime'))throw Error('runtime subpath split');
console.log(JSON.stringify({consumer,marker,peers:true,runtime:true,atomicDist:true}));`
)

// LinkProtocolReportPath is where a collection keeps the pinned pnpm protocol report that its workspaces are linked under: beside its registry.
func LinkProtocolReportPath(collection string) string {
	return filepath.Join(collection, ".omniview-dev", "link-protocol.json")
}

// EnsureLinkProtocolEvidence returns evidence that covers the pinned pnpm version: the evidence in hand, else the collection's stored report, else the report of a
// probe it runs now. The probe runs once per pin: its report is stored for the collection, and each workspace keeps the evidence it was launched with. It says what
// it is doing to progress.
func EnsureLinkProtocolEvidence(ctx context.Context, collection string, current LinkProtocolEvidence, progress io.Writer) (LinkProtocolEvidence, error) {
	return ensureLinkProtocolEvidence(ctx, collection, current, progress, ProbeLinkProtocol)
}

// ensureLinkProtocolEvidence takes the probe as an argument: the real one installs React from the npm registry, and a test stands in for it.
func ensureLinkProtocolEvidence(ctx context.Context, collection string, current LinkProtocolEvidence, progress io.Writer, probe func(context.Context) (LinkProtocolEvidence, error)) (LinkProtocolEvidence, error) {
	if current.validate() == nil {
		return current, nil
	}
	path := LinkProtocolReportPath(collection)
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		var stored LinkProtocolEvidence
		if json.Unmarshal(raw, &stored) == nil && stored.validate() == nil {
			return stored, nil
		}
	case !os.IsNotExist(err):
		return current, err
	}
	fmt.Fprintf(progress, "No protocol report for pnpm %s in %s: running the probe once (about 20 s; it installs React into a private store, so it needs the npm registry).\n", devcompose.Version, path)
	evidence, err := probe(ctx)
	if err != nil {
		return current, fmt.Errorf("the pinned pnpm protocol probe failed: %w", err)
	}
	if err = storeLinkProtocolReport(path, evidence); err != nil {
		return current, err
	}
	fmt.Fprintf(progress, "The pnpm %s protocol probe passed; its report is stored in %s.\n", devcompose.Version, path)
	return evidence, nil
}

// storeLinkProtocolReport writes the report privately and atomically: a reader sees the old file or the whole new one.
func storeLinkProtocolReport(path string, evidence LinkProtocolEvidence) error {
	raw, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".link-protocol-*.tmp")
	if err != nil {
		return err
	}
	_, writeErr := temp.Write(append(raw, '\n'))
	if err = errors.Join(writeErr, temp.Close()); err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(temp.Name())
	}
	return err
}

// ProbeLinkProtocol runs the pinned pnpm protocol probe and returns the report its gates earn. It uses the actual native12 executable in registered, disposable
// selected repositories under a temporary directory (installing React from the npm registry into a private store there): the real recursive peer, singleton,
// live-export and atomic-dist checks across one aggregate workspace, the refusal of a stale graph, and the refusal of a React 18 peer. Evidence is returned only
// after every gate; nothing is inferred from node_modules symlinks.
func ProbeLinkProtocol(ctx context.Context) (LinkProtocolEvidence, error) {
	var evidence LinkProtocolEvidence
	scratch, err := os.MkdirTemp("", "omniview-protocol-probe-")
	if err != nil {
		return evidence, err
	}
	// The directory holds disposable fixtures only: a failed removal leaves a temporary directory behind, never a wrong answer.
	defer func() { _ = os.RemoveAll(scratch) }()
	root, err := devcontract.CanonicalPath(scratch)
	if err != nil {
		return evidence, err
	}
	probe := protocolProbe{ctx: ctx, version: devcompose.Version}
	if err = probe.run(root); err != nil {
		return evidence, err
	}
	evidence = LinkProtocolEvidence{Protocol: probeProtocol, Versions: []string{probe.version}, AtomicDist: true, Peers: true, Runtime: true}
	return evidence, evidence.validate()
}

// protocolProbe is one run of the probe. Its steps read as the assertions they are: a step that fails ends the run with its message (a panic that only run
// recovers), so no gate can be skipped and no half-checked answer can leave as evidence.
type protocolProbe struct {
	ctx     context.Context
	version string
}

type probeError struct{ error }

func (p *protocolProbe) noError(err error, what string) {
	if err != nil {
		panic(probeError{fmt.Errorf("%s: %w", what, err)})
	}
}

func (p *protocolProbe) ok(condition bool, what string) {
	if !condition {
		panic(probeError{errors.New(what)})
	}
}

func (p *protocolProbe) object(value any, what string) map[string]any {
	object, ok := value.(map[string]any)
	p.ok(ok, what+" is not an object")
	return object
}

// write makes a file of the probe's own fixtures.
func (p *protocolProbe) write(path, content string) {
	p.noError(os.MkdirAll(filepath.Dir(path), 0o700), "create the directory of "+path)
	p.noError(os.WriteFile(path, []byte(content), 0o600), "write "+path) //nolint:gosec // every path is one the probe built under its own temporary directory
}

func (p *protocolProbe) put(path string, value any) {
	raw, err := json.MarshalIndent(value, "", "  ")
	p.noError(err, "encode "+path)
	p.write(path, string(raw)+"\n")
}

// repository makes one disposable source repository with a committed tree, as `workspace init` registers it.
func (p *protocolProbe) repository(collection, name, plugin string) SourceSpec {
	dir := filepath.Join(collection, name)
	p.write(filepath.Join(dir, "README"), "initial\n")
	if plugin != "" {
		p.write(filepath.Join(dir, "plugin.yaml"), "id: "+plugin+"\nname: Fixture\nversion: 1.0.0\n")
	}
	identity := []string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}
	for _, args := range [][]string{{"init", "--template=", "-b", probeBranch}, {"add", "."}, append(slices.Clone(identity), "commit", "-m", "initial")} {
		_, err := git(p.ctx, dir, "", args...)
		p.noError(err, "prepare "+name)
	}
	var source SourceSpec
	source.ID, source.Path = name, dir
	return source
}

// probeTarget is one package the probe links, and what it declares.
type probeTarget struct {
	name             string // the package's name
	inUI             bool   // it lives in the ui checkout rather than the host's
	dependsOnBaseUI  bool
	dependsOnRuntime bool
	peersBaseUI      bool // base-ui is a peer (and a workspace dev dependency) rather than a dependency
}

// dir is the package's directory under packages/ of its checkout.
func (t probeTarget) dir() string {
	name := strings.TrimPrefix(t.name, "@omniviewdev/")
	if t.inUI {
		return name
	}
	return "omniviewdev-" + name
}

func probeTargets() []probeTarget {
	return []probeTarget{
		{probeBaseUI, true, false, false, false},
		{probeAIUI, true, false, false, true},
		{probeEditors, true, false, false, true},
		{probeRuntime, false, false, false, true},
		{probeProviders, false, true, false, false},
		{probeVitePlugin, false, true, true, false},
	}
}

// probeFixture is the probe's disposable collection, its workspace and the composition installed over it.
type probeFixture struct {
	*protocolProbe
	w           Workspace
	root        string
	host        string
	ui          string
	plugins     []string // the plugins' ui directories
	targets     map[string]string
	encoded     string // targets, as the script reads them
	privateHome string
	graph       *BuildGraph
	plan        linkPlan
	owned       context.Context
	lastOutput  string
}

func (p *protocolProbe) run(scratch string) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			failure, ok := recovered.(probeError)
			if !ok {
				panic(recovered)
			}
			err = failure.error
		}
	}()
	f := p.fixture(scratch)
	f.writePackages()
	f.writeConsumers()
	f.compose()
	f.noError(f.install(), "native12 cold nested composition install; raw diagnostics withheld")
	f.check("before")
	f.replaceDistributions()
	f.check("after")
	f.refuseStaleGraph()
	f.refusePeerEdits()
	return nil
}

func (p *protocolProbe) fixture(scratch string) *probeFixture {
	f := new(probeFixture)
	f.protocolProbe = p
	collection := filepath.Join(scratch, "collection")
	var sources []SourceSpec
	for _, name := range []string{probeHost, probeSDK, probeUI} {
		sources = append(sources, p.repository(collection, name, ""))
	}
	pluginIDs := []string{"kubernetes", "probe"}
	for _, id := range pluginIDs {
		sources = append(sources, p.repository(collection, "omniview-plugin-"+id, id))
	}
	var initOptions InitOptions
	initOptions.Root, initOptions.Sources = collection, sources
	_, err := Init(p.ctx, initOptions)
	p.noError(err, "register the probe sources")
	home := filepath.Join(scratch, "home")
	p.noError(os.MkdirAll(home, 0o700), "create the probe home")
	var options Options
	options.Home = home
	options.Stopped = func(context.Context, devcontract.ResolvedWorkspace) error { return nil }
	manager, err := Open(collection, options)
	p.noError(err, "open the probe collection")
	var create CreateOptions
	create.Slug, create.Repositories, create.Plugins = "protocol-fixture", []string{probeUI}, pluginIDs
	f.w, err = manager.Create(p.ctx, create)
	p.noError(err, "create the probe workspace")
	p.ok(len(f.w.Manifest.Plugins) == len(pluginIDs), "the probe workspace selects its plugins")
	f.root = f.w.Root
	f.host, err = f.w.RepositoryPath(probeHost)
	p.noError(err, "find the probe host")
	f.ui, err = f.w.RepositoryPath(probeUI)
	p.noError(err, "find the probe ui")
	for _, selection := range f.w.Manifest.Plugins {
		source, pathErr := f.w.RepositoryPath(selection.RepositoryID)
		p.noError(pathErr, "find a probe plugin")
		f.plugins = append(f.plugins, filepath.Join(source, probeUI))
	}
	return f
}

// consumerRoots are the checkouts whose manifests the aggregate composes.
func (f *probeFixture) consumerRoots() []string {
	return append([]string{f.host, f.ui}, f.plugins...)
}

func (f *probeFixture) writePackages() {
	f.targets = map[string]string{}
	for _, target := range probeTargets() {
		checkout := f.host
		if target.inUI {
			checkout = f.ui
		}
		path := filepath.Join(checkout, "packages", target.dir())
		f.targets[target.name] = path
		f.writePackage(target, path)
	}
	encoded, err := json.Marshal(f.targets)
	f.noError(err, "encode the probe targets")
	f.encoded = string(encoded)
}

func (f *probeFixture) writePackage(target probeTarget, path string) {
	deps := map[string]string{}
	if target.dependsOnBaseUI {
		deps[probeBaseUI] = probeRange
	}
	if target.dependsOnRuntime {
		deps[probeRuntime] = probeRange
	}
	peers := map[string]string{probeReact: probeReactRange, probeReactDOM: probeReactRange}
	devDeps := map[string]string{}
	if target.peersBaseUI {
		peers[probeBaseUI] = probeRange
		devDeps[probeBaseUI] = probeWorkspaceRange
	}
	exports := map[string]any{".": map[string]string{probeTypesKey: probeTypes, "import": probeEntry}, "./style.css": "./dist/style.css", "./types": probeTypes, "./api": probeEntry, "./models": probeEntry, "./runtime": probeEntry}
	f.put(filepath.Join(path, "package.json"), map[string]any{"name": target.name, "version": probeVersion, probeMainField: probeEntry, probeTypesKey: probeTypes, "exports": exports, probeDependencies: deps, probeDevDeps: devDeps, probePeerDeps: peers})
	f.write(filepath.Join(path, "dist/index.cjs"), "module.exports={marker:'before',react:require('react')};\n")
	f.write(filepath.Join(path, "dist/index.d.ts"), "export declare const marker: 'before';\n")
	f.write(filepath.Join(path, "dist/style.css"), "@layer fixture { .before { color: red } }\n")
}

func (f *probeFixture) writeConsumers() {
	for _, path := range f.consumerRoots() {
		name := "fixture-plugin"
		switch path {
		case f.host:
			name = "fixture-host"
		case f.ui:
			name = "fixture-ui"
		}
		deps := map[string]string{probeReact: probeReactPin, probeReactDOM: probeReactPin}
		for target := range f.targets {
			deps[target] = probeRange
		}
		f.put(filepath.Join(path, "package.json"), map[string]any{"name": name, "private": true, "version": "1.0.0", "packageManager": "pnpm@" + f.version, probeDependencies: deps})
		// Nearest-child YAML exists before the cold install; native12 must honor
		// the owned root context while scripts retain their actual package cwd.
		f.write(filepath.Join(path, "pnpm-workspace.yaml"), "packages:\n  - packages/*\nminimumReleaseAge: 1440\nstrictPeerDependencies: true\n")
		f.write(filepath.Join(path, ".gitignore"), "node_modules/\ndist/\n")
	}
}

func (f *probeFixture) owner() devsession.ProcessOwner {
	return devsession.ProcessOwner{WorkspaceID: f.w.Manifest.WorkspaceID, Generation: probeGeneration, Role: probeRole, Source: f.root}
}

// compose plans the links, writes the aggregate composition's files and readies the owned context every pnpm and node command runs under.
func (f *probeFixture) compose() {
	f.graph = new(BuildGraph)
	f.graph.workspace = f.w
	f.graph.options.Generation = probeGeneration
	f.replan()
	for _, file := range f.plan.Composition.Files {
		f.write(file.Path, string(file.Data))
	}
	f.owned = context.WithValue(f.ctx, linkToolchainKey{}, f.graph)
	f.owned = context.WithValue(f.owned, linkCommandOwnerKey{}, f.owner())
	f.privateHome = filepath.Join(f.root, ".local", "protocol-home")
	f.noError(os.MkdirAll(f.privateHome, 0o700), "create the private home of the probe")
}

func (f *probeFixture) replan() {
	plan, err := makeLinkPlan(f.w)
	f.noError(err, "plan the probe links")
	f.plan, f.graph.plan = plan, plan
}

// peersCheck is the recursive audit of the original manifests' peers.
func peersCheck() []string {
	return []string{"-r", "peers", "check", probeJSONFlag, "--lockfile-only"}
}

// runPNPM runs the pinned native pnpm in the aggregate root, in a private home, under the owned runner.
func (f *probeFixture) runPNPM(args ...string) error {
	program, argv, err := f.graph.PNPMCommand(f.owned, f.version, args...)
	f.noError(err, "select the pinned pnpm")
	command := exec.Command(program, argv...) //nolint:noctx // the owned runner is this command's only canceller: a command that a context also cancels is refused
	command.Dir = f.root
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		lower := strings.ToLower(key)
		if strings.HasPrefix(lower, "npm_config_") || strings.HasPrefix(lower, "pnpm_config_") {
			continue
		}
		switch key {
		case "HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "PNPM_HOME", goWorkEnv, goFlagsEnv, nodePathEnv, probePNPMNodePath:
			continue
		}
		command.Env = append(command.Env, entry)
	}
	home := f.privateHome
	command.Env = append(command.Env, goWorkEnv+"=off", goFlagsEnv+"=", nodePathEnv+"=", probePNPMNodePath+"=", "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+filepath.Join(home, "config"), "XDG_CACHE_HOME="+filepath.Join(home, "cache"), "PNPM_HOME="+filepath.Join(home, "pnpm"), "NPM_CONFIG_USERCONFIG="+os.DevNull, "NPM_CONFIG_GLOBALCONFIG="+os.DevNull)
	// The probe is the recorded composition installer (BeginCompositionInstall in install).
	command.Env = append(command.Env, compositionInstallEnvironment+"=1")
	var stdout, stderr strings.Builder
	command.Stdout, command.Stderr = &stdout, &stderr
	err = RunRepositoryCommand(f.owned, command, f.owner())
	f.lastOutput = stdout.String()
	if err != nil {
		err = fmt.Errorf("%w (native12 private diagnostic summary: stdout=%s stderr=%s)", err, protocolProbeStreamSummary(stdout.String()), protocolProbeStreamSummary(stderr.String()))
	}
	return err
}

// install is the recorded composition install and the recursive peer audit that follows it.
func (f *probeFixture) install() error {
	writer, err := devoutputs.BeginCompositionInstall(f.owned, f.w.ResolvedWorkspace, *f.plan.Composition)
	f.noError(err, "begin the recorded composition install")
	installErr := f.runPNPM("install", "--ignore-scripts", "--strict-peer-dependencies", "--no-frozen-lockfile", "--store-dir", filepath.Join(f.privateHome, "store"), "--registry", "https://registry.npmjs.org")
	if errors.Is(installErr, errOwnedCommandUncertain) {
		return installErr
	}
	if strings.Contains(f.lastOutput, "Ignoring broken lockfile") {
		installErr = errors.Join(installErr, errors.New("native pnpm discarded the selected seed as a broken lockfile"))
	}
	peerErr := f.runPNPM(peersCheck()...)
	if errors.Is(peerErr, errOwnedCommandUncertain) {
		return peerErr
	}
	return errors.Join(installErr, peerErr, writer.Finish(context.WithoutCancel(f.owned)))
}

// nodeArgs are the arguments that run the script as the given consumer, for a marker the distributions must carry.
func (f *probeFixture) nodeArgs(consumer, marker string) []string {
	return []string{"--experimental-import-meta-resolve", "--input-type=module", "-e", probeScript, f.host, f.plugins[0], consumer, marker, f.encoded}
}

// check validates every consumer, so that each one both before and after a directory replacement sees the marker of the distributions.
func (f *probeFixture) check(marker string) {
	consumers := f.consumerRoots()
	for _, path := range f.targets {
		consumers = append(consumers, path)
	}
	for _, consumer := range consumers {
		_, err := linkCommand(f.owned, consumer, "node", f.nodeArgs(consumer, marker)...)
		f.noError(err, fmt.Sprintf("consumer %s marker %s", consumer, marker))
	}
}

func (f *probeFixture) replaceDistributions() {
	for _, path := range f.targets {
		staging := filepath.Join(path, "dist-next")
		f.write(filepath.Join(staging, "index.cjs"), "module.exports={marker:'after',react:require('react')};\n")
		f.write(filepath.Join(staging, "index.d.ts"), "export declare const marker: 'after';\n")
		f.write(filepath.Join(staging, "style.css"), "@layer fixture { .after { color: blue } }\n")
		f.noError(os.Rename(filepath.Join(path, "dist"), filepath.Join(path, "dist-old")), "move a distribution aside")
		f.noError(os.Rename(staging, filepath.Join(path, "dist")), "publish a distribution")
	}
}

// refuseStaleGraph: native12 defaults to installing before exec and continuing after an install failure. Managed consumers must instead reject a stale graph.
func (f *probeFixture) refuseStaleGraph() {
	consumerArgs := append([]string{"exec", "node"}, f.nodeArgs(f.host, "after")...)
	f.noError(f.runPNPM(consumerArgs...), "fresh graph must execute the real shared-package consumer")
	aggregatePath := filepath.Join(f.root, "package.json")
	lockPath := filepath.Join(f.root, probeLockfile)
	aggregateBytes, err := os.ReadFile(aggregatePath)
	f.noError(err, "read the aggregate manifest")
	lockBeforeRun, err := os.ReadFile(lockPath)
	f.noError(err, "read the aggregate lock")
	var stale map[string]any
	f.noError(json.Unmarshal(aggregateBytes, &stale), "decode the aggregate manifest")
	f.object(stale[probeDependencies], "the aggregate dependencies")["@omniviewdev/missing-workspace"] = probeWorkspaceRange
	f.put(aggregatePath, stale)
	staleRunErr := f.runPNPM(consumerArgs...)
	lockAfterRun, lockReadErr := os.ReadFile(lockPath)
	f.write(aggregatePath, string(aggregateBytes))
	f.noError(lockReadErr, "read the aggregate lock after the stale run")
	f.ok(staleRunErr != nil, "stale graph must not execute a consumer after an implicit installer fails")
	f.ok(bytes.Equal(lockBeforeRun, lockAfterRun), "consumer startup must not install or rewrite the aggregate lock")
}

type probePeerParent struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type probePeerIssue struct {
	WantedRange  string            `json:"wantedRange"`
	FoundVersion string            `json:"foundVersion"`
	Parents      []probePeerParent `json:"parents"`
}

type probePeerReport struct {
	Bad map[string][]probePeerIssue `json:"bad"`
}

// reportsReactMismatch says whether a consumer's audit names the controlled React 18 peer of base-ui against the React 19 found.
func reportsReactMismatch(report probePeerReport) bool {
	for _, issue := range report.Bad[probeReact] {
		if issue.WantedRange != "^18.0.0" || issue.FoundVersion != probeReactPin {
			continue
		}
		for _, parent := range issue.Parents {
			if parent.Name == probeBaseUI && parent.Version == probeVersion {
				return true
			}
		}
	}
	return false
}

func (f *probeFixture) assertReactMismatch() {
	var reports map[string]probePeerReport
	f.noError(json.Unmarshal([]byte(f.lastOutput), &reports), "recursive peer audit must produce native JSON; raw output withheld")
	for _, consumer := range f.consumerRoots() {
		relative, err := filepath.Rel(f.root, consumer)
		f.noError(err, "relate a consumer to the probe root")
		f.ok(reportsReactMismatch(reports[filepath.ToSlash(relative)]), "recursive audit omitted the controlled React18/19 peer mismatch for a selected consumer")
	}
}

// refusePeerEdits: a warm peer-only edit must fail the explicit recursive audit even if native install's up-to-date fast path exits successfully, and so must
// the same edit from cold resolution. Native12 overrides can rewrite install-time peer constraints; acceptance is the entire install plus recursive
// inspection of original manifests.
func (f *probeFixture) refusePeerEdits() {
	bad := filepath.Join(f.targets[probeBaseUI], "package.json")
	good, err := os.ReadFile(bad)
	f.noError(err, "read the peer fixture")
	var invalid map[string]any
	f.noError(json.Unmarshal(good, &invalid), "decode the peer fixture")
	f.object(invalid[probePeerDeps], "the peer dependencies")[probeReact] = "^18.0.0"
	f.put(bad, invalid)
	f.replan()
	warmErr := f.install()
	f.ok(!errors.Is(warmErr, errOwnedCommandUncertain), "warm installer subtree must actually terminate")
	f.ok(warmErr != nil, "warm peer-only edit must not be accepted by the install/audit transaction")
	f.assertReactMismatch()
	f.write(bad, string(good))
	f.noError(f.runPNPM(peersCheck()...), "the restored peers must pass the recursive audit")
	// Dispose only exact recorded module outputs, then repeat with invalid
	// peers from cold resolution rather than relying on warmed metadata.
	f.noError(devoutputs.Restore(f.owned, f.w.ResolvedWorkspace), "dispose the recorded module outputs")
	f.noError(os.Remove(filepath.Join(f.root, probeLockfile)), "remove the aggregate lock")
	f.put(bad, invalid)
	f.replan()
	coldErr := f.install()
	f.ok(!errors.Is(coldErr, errOwnedCommandUncertain), "cold installer subtree must actually terminate")
	f.ok(coldErr != nil, "cold React18 peer must fail original-manifest audit")
	f.assertReactMismatch()
	f.write(bad, string(good))
}

// Only fixed fixture identifiers and pnpm's error-code grammar may leave the
// private capture. Reporter messages, URLs, registry hosts, headers and paths
// remain withheld, even when an error record embeds them in its message.
func protocolProbeDiagnostics(raw string) string {
	seen := map[string]bool{}
	for _, code := range regexp.MustCompile(`\bERR_PNPM_[A-Z0-9_]{1,96}\b`).FindAllString(raw, -1) {
		seen[code] = true
	}
	for _, identifier := range []string{
		"PnpmError", "TypeError", "SyntaxError", "RangeError",
		"strictPeerDependencies", "pmOnFail", "linkWorkspacePackages", "autoInstallPeers",
		probeBaseUI, probeAIUI, probeEditors,
		probeRuntime, probeProviders, probeVitePlugin,
		"fixture-host", "fixture-ui", "fixture-plugin", probeReactDOM, probeReact,
	} {
		if strings.Contains(raw, identifier) {
			seen[identifier] = true
		}
	}
	identifiers := make([]string, 0, len(seen))
	for identifier := range seen {
		identifiers = append(identifiers, identifier)
	}
	sort.Strings(identifiers)
	if len(identifiers) == 0 {
		return "none recognized"
	}
	return strings.Join(identifiers, ", ")
}

// probeStreamSummary is all that may leave a native12 stream: sizes, the names of a few keys, fixed identifiers and fixed labels, never its text.
type probeStreamSummary struct {
	Bytes       int        `json:"bytes"`
	JSONRecords int        `json:"jsonRecords"`
	JSONKeys    []string   `json:"jsonKeys"`
	Identifiers string     `json:"identifiers"`
	Phrases     []string   `json:"phrases"`
	PeerDetails [][]string `json:"peerDetails"`
}

func protocolProbeStreamSummary(raw string) string {
	var summary probeStreamSummary
	summary.Bytes = len(raw)
	summary.Identifiers = protocolProbeDiagnostics(raw)
	keys := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record != nil {
			summary.JSONRecords++
			summary.PeerDetails = append(summary.PeerDetails, visitProbeRecord(record, keys)...)
		}
	}
	for key := range keys {
		summary.JSONKeys = append(summary.JSONKeys, key)
	}
	sort.Strings(summary.JSONKeys)
	summary.Phrases = probePhrases(strings.ToLower(raw))
	encoded, _ := json.Marshal(summary)
	return string(encoded)
}

// visitProbeRecord records which of the few safe key names a JSON record uses, and returns the controlled relationships of its messages.
func visitProbeRecord(value any, keys map[string]bool) [][]string {
	var details [][]string
	switch value := value.(type) {
	case map[string]any:
		for key, child := range value {
			if slices.Contains(strings.Fields(probeSafeKeys), key) {
				keys[key] = true
			}
			if message, ok := child.(string); ok && key == "message" {
				details = append(details, protocolProbePeerDetails(message)...)
			}
			details = append(details, visitProbeRecord(child, keys)...)
		}
	case []any:
		for _, child := range value {
			details = append(details, visitProbeRecord(child, keys)...)
		}
	}
	return details
}

// probePhrases labels, with fixed words, the kinds of message a lowercased stream holds.
func probePhrases(lower string) []string {
	var labels []string
	for _, phrase := range []struct{ text, label string }{
		{"unmet peer", "unmet-peer-message"},
		{"peer dependencies", "peer-dependencies-message"},
		{"workspace:", "mentions-workspace-protocol"},
		{"invalid semver", "invalid-semver-message"},
		{"invalid version", "invalid-version-message"},
		{"version range", "version-range-message"},
		{"unknown setting", "unknown-setting-message"},
		{"unknown option", "unknown-option-message"},
		{"unsupported protocol", "unsupported-protocol-message"},
		{"no matching version", "no-matching-version-message"},
		{"failed to parse", "parse-failure-message"},
		{"unexpected argument", "unexpected-argument-message"},
		{"minimum release age", "release-age-message"},
		{"enoent", "mentions-enoent"},
		{"eacces", "mentions-eacces"},
	} {
		if strings.Contains(lower, phrase.text) {
			labels = append(labels, phrase.label)
		}
	}
	return labels
}

func protocolProbePeerDetails(message string) [][]string {
	// Preserve package/expected/found ordering, but never forward message text,
	// link paths, URLs, arbitrary package names, or registry values.
	tokens := regexp.MustCompile(`@omniviewdev/(?:base-ui|ai-ui|editors|runtime|providers|vite-plugin)\b|\breact-dom\b|\breact\b|\b(?i:unmet peer|missing peer|found|expected|wanted|installed|resolved|invalid)\b|workspace:\*|link:|[~^<>=]*\b[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}\b`)
	var details [][]string
	for _, line := range strings.Split(message, "\n") {
		if selected := tokens.FindAllString(line, -1); len(selected) > 0 {
			details = append(details, selected)
		}
	}
	return details
}
