package devworkspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/stretchr/testify/require"
)

func TestLinkProtocolRejectsIndependentRootEvidence(t *testing.T) {
	t.Parallel()
	for _, evidence := range []LinkProtocolEvidence{
		{Protocol: "link", Versions: []string{"12.14.0"}, AtomicDist: true, Peers: true, Runtime: true},
		{Protocol: "workspace", Versions: []string{"10.34.7"}, AtomicDist: true, Peers: true, Runtime: true},
		{Protocol: "workspace", Versions: []string{"12.14.0", "10.6.2"}, AtomicDist: true, Peers: true, Runtime: true},
	} {
		require.Error(t, evidence.validate())
	}
	require.NoError(t, (LinkProtocolEvidence{Protocol: "workspace", Versions: []string{"12.14.0"}, AtomicDist: true, Peers: true, Runtime: true}).validate())
}

func TestLinkJournalRestoresOnlyUnchangedOwnedFiles(t *testing.T) {
	t.Parallel()
	root := linkFixtureRoot(t)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "host"), 0700))
	path := filepath.Join(root, "host", "go.mod")
	original := []byte("original\n")
	require.NoError(t, os.WriteFile(path, original, 0644))
	edit, err := snapshotLinkFile(root, path)
	require.NoError(t, err)
	edit.Applied = []byte("linked\n")
	edit.AppliedHash = linkHash(edit.Applied, true)
	j := linkJournal{SchemaVersion: 1, Root: root, WorkspaceID: "fixture", Files: []linkFile{edit}}
	require.NoError(t, writeLinkFile(root, edit, edit.Applied, true))
	require.NoError(t, restoreLinkFiles(root, &j))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, got)
	require.NoError(t, writeLinkFile(root, edit, edit.Applied, true))
	require.NoError(t, os.WriteFile(path, []byte("user change\n"), 0644))
	err = restoreLinkFiles(root, &j)
	require.ErrorContains(t, err, "changed")
	got, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "user change\n", string(got))
}

func TestLinkJournalDoesNotFollowRedirectedFiles(t *testing.T) {
	t.Parallel()
	root := linkFixtureRoot(t)
	outside := filepath.Join(t.TempDir(), "foreign")
	require.NoError(t, os.WriteFile(outside, []byte("foreign"), 0600))
	path := filepath.Join(root, "package.json")
	require.NoError(t, os.Symlink(outside, path))
	_, err := snapshotLinkFile(root, path)
	require.Error(t, err)
}

func TestLinkPlanIncludesRuntimeAndEverySelectedPlugin(t *testing.T) {
	t.Parallel()
	root := filepath.Join(linkFixtureRoot(t), "feature with spaces")
	files := map[string]string{
		"host/package.json":                                  `{"name":"host","private":true,"packageManager":"pnpm@12.14.0","dependencies":{"react":"19.0.0","react-dom":"19.0.0"}}`,
		"host/pnpm-workspace.yaml":                           "packages:\n  - packages/*\n",
		"host/packages/omniviewdev-runtime/package.json":     `{"name":"@omniviewdev/runtime","version":"1.0.0"}`,
		"host/packages/omniviewdev-providers/package.json":   `{"name":"@omniviewdev/providers","version":"1.0.0"}`,
		"host/packages/omniviewdev-vite-plugin/package.json": `{"name":"@omniviewdev/vite-plugin","version":"1.0.0"}`,
		"host/go.mod":                      "module host\n\ngo 1.26.0\n",
		"one/go.mod":                       "module one\n\ngo 1.26.0\n",
		"two/go.mod":                       "module two\n\ngo 1.26.0\n",
		"ui/package.json":                  `{"name":"ui","private":true,"packageManager":"pnpm@12.14.0"}`,
		"ui/pnpm-workspace.yaml":           "packages:\n  - packages/*\n",
		"ui/packages/base-ui/package.json": `{"name":"@omniviewdev/base-ui","version":"1.0.0"}`,
		"ui/packages/ai-ui/package.json":   `{"name":"@omniviewdev/ai-ui","version":"1.0.0"}`,
		"ui/packages/editors/package.json": `{"name":"@omniviewdev/editors","version":"1.0.0"}`,
		"one/ui/package.json":              `{"name":"plugin-one","private":true,"packageManager":"pnpm@12.14.0"}`,
		"two/ui/package.json":              `{"name":"plugin-two","private":true,"packageManager":"pnpm@12.14.0"}`,
	}
	for path, content := range files {
		path = filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0600))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(root, "sdk"), 0700))
	ui, sdk := "ui", "sdk"
	w := Workspace{ResolvedWorkspace: devcontract.ResolvedWorkspace{Root: root, Manifest: devcontract.WorkspaceManifest{Repositories: []devcontract.Repository{{ID: "omniview", Directory: "host"}, {ID: "ui", Directory: "ui"}, {ID: "sdk", Directory: "sdk"}, {ID: "one", Directory: "one"}, {ID: "two", Directory: "two"}}, Plugins: []devcontract.Plugin{{ID: "one", RepositoryID: "one"}, {ID: "two", RepositoryID: "two"}}, Links: devcontract.Links{HostPackages: true, UIRepositoryID: &ui, SDKRepositoryID: &sdk}}}}
	w.Manifest.WorkspaceID = "11111111-1111-4111-8111-111111111111"
	registerCompositionFixture(t, &w)
	plan, err := makeLinkPlan(w)
	require.NoError(t, err)
	require.Len(t, plan.Roots, 4)
	require.Len(t, plan.GoRoots, 3)
	selected, ok := plan.SDK.Directory()
	require.True(t, ok, "a linked SDK repository selects its checkout")
	require.Equal(t, filepath.Join(root, "sdk"), selected)
	for _, r := range plan.Roots {
		require.Equal(t, filepath.Join(root, "ui/packages/base-ui"), r.Targets["@omniviewdev/base-ui"])
		require.NotContains(t, r.Targets, "react")
	}
	runtime := false
	for _, c := range plan.Consumers {
		if c.Path == filepath.Join(root, "host/packages/omniviewdev-runtime") {
			runtime = true
		}
	}
	require.True(t, runtime, "runtime must receive its own effective-resolution diagnostics")
}

