package devworkspace

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsdk"
	sdkconfig "github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

func TestArchiveRuntimeLaunchValidation(t *testing.T) {
	archive := LaunchOptions{Mode: "browser", PluginRuntime: PluginRuntimeArchive}
	if err := archive.Validate(); err != nil {
		t.Fatalf("static browser archive runtime refused: %v", err)
	}
	for name, options := range map[string]LaunchOptions{
		"watch":         {Mode: "browser", Watch: true, PluginRuntime: PluginRuntimeArchive},
		"live frontend": {Mode: "browser", LiveFrontend: true, PluginRuntime: PluginRuntimeArchive},
		"native":        {Mode: "native", PluginRuntime: PluginRuntimeArchive},
	} {
		var failure *devcontract.Error
		if err := options.Validate(); !errors.As(err, &failure) || failure.Code != "archive_runtime_options" || failure.Exit != 2 {
			t.Fatalf("%s: incompatible combination was not refused with a usage error: %v", name, err)
		}
		if report := PreflightLaunch(context.Background(), Workspace{}, options, devsdk.ReleasePolicy()); !containsIssue(report, "archive_runtime_options") {
			t.Fatalf("%s: preflight did not report the incompatible combination: %+v", name, report.Issues)
		}
	}
	var failure *devcontract.Error
	if err := (LaunchOptions{Mode: "browser", PluginRuntime: "linked"}).Validate(); !errors.As(err, &failure) || failure.Code != "invalid_plugin_runtime" {
		t.Fatalf("unknown plugin runtime accepted: %v", err)
	}
	// Managed stays valid with every previously valid launch shape, spelled either way.
	for _, runtime := range []string{"", PluginRuntimeManaged} {
		if err := (LaunchOptions{Mode: "browser", Watch: true, LiveFrontend: true, PluginRuntime: runtime}).Validate(); err != nil {
			t.Fatalf("managed runtime %q refused: %v", runtime, err)
		}
	}
}

func containsIssue(report LaunchPreflight, code string) bool {
	for _, issue := range report.Issues {
		if issue.Code == code {
			return true
		}
	}
	return false
}

// Changing the runtime must invalidate a recorded host build: the reuse
// fingerprint of the host backend node differs between managed and archive.
func TestArchiveRuntimeChangesHostReuseFingerprint(t *testing.T) {
	f := newReuseFixture(t)
	g := f.g
	node := outputGraphNode(t, g, "host-backend")
	node.Dependencies = nil
	g.toolInputs = g.toolchainInputs // the fixture's constant stub would hide the variant
	fingerprint := func(options LaunchOptions) string {
		s := &workspaceSupervisor{workspace: g.workspace, options: options}
		g.options.HostVariant = s.hostVariant()
		inputs, err := g.nodeInputs(context.Background(), node)
		if err != nil {
			t.Fatal(err)
		}
		return inputs
	}
	managed := fingerprint(LaunchOptions{Mode: "browser"})
	if managed != fingerprint(LaunchOptions{Mode: "browser", PluginRuntime: PluginRuntimeManaged}) {
		t.Fatal("empty and explicit managed runtime produce different build fingerprints")
	}
	if managed == fingerprint(LaunchOptions{Mode: "browser", PluginRuntime: PluginRuntimeArchive}) {
		t.Fatal("archive runtime reuses a managed build fingerprint")
	}
}

