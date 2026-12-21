package devworkspace

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
)

func TestManagedCheckRefusesDriftWithoutAdoptingIt(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: managed check composition fixture")
	}
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{NoUI: true})
	w := g.workspace
	journal := OwnershipMetadataPaths(w)["repositoryOutputs"]
	before, err := os.ReadFile(journal)
	require.NoError(t, err)
	args, err := managedCheckArguments("runtime", "test", "src/contract.test.ts")
	require.NoError(t, err)
	// A clean fixture lacks the actual installed executable. Never fall back to
	// an ancestor tool, PATH, or an installation to make up for the missing bin.
	err = runManagedCheckLocked(t.Context(), w, "runtime", "test", args, io.Discard)
	require.ErrorContains(t, err, "no installation attempted")
	stamp := filepath.Join(w.Root, "node_modules", ".pnpm-task-run-state-v1")
	writeGraphFixture(t, stamp, "external task state")
	err = runManagedCheckLocked(t.Context(), w, "runtime", "test", args, io.Discard)
	var conflict *devoutputs.Conflict
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, filepath.Dir(stamp), conflict.Target)
	after, err := os.ReadFile(journal)
	require.NoError(t, err)
	require.Equal(t, before, after)
	data, err := os.ReadFile(stamp)
	require.NoError(t, err)
	require.Equal(t, "external task state", string(data))
}

func TestManagedCheckNeverAcquiresExternalCaches(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("slow: managed cache writer lifecycle")
	}
	for _, tc := range []struct {
		path     string
		reserved bool
	}{
		{".vite-temp", false},
		{".tmp/tsconfig.app.tsbuildinfo", false},
		{".tmp/tsconfig.app.tsbuildinfo", true},
		{".vite-temp/external.mjs", true},
		{".vitest-cache/transform", true},
		{".cache/sb-vite-plugin-externals", true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			g := graphFixture(t, graphFixtureOptions{NoUI: true})
			w := g.workspace
			dir := filepath.Join(w.Root, "host", "packages", "omniviewdev-runtime")
			args, err := managedCheckArguments("runtime", "typecheck", "")
			require.NoError(t, err)
			check := func() error {
				return runManagedCheckLocked(t.Context(), w, "runtime", "typecheck", args, io.Discard)
			}
			if tc.reserved {
				writer, e := devoutputs.BeginVite(t.Context(), w.ResolvedWorkspace, dir)
				require.NoError(t, e)
				// Do not launch a check against a live cache, or finish it on
				// behalf of the current writer.
				liveErr := check()
				require.NoError(t, writer.Finish(t.Context()))
				require.Error(t, liveErr)
				require.NotContains(t, liveErr.Error(), "no installation attempted")
			}
			path := filepath.Join(dir, "node_modules", tc.path)
			if tc.path == ".vite-temp" {
				require.NoError(t, os.Mkdir(path, 0700))
			} else {
				writeGraphFixture(t, path, "external")
			}
			var conflict *devoutputs.Conflict
			require.ErrorAs(t, check(), &conflict)
			_, err = os.Lstat(path)
			require.NoError(t, err)
		})
	}
}

func TestManagedCheckRefusesToolEscapesAndStaleVersions(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: managed check tool resolution")
	}
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	dir := filepath.Join(root, "host")
	ts := filepath.Join(dir, "node_modules", "@typescript", "native")
	writeGraphFixture(t, filepath.Join(ts, "package.json"), `{"name":"typescript","version":"7.0.2"}`)
	writeGraphFixture(t, filepath.Join(ts, "bin", "tsc"), `import "../lib/tsc.js"`)
	compiler, err := managedCheckTool(root, dir, "typecheck")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(ts, "bin", "tsc"), compiler)
	installed := filepath.Join(dir, "node_modules", "vitest")
	manifest := filepath.Join(installed, "package.json")
	writeGraphFixture(t, manifest, `{"name":"vitest","version":"3.2.4"}`)
	_, err = managedCheckTool(root, dir, "test")
	require.ErrorContains(t, err, "vitest@5.1.2")
	writeGraphFixture(t, manifest, `{"name":"vitest","version":"5.1.2"}`)
	external := filepath.Join(t.TempDir(), "external.mjs")
	writeGraphFixture(t, external, `process.exit(0)`)
	if err = os.Symlink(external, filepath.Join(installed, "vitest.mjs")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	_, err = managedCheckTool(root, dir, "test")
	require.ErrorContains(t, err, "leaves its package")
}