// The kit is a target of the composition only under the new UI, where a plugin builds against it: the feature's own kit then replaces the copy
// a plugin vendors (EX2d). The old UI's composition is what it was.
func TestLinkPlanTargetsTheKitOnlyForTheNewUI(t *testing.T) {
	for _, tc := range []struct {
		flavour string
		kit     bool
	}{{"current", false}, {"", true}, {"next", true}} {
		t.Run("OMNIVIEW_UI="+tc.flavour, func(t *testing.T) {
			t.Setenv("OMNIVIEW_UI", tc.flavour)
			root := linkFixtureRoot(t)
			files := map[string]string{
				"host/package.json":                                  `{"name":"host","private":true,"packageManager":"pnpm@12.14.0"}`,
				"host/pnpm-workspace.yaml":                           "packages:\n  - packages/*\n",
				"host/packages/omniviewdev-runtime/package.json":     `{"name":"@omniviewdev/runtime","version":"1.0.0"}`,
				"host/packages/omniviewdev-providers/package.json":   `{"name":"@omniviewdev/providers","version":"1.0.0"}`,
				"host/packages/omniviewdev-vite-plugin/package.json": `{"name":"@omniviewdev/vite-plugin","version":"1.0.0"}`,
				"host/packages/kit/package.json":                     `{"name":"@omniviewdev/kit","version":"1.0.0","private":true}`,
				"one/ui/package.json":                                `{"name":"plugin-one","private":true,"packageManager":"pnpm@12.14.0"}`,
			}
			for path, content := range files {
				path = filepath.Join(root, path)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
				require.NoError(t, os.WriteFile(path, []byte(content), 0600))
			}
			w := Workspace{ResolvedWorkspace: devcontract.ResolvedWorkspace{Root: root, Manifest: devcontract.WorkspaceManifest{Repositories: []devcontract.Repository{{ID: "omniview", Directory: "host"}, {ID: "one", Directory: "one"}}, Plugins: []devcontract.Plugin{{ID: "one", RepositoryID: "one"}}, Links: devcontract.Links{HostPackages: true}}}}
			w.Manifest.WorkspaceID = "11111111-1111-4111-8111-111111111111"
			registerCompositionFixture(t, &w)
			plan, err := makeLinkPlan(w)
			require.NoError(t, err)
			require.Equal(t, filepath.Join(root, "host/packages/omniviewdev-runtime"), plan.Composition.Targets["@omniviewdev/runtime"])
			if tc.kit {
				require.Equal(t, filepath.Join(root, "host/packages/kit"), plan.Composition.Targets["@omniviewdev/kit"])
			} else {
				require.NotContains(t, plan.Composition.Targets, "@omniviewdev/kit")
			}
			// A retained refresh can resume under a different shell environment.
			override := "next"
			if tc.kit {
				override = "current"
			}
			replayed, err := makeLinkPlanForUI(w, override)
			require.NoError(t, err)
			_, hasKit := replayed.Composition.Targets["@omniviewdev/kit"]
			require.Equal(t, !tc.kit, hasKit)
			retained := &linkJournal{Plan: plan}
			require.ErrorContains(t, checkLinkedUI(w, retained, override), "Kit selection")
			require.NoError(t, checkLinkedUI(w, retained, linkedUI(retained)))
			// A leftover packages/kit with no package.json (ignored build output stays when a branch without the kit is checked out) is no kit: the plan does not
			// fail on it, whatever the flavour.
			require.NoError(t, os.Remove(filepath.Join(root, "host/packages/kit/package.json")))
			require.NoError(t, os.MkdirAll(filepath.Join(root, "host/packages/kit/dist"), 0700))
			registerCompositionFixture(t, &w)
			plan, err = makeLinkPlan(w)
			require.NoError(t, err)
			require.NotContains(t, plan.Composition.Targets, "@omniviewdev/kit")
			// A host with no kit (the protocol probe's synthetic host, which checks pnpm and not the flavour) is planned without it, whatever the flavour.
			require.NoError(t, os.RemoveAll(filepath.Join(root, "host/packages/kit")))
			registerCompositionFixture(t, &w)
			plan, err = makeLinkPlan(w)
			require.NoError(t, err)
			require.NotContains(t, plan.Composition.Targets, "@omniviewdev/kit")
			// A redirected kit directory is refused before discovery, with the other host packages', even when no host package is linked; under the
			// old UI nothing looks at it before the composition's discovery does.
			foreign := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(foreign, "package.json"), []byte(`{"name":"@omniviewdev/kit"}`), 0600))
			require.NoError(t, os.RemoveAll(filepath.Join(root, "host/packages/kit")))
			require.NoError(t, os.Symlink(foreign, filepath.Join(root, "host/packages/kit")))
			w.Manifest.Links.HostPackages = false
			registerCompositionFixture(t, &w)
			_, err = makeLinkPlan(w)
			if tc.kit {
				require.ErrorContains(t, err, "dependency file path was redirected through a symlink")
			} else {
				require.ErrorContains(t, err, "source package/config directory was redirected through a symlink")
			}
		})
	}
}

