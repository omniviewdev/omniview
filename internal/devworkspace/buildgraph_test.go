package devworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/devsource"
)

type graphFixtureStage uint8

const (
	graphFixtureInstalled graphFixtureStage = iota
	graphFixtureLinked
	graphFixturePlanned
)

type graphFixtureOptions struct {
	NativeOnly  bool
	NoUI        bool
	ExternalKit bool
	CheckedKit  bool
	Stage       graphFixtureStage
}

// sdkDirectory returns the SDK checkout the fixture's plan selected.
func sdkDirectory(t testing.TB, g *BuildGraph) string {
	t.Helper()
	directory, ok := g.plan.SDK.Directory()
	if !ok {
		t.Fatal("the fixture plan selects no SDK checkout")
	}
	return directory
}

// fakeSDKIdentity is the deterministic source identity fixture verifiers report.
// Incomplete evidence is refused by the typed identity itself.
func fakeSDKIdentity(directory, revision, digest string) (devsdk.Identity, error) {
	return devsdk.NewSourceIdentity(devsource.Identity{Directory: directory, Revision: revision, SourceDigest: digest})
}

func graphFixture(t *testing.T, options ...graphFixtureOptions) *BuildGraph {
	t.Helper()
	nativeOnly := len(options) != 0 && options[0].NativeOnly
	externalKit := len(options) != 0 && options[0].ExternalKit
	noUI := nativeOnly || len(options) != 0 && options[0].NoUI
	stage := graphFixtureInstalled
	if len(options) != 0 {
		stage = options[0].Stage
	}
	planningOnly := stage == graphFixturePlanned
	root := filepath.Join(t.TempDir(), "workspaces", "feature")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	uiID, sdkID := "ui", "plugin-sdk"
	w := Workspace{ResolvedWorkspace: devcontract.ResolvedWorkspace{Root: root, Manifest: devcontract.WorkspaceManifest{WorkspaceID: "11111111-1111-4111-8111-111111111111", Repositories: []devcontract.Repository{{ID: "omniview", Directory: "host"}, {ID: "ui", Directory: "ui"}, {ID: "plugin-sdk", Directory: "sdk"}, {ID: "plugin", Directory: "plugin"}}, Plugins: []devcontract.Plugin{{ID: "plugin", RepositoryID: "plugin", Mode: "managed"}}, Links: devcontract.Links{HostPackages: true, UIRepositoryID: &uiID, SDKRepositoryID: &sdkID}}}}
	packages := map[string]string{"host": "omniview", "ui": "ui", "ui/packages/base-ui": "@omniviewdev/base-ui", "ui/packages/ai-ui": "@omniviewdev/ai-ui", "ui/packages/editors": "@omniviewdev/editors", "host/packages/omniviewdev-providers": "@omniviewdev/providers", "host/packages/omniviewdev-runtime": "@omniviewdev/runtime", "host/packages/omniviewdev-vite-plugin": "@omniviewdev/vite-plugin", "host/packages/kit": "@omniviewdev/kit", "plugin/ui": "plugin-ui"}
	repositories := []string{"host", "ui", "sdk", "plugin"}
	if nativeOnly {
		w.Manifest.Repositories = []devcontract.Repository{{ID: "omniview", Directory: "host"}, {ID: "plugin-sdk", Directory: "sdk"}}
		w.Manifest.Plugins = nil
		w.Manifest.Links = devcontract.Links{SDKRepositoryID: &sdkID}
		packages = map[string]string{"host": "omniview"}
		repositories = []string{"host", "sdk"}
	}
	if noUI && !nativeOnly {
		w.Manifest.Repositories = []devcontract.Repository{{ID: "omniview", Directory: "host"}, {ID: "plugin-sdk", Directory: "sdk"}, {ID: "plugin", Directory: "plugin"}}
		w.Manifest.Links.UIRepositoryID = nil
		repositories = []string{"host", "sdk", "plugin"}
		for relative := range packages {
			if relative == "ui" || strings.HasPrefix(relative, "ui/") {
				delete(packages, relative)
			}
		}
	}
	for rel, name := range packages {
		dir := filepath.Join(root, rel)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		version := "12.14.0"
		scripts := map[string]string{"build": "builder", "typecheck": "checker"}
		if len(options) > 0 && options[0].CheckedKit && rel == "host/packages/kit" {
			scripts["build:checked"] = "checked-builder"
		}
		if rel == "host" {
			scripts["typecheck:live"] = "tsc -p tsconfig.app.json --noEmit"
		}
		if externalKit && rel == "host/packages/kit" && options[0].CheckedKit {
			scripts["generate"] = "generator"
			scripts["build:generated"] = "checked-builder"
			scripts["build:checked"] = "generator && checked-builder"
		}
		manifest := map[string]any{"name": name, "version": "1.0.0", "private": true, "packageManager": "pnpm@" + version, "dependencies": map[string]string{"react": "19.0.0", "react-dom": "19.0.0"}, "scripts": scripts}
		if externalKit && name == "@omniviewdev/runtime" {
			manifest["omniviewExternalKit"] = true
		}
		raw, _ := json.Marshal(manifest)
		if err := os.WriteFile(filepath.Join(dir, "package.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range repositories {
		if err := os.MkdirAll(filepath.Join(root, rel), 0700); err != nil {
			t.Fatal(err)
		}
	}
	workspaces := []string{"host", "ui"}
	if noUI {
		workspaces = []string{"host"}
	}
	if nativeOnly {
		workspaces = nil
	}
	for _, rel := range workspaces {
		writeGraphFixture(t, filepath.Join(root, rel, "pnpm-workspace.yaml"), "packages:\n  - packages/*\n")
	}
	writeGraphFixture(t, filepath.Join(root, "host/packages/omniviewdev-runtime/src/bindings/index.ts"), "export const original = true;\n")
	if !nativeOnly {
		writeGraphFixture(t, filepath.Join(root, "host/packages/omniviewdev-vite-plugin/shims/runtime.mjs"), "export const original = true;\n")
	}
	writeGraphFixture(t, filepath.Join(root, "host/ui/providers/monaco/yaml.worker.bundle.js"), "self.original = true;\n")
	if !planningOnly {
		for _, rel := range repositories {
			dir := filepath.Join(root, rel)
			writeGraphFixture(t, filepath.Join(dir, ".gitignore"), "node_modules/\ndist/\n")
			fixtureSeedRepository(t, dir, fmt.Sprintf("graph:%s:native=%t:externalKit=%t:checkedKit=%t", rel, nativeOnly, externalKit && rel == "host", len(options) > 0 && options[0].CheckedKit && rel == "host"))
		}
	}
	cache := filepath.Join(filepath.Dir(filepath.Dir(root)), "profile-cache")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	registerCompositionFixture(t, &w)
	p, err := makeLinkPlan(w)
	if err != nil {
		t.Fatal(err)
	}
	if !planningOnly {
		j := linkJournal{SchemaVersion: 2, WorkspaceID: w.Manifest.WorkspaceID, Root: root, Phase: "applying", Manifest: w.Manifest, Plan: p, Evidence: fixtureLinkEvidence()}
		for _, file := range p.Composition.Files {
			e, err := snapshotLinkFile(root, file.Path)
			if err != nil {
				t.Fatal(err)
			}
			e.Applied, e.AppliedHash = file.Data, linkHash(file.Data, true)
			j.Files = append(j.Files, e)
		}
		if err := applyLinkFiles(&j); err != nil {
			t.Fatal(err)
		}
		j.Phase = "linked"
		if err := saveLinkJournal(&j); err != nil {
			t.Fatal(err)
		}
	}
	if stage == graphFixtureInstalled {
		writer, err := devoutputs.BeginCompositionInstall(context.Background(), w.ResolvedWorkspace, *p.Composition)
		if err != nil {
			t.Fatal(err)
		}
		if err = writer.Finish(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	g, err := compileBuildGraph(w, p, BuildOptions{
		Generation: "22222222-2222-4222-8222-222222222222", GoBuildCacheDirectory: cache,
		VerifySDK: func(_ context.Context, request devsdk.Request) (devsdk.Identity, error) {
			directory, _ := request.Selection.Directory()
			return fakeSDKIdentity(directory, strings.Repeat("a", 40), strings.Repeat("c", 64))
		}, HostBuild: func(context.Context, HostBuildRequest) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	g.run = func(_ context.Context, _ string, program string, _ ...string) ([]byte, error) {
		if program == "pnpm" {
			return []byte("{}"), nil
		}
		return nil, os.ErrInvalid
	}
	g.runProducer = func(_ context.Context, directory string, environment []string, _ string, args ...string) ([]byte, error) {
		if len(args) == 0 || args[len(args)-1] != "build" {
			return nil, nil
		}
		for _, entry := range environment {
			key, value, _ := strings.Cut(entry, "=")
			switch key {
			case "OMNIVIEW_BUILD_OUTPUT_DIRECTORY":
				name := "index.js"
				if directory == filepath.Join(root, "host") {
					name = "index.html"
				}
				writeGraphFixture(t, filepath.Join(value, name), "actual fixture compiler output\n")
			case "OMNIVIEW_SHIMS_OUTPUT_DIRECTORY":
				writeGraphFixture(t, filepath.Join(value, "runtime.mjs"), "export const fixture = true;\n")
			case "OMNIVIEW_YAML_WORKER_OUTPUT_FILE":
				writeGraphFixture(t, value, "self.fixture = true;\n")
			}
		}
		return nil, nil
	}
	return g
}

func TestBuildGraphOrdersRuntimeBeforeShimAndConsumers(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	position := map[string]int{}
	for i, n := range g.Nodes {
		position[n.ID] = i
	}
	for _, pair := range [][2]string{{"base-ui", "ai-ui"}, {"base-ui", "editors"}, {"bindings", "runtime"}, {"providers", "runtime"}, {"kit", "runtime"}, {"runtime", "vite-plugin"}, {"vite-plugin", "plugin-ui:plugin"}, {"plugin-ui:plugin", "host-frontend"}, {"host-frontend", "host-backend"}} {
		if position[pair[0]] >= position[pair[1]] {
			t.Fatalf("%s must precede %s: %+v", pair[0], pair[1], g.Nodes)
		}
	}
	for _, n := range g.Nodes {
		if n.ID == "base-ui" && n.PNPMVersion != "12.14.0" {
			t.Fatalf("UI pin flattened: %+v", n)
		}
		if n.ID == "runtime" && n.PNPMVersion != "12.14.0" {
			t.Fatalf("host pin flattened: %+v", n)
		}
	}
}

// The runtime's build reads the kit's built types and the new UI imports the kit as a built package, and in a managed workspace nothing but this graph builds it:
// the kit is a node of every flavour's graph.
func TestBuildGraphBuildsTheKitForEveryUIFlavour(t *testing.T) {
	for _, flavour := range []string{"", "current", "next"} {
		t.Run("OMNIVIEW_UI="+flavour, func(t *testing.T) {
			t.Setenv("OMNIVIEW_UI", flavour)
			g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
			if !slices.ContainsFunc(g.Nodes, func(n BuildNode) bool { return n.ID == "kit" }) {
				t.Fatalf("no kit node for the %q flavour: %+v", flavour, g.Nodes)
			}
		})
	}
}

func TestBuildGraphBuildsTheKitBeforeItsConsumers(t *testing.T) {
	for _, flavour := range []string{"", "current", "next"} {
		t.Run("OMNIVIEW_UI="+flavour, func(t *testing.T) {
			t.Setenv("OMNIVIEW_UI", flavour)
			g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
			position := map[string]int{}
			for i, n := range g.Nodes {
				position[n.ID] = i
			}
			kit := outputGraphNode(t, g, "kit")
			if kit.Kind != "javascript" || kit.Directory != filepath.Join(g.workspace.Root, "host/packages/kit") || kit.PNPMVersion != "12.14.0" || len(kit.Dependencies) != 0 {
				t.Fatalf("the kit is not built as the host's package with the host's pin, ahead of everything: %+v", kit)
			}
			for _, consumer := range []string{"runtime", "plugin-ui:plugin", "host-frontend"} {
				if position["kit"] >= position[consumer] || !slices.Contains(outputGraphNode(t, g, consumer).Dependencies, "kit") {
					t.Fatalf("%s must wait for the kit: %+v", consumer, g.Nodes)
				}
			}
		})
	}
}

// Plan for a changed kit API. Only verified, unchanged declarations can cut
// propagation to the externalizing runtime and the shims at execution time.
func TestBuildGraphAffectedClosureOfAKitEditBuildsTheKitAndWhatConsumesIt(t *testing.T) {
	for _, flavour := range []string{"", "next"} {
		t.Run("OMNIVIEW_UI="+flavour, func(t *testing.T) {
			t.Setenv("OMNIVIEW_UI", flavour)
			g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
			got, err := g.affected([]string{filepath.Join(g.workspace.Root, "host/packages/kit/src/table/Table.tsx")})
			if err != nil {
				t.Fatal(err)
			}
			ids := map[string]bool{}
			for _, n := range got {
				ids[n.ID] = true
			}
			change, _ := g.sourceWatchChange(nil, got)
			if !change.RestartHostVite || !change.RestartPlugins["plugin"] {
				t.Fatalf("kit publication missed a live Vite consumer: %+v", change)
			}
			for _, id := range []string{"kit", "runtime", "vite-plugin", "plugin-ui:plugin", "host-frontend"} {
				if !ids[id] {
					t.Fatalf("a kit edit does not build %s: %+v", id, ids)
				}
			}
			for _, id := range []string{"providers", "bindings", "host-backend"} {
				if ids[id] {
					t.Fatalf("a kit edit builds %s, which does not consume the kit: %+v", id, ids)
				}
			}
		})
	}
}

func TestBuildGraphAffectedClosureDoesNotBuildBackendForCSS(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	got, err := g.affected([]string{filepath.Join(g.workspace.Root, "ui/packages/base-ui/src/styles.css")})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, n := range got {
		ids[n.ID] = true
	}
	for _, id := range []string{"base-ui", "ai-ui", "editors", "runtime", "vite-plugin", "plugin-ui:plugin", "host-frontend"} {
		if !ids[id] {
			t.Fatalf("missing dependent %s: %+v", id, ids)
		}
	}
	if ids["bindings"] || ids["host-backend"] {
		t.Fatalf("CSS invoked backend/bindings: %+v", ids)
	}
}

func TestBuildGraphManifestMutationRequiresExplicitRelink(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	_, err := g.affected([]string{filepath.Join(g.workspace.Root, "plugin/ui/package.json")})
	if err == nil {
		t.Fatal("manifest mutation silently reused old dependency graph")
	}
}

func TestVerifyBuildSDKRejectsWrongEffectiveSourceAndIncompleteIdentity(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	for _, tc := range []struct {
		name, dir, revision, digest string
		want                        bool
	}{
		{"selected live source", sdkDirectory(t, g), strings.Repeat("a", 40), strings.Repeat("c", 64), true},
		{"missing content identity", sdkDirectory(t, g), strings.Repeat("a", 40), "", false},
		{"malformed digest", sdkDirectory(t, g), strings.Repeat("a", 40), "invalid", false},
		{"malformed revision", sdkDirectory(t, g), "invalid", strings.Repeat("c", 64), false},
		{"wrong source", filepath.Dir(sdkDirectory(t, g)), strings.Repeat("a", 40), strings.Repeat("c", 64), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g.run = func(_ context.Context, dir, program string, args ...string) ([]byte, error) {
				return json.Marshal(map[string]any{"Path": devsdk.Module, "Dir": tc.dir, "Replace": map[string]any{"Dir": tc.dir}})
			}
			g.options.VerifySDK = func(_ context.Context, request devsdk.Request) (devsdk.Identity, error) {
				directory, _ := request.Selection.Directory()
				return fakeSDKIdentity(directory, tc.revision, tc.digest)
			}
			_, err := g.verifySDK(context.Background(), filepath.Join(g.workspace.Root, "host"))
			if (err == nil) != tc.want {
				t.Fatalf("trust result=%v want success=%v", err, tc.want)
			}
		})
	}
}

// A verifier is injected code: its answer must still describe the selected
// checkout and be source evidence, whatever it claims.
func TestVerifyBuildSDKRejectsIdentityOfAnotherCheckoutOrVariant(t *testing.T) {
	g := graphFixture(t)
	g.run = func(context.Context, string, string, ...string) ([]byte, error) {
		return json.Marshal(map[string]any{"Path": devsdk.Module, "Dir": sdkDirectory(t, g)})
	}
	published, err := devsdk.NewPublishedIdentity(devsdk.Published{
		Module: devsdk.Module, Version: "v0.16.0",
		ModuleSum: "h1:q3jMU47l+0APFGpEdbJ4d5NmAnwaloV+siwiu3G4OOU=", GoModSum: "h1:FFxi7m1H27zsC3VwMZ6Z9zVrwIytVTAkRjLT5cpv0G4=",
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, answer := range map[string]func() (devsdk.Identity, error){
		"another checkout": func() (devsdk.Identity, error) {
			return fakeSDKIdentity(filepath.Dir(sdkDirectory(t, g)), strings.Repeat("a", 40), strings.Repeat("c", 64))
		},
		"published identity": func() (devsdk.Identity, error) { return published, nil },
		"zero identity":      func() (devsdk.Identity, error) { return devsdk.Identity{}, nil },
	} {
		t.Run(name, func(t *testing.T) {
			g.options.VerifySDK = func(context.Context, devsdk.Request) (devsdk.Identity, error) { return answer() }
			if _, err := g.verifySDK(context.Background(), filepath.Join(g.workspace.Root, "host")); err == nil {
				t.Fatal("graph trusted an identity that does not describe the selected source checkout")
			}
		})
	}
}

// Typed verification must report exactly what devsource.Verify observes for the
// effective checkout, and still notice the dirty edit that makes a build stale.
func TestVerifyBuildSDKReportsTheDevsourceIdentityOfTheSelectedCheckout(t *testing.T) {
	g := graphFixture(t)
	sdk := sdkDirectory(t, g)
	g.run = func(context.Context, string, string, ...string) ([]byte, error) {
		return json.Marshal(map[string]any{"Path": devsdk.Module, "Dir": sdk, "Replace": map[string]any{"Dir": sdk}})
	}
	g.options.VerifySDK = devsdk.NewVerifier(devsdk.Policy{})
	host := filepath.Join(g.workspace.Root, "host")
	before, err := g.verifySDK(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := devsource.Verify(context.Background(), sdk)
	if err != nil {
		t.Fatal(err)
	}
	if source, ok := before.Source(); !ok || source != expected {
		t.Fatalf("graph identity %+v differs from devsource.Verify %+v", source, expected)
	}
	if err = g.verifyUnchangedSDK(context.Background(), host, before); err != nil {
		t.Fatalf("unchanged checkout was refused: %v", err)
	}
	writeGraphFixture(t, filepath.Join(sdk, "dirty.go"), "package sdk\n")
	if err = g.verifyUnchangedSDK(context.Background(), host, before); err == nil {
		t.Fatal("dirty SDK edit during a build kept the old identity trusted")
	}
}

func TestVerifyBuildSDKRejectsSourceMutationDuringBuild(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	g.run = func(_ context.Context, dir, program string, args ...string) ([]byte, error) {
		return json.Marshal(map[string]any{"Path": devsdk.Module, "Dir": sdkDirectory(t, g)})
	}
	before, err := g.verifySDK(context.Background(), filepath.Join(g.workspace.Root, "host"))
	if err != nil {
		t.Fatal(err)
	}
	g.options.VerifySDK = func(_ context.Context, request devsdk.Request) (devsdk.Identity, error) {
		directory, _ := request.Selection.Directory()
		return fakeSDKIdentity(directory, strings.Repeat("a", 40), strings.Repeat("d", 64))
	}
	if err = g.verifyUnchangedSDK(context.Background(), filepath.Join(g.workspace.Root, "host"), before); err == nil {
		t.Fatal("source mutated during build but old identity remained trusted")
	}
}

func TestCheckedKitFailureKeepsPreviousPublication(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: staged publication in real repositories")
	}
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{NoUI: true, CheckedKit: true})
	kit := outputGraphNode(t, g, "kit")
	build := g.runProducer
	fail := false
	g.runProducer = func(ctx context.Context, dir string, env []string, program string, args ...string) ([]byte, error) {
		if !slices.Equal(args, []string{"run", "build:checked"}) {
			t.Fatalf("unexpected kit command: %v", args)
		}
		if fail {
			for _, entry := range env {
				if out, ok := strings.CutPrefix(entry, "OMNIVIEW_BUILD_OUTPUT_DIRECTORY="); ok {
					writeGraphFixture(t, filepath.Join(out, "index.js"), "unchecked")
				}
			}
			return nil, os.ErrInvalid
		}
		return build(ctx, dir, env, program, "run", "build")
	}
	if err := g.buildNode(t.Context(), kit); err != nil {
		t.Fatal(err)
	}
	before, digestErr := g.outputDigest(t.Context(), kit)
	if digestErr != nil {
		t.Fatal(digestErr)
	}
	fail = true
	if err := g.buildNode(t.Context(), kit); err == nil {
		t.Fatal("failed kit check succeeded")
	}
	if after, err := g.outputDigest(t.Context(), kit); err != nil || before != after {
		t.Fatalf("failed check replaced previous kit: %q vs %q (%v)", before, after, err)
	}
}

func TestBuildGraphTypecheckFailureStopsBuild(t *testing.T) {
	t.Parallel()
	g := graphFixture(t)
	calls := []string{}
	g.runProducer = func(_ context.Context, dir string, _ []string, program string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, os.ErrInvalid
	}
	var base BuildNode
	for _, n := range g.Nodes {
		if n.ID == "base-ui" {
			base = n
		}
	}
	if err := g.buildNode(context.Background(), base); err == nil {
		t.Fatal("failed typecheck reported success")
	}
	if len(calls) != 1 || !strings.Contains(calls[0], "run typecheck") {
		t.Fatalf("build continued after typecheck: %v", calls)
	}
}

func TestBuildGraphRequiresRealSDKSourceVerifier(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	opts := g.options
	opts.VerifySDK = nil
	if _, err := compileBuildGraph(g.workspace, g.plan, opts); err == nil {
		t.Fatal("constructor accepted a missing trusted source verifier")
	}
}

// A published selection is a first-class build plan: no SDK checkout is
// required to compile the graph, but the verifier still is.
func TestBuildGraphCompilesAPublishedSelectionWithoutASourceCheckout(t *testing.T) {
	g := graphFixture(t)
	plan := g.plan
	plan.SDK = devsdk.PublishedSelection()
	compiled, err := compileBuildGraph(g.workspace, plan, g.options)
	if err != nil {
		t.Fatalf("a published selection was refused: %v", err)
	}
	if compiled.plan.SDK.Mode() != devsdk.ModePublished {
		t.Fatal("the compiled graph lost its published selection")
	}
	opts := g.options
	opts.VerifySDK = nil
	if _, err := compileBuildGraph(g.workspace, plan, opts); err == nil {
		t.Fatal("a published graph without a verifier was planned")
	}
}

func TestBuildGraphRequiresOwnedGeneration(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	opts := g.options
	opts.Generation = ""
	if _, err := compileBuildGraph(g.workspace, g.plan, opts); err == nil {
		t.Fatal("constructor accepted a missing output-owning generation")
	}
}

func TestBuildGraphPrivateLockRejectsRedirectedLeaf(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	lockPath, err := GeneratedLockPath(g.workspace, "buildgraph")
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "foreign-lock")
	if err = os.WriteFile(outside, []byte("foreign bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, lockPath); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	called := false
	if err = g.withBuildLock(context.Background(), func() error { called = true; return nil }); err == nil || called {
		t.Fatalf("redirected private lock acquired: called=%v err=%v", called, err)
	}
	bytes, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(bytes) != "foreign bytes" {
		t.Fatal("private lock changed a foreign target")
	}
}

func writeGraphFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestBuildGraphRequiresExplicitCompilerCacheOutsideSource(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	for _, cache := range []string{"", filepath.Join(g.workspace.Root, "host")} {
		options := g.options
		options.GoBuildCacheDirectory = cache
		if _, err := compileBuildGraph(g.workspace, g.plan, options); err == nil {
			t.Fatalf("constructor accepted source/unowned cache %q", cache)
		}
	}
}

func TestBuildGraphAuditsWarmPeerEditBeforeAnyBuild(t *testing.T) {
	t.Parallel()
	g := graphFixture(t)
	manifest := filepath.Join(g.workspace.Root, "ui", "packages", "base-ui", "package.json")
	var pkg map[string]any
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		t.Fatal(err)
	}
	pkg["peerDependencies"] = map[string]string{"react": "^18.0.0"}
	raw, err = json.Marshal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, raw, 0600); err != nil {
		t.Fatal(err)
	}
	audited := false
	g.run = func(_ context.Context, dir, program string, args ...string) ([]byte, error) {
		if dir != g.workspace.Root || program != "pnpm" || strings.Join(args, " ") != "-r peers check --json --lockfile-only" {
			t.Fatalf("unexpected audit command %s %s %v", dir, program, args)
		}
		audited = true
		return nil, os.ErrInvalid
	}
	g.runProducer = func(context.Context, string, []string, string, ...string) ([]byte, error) {
		t.Fatal("stale composition reached a build producer")
		return nil, nil
	}
	if err := g.Bootstrap(context.Background()); err == nil || !audited {
		t.Fatalf("warm peer edit accepted or unaudited: audited=%v err=%v", audited, err)
	}
}
