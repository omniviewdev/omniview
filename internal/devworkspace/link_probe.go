package devworkspace

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/http/httpproxy"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/omniviewdev/omniview/internal/devsession"
)

const (
	// probeBound is how long a probe may take, all told. The run that the review timed took 8 to 11 s with the registry in reach, and pnpm alone gives up on one
	// that is not after minutes.
	probeBound = 90 * time.Second
	// registryTimeout is how long the probe waits to learn whether the registry answers at all.
	registryTimeout = 10 * time.Second
	probeRegistry   = "https://registry.npmjs.org"

	probeProtocol       = "workspace"
	probeSDK            = "plugin-sdk"
	probeTypesKey       = "types"
	probeDevDeps        = "devDependencies"
	probeBranch         = "main"
	probeMainField      = probeBranch // the same word: package.json's field that names the entry
	probePeerDeps       = "peerDependencies"
	hostRepositoryID    = "omniview"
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
// it is doing to progress. The probe ends when ctx does, and disposes everything it made on the way out.
func EnsureLinkProtocolEvidence(ctx context.Context, collection string, current LinkProtocolEvidence, progress io.Writer) (LinkProtocolEvidence, error) {
	return ensureLinkProtocolEvidence(ctx, collection, current, progress, ProbeLinkProtocol)
}

// StoredLinkProtocolEvidence resolves implicit evidence offline. An absent or
// stale report leaves the caller's evidence unchanged; never overwrite a
// corrupt or inaccessible report with a probe.
func StoredLinkProtocolEvidence(collection string, current LinkProtocolEvidence) (LinkProtocolEvidence, error) {
	if current.validate() == nil {
		return current, nil
	}
	stored, _, err := readCollectionEvidence(LinkProtocolReportPath(collection))
	if err != nil || stored.Protocol == "" {
		return current, err
	}
	return stored, nil
}

// A nonempty state means a probe is needed; only a valid report is returned.
func readCollectionEvidence(path string) (LinkProtocolEvidence, string, error) {
	var stored, empty LinkProtocolEvidence
	err := devsession.ReadPrivateJSON(path, &stored)
	switch {
	case os.IsNotExist(err):
		return empty, "No protocol report", nil
	case err != nil:
		var record *devsession.RecordError
		if errors.As(err, &record) {
			return empty, "", collectionEvidenceError(record.Reason)
		}
		return empty, "", collectionEvidenceError("read failed")
	case stored.validate() == nil:
		return stored, "", nil
	case stored.Protocol == probeProtocol && stored.AtomicDist && stored.Peers && stored.Runtime && len(stored.Versions) == 1 && stored.Versions[0] != "":
		return empty, "Stale protocol report", nil
	default:
		return empty, "", collectionEvidenceError("incomplete or incompatible report")
	}
}

const protocolUnprovedExit = 3

func collectionEvidenceError(reason string) error {
	failure := devcontract.Fail(protocolUnprovedExit, "link_protocol_unproved", "cannot use implicit collection report link-protocol.json for pnpm "+devcompose.Version+": "+reason+"; supply a successful pinned report with --link-evidence FILE")
	failure.Details = map[string]any{"source": "collection", "explicit": false, "pnpmVersion": devcompose.Version, reasonDetail: reason}
	return failure
}

// ensureLinkProtocolEvidence takes the probe as an argument: the real one installs React from the npm registry, and a test stands in for it.
func ensureLinkProtocolEvidence(ctx context.Context, collection string, current LinkProtocolEvidence, progress io.Writer, probe func(context.Context) (LinkProtocolEvidence, error)) (LinkProtocolEvidence, error) {
	if current.validate() == nil {
		return current, nil
	}
	path := LinkProtocolReportPath(collection)
	stored, state, err := readCollectionEvidence(path)
	if state == "" {
		return stored, err
	}
	if err = ctx.Err(); err != nil {
		return current, err
	}
	// A first probe may precede any stored collection metadata. Only create
	// the leaf under the supplied collection, never repair an existing path.
	directory := filepath.Dir(path)
	if err = os.Mkdir(directory, 0o700); err != nil && !os.IsExist(err) {
		return current, collectionEvidenceError("cannot create report directory")
	}
	if info, statErr := os.Lstat(directory); statErr != nil || !info.IsDir() {
		return current, collectionEvidenceError("invalid report directory")
	}
	// All pins share one report path. Serialize only cold launches and recheck
	// under the stable lock in case another process published while we waited.
	lock, err := devsession.AcquirePrivateLock(ctx, directory, "link-protocol.lock")
	if err != nil {
		if ctx.Err() != nil {
			return current, ctx.Err()
		}
		return current, collectionEvidenceError("cannot acquire private report lock")
	}
	defer lock.Close()
	stored, state, err = readCollectionEvidence(path)
	if state == "" {
		return stored, err
	}
	if err = ctx.Err(); err != nil {
		return current, err
	}
	fmt.Fprintf(progress, "%s for pnpm %s in %s: running the probe once (it needs the npm registry, and gives up after %s).\n", state, devcompose.Version, path, probeBound)
	started := time.Now()
	evidence, err := probe(ctx)
	if err != nil {
		return current, fmt.Errorf("the pinned pnpm %s protocol probe failed: %w", devcompose.Version, err)
	}
	if err = evidence.validate(); err != nil {
		return current, err
	}
	if err = ctx.Err(); err != nil {
		return current, err
	}
	if err = devsession.WritePrivateJSON(path, evidence); err != nil {
		return current, collectionEvidenceError("cannot publish private report")
	}
	fmt.Fprintf(progress, "The pnpm %s protocol probe passed in %.1f s; its report is stored in %s.\n", devcompose.Version, time.Since(started).Seconds(), path)
	return evidence, nil
}

// reachRegistry rejects a failing HTTP status before pnpm spends minutes retrying.
// pnpm evaluates its own trust store, which may differ from Go's.
func reachRegistry(ctx context.Context, registry string) error {
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, registry, nil)
	if err != nil {
		return err
	}
	// The proxy settings are read now, as pnpm reads them when it runs, and not once for the process as net/http's own do.
	proxyFor := httpproxy.FromEnvironment().ProxyFunc()
	transport := new(http.Transport)
	transport.Proxy = func(r *http.Request) (*url.URL, error) { return proxyFor(r.URL) }
	defer transport.CloseIdleConnections()
	client := new(http.Client)
	client.Transport = transport
	response, err := client.Do(request)
	var untrusted *tls.CertificateVerificationError
	switch {
	case errors.As(err, &untrusted):
		return nil
	case err != nil:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("the npm registry (%s) could not be reached; check registry and proxy access", request.URL.Host)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("the npm registry returned HTTP %d to HEAD; check registry and proxy access", response.StatusCode)
	}
	return nil
}