func TestSDKReplacementPreservesUserReplacement(t *testing.T) {
	t.Parallel()
	root := linkFixtureRoot(t)
	sdk := filepath.Join(root, "sdk with spaces")
	require.NoError(t, os.MkdirAll(sdk, 0700))
	original := []byte("module fixture\n\ngo 1.26.0\n\nrequire github.com/omniviewdev/plugin-sdk v0.5.0\n")
	changed, err := linkSDK(context.Background(), root, original, sdk)
	require.NoError(t, err)
	require.Contains(t, string(changed), `"`+sdk+`"`)
	again, err := linkSDK(context.Background(), root, changed, sdk)
	require.NoError(t, err)
	require.Equal(t, changed, again)
	_, err = linkSDK(context.Background(), root, append(original, []byte("\nreplace github.com/omniviewdev/plugin-sdk => /user/sdk\n")...), sdk)
	require.ErrorContains(t, err, "replacement")
}

func TestLinkProtocolRequiresObservedGate(t *testing.T) {
	t.Parallel()
	for _, e := range []LinkProtocolEvidence{{}, {Protocol: "file", Versions: []string{"10.34.7", "10.6.2"}, AtomicDist: true, Peers: true, Runtime: true}} {
		require.Error(t, e.validate())
	}
	e := LinkProtocolEvidence{Protocol: "workspace", Versions: []string{"12.14.0"}, AtomicDist: true, Peers: true, Runtime: true}
	require.NoError(t, e.validate())
	data, err := json.Marshal(e)
	require.NoError(t, err)
	require.True(t, strings.Contains(string(data), "atomicDist"))
}

func TestLinkRestoresAbsentFilesAndRejectsInterruptedInstallerChanges(t *testing.T) {
	t.Parallel()
	root := linkFixtureRoot(t)
	path := filepath.Join(root, "pnpm-lock.yaml")
	e, err := snapshotLinkFile(root, path)
	require.NoError(t, err)
	require.False(t, e.OriginalExists)
	e.Applied = []byte("generated: true\n")
	e.AppliedHash = linkHash(e.Applied, true)
	require.NoError(t, writeLinkFile(root, e, e.Applied, true))
	j := linkJournal{Files: []linkFile{e}}
	require.NoError(t, restoreLinkFiles(root, &j))
	require.NoFileExists(t, path)
	require.NoError(t, writeLinkFile(root, e, []byte("installer crash or user edit\n"), true))
	j.Files[0].Pending = true
	require.ErrorContains(t, restoreLinkFiles(root, &j), "unverified")
}

func TestLinkRestorePreflightsAllFilesBeforeChangingAny(t *testing.T) {
	t.Parallel()
	root := linkFixtureRoot(t)
	var files []linkFile
	for _, name := range []string{"go.mod", "go.sum"} {
		path := filepath.Join(root, name)
		require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
		e, err := snapshotLinkFile(root, path)
		require.NoError(t, err)
		e.Applied = []byte("applied")
		e.AppliedHash = linkHash(e.Applied, true)
		require.NoError(t, writeLinkFile(root, e, e.Applied, true))
		files = append(files, e)
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.sum"), []byte("user"), 0600))
	require.Error(t, restoreLinkFiles(root, &linkJournal{Files: files}))
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	require.NoError(t, err)
	require.Equal(t, "applied", string(data), "first file must not restore before a later conflict is discovered")
}

func TestSDKReplacementChecksConflictsAfterMatchingDefault(t *testing.T) {
	t.Parallel()
	root := linkFixtureRoot(t)
	sdk := filepath.Join(root, "selected-sdk")
	require.NoError(t, os.MkdirAll(sdk, 0700))
	original := []byte("module fixture\n\ngo 1.26.0\n\nrequire github.com/omniviewdev/plugin-sdk v0.5.0\n\nreplace (\n github.com/omniviewdev/plugin-sdk => " + sdk + "\n github.com/omniviewdev/plugin-sdk v0.5.0 => /user/version-specific-sdk\n)\n")
	_, err := linkSDK(context.Background(), root, original, sdk)
	require.ErrorContains(t, err, "replacement")
}

func TestLinkInstallerPreservesEditorChangesAcrossProcessBoundary(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"package.json", "pnpm-workspace.yaml"} {
		t.Run(name, func(t *testing.T) {
			w, root := linkInstallerFixture(t)
			j := compositionJournalFixture(t, w)
			contents := map[string][]byte{}
			for _, file := range j.Files {
				contents[file.Path] = append([]byte(nil), file.Applied...)
			}
			edited := []byte("user edit made while pnpm was running")
			run := func(_ context.Context, _ string, _ string, _ ...string) ([]byte, error) {
				require.NoError(t, os.WriteFile(filepath.Join(root, name), edited, 0600))
				require.NoError(t, os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("installer output"), 0600))
				return nil, nil
			}
			err := installComposition(context.Background(), w.ResolvedWorkspace, j, run)
			require.ErrorContains(t, err, "changed")
			require.Error(t, restoreLinkFiles(w.Root, j))
			actual, err := os.ReadFile(filepath.Join(root, name))
			require.NoError(t, err)
			require.Equal(t, edited, actual, "unlink must not bless an editor's bytes as installer-owned")
			for _, file := range j.Files {
				if file.Path == name {
					require.Equal(t, contents[name], file.Applied)
				}
			}
		})
	}
}