func TestArchiveReadinessIsCapabilityAware(t *testing.T) {
	backend := sdkconfig.PluginMeta{ID: "p", Capabilities: []string{"resource", "ui"}}
	frontend := sdkconfig.PluginMeta{ID: "f", Capabilities: []string{"ui"}}
	// The host serves signals, so readiness waits for a declared "signals" as for every backend capability.
	signals := sdkconfig.PluginMeta{ID: "s", Capabilities: []string{"resource", "signals"}}
	// The host serves nothing for agent guidance, so it is never active and readiness does not wait for it.
	agent := sdkconfig.PluginMeta{ID: "a", Capabilities: []string{"agent"}, Agent: &sdkconfig.AgentSpec{Instructions: "agent/instructions.md"}}
	for name, tc := range map[string]struct {
		info  sdktypes.PluginInfo
		ready bool
		code  string
	}{
		"backend running with negotiated capability":  {info: sdktypes.PluginInfo{ID: "p", Metadata: backend, Enabled: true, Phase: "Running", Capabilities: []capability.Capability{"resource"}}, ready: true},
		"backend running without negotiated provider": {info: sdktypes.PluginInfo{ID: "p", Metadata: backend, Enabled: true, Phase: "Running"}},
		"backend still starting":                      {info: sdktypes.PluginInfo{ID: "p", Metadata: backend, Enabled: true, Phase: "Starting"}},
		"frontend only installed":                     {info: sdktypes.PluginInfo{ID: "f", Metadata: frontend, Enabled: true, Phase: "Installed"}, ready: true},
		"declared signals not negotiated":             {info: sdktypes.PluginInfo{ID: "s", Metadata: signals, Enabled: true, Phase: "Running", Capabilities: []capability.Capability{"resource"}}},
		"declared signals negotiated":                 {info: sdktypes.PluginInfo{ID: "s", Metadata: signals, Enabled: true, Phase: "Running", Capabilities: []capability.Capability{"resource", "signals"}}, ready: true},
		"agent guidance only":                         {info: sdktypes.PluginInfo{ID: "a", Metadata: agent, Enabled: true, Phase: "Running"}, ready: true},
		"failed":                                      {info: sdktypes.PluginInfo{ID: "p", Metadata: backend, Enabled: true, Phase: "Failed"}, code: "plugin_not_ready"},
		"dev linked source is not an archive":         {info: sdktypes.PluginInfo{ID: "p", Metadata: backend, Enabled: true, DevMode: true, Phase: "Running", Capabilities: []capability.Capability{"resource"}}, code: "archive_runtime_conflict"},
	} {
		ready, err := archivePluginReady(tc.info)
		var failure *devcontract.Error
		switch {
		case tc.code != "" && (!errors.As(err, &failure) || failure.Code != tc.code):
			t.Fatalf("%s: want %s, got %v", name, tc.code, err)
		case tc.code == "" && err != nil:
			t.Fatalf("%s: %v", name, err)
		case ready != tc.ready:
			t.Fatalf("%s: ready=%v", name, ready)
		}
	}
}

func readArchiveFiles(t *testing.T, path string) map[string][]byte {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		if header.Typeflag != tar.TypeReg {
			t.Fatalf("archive entry %s is not a regular file", header.Name)
		}
		raw, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		files[header.Name] = raw
		if header.Name == "bin/plugin" && header.Mode&0o111 == 0 {
			t.Fatal("backend entry is not executable")
		}
	}
}