// ProbeLinkProtocol runs the pinned pnpm protocol probe and returns the report its gates earn. It uses the actual native12 executable in registered, disposable
// selected repositories under a temporary directory (installing React from the npm registry into a private store there): the real recursive peer, singleton,
// live-export and atomic-dist checks across one aggregate workspace, the refusal of a stale graph, and the refusal of a React 18 peer. Evidence is returned only
// after every gate; nothing is inferred from node_modules symlinks. The probe's only network access is the npm registry. It ends at ctx or at its own bound of
// 90 s, and on every way out (an error, a limit, an interruption) its pnpm and node processes are gone and its temporary directory is removed.
func ProbeLinkProtocol(ctx context.Context) (LinkProtocolEvidence, error) {
	return newProtocolProbe(ctx).execute()
}

// probeTools are the probe's three contacts with the world outside its own fixtures: the registry, pnpm and node. A test replaces them.
type probeTools struct {
	registry func(ctx context.Context) error
	pnpm     func(f *probeFixture, args ...string) error
	node     func(f *probeFixture, consumer string, args []string) error
}

func realProbeTools() probeTools {
	return probeTools{
		registry: func(ctx context.Context) error { return reachRegistry(ctx, probeRegistry) },
		pnpm:     execPNPM,
		node: func(f *probeFixture, consumer string, args []string) error {
			_, err := linkCommand(f.owned, consumer, "node", args...)
			return err
		},
	}
}

// protocolProbe is one run of the probe. Its steps read as the assertions they are: a step that fails ends the run with its message (a panic that only run
// recovers), so no gate can be skipped and no half-checked answer can leave as evidence.
type protocolProbe struct {
	ctx     context.Context
	version string
	bound   time.Duration
	tools   probeTools
}

func newProtocolProbe(ctx context.Context) *protocolProbe {
	return &protocolProbe{ctx: ctx, version: devcompose.Version, bound: probeBound, tools: realProbeTools()}
}