func TestLinkPlanRejectsEscapedPackageAndFrontendDirectories(t *testing.T) {
	t.Parallel()
	for _, nested := range []string{"packages/omniviewdev-runtime", "ui"} {
		t.Run(nested, func(t *testing.T) {
			root := linkFixtureRoot(t)
			host, plugin := filepath.Join(root, "host"), filepath.Join(root, "plugin")
			for _, path := range []string{host, plugin} {
				require.NoError(t, os.MkdirAll(path, 0700))
				require.NoError(t, os.WriteFile(filepath.Join(path, "package.json"), []byte(`{"name":"fixture","packageManager":"pnpm@12.14.0"}`), 0600))
			}
			foreign := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(foreign, "package.json"), []byte(`{"name":"foreign"}`), 0600))
			base := host
			if nested == "ui" {
				base = plugin
			}
			path := filepath.Join(base, nested)
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
			require.NoError(t, os.Symlink(foreign, path))
			w := Workspace{ResolvedWorkspace: devcontract.ResolvedWorkspace{Root: root, Manifest: devcontract.WorkspaceManifest{Repositories: []devcontract.Repository{{ID: "omniview", Directory: "host"}, {ID: "plugin", Directory: "plugin"}}, Plugins: []devcontract.Plugin{{ID: "plugin", RepositoryID: "plugin"}}}}}
			_, err := makeLinkPlan(w)
			require.ErrorContains(t, err, "symlink")
			content, err := os.ReadFile(filepath.Join(foreign, "package.json"))
			require.NoError(t, err)
			require.Equal(t, `{"name":"foreign"}`, string(content))
		})
	}
}

func TestFailedLinkInstallerDoesNotAcquireUnknownLockfileBytes(t *testing.T) {
	t.Parallel()
	w, root := linkInstallerFixture(t)
	path := filepath.Join(root, "pnpm-lock.yaml")
	j := compositionJournalFixture(t, w)
	original := append([]byte(nil), j.Files[2].Applied...)
	run := func(_ context.Context, _ string, _ string, _ ...string) ([]byte, error) {
		require.NoError(t, os.WriteFile(path, []byte("unknown partial output"), 0600))
		return nil, devcontract.Fail(5, "fixture_failure", "fixture process failed")
	}
	require.Error(t, installComposition(context.Background(), w.ResolvedWorkspace, j, run))
	require.True(t, j.Files[2].Pending)
	require.Equal(t, original, j.Files[2].Applied)
	require.ErrorContains(t, restoreLinkFiles(w.Root, j), "unverified")
	actual, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "unknown partial output", string(actual))
}