func TestPluginArchiveLayoutDigestAndRefusals(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "plugin")
	if err := os.WriteFile(binary, []byte("backend bytes"), 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("backend bytes"))
	expected := hex.EncodeToString(sum[:])
	assets := filepath.Join(dir, "assets")
	if err := os.MkdirAll(filepath.Join(assets, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"entry.js": "export {}", "nested/chunk.js": "chunk"} {
		if err := os.WriteFile(filepath.Join(assets, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := archiveAssetEntries(assets, "assets/", nil)
	if err != nil || len(entries) != 2 {
		t.Fatalf("assets were not listed: %v %v", entries, err)
	}
	entries = append(entries, archiveEntry{name: "bin/plugin", path: binary, mode: 0o755})
	path := filepath.Join(dir, "out.tar.gz")
	digest, err := writePluginArchive(path, []byte("id: p\n"), entries, expected)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := sha256.Sum256(raw); hex.EncodeToString(got[:]) != digest {
		t.Fatal("reported archive digest differs from the written bytes")
	}
	files := readArchiveFiles(t, path)
	for name, want := range map[string]string{"plugin.yaml": "id: p\n", "bin/plugin": "backend bytes", "assets/entry.js": "export {}", "assets/nested/chunk.js": "chunk"} {
		if string(files[name]) != want {
			t.Fatalf("%s missing or changed: %q", name, files[name])
		}
	}
	// A backend whose bytes differ from the recorded build evidence is never packaged.
	// Bytes swapped after the recorded digest was taken are never packaged.
	if err = os.WriteFile(binary, []byte("swapped bytes"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err = writePluginArchive(filepath.Join(dir, "bad.tar.gz"), []byte("id: p\n"), entries, expected); err == nil {
		t.Fatal("backend bytes that differ from the recorded digest were packaged")
	}
	if err = os.WriteFile(binary, []byte("backend bytes"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Symlinked assets are refused, not followed.
	if err = os.Symlink(binary, filepath.Join(assets, "link.js")); err != nil {
		t.Fatal(err)
	}
	if _, err = archiveAssetEntries(assets, "assets/", nil); err == nil {
		t.Fatal("symlinked asset accepted")
	}
	if _, err = writePluginArchive(filepath.Join(dir, "link.tar.gz"), []byte("id: p\n"), []archiveEntry{{name: "assets/link.js", path: filepath.Join(assets, "link.js"), mode: 0o644}}, ""); err == nil {
		t.Fatal("symlinked input packaged")
	}
	if _, err = writePluginArchive(path, []byte("id: p\n"), nil, ""); err == nil {
		t.Fatal("existing archive was overwritten")
	}
}

func TestPublishedGeneratedFileDigestBindsBytesAfterPublication(t *testing.T) {
	w := generatedFixture(t)
	prepared, err := PrepareGeneratedTree(w, "build/p", "generation")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(prepared.Directory, "plugin"), []byte("built bytes"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = RecordGeneratedTree(prepared); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("built bytes"))
	digest, err := publishedGeneratedFileDigest(w, "build/p/plugin")
	if err != nil || digest != hex.EncodeToString(sum[:]) {
		t.Fatalf("recorded publication digest: %q %v", digest, err)
	}
	if _, err = publishedGeneratedFileDigest(w, "build/p/missing"); err == nil {
		t.Fatal("unrecorded file accepted")
	}
	if err = os.WriteFile(filepath.Join(w.Root, ".local/build/p/plugin"), []byte("swapped after build"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err = publishedGeneratedFileDigest(w, "build/p/plugin"); err == nil {
		t.Fatal("bytes mutated after the build record were accepted")
	}
}

func TestArchiveAssetsRefuseRedirectedParentDirectory(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	assets, outside := filepath.Join(dir, "assets"), filepath.Join(dir, "outside")
	for _, d := range []string{assets, outside} {
		if err = os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(outside, "secret.js"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(assets, "nested")); err != nil {
		t.Fatal(err)
	}
	if _, err = archiveAssetEntries(assets, "assets/", nil); err == nil {
		t.Fatal("asset reached through a redirected parent directory was listed")
	}
	if err = os.RemoveAll(assets); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, assets); err != nil {
		t.Fatal(err)
	}
	if _, err = archiveAssetEntries(assets, "assets/", nil); err == nil {
		t.Fatal("redirected asset root was listed")
	}
}

// Frontend-only plugin through the real ledger path: build via the graph, then
// publish; mutating or redirecting assets after the build record must fail.
func TestPublishPluginArchiveFrontendOnlyThroughOwnedOutputs(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees and child processes")
	}
	f := newReuseFixture(t)
	g := f.g
	source := filepath.Join(g.workspace.Root, "plugin")
	const manifest = "id: plugin\nversion: 0.1.0\nname: Plugin\n" +
		"roles:\n  - {id: outage, refines: status-error, default: {dark: '#EBAABB'}}\naccent: {colors: {primary: '#123456'}}\n"
	writeGraphFixture(t, filepath.Join(source, "plugin.yaml"), manifest+"capabilities: [ui]\n")
	fixtureGit(t, source, "add", "plugin.yaml")
	fixtureGit(t, source, "commit", "-m", "metadata")
	inner := g.runProducer
	g.runProducer = func(ctx context.Context, directory string, environment []string, program string, args ...string) ([]byte, error) {
		out, err := inner(ctx, directory, environment, program, args...)
		if directory == filepath.Join(source, "ui") {
			for _, entry := range environment {
				if key, value, _ := strings.Cut(entry, "="); key == "OMNIVIEW_BUILD_OUTPUT_DIRECTORY" {
					writeGraphFixture(t, filepath.Join(value, "assets", "entry.js"), "export {}\n")
					writeGraphFixture(t, filepath.Join(value, "assets", "chunk", "a.js"), "a\n")
				}
			}
		}
		return out, err
	}
	f.bootstrap(t)
	plugin := g.workspace.Manifest.Plugins[0]
	path, receipt, err := g.PublishPluginArchive(context.Background(), plugin)
	if err != nil {
		t.Fatal(err)
	}
	files := readArchiveFiles(t, path)
	if receipt.AssetFiles != 2 || string(files["assets/entry.js"]) != "export {}\n" || files["bin/plugin"] != nil || !strings.Contains(string(files["plugin.yaml"]), "id: plugin") {
		t.Fatalf("frontend-only archive layout wrong: %+v %v", receipt, files)
	}
	checkMetadata := func(files map[string][]byte) sdkconfig.PluginMeta {
		t.Helper()
		var meta sdkconfig.PluginMeta
		require.NoError(t, meta.Load(bytes.NewReader(files["plugin.yaml"])))
		require.Equal(t, "#123456", meta.Accent.Colors.Primary)
		require.Equal(t, []sdkconfig.PluginRole{{
			ID: "outage", Refines: "status-error", Default: map[string]string{"dark": "#EBAABB"},
		}}, meta.Roles)
		return meta
	}
	require.Nil(t, checkMetadata(files).Themes)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != receipt.ArchiveSHA256 {
		t.Fatal("receipt digest differs from published archive")
	}

	const familyPath = "themes/arctic.theme.json"
	const family = `{"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic","variants":[{"id":"night","name":"Night","scheme":"dark","extends":"builtin:void","colors":{"accent":"#81A1C1"}}]}`
	writeGraphFixture(t, filepath.Join(source, "plugin.yaml"), manifest+"capabilities: [ui, themes]\nthemes: {families: ["+familyPath+"]}\n")
	writeGraphFixture(t, filepath.Join(source, familyPath), family)
	path, _, err = g.PublishPluginArchive(t.Context(), plugin)
	require.NoError(t, err)
	files = readArchiveFiles(t, path)
	meta := checkMetadata(files)
	require.Equal(t, &sdkconfig.ThemesSpec{Families: []string{familyPath}}, meta.Themes)
	if !bytes.Equal(files[familyPath], []byte(family)) {
		t.Fatalf("archive changed authored theme family bytes: %q", files[familyPath])
	}
	require.Equal(t, []byte("export {}\n"), files["assets/entry.js"])

	assets := filepath.Join(source, "ui", "dist", "assets")
	if err = os.WriteFile(filepath.Join(assets, "entry.js"), []byte("tampered\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = g.PublishPluginArchive(context.Background(), plugin); err == nil {
		t.Fatal("asset mutated after the recorded publication was packaged")
	}
}

func TestThemeOnlyArchiveFromWorkspace(t *testing.T) {
	ctx := context.Background()
	m, _ := fixtureManager(t, "kubernetes")
	w, err := m.Create(ctx, CreateOptions{Slug: "theme-archive", Plugins: []string{"kubernetes"}})
	require.NoError(t, err)
	plugin := w.Manifest.Plugins[0]
	source, err := w.RepositoryPath(plugin.RepositoryID)
	require.NoError(t, err)
	const manifest = `# This comment must survive.
id: kubernetes
version: 1.0.0
name: Arctic
capabilities: [themes]
themes:
  families: [themes/arctic.theme.json]
`
	const family = `{"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic","variants":[{"id":"night","name":"Night","scheme":"dark","extends":"builtin:void","colors":{"accent":"#81A1C1"}}]}`
	const familyPath = "themes/arctic.theme.json"
	writeGraphFixture(t, filepath.Join(source, "plugin.yaml"), manifest)
	writeGraphFixture(t, filepath.Join(source, familyPath), family)
	writeGraphFixture(t, filepath.Join(source, "themes", "undeclared.theme.json"), "not a family")
	writeGraphFixture(t, filepath.Join(source, "bin", "plugin"), "not a producer output")
	writeGraphFixture(t, filepath.Join(source, "assets", "entry.js"), "throw new Error('not a producer output')")
	writeGraphFixture(t, filepath.Join(source, "go.mod"), "module tools")
	writeGraphFixture(t, filepath.Join(source, "package.json"), `{"name":"tools","packageManager":"npm@11","dependencies":{"@mui/material":"*"}}`)
	host, err := w.RepositoryPath("omniview")
	require.NoError(t, err)
	writeGraphFixture(t, filepath.Join(host, "package.json"), `{"name":"host","packageManager":"pnpm@12.14.0"}`)
	writeConsumerModule(t, host, devsdk.FloorVersion)
	report := PreflightLaunch(ctx, w, LaunchOptions{Mode: "browser", LinkEvidence: launchEvidence()}, devsdk.ReleasePolicy())
	require.True(t, report.Ready, "%v", issueCodes(report))
	require.Equal(t, []SDKConsumer{{RepositoryID: "omniview", RequiredVersion: devsdk.FloorVersion, Verification: SDKUnresolved}}, report.SDK.Consumers)
	nodes, err := planBuildNodes(w)
	require.NoError(t, err)
	for _, node := range nodes {
		require.NotEqual(t, "plugin-ui:"+plugin.ID, node.ID)
		require.NotEqual(t, "plugin-backend:"+plugin.ID, node.ID)
	}

	check := func(path string, receipt ArchivePluginStatus) {
		t.Helper()
		require.Equal(t, map[string][]byte{
			"plugin.yaml": []byte(manifest),
			familyPath:    []byte(family),
		}, readArchiveFiles(t, path))
		require.Empty(t, receipt.BackendSHA256)
		require.Zero(t, receipt.AssetFiles)
	}

	// No source composition has been linked and no producer outputs exist.
	path, receipt, err := m.BuildPluginArchive(ctx, "theme-archive", plugin.ID, io.Discard)
	require.NoError(t, err)
	check(path, receipt)

	g := &BuildGraph{workspace: w, options: BuildOptions{Generation: NewGeneration()}, Nodes: []BuildNode{
		{ID: "plugin-ui:" + plugin.ID, Directory: filepath.Join(source, "ui")},
		{ID: "plugin-backend:" + plugin.ID, Directory: source},
	}}
	path, receipt, err = g.PublishPluginArchive(ctx, plugin)
	require.NoError(t, err)
	check(path, receipt)

	writeGraphFixture(t, filepath.Join(source, familyPath), "{}")
	_, _, err = g.PublishPluginArchive(ctx, plugin)
	require.ErrorContains(t, err, familyPath)
	check(path, receipt)
	writeGraphFixture(t, filepath.Join(source, familyPath), family)

	writeGraphFixture(t, filepath.Join(source, "plugin.yaml"), manifest+strings.Repeat(" ", 256<<10))
	_, _, err = g.PublishPluginArchive(ctx, plugin)
	require.ErrorContains(t, err, "plugin.yaml exceeds")
	check(path, receipt)
	writeGraphFixture(t, filepath.Join(source, "plugin.yaml"), manifest)

	outside := t.TempDir()
	writeGraphFixture(t, filepath.Join(outside, "arctic.theme.json"), family)
	require.NoError(t, os.Rename(filepath.Join(source, "themes"), filepath.Join(source, "old-themes")))
	require.NoError(t, os.Symlink(outside, filepath.Join(source, "themes")))
	_, _, err = g.PublishPluginArchive(ctx, plugin)
	require.Error(t, err)
	check(path, receipt)

	require.NoError(t, os.Remove(filepath.Join(source, "themes")))
	require.NoError(t, os.Rename(filepath.Join(source, "old-themes"), filepath.Join(source, "themes")))
	original := source + "-original"
	require.NoError(t, os.Rename(source, original))
	require.NoError(t, os.Symlink(original, source))
	_, _, err = g.PublishPluginArchive(ctx, plugin)
	require.Error(t, err)
	check(path, receipt)
}

func TestThemeAndVisualWorkspaceArchiveUsesDeclaredFileGraph(t *testing.T) {
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	plugin := g.workspace.Manifest.Plugins[0]
	source, err := g.workspace.RepositoryPath(plugin.RepositoryID)
	require.NoError(t, err)
	const manifest = "id: plugin\ncapabilities: [themes, visuals]\nthemes: {families: [themes/arctic.theme.json]}\nvisuals: {packs: [visuals/nested/brand.json]}\n"
	const family = `{"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic","variants":[{"id":"night","name":"Night","scheme":"dark","extends":"builtin:void","colors":{"accent":"#81A1C1"}}]}`
	const visual = `{"schema":"` + derived.PackSchema + `","id":"plugin/brand","assets":[{"id":"logo","file":"icons/logo.svg","mode":"mask"}]}`
	const svg = `<svg xmlns="http://www.w3.org/2000/svg"/>`
	want := map[string][]byte{
		"plugin.yaml":                   []byte(manifest),
		"themes/arctic.theme.json":      []byte(family),
		"visuals/nested/brand.json":     []byte(visual),
		"visuals/nested/icons/logo.svg": []byte(svg),
	}
	for path, body := range want {
		writeGraphFixture(t, filepath.Join(source, path), string(body))
	}
	writeGraphFixture(t, filepath.Join(source, "visuals/nested/icons/unused.svg"), svg)
	writeGraphFixture(t, filepath.Join(source, "visuals/nested/icons/main.js"), "export {}")
	archive, receipt, err := g.PublishPluginArchive(t.Context(), plugin)
	require.NoError(t, err)
	require.Equal(t, want, readArchiveFiles(t, archive))
	require.Empty(t, receipt.BackendSHA256)

	icons := filepath.Join(source, "visuals/nested/icons")
	require.NoError(t, os.Rename(icons, icons+"-other"))
	require.NoError(t, os.Symlink("icons-other", icons))
	_, _, err = g.PublishPluginArchive(t.Context(), plugin)
	require.ErrorContains(t, err, "must be a directory, not a link")
	require.Equal(t, want, readArchiveFiles(t, archive), "a failed rebuild leaves the prior archive published")
}

func TestDevDataOnlyToolingExcludedFromLinkPlan(t *testing.T) {
	const checks = "checks: {packs: [checks/rules.yaml]}\n"
	const themes = "themes: {families: [themes/arctic.theme.json]}\n"
	for name, declaration := range map[string]string{
		"T":  "capabilities: [themes]\n" + themes,
		"C":  "capabilities: [checks]\n" + checks,
		"TC": "capabilities: [themes, checks]\n" + themes + checks,
		"V":  "capabilities: [visuals]\nvisuals: {packs: [visuals/brand.json]}\n",
	} {
		t.Run(name, func(t *testing.T) {
			checkDataOnlyTooling(t, "id: plugin\n"+declaration)
		})
	}
}

func checkDataOnlyTooling(t *testing.T, manifest string) {
	t.Helper()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	w := g.workspace
	plugin := w.Manifest.Plugins[0]
	source, err := w.RepositoryPath(plugin.RepositoryID)
	require.NoError(t, err)
	host, err := w.RepositoryPath("omniview")
	require.NoError(t, err)
	writeGraphFixture(t, filepath.Join(source, "plugin.yaml"), manifest)
	writeGraphFixture(t, filepath.Join(source, "themes/arctic.theme.json"),
		`{"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic","variants":[{"id":"night","name":"Night","scheme":"dark","extends":"builtin:void","colors":{"accent":"#81A1C1"}}]}`)
	writeGraphFixture(t, filepath.Join(source, "go.mod"), "module tools")
	frontend := filepath.Join(source, "ui")
	writeGraphFixture(t, filepath.Join(frontend, "package.json"),
		`{"name":"tools","packageManager":"npm@11","dependencies":{"@mui/material":"*"}}`)
	plan, err := makeLinkPlan(w)
	require.NoError(t, err)
	require.Equal(t, []string{host}, plan.GoRoots)
	for _, root := range plan.Roots {
		require.NotEqual(t, frontend, root.Path)
	}
	for _, consumer := range plan.Consumers {
		require.NotEqual(t, frontend, consumer.Path)
	}
	require.NoError(t, validateRuntimeUIContracts(w, plan))
	nodes, err := planBuildNodes(w)
	require.NoError(t, err)
	for _, node := range nodes {
		require.NotEqual(t, source, node.Directory)
		require.NotEqual(t, frontend, node.Directory)
	}
	writeGraphFixture(t, filepath.Join(frontend, "package.json"), "changed incidental tooling")
	require.NoError(t, devcompose.CheckInputs(*plan.Composition))
}
