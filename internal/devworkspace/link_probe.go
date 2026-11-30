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
	"sort"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/omniviewdev/omniview/internal/devsession"
)

// LinkProtocolReportPath is where a collection keeps the pinned pnpm protocol report that its workspaces are linked under: beside its registry.
func LinkProtocolReportPath(collection string) string {
	return filepath.Join(collection, ".omniview-dev", "link-protocol.json")
}

// probeLinkProtocol is the probe EnsureLinkProtocolEvidence runs. A test replaces it: the real one installs React from the npm registry.
var probeLinkProtocol = ProbeLinkProtocol

// EnsureLinkProtocolEvidence returns evidence that covers the pinned pnpm version: the evidence in hand, else the collection's stored report, else the report of a
// probe it runs now. The probe runs once per pin: its report is stored for the collection, and each workspace keeps the evidence it was launched with. It says what
// it is doing to progress.
func EnsureLinkProtocolEvidence(ctx context.Context, collection string, current LinkProtocolEvidence, progress io.Writer) (LinkProtocolEvidence, error) {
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
	evidence, err := probeLinkProtocol(ctx)
	if err != nil {
		return current, devcontract.Fail(3, "link_protocol_probe_failed", "the pinned pnpm protocol probe failed: "+err.Error()+"; pass --link-evidence FILE from a successful run (docs/development-cli.md#protocol-evidence)")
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
func ProbeLinkProtocol(ctx context.Context) (evidence LinkProtocolEvidence, err error) {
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
	defer func() {
		if recovered := recover(); recovered != nil {
			failure, ok := recovered.(probeFailure)
			if !ok {
				panic(recovered)
			}
			evidence, err = LinkProtocolEvidence{}, failure.error
		}
	}()
	probe := protocolProbe{ctx: ctx, version: devcompose.Version}
	probe.run(root)
	evidence = LinkProtocolEvidence{Protocol: "workspace", Versions: []string{probe.version}, AtomicDist: true, Peers: true, Runtime: true}
	return evidence, evidence.validate()
}

// protocolProbe is one run of the probe. Its steps read as the assertions they are: a step that fails ends the run with its message (a panic that only
// ProbeLinkProtocol recovers), so no gate can be skipped and no half-checked answer can leave as evidence.
type protocolProbe struct {
	ctx     context.Context
	version string
}

type probeFailure struct{ error }

func (p *protocolProbe) noError(err error, what string) {
	if err != nil {
		panic(probeFailure{fmt.Errorf("%s: %w", what, err)})
	}
}

func (p *protocolProbe) ok(condition bool, what string) {
	if !condition {
		panic(probeFailure{errors.New(what)})
	}
}

func probeGit(dir string, args ...string) error {
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid", "GIT_TERMINAL_PROMPT=0", "GOWORK=off")
	if out, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// repository makes one disposable source repository with a committed tree, as `workspace init` registers it.
func (p *protocolProbe) repository(collection, name, plugin string) SourceSpec {
	dir := filepath.Join(collection, name)
	p.noError(os.MkdirAll(dir, 0700), "create "+name)
	p.noError(os.WriteFile(filepath.Join(dir, "README"), []byte("initial\n"), 0600), "write "+name)
	if plugin != "" {
		p.noError(os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("id: "+plugin+"\nname: Fixture\nversion: 1.0.0\n"), 0600), "write the manifest of "+name)
	}
	for _, args := range [][]string{{"init", "--template=", "-b", "main"}, {"add", "."}, {"commit", "-m", "initial"}} {
		p.noError(probeGit(dir, args...), "prepare "+name)
	}
	return SourceSpec{ID: name, Path: dir}
}

func (p *protocolProbe) run(scratch string) {
	version := p.version
	collection := filepath.Join(scratch, "collection")
	p.noError(os.MkdirAll(collection, 0700), "create the probe collection")
	sources := []SourceSpec{}
	for _, source := range []struct{ name, plugin string }{{"omniview", ""}, {"plugin-sdk", ""}, {"ui", ""}, {"omniview-plugin-kubernetes", "kubernetes"}, {"omniview-plugin-probe", "probe"}} {
		sources = append(sources, p.repository(collection, source.name, source.plugin))
	}
	_, err := Init(p.ctx, InitOptions{Root: collection, Sources: sources})
	p.noError(err, "register the probe sources")
	home := filepath.Join(scratch, "home")
	p.noError(os.MkdirAll(home, 0700), "create the probe home")
	manager, err := Open(collection, Options{Home: home, Stopped: func(context.Context, devcontract.ResolvedWorkspace) error { return nil }})
	p.noError(err, "open the probe collection")
	w, err := manager.Create(p.ctx, CreateOptions{Slug: "protocol-fixture", Repositories: []string{"ui"}, Plugins: []string{"kubernetes", "probe"}})
	p.noError(err, "create the probe workspace")
	root := w.Root
	host, err := w.RepositoryPath("omniview")
	p.noError(err, "find the probe host")
	ui, err := w.RepositoryPath("ui")
	p.noError(err, "find the probe ui")
	p.ok(len(w.Manifest.Plugins) == 2, "the probe workspace selects its two plugins")
	plugins := []string{}
	for _, selection := range w.Manifest.Plugins {
		source, err := w.RepositoryPath(selection.RepositoryID)
		p.noError(err, "find a probe plugin")
		plugins = append(plugins, filepath.Join(source, "ui"))
	}
	plugin := plugins[0]
	put := func(path string, value any) {
		raw, err := json.MarshalIndent(value, "", "  ")
		p.noError(err, "encode "+path)
		p.noError(os.MkdirAll(filepath.Dir(path), 0700), "create the directory of "+path)
		p.noError(os.WriteFile(path, append(raw, '\n'), 0600), "write "+path)
	}
	write := func(path, content string) {
		p.noError(os.MkdirAll(filepath.Dir(path), 0700), "create the directory of "+path)
		p.noError(os.WriteFile(path, []byte(content), 0600), "write "+path)
	}
	targets := map[string]string{}
	for _, name := range []string{"base-ui", "ai-ui", "editors"} {
		targets["@omniviewdev/"+name] = filepath.Join(ui, "packages", name)
	}
	for _, name := range []string{"runtime", "providers", "vite-plugin"} {
		targets["@omniviewdev/"+name] = filepath.Join(host, "packages", "omniviewdev-"+name)
	}
	for name, path := range targets {
		deps := map[string]string{}
		if name != "@omniviewdev/base-ui" {
			deps["@omniviewdev/base-ui"] = "^0.0.1"
		}
		if name == "@omniviewdev/vite-plugin" {
			deps["@omniviewdev/runtime"] = "^0.0.1"
		}
		peers := map[string]string{"react": "^19.0.0", "react-dom": "^19.0.0"}
		devDeps := map[string]string{}
		if name == "@omniviewdev/ai-ui" || name == "@omniviewdev/editors" {
			delete(deps, "@omniviewdev/base-ui")
			peers["@omniviewdev/base-ui"] = "^0.0.1"
			devDeps["@omniviewdev/base-ui"] = "workspace:*"
		}
		if name == "@omniviewdev/runtime" {
			delete(deps, "@omniviewdev/base-ui")
			peers["@omniviewdev/base-ui"] = "^0.0.1"
			devDeps["@omniviewdev/base-ui"] = "workspace:*"
		}
		put(filepath.Join(path, "package.json"), map[string]any{"name": name, "version": "0.0.1", "main": "./dist/index.cjs", "types": "./dist/index.d.ts", "exports": map[string]any{".": map[string]string{"types": "./dist/index.d.ts", "import": "./dist/index.cjs"}, "./style.css": "./dist/style.css", "./types": "./dist/index.d.ts", "./api": "./dist/index.cjs", "./models": "./dist/index.cjs", "./runtime": "./dist/index.cjs"}, "dependencies": deps, "devDependencies": devDeps, "peerDependencies": peers})
		write(filepath.Join(path, "dist/index.cjs"), "module.exports={marker:'before',react:require('react')};\n")
		write(filepath.Join(path, "dist/index.d.ts"), "export declare const marker: 'before';\n")
		write(filepath.Join(path, "dist/style.css"), "@layer fixture { .before { color: red } }\n")
	}
	rootManifest := func(path, version string) {
		deps := map[string]string{"react": "19.0.0", "react-dom": "19.0.0"}
		for name := range targets {
			deps[name] = "^0.0.1"
		}
		name := "fixture-plugin"
		if path == host {
			name = "fixture-host"
		} else if path == ui {
			name = "fixture-ui"
		}
		put(filepath.Join(path, "package.json"), map[string]any{"name": name, "private": true, "version": "1.0.0", "packageManager": "pnpm@" + version, "dependencies": deps})
	}
	rootManifest(host, version)
	rootManifest(ui, version)
	for _, path := range plugins {
		rootManifest(path, version)
	}
	// Nearest-child YAML exists before the cold install; native12 must honor
	// the owned root context while scripts retain their actual package cwd.
	for _, path := range append([]string{host, ui}, plugins...) {
		write(filepath.Join(path, "pnpm-workspace.yaml"), "packages:\n  - packages/*\nminimumReleaseAge: 1440\nstrictPeerDependencies: true\n")
		write(filepath.Join(path, ".gitignore"), "node_modules/\ndist/\n")
	}
	plan, err := makeLinkPlan(w)
	p.noError(err, "plan the probe links")
	graph := &BuildGraph{workspace: w, plan: plan, options: BuildOptions{Generation: "44444444-4444-4444-8444-444444444444"}}
	for _, file := range plan.Composition.Files {
		write(file.Path, string(file.Data))
	}
	ctx := context.WithValue(p.ctx, linkToolchainKey{}, graph)
	ctx = context.WithValue(ctx, linkCommandOwnerKey{}, devsession.ProcessOwner{WorkspaceID: w.Manifest.WorkspaceID, Generation: graph.options.Generation, Role: "protocol-command", Source: root})
	privateHome := filepath.Join(root, ".local", "protocol-home")
	p.noError(os.MkdirAll(privateHome, 0700), "create the private home of the probe")
	var lastOutput string
	runPNPM := func(args ...string) error {
		program, argv, err := graph.PNPMCommand(ctx, version, args...)
		p.noError(err, "select the pinned pnpm")
		command := exec.Command(program, argv...)
		command.Dir = root
		for _, entry := range os.Environ() {
			key, _, _ := strings.Cut(entry, "=")
			lower := strings.ToLower(key)
			if strings.HasPrefix(lower, "npm_config_") || strings.HasPrefix(lower, "pnpm_config_") {
				continue
			}
			switch key {
			case "HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "PNPM_HOME", "GOWORK", "GOFLAGS", "NODE_PATH", "OMNIVIEW_PNPM_NODE_PATH":
				continue
			}
			command.Env = append(command.Env, entry)
		}
		command.Env = append(command.Env, "GOWORK=off", "GOFLAGS=", "NODE_PATH=", "OMNIVIEW_PNPM_NODE_PATH=", "HOME="+privateHome, "USERPROFILE="+privateHome, "XDG_CONFIG_HOME="+filepath.Join(privateHome, "config"), "XDG_CACHE_HOME="+filepath.Join(privateHome, "cache"), "PNPM_HOME="+filepath.Join(privateHome, "pnpm"), "NPM_CONFIG_USERCONFIG="+os.DevNull, "NPM_CONFIG_GLOBALCONFIG="+os.DevNull)
		// The probe is the recorded composition installer (BeginCompositionInstall below).
		command.Env = append(command.Env, compositionInstallEnvironment+"=1")
		var stdout, stderr strings.Builder
		command.Stdout, command.Stderr = &stdout, &stderr
		err = RunRepositoryCommand(ctx, command, devsession.ProcessOwner{WorkspaceID: w.Manifest.WorkspaceID, Generation: graph.options.Generation, Role: "protocol-command", Source: root})
		lastOutput = stdout.String()
		if err != nil {
			err = fmt.Errorf("%w (native12 private diagnostic summary: stdout=%s stderr=%s)", err, protocolProbeStreamSummary(stdout.String()), protocolProbeStreamSummary(stderr.String()))
		}
		return err
	}
	assertReactMismatch := func() {
		var reports map[string]struct {
			Bad map[string][]struct {
				WantedRange  string                           `json:"wantedRange"`
				FoundVersion string                           `json:"foundVersion"`
				Parents      []struct{ Name, Version string } `json:"parents"`
			} `json:"bad"`
		}
		p.noError(json.Unmarshal([]byte(lastOutput), &reports), "recursive peer audit must produce native JSON; raw output withheld")
		for _, consumer := range append([]string{host, ui}, plugins...) {
			relative, err := filepath.Rel(root, consumer)
			p.noError(err, "relate a consumer to the probe root")
			found := false
			for _, issue := range reports[filepath.ToSlash(relative)].Bad["react"] {
				if issue.WantedRange != "^18.0.0" || issue.FoundVersion != "19.0.0" {
					continue
				}
				for _, parent := range issue.Parents {
					if parent.Name == "@omniviewdev/base-ui" && parent.Version == "0.0.1" {
						found = true
					}
				}
			}
			p.ok(found, "recursive audit omitted the controlled React18/19 peer mismatch for a selected consumer")
		}
	}
	install := func() error {
		writer, err := devoutputs.BeginCompositionInstall(ctx, w.ResolvedWorkspace, *plan.Composition)
		p.noError(err, "begin the recorded composition install")
		installErr := runPNPM("install", "--ignore-scripts", "--strict-peer-dependencies", "--no-frozen-lockfile", "--store-dir", filepath.Join(privateHome, "store"), "--registry", "https://registry.npmjs.org")
		if errors.Is(installErr, errOwnedCommandUncertain) {
			return installErr
		}
		if strings.Contains(lastOutput, "Ignoring broken lockfile") {
			installErr = errors.Join(installErr, errors.New("native pnpm discarded the selected seed as a broken lockfile"))
		}
		peerErr := runPNPM("-r", "peers", "check", "--json", "--lockfile-only")
		if errors.Is(peerErr, errOwnedCommandUncertain) {
			return peerErr
		}
		return errors.Join(installErr, peerErr, writer.Finish(context.WithoutCancel(ctx)))
	}
	p.noError(install(), "native12 cold nested composition install; raw diagnostics withheld")
	consumers := append([]string{host, ui}, plugins...)
	for _, path := range targets {
		consumers = append(consumers, path)
	}
	// Validate all consumers both before and after *directory* replacement. New
	// Node processes also prevent module cache from disguising stale hardlinks.
	probe := `import fs from 'node:fs';import path from 'node:path';import {createRequire} from 'node:module';import {fileURLToPath,pathToFileURL} from 'node:url';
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
	encoded, err := json.Marshal(targets)
	p.noError(err, "encode the probe targets")
	check := func(marker string) {
		for _, consumer := range consumers {
			_, err := linkCommand(ctx, consumer, "node", "--experimental-import-meta-resolve", "--input-type=module", "-e", probe, host, plugin, consumer, marker, string(encoded))
			p.noError(err, fmt.Sprintf("consumer %s marker %s", consumer, marker))
		}
	}
	check("before")
	for _, path := range targets {
		staging := filepath.Join(path, "dist-next")
		write(filepath.Join(staging, "index.cjs"), "module.exports={marker:'after',react:require('react')};\n")
		write(filepath.Join(staging, "index.d.ts"), "export declare const marker: 'after';\n")
		write(filepath.Join(staging, "style.css"), "@layer fixture { .after { color: blue } }\n")
		p.noError(os.Rename(filepath.Join(path, "dist"), filepath.Join(path, "dist-old")), "move a distribution aside")
		p.noError(os.Rename(staging, filepath.Join(path, "dist")), "publish a distribution")
	}
	check("after")
	// Native12 defaults to installing before exec and continuing after an
	// install failure. Managed consumers must instead reject a stale graph.
	consumerArgs := []string{"exec", "node", "--experimental-import-meta-resolve", "--input-type=module", "-e", probe, host, plugin, host, "after", string(encoded)}
	p.noError(runPNPM(consumerArgs...), "fresh graph must execute the real shared-package consumer")
	aggregatePath := filepath.Join(root, "package.json")
	aggregateBytes, err := os.ReadFile(aggregatePath)
	p.noError(err, "read the aggregate manifest")
	lockBeforeRun, err := os.ReadFile(filepath.Join(root, "pnpm-lock.yaml"))
	p.noError(err, "read the aggregate lock")
	var staleAggregate map[string]any
	p.noError(json.Unmarshal(aggregateBytes, &staleAggregate), "decode the aggregate manifest")
	staleAggregate["dependencies"].(map[string]any)["@omniviewdev/missing-workspace"] = "workspace:*"
	put(aggregatePath, staleAggregate)
	staleRunErr := runPNPM(consumerArgs...)
	lockAfterRun, lockReadErr := os.ReadFile(filepath.Join(root, "pnpm-lock.yaml"))
	p.noError(os.WriteFile(aggregatePath, aggregateBytes, 0600), "restore the aggregate manifest")
	p.noError(lockReadErr, "read the aggregate lock after the stale run")
	p.ok(staleRunErr != nil, "stale graph must not execute a consumer after an implicit installer fails")
	p.ok(bytes.Equal(lockBeforeRun, lockAfterRun), "consumer startup must not install or rewrite the aggregate lock")
	// A warm peer-only edit must fail the explicit recursive audit even if
	// native install's up-to-date fast path exits successfully.
	bad := filepath.Join(targets["@omniviewdev/base-ui"], "package.json")
	good, err := os.ReadFile(bad)
	p.noError(err, "read the peer fixture")
	var invalid map[string]any
	p.noError(json.Unmarshal(good, &invalid), "decode the peer fixture")
	invalid["peerDependencies"].(map[string]any)["react"] = "^18.0.0"
	put(bad, invalid)
	warmPlan, err := makeLinkPlan(w)
	p.noError(err, "plan the warm edit")
	plan, graph.plan = warmPlan, warmPlan
	warmErr := install()
	p.ok(!errors.Is(warmErr, errOwnedCommandUncertain), "warm installer subtree must actually terminate")
	p.ok(warmErr != nil, "warm peer-only edit must not be accepted by the install/audit transaction")
	assertReactMismatch()
	p.noError(os.WriteFile(bad, good, 0600), "restore the peer fixture")
	p.noError(runPNPM("-r", "peers", "check", "--json", "--lockfile-only"), "the restored peers must pass the recursive audit")
	// Dispose only exact recorded module outputs, then repeat with invalid
	// peers from cold resolution rather than relying on warmed metadata.
	p.noError(devoutputs.Restore(ctx, w.ResolvedWorkspace), "dispose the recorded module outputs")
	p.noError(os.Remove(filepath.Join(root, "pnpm-lock.yaml")), "remove the aggregate lock")
	put(bad, invalid)
	invalidPlan, err := makeLinkPlan(w)
	p.noError(err, "plan the cold edit")
	plan = invalidPlan
	graph.plan = invalidPlan
	// Native12 overrides can rewrite install-time peer constraints; acceptance
	// is the entire install plus recursive inspection of original manifests.
	coldInstallErr := install()
	p.ok(!errors.Is(coldInstallErr, errOwnedCommandUncertain), "cold installer subtree must actually terminate")
	p.ok(coldInstallErr != nil, "cold React18 peer must fail original-manifest audit")
	assertReactMismatch()
	p.noError(os.WriteFile(bad, good, 0600), "restore the peer fixture")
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
		"@omniviewdev/base-ui", "@omniviewdev/ai-ui", "@omniviewdev/editors",
		"@omniviewdev/runtime", "@omniviewdev/providers", "@omniviewdev/vite-plugin",
		"fixture-host", "fixture-ui", "fixture-plugin", "react-dom", "react",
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

func protocolProbeStreamSummary(raw string) string {
	summary := struct {
		Bytes       int        `json:"bytes"`
		JSONRecords int        `json:"jsonRecords"`
		JSONKeys    []string   `json:"jsonKeys"`
		Identifiers string     `json:"identifiers"`
		Phrases     []string   `json:"phrases"`
		PeerDetails [][]string `json:"peerDetails"`
	}{Bytes: len(raw), Identifiers: protocolProbeDiagnostics(raw)}
	keys := map[string]bool{}
	var visit func(any)
	visit = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			for key, child := range value {
				switch key {
				case "code", "errorCode", "err", "error", "message", "name", "level", "pkgsStack", "hint", "details", "stack":
					keys[key] = true
				}
				if key == "message" {
					if message, ok := child.(string); ok {
						summary.PeerDetails = append(summary.PeerDetails, protocolProbePeerDetails(message)...)
					}
				}
				visit(child)
			}
		case []any:
			for _, child := range value {
				visit(child)
			}
		}
	}
	for _, line := range strings.Split(raw, "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record != nil {
			summary.JSONRecords++
			visit(record)
		}
	}
	for key := range keys {
		summary.JSONKeys = append(summary.JSONKeys, key)
	}
	sort.Strings(summary.JSONKeys)
	lower := strings.ToLower(raw)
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
			summary.Phrases = append(summary.Phrases, phrase.label)
		}
	}
	encoded, _ := json.Marshal(summary)
	return string(encoded)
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