func TestLinkPlanRejectsSelectedUIPackageSymlink(t *testing.T) {
	t.Parallel()
	root := linkFixtureRoot(t)
	host, ui, foreign := filepath.Join(root, "host"), filepath.Join(root, "ui"), t.TempDir()
	require.NoError(t, os.MkdirAll(host, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(host, "package.json"), []byte(`{"name":"host","packageManager":"pnpm@12.14.0"}`), 0600))
	require.NoError(t, os.MkdirAll(filepath.Join(ui, "packages"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(foreign, "package.json"), []byte(`{"name":"@omniviewdev/base-ui"}`), 0600))
	require.NoError(t, os.Symlink(foreign, filepath.Join(ui, "packages/base-ui")))
	id := "ui"
	w := Workspace{ResolvedWorkspace: devcontract.ResolvedWorkspace{Root: root, Manifest: devcontract.WorkspaceManifest{Repositories: []devcontract.Repository{{ID: "omniview", Directory: "host"}, {ID: "ui", Directory: "ui"}}, Links: devcontract.Links{UIRepositoryID: &id}}}}
	_, err := makeLinkPlan(w)
	require.ErrorContains(t, err, "symlink")
}

func TestLinkApplyPreflightsEditsMadeDuringSDKPlanning(t *testing.T) {
	t.Parallel()
	for _, editedName := range []string{"pnpm-workspace.yaml", "go.mod"} {
		t.Run(editedName, func(t *testing.T) {
			root := linkFixtureRoot(t)
			j := linkJournal{Root: root, Phase: "applying"}
			for _, name := range []string{"pnpm-workspace.yaml", "go.mod"} {
				path := filepath.Join(root, name)
				require.NoError(t, os.WriteFile(path, []byte("original "+name), 0600))
				e, err := snapshotLinkFile(root, path)
				require.NoError(t, err)
				e.Applied = []byte("prepared " + name)
				e.AppliedHash = linkHash(e.Applied, true)
				j.Files = append(j.Files, e)
			}
			// Model the editor save while the SDK's external go mod edit commands run,
			// after snapshots but before any prepared configuration may be applied.
			edited := []byte("editor save during SDK planning")
			require.NoError(t, os.WriteFile(filepath.Join(root, editedName), edited, 0600))
			require.ErrorContains(t, applyLinkFiles(&j), "changed")
			for _, name := range []string{"pnpm-workspace.yaml", "go.mod"} {
				actual, err := os.ReadFile(filepath.Join(root, name))
				require.NoError(t, err)
				expected := []byte("original " + name)
				if name == editedName {
					expected = edited
				}
				require.Equal(t, expected, actual, "no configuration may be applied when any original hash changed")
			}
		})
	}
}

func TestLinkEvidenceReturnsJournalValuesAndRejectsChangedState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, _ := fixtureManager(t, "omniview")
	w := fixtureWorkspace(t, m, CreateOptions{Slug: "link-evidence"})
	var err error
	_, err = m.LinkEvidence(ctx, "link-evidence")
	require.Error(t, err, "an unlinked workspace must not acquire synthetic evidence")
	host := filepath.Join(w.Root, "omniview")
	path := filepath.Join(host, "package.json")
	original := []byte(`{"name":"fixture","private":true,"packageManager":"pnpm@12.14.0","dependencies":{"react":"19.0.0","react-dom":"19.0.0"}}`)
	require.NoError(t, os.WriteFile(path, original, 0600))
	for _, name := range []string{"runtime", "providers", "vite-plugin"} {
		target := filepath.Join(host, "packages", "omniviewdev-"+name, "package.json")
		require.NoError(t, os.MkdirAll(filepath.Dir(target), 0700))
		require.NoError(t, os.WriteFile(target, []byte(`{"name":"@omniviewdev/`+name+`","version":"1.0.0"}`), 0600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(host, "pnpm-workspace.yaml"), []byte("packages:\n  - packages/*\n"), 0600))
	j := compositionJournalFixture(t, w)
	j.Phase = "linked"
	evidence := j.Evidence
	require.NoError(t, saveLinkJournal(j))
	actual, err := m.LinkEvidence(ctx, "link-evidence")
	require.NoError(t, err)
	require.Equal(t, evidence, actual)
	actual.Versions[0] = "caller mutation"
	again, err := m.LinkEvidence(ctx, "link-evidence")
	require.NoError(t, err)
	require.Equal(t, evidence, again)
	var edited map[string]any
	require.NoError(t, json.Unmarshal(original, &edited))
	edited["peerDependencies"] = map[string]string{"react": "^18.0.0"}
	edit, err := json.Marshal(edited)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, edit, 0600))
	actual, err = m.LinkEvidence(ctx, "link-evidence")
	require.NoError(t, err, "static protocol proof remains retrievable for stopped reconfiguration")
	require.Equal(t, evidence, actual)
	_, err = devcompose.Installed(w.ResolvedWorkspace, host)
	require.Error(t, err, "static proof must not authorize running stale installed inputs")
	generated := filepath.Join(w.Root, "package.json")
	require.NoError(t, os.WriteFile(generated, []byte("human aggregate edit"), 0600))
	_, err = m.LinkEvidence(ctx, "link-evidence")
	require.ErrorContains(t, err, "changed", "generated-byte ownership remains a CAS boundary")
	require.NoError(t, os.WriteFile(generated, j.Files[0].Applied, 0600))
	require.NoError(t, os.WriteFile(path, original, 0600))
	j.Manifest.DisplayName = "different selection"
	require.NoError(t, saveLinkJournal(j))
	_, err = m.LinkEvidence(ctx, "link-evidence")
	require.ErrorContains(t, err, "selection changed")
	j.Manifest = w.Manifest
	j.Phase = "applying"
	require.NoError(t, saveLinkJournal(j))
	_, err = m.LinkEvidence(ctx, "link-evidence")
	require.ErrorContains(t, err, "incomplete")
}

