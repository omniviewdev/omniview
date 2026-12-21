package devworkspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fsnotify/fsnotify"
)

type graphManagedFixture struct{}

func (*graphManagedFixture) SetDependencyWatching(string, string, bool) error {
	return nil
}
func (*graphManagedFixture) RebuildPluginGeneration(context.Context, string, string) error {
	return nil
}

func TestWatchTreeIncludesNewSourceDirectoriesButNotOutputs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, rel := range []string{"settings/new", "log", "proto", "pkg/new/module", "packages/omniviewdev-runtime/src/feature", "packages/omniviewdev-runtime/src/bindings/nested", "dist/generated", "shims/generated", "node_modules/dependency", ".git/objects"} {
		if err := os.MkdirAll(filepath.Join(root, rel), 0700); err != nil {
			t.Fatal(err)
		}
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	g := &BuildGraph{Nodes: []BuildNode{{ID: "bindings", Directory: root}}}
	if err = g.addWatchTree(w, root); err != nil {
		t.Fatal(err)
	}
	watched := map[string]bool{}
	for _, dir := range w.WatchList() {
		watched[dir] = true
	}
	for _, rel := range []string{"settings/new", "log", "proto", "pkg/new/module", "packages/omniviewdev-runtime/src", "packages/omniviewdev-runtime/src/feature"} {
		if !watched[filepath.Join(root, rel)] {
			t.Fatalf("source not watched: %s", rel)
		}
	}
	for _, rel := range []string{"packages/omniviewdev-runtime/src/bindings", "packages/omniviewdev-runtime/src/bindings/nested", "dist", "dist/generated", "shims", "shims/generated", "node_modules", "node_modules/dependency", ".git", ".git/objects"} {
		if watched[filepath.Join(root, rel)] {
			t.Fatalf("generated/dependency output watched: %s", rel)
		}
	}
}

func TestWatchRecoversVanishingDirectoriesWithoutSkippingRealErrors(t *testing.T) {
	t.Parallel()
	g := &BuildGraph{}
	root := t.TempDir()
	tmp := filepath.Join(root, "_tmp_install")
	replacement := filepath.Join(root, "new-source")
	if err := os.Mkdir(tmp, 0700); err != nil {
		t.Fatal(err)
	}
	var seen bool
	err := g.registerWatchTree(root, true, func(path string) error {
		switch path {
		case tmp:
			if err := os.Rename(tmp, replacement); err != nil {
				return err
			}
			return os.ErrNotExist
		case replacement:
			seen = true
		}
		return nil
	})
	if err != nil || !seen {
		t.Fatalf("missed replacement after transient Add failure: seen=%v err=%v", seen, err)
	}
	add := func(string) error { return nil }
	if err := g.registerWatchTree(tmp, false, add); err != nil {
		t.Fatalf("vanished optional event root: %v", err)
	}
	if err := g.registerWatchTree(tmp, true, add); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing required root accepted: %v", err)
	}
	if err := g.registerWatchTree(replacement, false, func(string) error { return os.ErrPermission }); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("permission error lost: %v", err)
	}
}

func TestWatchSkipsKitToolScratchButKeepsReviewedReports(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	scratch := filepath.Join(root, ".tool-cache", "api-extractor")
	reports := filepath.Join(root, "api")
	for _, dir := range []string{scratch, reports} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	watched := make(map[string]bool)
	err := (&BuildGraph{}).registerWatchTree(root, true, func(path string) error {
		watched[path] = true
		return nil
	})
	if err != nil || watched[scratch] || !watched[reports] {
		t.Fatalf("unexpected kit watches: %v (%v)", watched, err)
	}
}

func TestWatchIgnoresItsGeneratedBindingsAndShims(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	if !g.generatedSourceOutput(filepath.Join(g.workspace.Root, "host/packages/omniviewdev-runtime/src/bindings/models.ts")) {
		t.Fatal("bindings generation would enqueue a second build")
	}
	if !g.generatedSourceOutput(filepath.Join(g.workspace.Root, "host/ui/providers/monaco/yaml.worker.bundle.js")) {
		t.Fatal("worker publication would enqueue a second build")
	}
	if !g.generatedSourceOutput(filepath.Join(g.workspace.Root, "host/vite.config.ts.timestamp-123-abc.mjs")) {
		t.Fatal("Vite config loading would enqueue a second build")
	}
	if g.generatedSourceOutput(filepath.Join(g.workspace.Root, "host/vite.config.ts.timestamp-human.mjs")) {
		t.Fatal("non-loader user source was ignored")
	}
	if !ignoredBuildDirectory("shims") {
		t.Fatal("shim generation would rebuild itself forever")
	}
}