// execute is the whole probe: the registry, a temporary directory that is removed whatever happens, the gates, and the report they earn.
func (p *protocolProbe) execute() (LinkProtocolEvidence, error) {
	var evidence LinkProtocolEvidence
	caller := p.ctx
	bounded, cancel := context.WithTimeout(caller, p.bound)
	defer cancel()
	p.ctx = bounded
	if err := p.tools.registry(bounded); err != nil {
		return evidence, p.explain(caller, bounded, err)
	}
	scratch, err := os.MkdirTemp("", "omniview-protocol-probe-")
	if err != nil {
		return evidence, err
	}
	// The directory holds disposable fixtures only. It is removed after the run has returned, and the run returns only after the processes it started are gone.
	root, err := devcontract.CanonicalPath(scratch)
	if err == nil {
		if runErr := p.run(root); runErr != nil {
			err = p.explain(caller, bounded, runErr)
		}
	}
	if os.RemoveAll(scratch) != nil {
		err = errors.Join(err, errors.New("could not remove protocol probe scratch directory"))
	}
	if err != nil {
		return evidence, err
	}
	evidence = LinkProtocolEvidence{Protocol: probeProtocol, Versions: []string{p.version}, AtomicDist: true, Peers: true, Runtime: true}
	return evidence, evidence.validate()
}

// explain says why a run failed: the caller's interruption or limit, the probe's own bound, or the message of the step that failed.
func (p *protocolProbe) explain(caller, bounded context.Context, err error) error {
	switch {
	case caller.Err() != nil:
		return fmt.Errorf("it was interrupted (%w)", caller.Err())
	case bounded.Err() != nil:
		return fmt.Errorf("it did not finish within %s", p.bound)
	}
	return err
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

// run builds the probe's fixtures under scratch and passes every gate, or ends with the message of the one that failed.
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
	f.noError(f.install(false), "the cold nested composition install")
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
	for _, name := range []string{hostRepositoryID, probeSDK, probeUI} {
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
	f.host, err = f.w.RepositoryPath(hostRepositoryID)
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

func (f *probeFixture) runPNPM(args ...string) error {
	return f.tools.pnpm(f, args...)
}

// execPNPM runs the pinned native pnpm in the aggregate root, in a private home, under the owned runner. A failure names pnpm's error codes, never its text, which
// may hold URLs, paths and credentials.
func execPNPM(f *probeFixture, args ...string) error {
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
		if codes := pnpmErrorCodes(f.lastOutput + "\n" + stderr.String()); len(codes) > 0 {
			err = fmt.Errorf("%w (pnpm reported %s)", err, strings.Join(codes, ", "))
		}
	}
	return err
}

// pnpmErrorCodes names the error codes of a pnpm stream: its fixed grammar, once each, in order.
func pnpmErrorCodes(raw string) []string {
	codes := regexp.MustCompile(`\bERR_PNPM_[A-Z0-9_]{1,96}\b`).FindAllString(raw, -1)
	slices.Sort(codes)
	return slices.Compact(codes)
}

// install is the recorded composition install and the recursive peer audit that follows it.
func (f *probeFixture) install(expectMismatch bool) error {
	writer, err := devoutputs.BeginCompositionInstall(f.owned, f.w.ResolvedWorkspace, *f.plan.Composition)
	f.noError(err, "begin the recorded composition install")
	installErr := f.runPNPM("install", "--ignore-scripts", "--strict-peer-dependencies", "--no-frozen-lockfile", "--store-dir", filepath.Join(f.privateHome, "store"), "--registry", probeRegistry)
	if errors.Is(installErr, errOwnedCommandUncertain) {
		return installErr
	}
	if strings.Contains(f.lastOutput, "Ignoring broken lockfile") {
		installErr = errors.Join(installErr, errors.New("native pnpm discarded the selected seed as a broken lockfile"))
	}
	// Only the negative fixtures need the audit JSON after a failed install.
	var peerErr error
	if installErr == nil || expectMismatch {
		peerErr = f.runPNPM(peersCheck()...)
		if errors.Is(peerErr, errOwnedCommandUncertain) {
			return peerErr
		}
		if peerErr != nil {
			peerErr = fmt.Errorf("recursive peer audit: %w", peerErr)
		}
	}
	if finishErr := writer.Finish(context.WithoutCancel(f.owned)); finishErr != nil {
		f.noError(errors.Join(installErr, peerErr, fmt.Errorf("finish recorded install: %w", finishErr)), "composition cleanup")
	}
	return errors.Join(installErr, peerErr)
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
		f.noError(f.tools.node(f, consumer, f.nodeArgs(consumer, marker)), fmt.Sprintf("consumer %s marker %s", consumer, marker))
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
	warmErr := f.install(true)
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
	coldErr := f.install(true)
	f.ok(!errors.Is(coldErr, errOwnedCommandUncertain), "cold installer subtree must actually terminate")
	f.ok(coldErr != nil, "cold React18 peer must fail original-manifest audit")
	f.assertReactMismatch()
	f.write(bad, string(good))
}