func TestCompositionInstallAuditsPeersBeforeAcquiringLockProvenance(t *testing.T) {
	t.Parallel()
	w, _ := linkInstallerFixture(t)
	plan, err := makeLinkPlan(w)
	require.NoError(t, err)
	require.NotNil(t, plan.Composition)
	j := linkJournal{SchemaVersion: 2, Root: w.Root, WorkspaceID: w.Manifest.WorkspaceID, Manifest: w.Manifest, Plan: plan, Phase: "applying"}
	for _, generated := range plan.Composition.Files {
		e, err := snapshotLinkFile(w.Root, generated.Path)
		require.NoError(t, err)
		e.Applied, e.AppliedHash = generated.Data, linkHash(generated.Data, true)
		j.Files = append(j.Files, e)
	}
	require.NoError(t, applyLinkFiles(&j))
	var commands [][]string
	run := func(_ context.Context, dir, program string, args ...string) ([]byte, error) {
		require.Equal(t, w.Root, dir)
		require.Equal(t, "pnpm", program)
		commands = append(commands, append([]string(nil), args...))
		if args[0] == "install" {
			require.NoError(t, os.WriteFile(filepath.Join(w.Root, "pnpm-lock.yaml"), []byte("partial generated lock"), 0600))
			return nil, nil
		}
		return nil, devcontract.Fail(5, "peer_failure", "incompatible selected peer")
	}
	require.ErrorContains(t, installComposition(context.Background(), w.ResolvedWorkspace, &j, run), "peer")
	require.Equal(t, [][]string{{"install", "--ignore-scripts", "--strict-peer-dependencies", "--no-frozen-lockfile"}, {"-r", "peers", "check", "--json", "--lockfile-only"}}, commands)
	require.ErrorContains(t, restoreLinkFiles(w.Root, &j), "unverified")
}

func linkFixtureRoot(t *testing.T) string {
	t.Helper()
	root, err := devcontract.CanonicalPath(t.TempDir())
	require.NoError(t, err)
	return root
}

func linkInstallerFixture(t *testing.T) (Workspace, string) {
	t.Helper()
	collection := linkFixtureRoot(t)
	root := filepath.Join(collection, "workspaces", "feature")
	host := filepath.Join(root, "host")
	require.NoError(t, os.MkdirAll(host, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(host, "package.json"), []byte(`{"name":"fixture","private":true,"packageManager":"pnpm@12.14.0","dependencies":{"react":"19.0.0","react-dom":"19.0.0"}}`), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(host, ".gitignore"), []byte("node_modules/\n"), 0600))
	fixtureGit(t, host, "init")
	fixtureGit(t, host, "add", ".")
	fixtureGit(t, host, "commit", "-m", "fixture source")
	w := Workspace{ResolvedWorkspace: devcontract.ResolvedWorkspace{Root: root, Manifest: devcontract.WorkspaceManifest{
		WorkspaceID:  "11111111-1111-4111-8111-111111111111",
		Repositories: []devcontract.Repository{{ID: "omniview", Directory: "host"}},
	}}}
	registerCompositionFixture(t, &w)
	return w, root
}

func fixtureLinkEvidence() LinkProtocolEvidence {
	return LinkProtocolEvidence{Protocol: "workspace", Versions: []string{"12.14.0"}, AtomicDist: true, Peers: true, Runtime: true}
}

func compositionJournalFixture(t *testing.T, w Workspace) *linkJournal {
	t.Helper()
	plan, err := makeLinkPlan(w)
	require.NoError(t, err)
	j := &linkJournal{SchemaVersion: 2, WorkspaceID: w.Manifest.WorkspaceID, Root: w.Root, Phase: "applying", Manifest: w.Manifest, Plan: plan, Evidence: fixtureLinkEvidence()}
	for _, file := range plan.Composition.Files {
		e, err := snapshotLinkFile(w.Root, file.Path)
		require.NoError(t, err)
		e.Applied, e.AppliedHash = file.Data, linkHash(file.Data, true)
		j.Files = append(j.Files, e)
	}
	require.NoError(t, applyLinkFiles(j))
	return j
}

func registerCompositionFixture(t *testing.T, w *Workspace) {
	t.Helper()
	w.Manifest.SchemaVersion = 1
	w.Manifest.Slug, w.Manifest.DisplayName = "fixture", "Fixture"
	w.Manifest.Profile.Kind = "development"
	w.Manifest.Ports.Policy = "sticky"
	for i := range w.Manifest.Repositories {
		w.Manifest.Repositories[i].BaseRef = "main"
		w.Manifest.Repositories[i].BaseCommit = strings.Repeat("a", 40)
		w.Manifest.Repositories[i].Branch = "fixture"
	}
	for i := range w.Manifest.Plugins {
		w.Manifest.Plugins[i].Mode = "managed"
	}
	w.ManifestPath = filepath.Join(w.Root, "workspace.json")
	w.StateRoot = filepath.Join(w.Root, ".state")
	require.NoError(t, w.Manifest.Validate())
	fixtureJSON(t, w.ManifestPath, w.Manifest)
}

func TestCompositionInstallNeverFinishesUncertainProducer(t *testing.T) {
	t.Parallel()
	w, _ := linkInstallerFixture(t)
	j := compositionJournalFixture(t, w)
	run := func(context.Context, string, string, ...string) ([]byte, error) {
		return nil, errors.Join(errOwnedCommandUncertain, context.Canceled)
	}
	require.ErrorIs(t, installComposition(context.Background(), w.ResolvedWorkspace, j, run), errOwnedCommandUncertain)
	require.Error(t, devoutputs.Restore(context.Background(), w.ResolvedWorkspace), "unknown descendants retain live output intent")
	require.True(t, j.Files[2].Pending)
}