// Use the checkout's real config loaders, including Vite 7 and 8. A Go-only
// checkout has no installed UI tools and must never fetch them for this test.
func TestManagedCheckInstalledTools(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: installed workspace check tools")
	}
	root, rootErr := filepath.Abs("../..")
	require.NoError(t, rootErr)
	root, rootErr = filepath.EvalSymlinks(root)
	require.NoError(t, rootErr)
	if _, err := os.Stat(filepath.Join(root, "node_modules", "vitest")); os.IsNotExist(err) {
		t.Skip("requires installed frontend dependencies")
	}
	for _, tc := range []struct{ target, dir, filter string }{
		{"host", ".", "ui-next/graph/core/language/lexer.test.ts"},
		{"kit", "packages/kit", "scripts/outputDirectory.test.ts"},
		{"runtime", "packages/omniviewdev-runtime", "src/activity/client.test.ts"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			dir := filepath.Join(root, tc.dir)
			cache := t.TempDir()
			run := func(kind string, args []string) string {
				t.Helper()
				script, err := managedCheckTool(root, dir, kind)
				require.NoError(t, err)
				cmd := exec.CommandContext(t.Context(), "node", managedCheckInvocation(script, kind, cache, args)...)
				cmd.Dir = dir
				cmd.Env = managedCheckEnvironment(cmd.Environ(), cache)
				out, err := cmd.CombinedOutput()
				require.NoError(t, err, "%s", out)
				return string(out)
			}

			// Scale each real project to one file and simulate an older checkout
			// whose incremental compiler writes into a protected module root.
			project := t.TempDir()
			writeGraphFixture(t, filepath.Join(project, "input.ts"), "const n: number = 42; export { n };")
			commands, err := managedCheckArguments(tc.target, "typecheck", "")
			require.NoError(t, err)
			for _, args := range commands {
				config, marshalErr := json.Marshal(map[string]any{
					"extends": filepath.Join(dir, args[1]),
					"include": []string{"input.ts"},
					"compilerOptions": map[string]any{
						"types":           []string{},
						"incremental":     true,
						"tsBuildInfoFile": "node_modules/.tmp/state.tsbuildinfo",
					},
				})
				require.NoError(t, marshalErr)
				args[1] = filepath.Join(project, args[1])
				writeGraphFixture(t, args[1], string(config))
				run("typecheck", args)
				require.NoDirExists(t, filepath.Join(project, "node_modules"))
			}

			commands, err = managedCheckArguments(tc.target, "test", tc.filter)
			require.NoError(t, err)
			output := run("test", append(commands[0], "--reporter=verbose"))
			require.Contains(t, filepath.ToSlash(output), tc.filter)
			if tc.target == "kit" {
				commands, err = managedCheckArguments(tc.target, "lint:css", "")
				require.NoError(t, err)
				run("lint:css", append(commands[0][:2], "src/components/Avatar/Avatar.module.css"))
				require.FileExists(t, filepath.Join(cache, "stylelint"))
			}
		})
	}
}

func TestManagedCheckRejectsInstallerAndOutputFlags(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: managed check CLI guard")
	}
	t.Parallel()
	for _, filter := range []string{"--configLoader=bundle", "--update", "--outputFile=result", "../other-package"} {
		_, err := managedCheckArguments("host", "test", filter)
		require.Equal(t, 2, devcontract.ExitCode(err), filter)
	}
	_, err := managedCheckArguments("host", "storybook", "")
	require.ErrorContains(t, err, "separate checkout")
	_, err = managedCheckArguments("host", "lint:css", "")
	require.Equal(t, 2, devcontract.ExitCode(err))
	_, err = managedCheckArguments("kit", "lint:css", "--fix")
	require.Equal(t, 2, devcontract.ExitCode(err))
}