func TestCompositionInstallDoesNotAdoptSourceEditAtTerminalBoundary(t *testing.T) {
	t.Parallel()
	w, _ := linkInstallerFixture(t)
	j := compositionJournalFixture(t, w)
	path := filepath.Join(w.Root, "host", "package.json")
	edit := []byte(`{"name":"edited","private":true,"packageManager":"pnpm@12.14.0","dependencies":{"react":"19.0.0","react-dom":"19.0.0"}}`)
	run := func(_ context.Context, _ string, _ string, args ...string) ([]byte, error) {
		if args[0] == "install" {
			require.NoError(t, os.WriteFile(path, edit, 0600))
			require.NoError(t, os.WriteFile(filepath.Join(w.Root, "pnpm-lock.yaml"), []byte("unattested new lock"), 0600))
		}
		return nil, nil
	}
	require.ErrorContains(t, installComposition(context.Background(), w.ResolvedWorkspace, j, run), "changed")
	require.True(t, j.Files[2].Pending)
	actual, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, edit, actual)
	require.ErrorContains(t, restoreLinkFiles(w.Root, j), "unverified")
}

// pnpm reads a vendored tarball again when it installs. What it records for the file must be what the composition checked, and a lock that says
// otherwise is not adopted: the file changed after it was checked, or the package came from somewhere else.
func TestCompositionInstallChecksWhatPnpmRecordedForAVendoredTarball(t *testing.T) {
	t.Parallel()
	record := func(integrity string) string {
		return "  vend@file:host/vendor/vend.tgz:\n    resolution: {integrity: " + integrity + ", tarball: file:host/vendor/vend.tgz}\n    version: 1.0.0\n"
	}
	// The importer resolves the dependency to the tarball's record, whose path is the one from the lock's directory; another importer that does so too is not
	// what was checked.
	placed := "  host:\n    dependencies:\n      vend: {specifier: 'file:vendor/vend.tgz', version: 'file:host/vendor/vend.tgz'}\n"
	shared := placed + "  other:\n    dependencies:\n      vend: {specifier: 'file:vendor/vend.tgz', version: 'file:host/vendor/vend.tgz'}\n"
	for _, tc := range []struct{ name, importers, packages, snapshots, want string }{
		{"the integrity that was checked", placed, record("sha512-checked"), "\n  vend@file:host/vendor/vend.tgz: {}\n", ""},
		{"another integrity", placed, record("sha512-swapped"), "{}", "not the"},
		{"no record of the tarball", placed, "  other@1.0.0: {}\n", "{}", "did not install"},
		{"a dependency that pnpm linked outside the tree", placed, record("sha512-checked"), "\n  vend@file:host/vendor/vend.tgz:\n    dependencies: {leak: link:../../tmp/secret}\n", `"leak"`},
		{"no snapshot of the tarball", placed, record("sha512-checked"), "{}", "no snapshot"},
		{"an importer that does not resolve the tarball", "  host: {}\n", record("sha512-checked"), "\n  vend@file:host/vendor/vend.tgz: {}\n", "did not resolve"},
		{"another importer that resolves the tarball too", shared, record("sha512-checked"), "\n  vend@file:host/vendor/vend.tgz: {}\n", `importer "other"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, _ := linkInstallerFixture(t)
			j := compositionJournalFixture(t, w)
			// The fixture vendors nothing: record a tarball the way the composition does, a file below the host with its hash among the inputs.
			tarball := filepath.Join(w.Root, "host/vendor/vend.tgz")
			require.NoError(t, os.MkdirAll(filepath.Dir(tarball), 0o700))
			require.NoError(t, os.WriteFile(tarball, []byte("tarball bytes"), 0o600))
			sum := sha256.Sum256([]byte("tarball bytes"))
			j.Plan.Composition.SourceHashes["host/vendor/vend.tgz"] = hex.EncodeToString(sum[:])
			j.Plan.Composition.Vendored = []devcompose.VendoredTarball{{Importer: "host", Name: "vend", Specifier: "file:vendor/vend.tgz", Tarball: "host/vendor/vend.tgz", Integrity: "sha512-checked", Override: "", Host: false}}
			run := func(_ context.Context, _ string, _ string, args ...string) ([]byte, error) {
				if args[0] == "install" {
					lock := "lockfileVersion: '9.0'\nimporters:\n" + tc.importers + "packages:\n" + tc.packages + "snapshots: " + tc.snapshots + "\n"
					require.NoError(t, os.WriteFile(filepath.Join(w.Root, "pnpm-lock.yaml"), []byte(lock), 0600))
				}
				return nil, nil
			}
			err := installComposition(context.Background(), w.ResolvedWorkspace, j, run)
			if tc.want == "" {
				require.NoError(t, err)
				require.False(t, j.Files[2].Pending)
				return
			}
			require.ErrorContains(t, err, tc.want)
			require.ErrorContains(t, err, "workspace recover", "the way out of a lock that is left pending is named")
			require.True(t, j.Files[2].Pending, "a lock that does not match what was checked is not adopted")
		})
	}
}

// A refusal of the lock that was already attested (pnpm wrote the same bytes) leaves nothing pending, so recovery is not what it asks for.
func TestCompositionInstallRefusalOfTheAttestedLockLeavesNothingPending(t *testing.T) {
	t.Parallel()
	w, _ := linkInstallerFixture(t)
	j := compositionJournalFixture(t, w)
	tarball := filepath.Join(w.Root, "host/vendor/vend.tgz")
	require.NoError(t, os.MkdirAll(filepath.Dir(tarball), 0o700))
	require.NoError(t, os.WriteFile(tarball, []byte("tarball bytes"), 0o600))
	sum := sha256.Sum256([]byte("tarball bytes"))
	j.Plan.Composition.SourceHashes["host/vendor/vend.tgz"] = hex.EncodeToString(sum[:])
	j.Plan.Composition.Vendored = []devcompose.VendoredTarball{{Importer: "host", Name: "vend", Specifier: "file:vendor/vend.tgz", Tarball: "host/vendor/vend.tgz", Integrity: "sha512-checked", Override: "", Host: false}}
	run := func(context.Context, string, string, ...string) ([]byte, error) { return nil, nil } // pnpm leaves the lock as it is
	err := installComposition(context.Background(), w.ResolvedWorkspace, j, run)
	require.ErrorContains(t, err, "did not install")
	require.NotContains(t, err.Error(), "workspace recover")
	require.False(t, j.Files[2].Pending)
}

func TestDeselectedSourceDoesNotBlockUnlinkOrRemoval(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees and child processes")
	}
	t.Parallel()
	m, root := fixtureManager(t, "ui")
	ctx := context.Background()
	w := fixtureWorkspace(t, m, CreateOptions{Slug: "deselected", Repositories: []string{"ui"}})
	var err error
	ui := filepath.Join(w.Root, "ui")
	fixtureGit(t, ui, "commit", "--allow-empty", "-m", "retained feature work")
	tip := fixtureGit(t, ui, "rev-parse", "HEAD")
	branch := fixtureGit(t, ui, "branch", "--show-current")
	_, err = m.Edit(ctx, w.Manifest.Slug, EditOptions{RemoveRepositories: []string{"ui"}})
	require.NoError(t, err)
	require.NoDirExists(t, ui)

	report, err := m.Unlink(ctx, w.Manifest.Slug)
	require.NoError(t, err)
	require.Equal(t, "unlinked", report.Phase)
	_, err = m.RemoveWorkspace(ctx, w.Manifest.Slug, RemoveOptions{}, nil)
	require.NoError(t, err)
	require.NoDirExists(t, w.Root)
	require.Equal(t, tip, fixtureGit(t, filepath.Join(root, "ui", ".bare"), "rev-parse", branch))
}

func TestUnlinkStillRejectsMissingSelectedWorktree(t *testing.T) {
	t.Parallel()
	m, _ := fixtureManager(t, "ui")
	ctx := context.Background()
	w := fixtureWorkspace(t, m, CreateOptions{Slug: "missing-selected", Repositories: []string{"ui"}})
	var err error
	ui := filepath.Join(w.Root, "ui")
	moved := filepath.Join(t.TempDir(), "moved-ui")
	require.NoError(t, os.Rename(ui, moved))

	_, err = m.Unlink(ctx, w.Manifest.Slug)
	var typed *devcontract.Error
	require.ErrorAs(t, err, &typed)
	require.Equal(t, "foreign_worktree", typed.Code)
	require.FileExists(t, filepath.Join(moved, "README"))
	require.FileExists(t, filepath.Join(w.Root, "omniview", "README"))
}

func TestLinkConflictRecoveryRequiresSavedPrerequisites(t *testing.T) {
	t.Parallel()
	root := linkFixtureRoot(t)
	path := filepath.Join(root, "go.mod")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
	entry, err := snapshotLinkFile(root, path)
	require.NoError(t, err)
	entry.AppliedHash = entry.OriginalHash
	require.NoError(t, os.WriteFile(path, []byte("user edit"), 0600))
	j := &linkJournal{Root: root, Phase: "linked", Files: []linkFile{entry}}
	check := func(wantCommand bool) {
		t.Helper()
		var failure *devcontract.Error
		require.ErrorAs(t, checkLinkFiles(root, j), &failure)
		require.Equal(t, "link_conflict", failure.Code)
		require.Equal(t, path, failure.Details["path"])
		require.Equal(t, "linked", failure.Details["linkPhase"])
		command, exists := failure.Details["recoveryCommand"]
		require.Equal(t, wantCommand, exists)
		if exists {
			require.Equal(t, workspaceRecoveryCommand(Workspace{ResolvedWorkspace: devcontract.ResolvedWorkspace{ManifestPath: filepath.Join(root, "workspace.json")}}, "refresh"), command)
		}
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, "user edit", string(got))
	}
	check(false)
	j.Evidence = LinkProtocolEvidence{Protocol: "workspace", Versions: []string{devcompose.Version}, AtomicDist: true, Peers: true, Runtime: true}
	check(false)
	w := Workspace{ResolvedWorkspace: devcontract.ResolvedWorkspace{Root: root}}
	require.NoError(t, rawSaveLaunchJSON(launchPath(w, "launch.json"), LaunchOptions{Mode: "browser"}))
	check(true)
	j.Phase = "applying"
	var failure *devcontract.Error
	require.ErrorAs(t, checkLinkFiles(root, j), &failure)
	require.NotContains(t, failure.Details, "recoveryCommand")
}
